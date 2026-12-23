package launcher

import (
	"archive/zip"

	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestUnsafe(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "bad.zip")
	f, _ := os.Create(p)
	w := zip.NewWriter(f)
	w.Create("../escape.wav")
	w.Close()
	f.Close()
	if unpack(p, d, nil) == nil {
		t.Fatal("path traversal")
	}
}

func TestVoiceCache(t *testing.T) {
	root = t.TempDir()
	os.Mkdir(filepath.Join(root, "audio"), 0755)
	if e := voices(false); e != nil || Ready() {
		t.Fatal("empty install", e)
	}
	src := os.Getenv("PV_TEST_PACKS")
	if src == "" {
		return
	}
	var r release
	json.Unmarshal(bootstrap, &r)
	for _, a := range r.Assets {
		f, e := os.Open(filepath.Join(src, a.Name))
		if e != nil {
			t.Fatal(e)
		}
		g, e := os.Create(filepath.Join(root, a.Digest[7:]+".zip"))
		if e != nil {
			t.Fatal(e)
		}
		_, e = io.Copy(g, f)
		g.Close()
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	if e := voices(true); e != nil || !Ready() {
		t.Fatal(e)
	}
	for _, a := range r.Assets {
		os.Remove(filepath.Join(root, a.Digest[7:]+".zip"))
	}
	if e := voices(false); e != nil || !Ready() {
		t.Fatal("cache missed", e)
	}
}
