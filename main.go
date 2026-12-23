package main

import (
	"bufio"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"mobai-overlay/launcher"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unsafe"
)

var user32 = syscall.NewLazyDLL("user32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")
var winmm = syscall.NewLazyDLL("winmm.dll")

func call(d *syscall.LazyDLL, n string, a ...uintptr) uintptr {
	r, _, _ := d.NewProc(n).Call(a...)
	return r
}
func wide(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

var audioActive atomic.Bool

func play(p string) bool {
	ok := call(winmm, "PlaySoundW", uintptr(unsafe.Pointer(wide(p))), 0, 0x20003) != 0
	audioActive.Store(ok)
	return ok
}
func stop(reason ...string) {
	call(winmm, "PlaySoundW", 0, 0, 0)
	if audioActive.Swap(false) {
		why := "state_change"
		if len(reason) > 0 {
			why = reason[0]
		}
		event("info", "audio_stop", map[string]any{"reason": why})
	}
}

type rect struct{ L, T, R, B int32 }
type bitmapInfo struct {
	Size                   uint32
	Width, Height          int32
	Planes, BitCount       uint16
	Compression, SizeImage uint32
	XP, YP                 int32
	Used, Important        uint32
}

// Capture only the visible foreground game, never read its process or files.
func capture(path string) (bool, error) { return captureArea(path, false) }
func captureArea(path string, full bool) (bool, error) {
	hwnd := call(user32, "GetForegroundWindow")
	title := make([]uint16, 512)
	call(user32, "GetWindowTextW", hwnd, uintptr(unsafe.Pointer(&title[0])), 512)
	if syscall.UTF16ToString(title) != "PetitPlanet" {
		return false, nil
	}
	var r rect
	if call(user32, "GetClientRect", hwnd, uintptr(unsafe.Pointer(&r))) == 0 {
		return false, fmt.Errorf("GetClientRect failed")
	}
	type point struct{ X, Y int32 }
	origin := point{}
	call(user32, "ClientToScreen", hwnd, uintptr(unsafe.Pointer(&origin)))
	w, h := int(r.R), int(r.B)
	if w < 320 || h < 200 {
		return false, nil
	}
	y := int(float64(h) * .64)
	ch := int(float64(h) * .32)
	if full {
		y, ch = 0, h
	}
	dc := call(user32, "GetDC", 0)
	if dc == 0 {
		return false, fmt.Errorf("GetDC failed")
	}
	defer call(user32, "ReleaseDC", 0, dc)
	mem := call(gdi, "CreateCompatibleDC", dc)
	if mem == 0 {
		return false, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer call(gdi, "DeleteDC", mem)
	bmp := call(gdi, "CreateCompatibleBitmap", dc, uintptr(w), uintptr(ch))
	if bmp == 0 {
		return false, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer call(gdi, "DeleteObject", bmp)
	old := call(gdi, "SelectObject", mem, bmp)
	ok := call(gdi, "BitBlt", mem, 0, 0, uintptr(w), uintptr(ch), dc, uintptr(origin.X), uintptr(int(origin.Y)+y), 0x40CC0020)
	call(gdi, "SelectObject", mem, old)
	if ok == 0 {
		return false, fmt.Errorf("BitBlt failed")
	}
	info := bitmapInfo{Size: 40, Width: int32(w), Height: -int32(ch), Planes: 1, BitCount: 32}
	data := make([]byte, w*ch*4)
	if call(gdi, "GetDIBits", mem, bmp, 0, uintptr(ch), uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&info)), 0) == 0 {
		return false, fmt.Errorf("GetDIBits failed")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, ch))
	for i := 0; i < len(data); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = data[i+2], data[i+1], data[i], 255
	}
	f, e := os.Create(path)
	if e != nil {
		return false, e
	}
	if w > 1920 {
		scaled := image.NewRGBA(image.Rect(0, 0, 1920, ch*1920/w))
		for py := 0; py < scaled.Bounds().Dy(); py++ {
			for px := 0; px < 1920; px++ {
				scaled.SetRGBA(px, py, img.RGBAAt(px*w/1920, py*w/1920))
			}
		}
		img = scaled
	}
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	e = encoder.Encode(f, img)
	f.Close()
	return true, e
}

type dialogue struct {
	ID, Text, End, File, Template, Variant string
	Character                              string `json:"character,omitempty"`
}

var entries = []dialogue{
	{ID: "Performance_11010070201_32450_content", Text: "Хохо приветствую Сегодня жизнь бьёт ключом Если тебе что-нибудь понадобится я всегда рядом", End: "я всегда рядом", File: "greeting.wav"},
	{ID: "Performance_11010070201_32444_content", Text: "Хохо привет Солнышко пригревает Сегодня на редкость славный денёк Если что-то понадобится ты всегда можешь обратиться ко мне", End: "обратиться ко мне", File: "weather.wav"},
}

