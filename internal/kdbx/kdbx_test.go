package kdbx

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tobischo/gokeepasslib/v3"
	"github.com/tobischo/gokeepasslib/v3/wrappers"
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

	if len(db.entries) != len(want) {
		t.Fatalf("entries: %+v", db.entries)
	}

	for _, e := range db.entries {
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
	if err != nil || len(db.entries) != 1 || db.entries[0].User != "root" || db.entries[0].Password == "" {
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

	rootless := gokeepasslib.NewDatabase()
	rootless.Content.Root = nil

	if _, err := load("rootless.kdbx", rootless); err == nil {
		t.Error("a database without a root group opened")
	}
}

func build(t *testing.T, path string, credentials *gokeepasslib.DBCredentials, bin bool) {
	t.Helper()

	entry := func(title, url string) gokeepasslib.Entry {
		e := gokeepasslib.NewEntry()
		e.Values = append(e.Values,
			gokeepasslib.ValueData{Key: "Title", Value: gokeepasslib.V{Content: title}},
			gokeepasslib.ValueData{Key: "URL", Value: gokeepasslib.V{Content: url}},
			gokeepasslib.ValueData{Key: "Password", Value: gokeepasslib.V{Content: title + " pw", Protected: wrappers.NewBoolWrapper(true)}})

		return e
	}

	trash := gokeepasslib.NewGroup()
	trash.Name = "Recycle Bin"
	trash.Entries = append(trash.Entries, entry("Trashed", ""))

	top := gokeepasslib.NewGroup()
	top.Name = "Main"
	top.Entries = append(top.Entries, entry("Kept", "ssh://only-in-url"))
	top.Groups = append(top.Groups, trash)

	db := gokeepasslib.NewDatabase()
	db.Credentials = credentials
	db.Content.Meta.RecycleBinEnabled = wrappers.NewBoolWrapper(bin)
	db.Content.Meta.RecycleBinUUID = trash.UUID
	db.Content.Root.Groups = []gokeepasslib.Group{top}

	if err := db.LockProtectedEntries(); err != nil {
		t.Fatal(err)
	}

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	if err := gokeepasslib.NewEncoder(f).Encode(db); err != nil {
		t.Fatal(err)
	}
}

func TestRecycleBinAndKeyFile(t *testing.T) {
	dir := t.TempDir()

	keyFile := filepath.Join(dir, "only.key")
	if err := os.WriteFile(keyFile, bytes.Repeat([]byte("k"), 64), 0o600); err != nil {
		t.Fatal(err)
	}

	keyOnly, err := gokeepasslib.NewKeyDataCredentials(bytes.Repeat([]byte("k"), 64))
	if err != nil {
		t.Fatal(err)
	}

	build(t, filepath.Join(dir, "bin.kdbx"), keyOnly, true)
	build(t, filepath.Join(dir, "nobin.kdbx"), gokeepasslib.NewPasswordCredentials("p"), false)

	db, err := Open(filepath.Join(dir, "bin.kdbx"), "", keyFile)
	if err != nil {
		t.Fatalf("key file alone: %v", err)
	}

	if got := db.entries; len(got) != 1 || got[0].Title != "Kept" || got[0].Password != "Kept pw" || !reflect.DeepEqual(got[0].Path, []string{"Kept"}) {
		t.Errorf("with the recycle bin: %+v", got)
	}

	if got := db.Find("ONLY-in-url"); len(got) != 1 {
		t.Errorf("find by URL: %+v", got)
	}

	if _, err := Open(filepath.Join(dir, "bin.kdbx"), "", ""); !errors.Is(err, ErrCredentials) {
		t.Errorf("without the key file: %v", err)
	}

	db, err = Open(filepath.Join(dir, "nobin.kdbx"), "p", "")
	if err != nil {
		t.Fatal(err)
	}

	if got := db.Find("trashed"); len(got) != 1 || !reflect.DeepEqual(got[0].Path, []string{"Recycle Bin", "Trashed"}) {
		t.Errorf("a recycle bin that is switched off: %+v", db.entries)
	}
}
