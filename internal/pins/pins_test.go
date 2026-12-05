package pins

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "hosts.json")

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := s.Get("win.lab:3389"); ok {
		t.Error("an empty store knows a host")
	}

	if err := s.Set("win.lab:3389", "aa11"); err != nil {
		t.Fatal(err)
	}

	if err := s.Set("other:3389", "bb22"); err != nil {
		t.Fatal(err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	if got, ok := again.Get("win.lab:3389"); !ok || got != "aa11" {
		t.Errorf("read back %q, %v", got, ok)
	}

	if err := again.Set("win.lab:3389", "cc33"); err != nil {
		t.Fatal(err)
	}

	third, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	if a, _ := third.Get("win.lab:3389"); a != "cc33" {
		t.Errorf("a changed fingerprint: %q", a)
	}

	if b, ok := third.Get("other:3389"); !ok || b != "bb22" {
		t.Errorf("the other host after a change: %q, %v", b, ok)
	}

	empty := filepath.Join(t.TempDir(), "null.json")
	os.WriteFile(empty, []byte("null"), 0o600)

	if s, err := Open(empty); err != nil || s.Set("a:1", "aa") != nil {
		t.Errorf("a file holding null: %v", err)
	}

	if dir, err := os.Stat(filepath.Dir(path)); err != nil || runtime.GOOS != "windows" && dir.Mode().Perm() != 0o700 {
		t.Errorf("folder: %v, %v", dir.Mode(), err)
	}

	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file: %v, %v", info.Mode(), err)
	}

	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*"))
	if len(left) != 1 {
		t.Errorf("files left: %v", left)
	}

	os.WriteFile(path, []byte("not json"), 0o600)

	if _, err := Open(path); err == nil {
		t.Error("a damaged file opened")
	}
}