func norm(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r == 'ё' {
			r = 'е'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
func distance(a, b []rune) int {
	p := make([]int, len(b)+1)
	for j := range p {
		p[j] = j
	}
	for i, x := range a {
		q := make([]int, len(b)+1)
		q[0] = i + 1
		for j, y := range b {
			c := 0
			if x != y {
				c = 1
			}
			q[j+1] = min(q[j]+1, p[j+1]+1, p[j]+c)
		}
		p = q
	}
	return p[len(b)]
}

var placeholder = regexp.MustCompile(`\{[^}]*\}`)

func buildPatternFor(d dialogue) (*regexp.Regexp, string, string) {
	template := d.Template
	if template == "" {
		template = d.Text
	}
	parts := placeholder.Split(template, -1)
	pattern := "^.{0,80}?"
	first, last := "", ""
	for i, p := range parts {
		part := norm(p)
		if first == "" && part != "" {
			first = part
		}
		if part != "" {
			last = part
		}
		pattern += regexp.QuoteMeta(part)
		if i < len(parts)-1 {
			pattern += ".{0,80}?"
		}
	}
	pattern += "$"
	tail := []rune(last)
	if len(tail) > 12 {
		tail = tail[len(tail)-12:]
	}
	return regexp.MustCompile(pattern), first, string(tail)
}
func match(text string) int { i, _, _ := matchScores(text); return i }

// Every candidate is checked at the same prefix length. Shared introductions
// and gender variants therefore remain ambiguous until differentiating text.
func matchEarly(text string) int {
	s, speaker, ok := dialogueBody(text)
	if !ok {
		return -1
	}
	for count := 16; count <= 64; count += 4 {
		found := -1
		ambiguous := false
		for i, d := range entries {
			if speakerOf(d) != speaker {
				continue
			}
			pattern := earlyPattern(d, count)
			if pattern == nil {
				continue
			}
			if pattern.MatchString(s) {
				if found >= 0 && entries[found].File != d.File {
					ambiguous = true
					break
				}
				found = i
			}
		}
		if found >= 0 && !ambiguous {
			return found
		}
	}
	return -1
}
func matchScores(text string) (int, float64, float64) {
	s, speaker, ok := dialogueBody(text)
	if !ok {
		return -1, 0, 0
	}
	best := -1
	// An exact complete template outranks a fuzzy suffix of another line.
	for i, d := range entries {
		if speakerOf(d) != speaker {
			continue
		}
		pattern, _, _ := patternFor(d)
		if pattern.MatchString(s) {
			if best >= 0 && entries[best].File != d.File {
				return -1, 1, 1
			}
			best = i
		}
	}
	if best >= 0 {
		return best, 1, 0
	}
	score, second := 0.0, 0.0
	for i, d := range entries {
		if speakerOf(d) != speaker {
			continue
		}
		pattern, first, tail := patternFor(d)
		if tail == "" || !strings.Contains(s, tail) {
			continue
		}
		value := 0.0
		if pattern.MatchString(s) {
			value = 1
		} else {
			prefix := []rune(first)
			if len(prefix) > 16 {
				prefix = prefix[:16]
			}
			candidate := s
			if at := strings.Index(candidate, string(prefix)); at >= 0 {
				candidate = candidate[at:]
			}
			a, b := []rune(candidate), []rune(norm(d.Text))
			value = 1 - float64(distance(a, b))/float64(max(len(a), len(b)))
		}
		if value > score {
			if best >= 0 && entries[best].File != d.File {
				second = score
			}
			best = i
			score = value
		} else if best >= 0 && entries[best].File != d.File && value > second {
			second = value
		}
	}
	if score < .90 || (score < .999 && score-second < .025) || (score >= .999 && second >= .999) {
		return -1, score, second
	}
	return best, score, second
}
func loadCatalog(root string) error {
	b, e := os.ReadFile(filepath.Join(root, "catalog.json"))
	if os.IsNotExist(e) {
		return fmt.Errorf("catalog.json is missing; keep the complete application folder together")
	}
	if e != nil {
		return e
	}
	var list []dialogue
	if e = json.Unmarshal(b, &list); e != nil {
		return e
	}
	if len(list) == 0 {
		return fmt.Errorf("empty catalog")
	}
	for _, d := range list {
		if d.ID == "" || d.Text == "" || d.File == "" || filepath.Base(d.File) != d.File || strings.ToLower(filepath.Ext(d.File)) != ".wav" {
			return fmt.Errorf("invalid catalog entry")
		}
	}
	entries = list
	return nil
}

type response struct {
	Words []boardWord
	Text  string `json:"text"`
	Error string `json:"error"`
}

//go:embed avatar.ico panel.ps1 ocr_bridge.ps1 data
var bundled embed.FS

func main() {
	call(user32, "SetProcessDPIAware")
	self := flag.Bool("self-test", false, "test matching without capture or audio")
	imagePath := flag.String("ocr-image", "", "recognize a saved image once")
	flag.Parse()
	if *self {
		tests := []struct {
			s    string
			want int
		}{{"Мобай Игрок123, хохо, приветствую! Сегодня жизнь бьёт ключом. Если тебе что-нибудь понадобится, я всегда рядом.", 0}, {"Мобай ДругоеИмя, хохо, привет! Солнышко пригревает. Сегодня на редкость славный денек. Если что-то понадобится, ты всегда можешь обратиться ко мне.", 1}, {"Мобай хохо приветствую Сегодня жизнь", -1}, {"Гленн хохо приветствую Сегодня жизнь бьет ключом Если тебе что-нибудь понадобится я всегда рядом", -1}, {"Мобай Добрый вечер, принеси мне яблоко.", -1}}
		for _, t := range tests {
			if got := match(t.s); got != t.want {
				panic(fmt.Sprintf("match=%d want=%d", got, t.want))
			}
		}
		fmt.Println("Matching tests passed")
		return
	}
	exe, _ := os.Executable()
	root := filepath.Dir(exe)
	if *imagePath == "" {
		var err error
		root, err = launcher.Setup(exe, bundled)
		if err != nil {
			launcher.Error(err)
			return
		}
	}
	if e := openLog(root); e != nil {
		fmt.Println("Cannot open diagnostic log:", e)
		return
	}
	defer func() {
		if r := recover(); r != nil {
			event("fatal", "panic", map[string]any{"error": fmt.Sprint(r), "stack": string(debug.Stack())})
		}
		event("info", "exit", nil)
		closeLog()
	}()
	if e := loadCatalog(root); e != nil {
		problem("catalog_error", e)
		return
	}
	info("startup", map[string]any{"catalog_size": len(entries), "capture": "GDI", "ocr": "Windows OCR", "game_files_access": false, "poll_interval_ms": 70, "wait_for_full_text": false, "png_compression": "none", "missing_grace_ms": 900, "switch_confirmation_ms": 300})
	bridge := exec.Command("powershell.exe", "-NoProfile", "-File", filepath.Join(root, "ocr_bridge.ps1"))
	bridge.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	input, e := bridge.StdinPipe()
	if e != nil {
		panic(e)
	}
	output, e := bridge.StdoutPipe()
	if e != nil {
		panic(e)
	}
	bridge.Stderr = workerLogWriter{}
	if e = bridge.Start(); e != nil {
		panic(e)
	}
	defer func() { stop(); input.Close(); bridge.Process.Kill(); bridge.Wait() }()
	signals := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() { <-signals; close(done); stop(); input.Close(); bridge.Process.Kill() }()
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 65536), 1024*1024)
	var panel *voicePanel
	if *imagePath == "" {
		var closePanel func()
		var panelErr error
		panel, closePanel, panelErr = launchPanel(root, signals)
		if panelErr != nil {
			launcher.Error(panelErr)
			return
		}
		defer closePanel()
		launcher.Start()
	}
	if !scanner.Scan() || scanner.Text() != "READY" {
		problem("ocr_init", fmt.Errorf("%s", scanner.Text()))
		if panel != nil {
			launcher.OCR(false)
			<-done
		}
		return
	}
	info("ocr_ready", nil)
	if panel != nil {
		launcher.OCR(true)
	}
	var boardWords []boardWord
	request := func(p string) (string, error) {
		b, _ := json.Marshal(p)
		if _, e := fmt.Fprintln(input, string(b)); e != nil {
			return "", e
		}
		if !scanner.Scan() {
			return "", fmt.Errorf("OCR worker stopped")
		}
		var r response
		if e := json.Unmarshal(scanner.Bytes(), &r); e != nil {
			return "", e
		}
		if r.Error != "" {
			return "", fmt.Errorf("%s", r.Error)
		}
		boardWords = r.Words
		return r.Text, nil
	}
	if *imagePath != "" {
		p, _ := filepath.Abs(*imagePath)
		text, e := request(p)
		fmt.Printf("OCR: %s\nmatch: %d; error: %v\n", text, match(text), e)
		started := time.Now()
		_, e = request(p)
		fmt.Printf("Warm OCR: %s; error: %v\n", time.Since(started).Round(time.Millisecond), e)
		return
	}
	tmp, e := os.MkdirTemp("", "mobai-overlay-")
	if e != nil {
		panic(e)
	}
	defer os.RemoveAll(tmp)
	fmt.Println("Only visible foreground PetitPlanet. No game files or memory access.")
	path := filepath.Join(tmp, "frame.png")
	playback := newPlaybackState()
	previousVisible := false
	previousHash := ""
	heartbeat := time.Now()
	frames := 0
	paused := false
	keys := map[int]bool{}
	os.Remove(filepath.Join(root, "orders.visible"))
	orders := orderHelper{root: root}
	orders.hide()
	defer orders.hide()
	press := make(chan struct{}, 1)
	quit := make(chan struct{})
	defer close(quit)
	go watchHintKey(press, quit)
	for {
		select {
		case <-done:
			return
		default:
		}
		scan := false
		for _, key := range []int{118, 119, 120} {
			down := call(user32, "GetAsyncKeyState", uintptr(key))&0x8000 != 0
			if down && !keys[key] {
				if key == 118 {
					scan = true
				} else if key == 119 {
					orders.hide()
					paused = !paused
					stop("paused")
					playback.interrupt()
					info("pause", map[string]any{"paused": paused})
				} else {
					playback.replay()
				}
			}
			keys[key] = down
		}
		if paused {
			select {
			case <-press:
			default:
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		started := time.Now()
		visible, e := capture(path)
		if e != nil {
			problem("capture_error", e)
			stop()
			time.Sleep(time.Second)
			continue
		}
		if visible != previousVisible {
			info("game_visibility", map[string]any{"foreground": visible})
			previousVisible = visible
		}
		if !visible {
			select {
			case <-press:
			default:
			}
			orders.hide()
			stop("game_not_foreground")
			playback.interrupt()
			time.Sleep(250 * time.Millisecond)
			continue
		}
		captureMS := time.Since(started).Milliseconds()
		ocrStarted := time.Now()
		text, e := request(path)
		ocrMS := time.Since(ocrStarted).Milliseconds()
		if e != nil {
			problem("ocr_error", e)
			return
		}
		orders.kitchen(text, time.Now())
		select {
		case <-press:
			orders.toggle()
		default:
		}
		if scan || orders.due(text) {
			orders.read(path, request, scan, &boardWords)
		}
		found, bestScore, secondScore := matchScores(text)
		matchMode := "complete"
		if found < 0 {
			found = matchEarly(text)
			if found >= 0 {
				matchMode = "unique_prefix"
			}
		}
		_, detectedSpeaker, speakerVisible := dialogueBody(text)
		if found < 0 && !speakerVisible && retainCurrentWithoutSpeaker(text, playback.current) {
			found = playback.current
			matchMode = "retained_speaker_missing"
		}
		matchedID := ""
		if found >= 0 && !panel.allowed(speakerOf(entries[found]), &playback) {
			found = -1
			matchMode = "speaker_disabled"
		}
		if found >= 0 {
			matchedID = entries[found].ID
		}
		frames++
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))[:16]
		if hash != previousHash {
			event("debug", "ocr_change", map[string]any{"text_hash": hash, "characters": len([]rune(text)), "ocr_preview": redactOCR(text), "speaker_detected": detectedSpeaker, "match_index": found, "match_mode": matchMode, "text_id": matchedID, "match_score": bestScore, "runner_up_score": secondScore, "capture_ocr_ms": time.Since(started).Milliseconds(), "capture_png_ms": captureMS, "ocr_ms": ocrMS})
			previousHash = hash
		}
		if time.Since(heartbeat) > 30*time.Second {
			event("info", "heartbeat", map[string]any{"frames": frames, "capture_ocr_ms": time.Since(started).Milliseconds(), "capture_png_ms": captureMS, "ocr_ms": ocrMS})
			heartbeat = time.Now()
		}
		decision := playback.observe(found, speakerVisible, started)
		if decision.stopReason != "" {
			stop(decision.stopReason)
		}
		if decision.play >= 0 {
			selected := entries[decision.play]
			if launcher.Ready() && !panel.start(selected, filepath.Join(root, "audio", selected.File)) {
				problem("audio_error", fmt.Errorf("PlaySoundW returned false: %s", selected.File))
				playback.replay()
				time.Sleep(time.Second)
				continue
			}
			if launcher.Ready() {
				info("audio_play", map[string]any{"text_id": selected.ID, "character": speakerOf(selected), "file": selected.File, "match_mode": matchMode, "candidate_to_play_ms": decision.candidateMS, "capture_ocr_ms": time.Since(started).Milliseconds(), "capture_png_ms": captureMS, "ocr_ms": ocrMS})
			}
		}
		time.Sleep(70 * time.Millisecond)
	}
}
