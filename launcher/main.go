package main

import (
	"archive/zip"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const repo = "vetrojet/PetitVoice"

type asset struct {
	Name, Digest string
	Size         int64
}
type release struct {
	Tag    string `json:"tag_name"`
	Assets []asset
}

var tagRE = regexp.MustCompile("^v[0-9]+[.][0-9]+[.][0-9]+(-[a-zA-Z0-9.]+)?$")

func ask(msg string, flags uintptr) bool {
	a, _ := syscall.UTF16PtrFromString(msg)
	b, _ := syscall.UTF16PtrFromString("PetitVoice")
	n, _, _ := syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), flags)
	return n == 6
}

//go:embed bootstrap.json
var bootstrap []byte

func latest() (release, error) {
	c := http.Client{Timeout: 12 * time.Second}
	r, e := c.Get("https://api.github.com/repos/" + repo + "/releases?per_page=10")
	if e != nil {
		return release{}, e
	}
	defer r.Body.Close()
	var rows []release
	if r.StatusCode != 200 {
		return release{}, fmt.Errorf("GitHub %s", r.Status)
	}
	if e = json.NewDecoder(r.Body).Decode(&rows); e != nil {
		return release{}, e
	}
	for _, v := range rows {
		if tagRE.MatchString(v.Tag) {
			for _, a := range v.Assets {
				if a.Name == "app.zip" {
					return v, nil
				}
			}
		}
	}
	return release{}, fmt.Errorf("нет доступного релиза")
}
func valid(p, d string) bool {
	f, e := os.Open(p)
	if e != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return e == nil && fmt.Sprintf("sha256:%x", h.Sum(nil)) == d
}

type progress struct{ total, bytes, last int64 }

