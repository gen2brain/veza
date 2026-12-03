package pins

import (
	"os"
	"path/filepath"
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

	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*"))
	if len(left) != 1 {
		t.Errorf("files left: %v", left)
	}

	os.WriteFile(path, []byte("not json"), 0o600)

	if _, err := Open(path); err == nil {
		t.Error("a damaged file opened")
	}
}
