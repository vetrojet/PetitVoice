package main

import (
	"archive/zip"
	"crypto/sha256"
	"fmt"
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
	if unpack(p, d, false) == nil {
		t.Fatal("path traversal")
	}
}
func TestInstall(t *testing.T) {
	src := os.Getenv("PV_TEST_PACKS")
	if src == "" {
		t.Skip()
	}
	d := t.TempDir()
	r := release{Tag: "v0.1.0-alpha.1"}
	packs, _ := filepath.Glob(filepath.Join(src, "*.zip"))
	for _, p := range packs {
		f, e := os.Open(p)
		if e != nil {
			t.Fatal(e)
		}
		h := sha256.New()
		n, e := io.Copy(h, f)
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		hash := fmt.Sprintf("%x", h.Sum(nil))
		if e = os.Link(p, filepath.Join(d, hash+".zip")); e != nil {
			t.Fatal(e)
		}
		r.Assets = append(r.Assets, asset{filepath.Base(p), "sha256:" + hash, n})
	}
	if e := install(d, "", r); e != nil {
		t.Fatal(e)
	}
	ptr, _ := os.ReadFile(filepath.Join(d, "current"))
	if string(ptr) != r.Tag {
		t.Fatal("current")
	}
}
