package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"mobai-overlay/launcher"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
)

type voicePanel struct {
	sync.Mutex
	muted   map[string]bool
	active  string
	changed map[string]bool
}

func (v *voicePanel) update(name string, enabled bool) {
	v.Lock()
	defer v.Unlock()
	v.muted[name] = !enabled
	v.changed[name] = true
	if !enabled && v.active == name {
		stop("speaker_disabled")
		v.active = ""
	}
	event("info", "speaker_setting", map[string]any{"character": name, "enabled": enabled})
}
func (v *voicePanel) allowed(name string, state *playbackState) bool {
	v.Lock()
	defer v.Unlock()
	if v.changed[name] {
		delete(v.changed, name)
		if state.current >= 0 && speakerOf(entries[state.current]) == name {
			state.replay()
		}
		if !v.muted[name] && state.current < 0 {
			state.replay()
		}
	}
	return !v.muted[name]
}
func (v *voicePanel) start(d dialogue, path string) bool {
	v.Lock()
	defer v.Unlock()
	if v.muted[speakerOf(d)] {
		return true
	}
	v.active = speakerOf(d)
	return play(path)
}
func launchPanel(root string, signals chan os.Signal) (*voicePanel, func(), error) {
	v := &voicePanel{muted: map[string]bool{}, changed: map[string]bool{}}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-STA", "-File", filepath.Join(root, "panel.ps1"), "-OwnerID", fmt.Sprint(os.Getpid()))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stderr = workerLogWriter{}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, nil, err
	}
	ready := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			if scanner.Text() == "READY" {
				ready <- true
				continue
			}
			if scanner.Text() == "DOWNLOAD" {
				launcher.Download()
				continue
			}
			if scanner.Text() == "CHECK" {
				launcher.CheckUpdates()
				continue
			}
			if scanner.Text() == "UPDATE" {
				launcher.Update()
				continue
			}
			var change struct {
				Name    string
				Enabled bool
			}
			if json.Unmarshal(scanner.Bytes(), &change) == nil && change.Name != "" {
				v.update(change.Name, change.Enabled)
			}
		}
		cmd.Wait()
		close(ready)
		select {
		case signals <- os.Interrupt:
		default:
		}
	}()
	if !<-ready {
		return nil, nil, fmt.Errorf("panel exited before startup")
	}
	return v, func() { cmd.Process.Kill() }, nil
}
