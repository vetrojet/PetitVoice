package launcher

import (
	"archive/zip"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const repo = "vetrojet/PetitVoice"

type asset struct {
	Name, Digest string
	Size         int64
	Hashes       map[string]string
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

//go:embed packs.json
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
				if a.Name == "PetitVoice.exe" {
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
		status(fmt.Sprintf("%s · %d%%", label, p.last), int(p.last), true)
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
func unpack(p, dir string, hashes map[string]string) error {
	z, e := zip.OpenReader(p)
	if e != nil {
		return e
	}
	defer z.Close()
	for _, f := range z.File {
		n := f.Name
		allowed := regexp.MustCompile("^audio/[A-Za-z0-9_.-]+[.]wav$").MatchString(n)
		if hashes[n] == "" {
			return fmt.Errorf("unknown file")
		}
		if valid(filepath.Join(dir, n), hashes[n]) {
			continue
		}
		if !allowed || !f.Mode().IsRegular() || f.UncompressedSize64 > 128<<20 {
			return fmt.Errorf("недопустимый файл %s", n)
		}
		src, e := f.Open()
		if e != nil {
			return e
		}
		target := filepath.Join(dir, n)
		dst, e := os.CreateTemp(filepath.Dir(target), "*.part")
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
		if !valid(dst.Name(), hashes[n]) {
			os.Remove(dst.Name())
			return fmt.Errorf("SHA-256 %s", n)
		}
		if e = os.Rename(dst.Name(), target); e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}

const version = "v0.1.0-alpha.5"

var root, label string
var ready, busy atomic.Bool
var next atomic.Pointer[release]

func Ready() bool   { return ready.Load() }
func Error(e error) { ask(e.Error(), 16) }
func write(name string, b []byte) error {
	p := filepath.Join(root, name)
	if err := os.WriteFile(p+".tmp", b, 0600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}
func status(msg string, value int, active bool) {
	b, _ := json.Marshal(map[string]any{"message": msg, "value": value, "busy": active, "ready": Ready()})
	write("download.json", b)
}
func OCR(ok bool) {
	if ok {
		write("ocr.status", []byte("ready"))
	} else {
		write("ocr.status", []byte("error"))
	}
}
func Setup(exe string, files embed.FS) (string, error) {
	root = filepath.Join(os.Getenv("LOCALAPPDATA"), "PetitVoice")
	if e := os.MkdirAll(filepath.Join(root, "audio"), 0755); e != nil {
		return "", e
	}
	lock, _ := syscall.UTF16PtrFromString("Local\\PetitVoice-" + version)
	h, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(lock)))
	if h == 0 || err == syscall.ERROR_ALREADY_EXISTS {
		return "", fmt.Errorf("PetitVoice уже запущен")
	}
	dest := "PetitVoice-" + version + ".exe"
	if !strings.EqualFold(exe, filepath.Join(root, dest)) {
		b, e := os.ReadFile(exe)
		if e != nil {
			return "", e
		}
		if e = write(dest, b); e != nil {
			return "", e
		}
	}
	for _, n := range []string{"avatar.ico", "panel.ps1", "ocr_bridge.ps1", "data/catalog.json"} {
		b, e := files.ReadFile(n)
		if e != nil {
			return "", e
		}
		if e = write(filepath.Base(n), b); e != nil {
			return "", e
		}
	}
	for _, n := range []string{"orders.txt", "voices.json"} {
		if _, e := os.Stat(filepath.Join(root, n)); os.IsNotExist(e) {
			if b, e := os.ReadFile(filepath.Join(root, "v0.1.0-alpha.1", n)); e == nil {
				write(n, b)
			}
		}
	}
	write("ocr.status", []byte("wait"))
	write("update.status", nil)
	status("Проверяем озвучки…", 0, true)
	return root, nil
}
func Start() { check(false); CheckUpdates() }

var checking atomic.Bool

func newer(a, b string) bool {
	re := regexp.MustCompile("^v([0-9]+)[.]([0-9]+)[.]([0-9]+)(-alpha[.]([0-9]+))?$")
	x, y := re.FindStringSubmatch(a), re.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for _, i := range []int{1, 2, 3, 5} {
		if i == 5 && (x[i] == "" || y[i] == "") {
			return x[i] == "" && y[i] != ""
		}
		l, _ := strconv.Atoi(x[i])
		r, _ := strconv.Atoi(y[i])
		if l != r {
			return l > r
		}
	}
	return false
}
func fallback() (release, error) {
	c := http.Client{Timeout: 12 * time.Second}
	res, e := c.Get("https://raw.githubusercontent.com/" + repo + "/main/update.json")
	if e != nil {
		return release{}, e
	}
	defer res.Body.Close()
	var r release
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&r) != nil || !tagRE.MatchString(r.Tag) || len(r.Assets) != 1 || r.Assets[0].Name != "PetitVoice.exe" || !regexp.MustCompile("^sha256:[a-f0-9]{64}$").MatchString(r.Assets[0].Digest) {
		return release{}, fmt.Errorf("invalid release metadata")
	}
	return r, nil
}
func CheckUpdates() {
	if !checking.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer checking.Store(false)
		write("update.status", []byte("Проверяем обновления…"))
		r, e := latest()
		if e != nil {
			write("update.status", []byte("Проверяем резервный источник…"))
			alt, err := fallback()
			if err != nil {
				write("update-error.log", []byte(fmt.Sprint(e, " / ", err)))
				write("update.status", []byte("GitHub недоступен. Повторим проверку через минуту."))
				time.AfterFunc(time.Minute, CheckUpdates)
				return
			}
			r = alt
		}
		if newer(r.Tag, version) {
			next.Store(&r)
			write("update.status", []byte("Доступна "+r.Tag))
			return
		}
		write("update.status", []byte("Установлена последняя версия · "+version))
	}()
}
func Download() { check(true) }
func check(fetch bool) {
	if !busy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer busy.Store(false)
		if e := voices(fetch); e != nil {
			status("Не удалось установить пакет "+label+". Повторите загрузку.", 0, false)
			write("download-error.log", []byte(e.Error()))
		}
	}()
}
func voices(fetch bool) error {
	var r release
	if e := json.Unmarshal(bootstrap, &r); e != nil {
		return e
	}
	names := map[string]string{"elsa.zip": "Эльзасани", "glenn.zip": "Гленн", "isaki.zip": "Исаки", "mobai.zip": "Мобай", "morz.zip": "Морз"}
	missing := 0
	var size int64
	for i, a := range r.Assets {
		label = names[a.Name]
		status("Проверка · "+label, 100*i/len(r.Assets), true)
		need := false
		for n, d := range a.Hashes {
			target := filepath.Join(root, n)
			if valid(target, d) {
				continue
			}
			old := filepath.Join(root, r.Tag, n)
			if valid(old, d) {
				b, e := os.ReadFile(old)
				if e == nil && write(n, b) == nil {
					continue
				}
			}
			need = true
			break
		}
		if !need {
			continue
		}
		missing++
		if !fetch {
			if !valid(filepath.Join(root, a.Digest[7:]+".zip"), a.Digest) {
				size += a.Size
			}
			continue
		}
		label = fmt.Sprintf("%d/%d · %s", i+1, len(r.Assets), label)
		status("Загрузка · "+label, 0, true)
		var p string
		var e error
		for attempt := 0; attempt < 3; attempt++ {
			p, e = download(root, r.Tag, a)
			if e == nil {
				break
			}
			status("Повтор загрузки · "+label, 0, true)
			time.Sleep(2 * time.Second)
		}
		if e != nil {
			return e
		}
		status("Распаковка · "+label, 100, true)
		if e = unpack(p, root, a.Hashes); e != nil {
			return e
		}
	}
	if missing > 0 && !fetch {
		ready.Store(false)
		status(fmt.Sprintf("Нужно установить пакетов — %d. Загрузка — %.0f МБ", missing, float64(size)/1e6), 0, false)
		return nil
	}
	ready.Store(true)
	status("Все озвучки установлены", 100, false)
	return nil
}
func Update() {
	r := next.Load()
	if r == nil || !busy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer busy.Store(false)
		label = "Обновление"
		for _, a := range r.Assets {
			if a.Name == "PetitVoice.exe" {
				p, e := download(root, r.Tag, a)
				dst := filepath.Join(root, "PetitVoice-"+r.Tag+".exe")
				if e == nil {
					e = os.Rename(p, dst)
				}
				if e == nil {
					e = exec.Command(dst).Start()
				}
				if e == nil {
					os.Exit(0)
				}
				status("Ошибка обновления. Повторите попытку.", 0, false)
				return
			}
		}
	}()
}
