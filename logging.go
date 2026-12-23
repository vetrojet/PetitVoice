package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var diagnostic struct {
	sync.Mutex
	file *os.File
	last map[string]time.Time
}

func closeLog() {
	diagnostic.Lock()
	defer diagnostic.Unlock()
	if diagnostic.file != nil {
		diagnostic.file.Close()
		diagnostic.file = nil
	}
}

func openLog(root string) error {
	dir := filepath.Join(root, "logs")
	if e := os.MkdirAll(dir, 0755); e != nil {
		return e
	}
	path := filepath.Join(dir, "current.jsonl")
	if s, e := os.Stat(path); e == nil && s.Size() > 5*1024*1024 {
		os.Remove(filepath.Join(dir, "previous-3.jsonl"))
		for i := 2; i >= 1; i-- {
			os.Rename(filepath.Join(dir, fmt.Sprintf("previous-%d.jsonl", i)), filepath.Join(dir, fmt.Sprintf("previous-%d.jsonl", i+1)))
		}
		os.Rename(path, filepath.Join(dir, "previous-1.jsonl"))
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if e != nil {
		return e
	}
	diagnostic.file = f
	diagnostic.last = map[string]time.Time{}
	return nil
}
func event(level, name string, fields map[string]any) {
	diagnostic.Lock()
	defer diagnostic.Unlock()
	if diagnostic.file == nil {
		return
	}
	row := map[string]any{"time": time.Now().UTC().Format(time.RFC3339Nano), "level": level, "event": name, "pid": os.Getpid(), "version": "0.1.0-alpha.3"}
	for k, v := range fields {
		row[k] = v
	}
	json.NewEncoder(diagnostic.file).Encode(row)
	// Bound disk usage even in a long-running session. Keep three 5 MB files.
	if s, e := diagnostic.file.Stat(); e == nil && s.Size() > 5*1024*1024 {
		path := diagnostic.file.Name()
		dir := filepath.Dir(path)
		diagnostic.file.Close()
		os.Remove(filepath.Join(dir, "previous-3.jsonl"))
		for i := 2; i >= 1; i-- {
			os.Rename(filepath.Join(dir, fmt.Sprintf("previous-%d.jsonl", i)), filepath.Join(dir, fmt.Sprintf("previous-%d.jsonl", i+1)))
		}
		os.Rename(path, filepath.Join(dir, "previous-1.jsonl"))
		diagnostic.file, _ = os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	}
}
func problem(stage string, err error) {
	event("error", stage, map[string]any{"error": err.Error()})
	diagnostic.Lock()
	defer diagnostic.Unlock()
	key := stage + err.Error()
	if time.Since(diagnostic.last[key]) > 5*time.Second {
		fmt.Printf("%s [ERROR] %s: %v\n", time.Now().Format("15:04:05"), stage, err)
		diagnostic.last[key] = time.Now()
	}
}
func info(name string, fields map[string]any) {
	event("info", name, fields)
	fmt.Printf("%s [INFO] %s %v\n", time.Now().Format("15:04:05"), name, fields)
}

var nicknameInOCR = regexp.MustCompile(`(?i)(мобай\s+)[^,!?\n]{1,60}([,!?])`)

func redactOCR(text string) string {
	s := nicknameInOCR.ReplaceAllString(text, "${1}[name]${2}")
	s = strings.ReplaceAll(s, "\n", " ")
	r := []rune(s)
	if len(r) > 700 {
		r = r[:700]
	}
	return string(r)
}

type workerLogWriter struct{}

func (workerLogWriter) Write(data []byte) (int, error) {
	text := strings.TrimSpace(string(data))
	if text != "" {
		problem("ocr_worker", fmt.Errorf("%s", text))
	}
	return len(data), nil
}
