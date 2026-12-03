package kdbx

import (
	"errors"
	"strings"
	"testing"
)

func TestOpen(t *testing.T) {
	db, err := Open("testdata/plain.kdbx", "master pass", "")
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]Entry{
		"Router":              {User: "admin", URL: "ssh://10.0.0.1", Password: `r0uter"<&>pw`},
		"Lab/Switches/core-1": {User: "netops", URL: "telnet://core-1.lab:23", Password: "sw1tch pw"},
		"Lab/web":             {User: "deploy", URL: "https://web.lab", Password: "ünïcode-pw"},
	}

	if len(db.Entries()) != len(want) {
		t.Fatalf("entries: %+v", db.Entries())
	}

	for _, e := range db.Entries() {
		w, ok := want[strings.Join(e.Path, "/")]
		if !ok || e.User != w.User || e.URL != w.URL || e.Password != w.Password || len(e.ID) != 32 {
			t.Errorf("entry %+v", e)
		}

		again, err := db.Entry(e.ID)
		if err != nil || again.Password != e.Password {
			t.Errorf("by identifier: %+v, %v", again, err)
		}
	}

	if _, err := db.Entry("00"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown identifier: %v", err)
	}

	if got := db.Find("LAB netops"); len(got) != 1 || got[0].Title != "core-1" {
		t.Errorf("find: %+v", got)
	}

	if got := db.Find(""); len(got) != 3 {
		t.Errorf("find everything: %d", len(got))
	}
}

func TestCredentials(t *testing.T) {
	if _, err := Open("testdata/plain.kdbx", "wrong", ""); !errors.Is(err, ErrCredentials) {
		t.Errorf("wrong password: %v", err)
	}

	db, err := Open("testdata/keyed.kdbx", "key pass", "testdata/with.key")
	if err != nil || len(db.Entries()) != 1 || db.Entries()[0].User != "root" || db.Entries()[0].Password == "" {
		t.Fatalf("password and key file: %+v, %v", db, err)
	}

	if _, err := Open("testdata/keyed.kdbx", "key pass", ""); !errors.Is(err, ErrCredentials) {
		t.Errorf("without the key file: %v", err)
	}

	db, err = Open("testdata/argon2.kdbx", "abcdefg12345678", "")
	if err != nil || len(db.Find("sample entry2")) != 1 || db.Find("sample entry2")[0].User != "test" {
		t.Fatalf("Argon2 and ChaCha20: %v", err)
	}

	if _, err := Open("testdata/argon2.kdbx", "abcdefg", ""); !errors.Is(err, ErrCredentials) {
		t.Errorf("Argon2 with a wrong password: %v", err)
	}

	if _, err := Open("testdata/missing.kdbx", "x", ""); err == nil {
		t.Error("a missing file opened")
	}

	if _, err := Open("kdbx.go", "x", ""); err == nil || errors.Is(err, ErrCredentials) {
		t.Errorf("not a database: %v", err)
	}
}