func (p *progress) Write(b []byte) (int, error) {
	p.bytes += int64(len(b))
	if p.total > 0 && p.bytes*100/p.total >= p.last+2 {
		p.last = p.bytes * 100 / p.total
		fmt.Printf("\r%d%%  ", p.last)
	}
	return len(b), nil
}
func download(dir, tag string, a asset) (string, error) {
	if !regexp.MustCompile("^sha256:[a-f0-9]{64}$").MatchString(a.Digest) {
		return "", fmt.Errorf("нет SHA-256 для %s", a.Name)
	}
	p := filepath.Join(dir, a.Digest[7:]+".zip")
	if valid(p, a.Digest) {
		return p, nil
	}
	fmt.Printf("%s  %.1f MB\n", a.Name, float64(a.Size)/1e6)
	c := http.Client{Timeout: 60 * time.Minute}
	r, e := c.Get("https://github.com/" + repo + "/releases/download/" + tag + "/" + a.Name)
	if e != nil {
		return "", e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return "", fmt.Errorf("%s %s", a.Name, r.Status)
	}
	tmp := p + ".part"
	defer os.Remove(tmp)
	f, e := os.Create(tmp)
	if e != nil {
		return "", e
	}
	defer fmt.Println()
	n, e := io.Copy(io.MultiWriter(f, &progress{total: a.Size}), io.LimitReader(r.Body, a.Size+1))
	f.Close()
	if e != nil || n != a.Size || !valid(tmp, a.Digest) {
		return "", fmt.Errorf("ошибка загрузки %s", a.Name)
	}
	return p, os.Rename(tmp, p)
}
func unpack(p, dir string, app bool) error {
	z, e := zip.OpenReader(p)
	if e != nil {
		return e
	}
	defer z.Close()
	for _, f := range z.File {
		n := f.Name
		allowed := regexp.MustCompile("^audio/[A-Za-z0-9_.-]+[.]wav$").MatchString(n)
		if app {
			allowed = n == "overlay.exe" || n == "panel.ps1" || n == "ocr_bridge.ps1" || n == "catalog.json"
		}
		if !allowed || !f.Mode().IsRegular() || f.UncompressedSize64 > 128<<20 {
			return fmt.Errorf("недопустимый файл %s", n)
		}
		src, e := f.Open()
		if e != nil {
			return e
		}
		dst, e := os.OpenFile(filepath.Join(dir, n), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			src.Close()
			return e
		}
		_, e = io.Copy(dst, src)
		src.Close()
		ce := dst.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}
func verify(dir string) error {
	for _, n := range []string{"overlay.exe", "panel.ps1", "ocr_bridge.ps1"} {
		if _, e := os.Stat(filepath.Join(dir, n)); e != nil {
			return e
		}
	}
	data, e := os.ReadFile(filepath.Join(dir, "catalog.json"))
	if e != nil {
		return e
	}
	var rows []struct{ File string }
	if json.Unmarshal(data, &rows) != nil || len(rows) == 0 {
		return fmt.Errorf("ошибка каталога")
	}
	for _, r := range rows {
		if !filepath.IsLocal(r.File) {
			return fmt.Errorf("путь WAV")
		}
		if _, e = os.Stat(filepath.Join(dir, "audio", r.File)); e != nil {
			return e
		}
	}
	return nil
}
func install(root, old string, r release) error {
	stage, e := os.MkdirTemp(root, "stage-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	if e = os.Mkdir(filepath.Join(stage, "audio"), 0755); e != nil {
		return e
	}
	for _, a := range r.Assets {
		if !regexp.MustCompile("^[a-z0-9_-]+[.]zip$").MatchString(a.Name) {
			continue
		}
		p, e := download(root, r.Tag, a)
		if e != nil {
			return e
		}
		if e = unpack(p, stage, a.Name == "app.zip"); e != nil {
			return e
		}
	}
	if e = verify(stage); e != nil {
		return e
	}
	for _, name := range []string{"voices.json", "orders.txt"} {
		if d, err := os.ReadFile(filepath.Join(root, old, name)); err == nil {
			if e = os.WriteFile(filepath.Join(stage, name), d, 0600); e != nil {
				return e
			}
		}
	}
	if e = os.Rename(stage, filepath.Join(root, r.Tag)); e != nil {
		return e
	}
	ptr := filepath.Join(root, "current")
	if e = os.WriteFile(ptr+".tmp", []byte(r.Tag), 0600); e != nil {
		return e
	}
	return os.Rename(ptr+".tmp", ptr)
}
func run() error {
	root := filepath.Join(os.Getenv("LOCALAPPDATA"), "PetitVoice")
	if e := os.MkdirAll(root, 0755); e != nil {
		return e
	}
	lock, e := syscall.UTF16PtrFromString("Local\\PetitVoiceInstaller")
	if e != nil {
		return e
	}
	h, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(lock)))
	if h == 0 || err == syscall.ERROR_ALREADY_EXISTS {
		return fmt.Errorf("Установка уже выполняется")
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	b, _ := os.ReadFile(filepath.Join(root, "current"))
	old := strings.TrimSpace(string(b))
	if !tagRE.MatchString(old) {
		old = ""
	}
	fmt.Println("PetitVoice | Checking GitHub...")
	r, e := latest()
	if e != nil && old == "" {
		fmt.Println("GitHub API unavailable. Installing bundled release.")
		r = release{}
		if err := json.Unmarshal(bootstrap, &r); err != nil {
			return err
		}
		e = nil
	}
	if e == nil && r.Tag != old {
		if old == "" || ask("Доступна версия "+r.Tag+". Закройте оверлей перед обновлением. Установить?", 0x24) {
			e = install(root, old, r)
			if e == nil {
				old = r.Tag
			}
		}
	}
	if e != nil {
		if old == "" {
			return e
		}
		fmt.Println("Offline:", e)
		if r.Tag != "" {
			ask("Обновление не удалось. Запускаю предыдущую версию.\n"+e.Error(), 48)
		}
	}
	dir := filepath.Join(root, old)
	cmd := exec.Command(filepath.Join(dir, "overlay.exe"))
	cmd.Dir = dir
	return cmd.Start()
}
func main() {
	if e := run(); e != nil {
		ask(e.Error(), 16)
	}
}
