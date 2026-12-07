package termlog

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestWriter(t *testing.T) {
	for name, c := range map[string][2]string{
		"plain":       {"hello\r\nworld\r\n", "hello\nworld\n"},
		"colors":      {"\x1b[1;32muser@host\x1b[0m:\x1b[34m~\x1b[0m$ ls\r\n", "user@host:~$ ls\n"},
		"title":       {"\x1b]0;user@host: ~\x07prompt$ \x1b]2;x\x1b\\done\r\n", "prompt$ done\n"},
		"backspace":   {"lss\b \b\r\n", "ls \n"},
		"retype":      {"$ git stauts\r$ git status\x1b[K\r\n", "$ git status\n"},
		"erase":       {"long line here\rshort\x1b[K\r\n", "short\n"},
		"progress":    {"10%\r50%\r100%\r\ndone\r\n", "100%\ndone\n"},
		"charset":     {"\x1b(Bok\x1b)0\r\n", "ok\n"},
		"controls":    {"a\x00b\x07c\x7fd\te\r\n", "abcd\te\n"},
		"utf8":        {"čćž 🔑\r\n", "čćž 🔑\n"},
		"unfinished":  {"no newline", "no newline"},
		"private":     {"\x1b[?2004hprompt\x1b[?2004l\r\n", "prompt\n"},
		"dcs":         {"\x1bP1$r0m\x1b\\after\r\n", "after\n"},
		"lone escape": {"a\x1b7b\x1b8c\r\n", "abc\n"},
		"start bs":    {"\b\bx\r\n", "x\n"},
	} {
		whole := &bytes.Buffer{}
		w := New(whole)
		w.Write([]byte(c[0]))
		w.Flush()

		if whole.String() != c[1] {
			t.Errorf("%s: %q, want %q", name, whole.String(), c[1])
		}

		split := &bytes.Buffer{}
		w = New(split)

		for i := range len(c[0]) {
			w.Write([]byte{c[0][i]})
		}

		w.Flush()

		if split.String() != c[1] {
			t.Errorf("%s byte by byte: %q, want %q", name, split.String(), c[1])
		}
	}
}

func TestCreateAndName(t *testing.T) {
	for title, want := range map[string]string{
		"web-01":       "web-01-20261203-120000.log",
		"a/b\\c:d*e?":  "a_b_c_d_e_-20261203-120000.log",
		"  ":           "session-20261203-120000.log",
		"..":           "session-20261203-120000.log",
		"Šabac \"db\"": "Šabac _db_-20261203-120000.log",
		"a\tb\x01c":    "a_b_c-20261203-120000.log",
		"x<y>|z":       "x_y__z-20261203-120000.log",
	} {
		if got := Name(title, "20261203-120000"); got != want {
			t.Errorf("%q: %q", title, got)
		}
	}

	held := &bytes.Buffer{}
	h := New(held)
	h.Write([]byte("done\r\n10%\r50%"))
	h.Sync()

	if held.String() != "done\n" {
		t.Errorf("after Sync: %q", held.String())
	}

	h.Write([]byte("\r100%\r\n"))
	h.Flush()

	if held.String() != "done\n100%\n" {
		t.Errorf("after the line ended: %q", held.String())
	}

	path := filepath.Join(t.TempDir(), "logs", "x.log")

	w, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}

	w.Write([]byte("first\r\n"))

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}

	again.Write([]byte("second"))

	if err := again.Close(); err != nil {
		t.Fatal(err)
	}

	if err := again.Close(); err == nil {
		t.Error("closing twice gave no error")
	}

	if dir, err := os.Stat(filepath.Dir(path)); err != nil || runtime.GOOS != "windows" && dir.Mode().Perm() != 0o700 {
		t.Errorf("folder: %v, %v", dir.Mode(), err)
	}

	data, _ := os.ReadFile(path)
	info, _ := os.Stat(path)

	if string(data) != "first\nsecond" || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file: %q, mode %v", data, info.Mode())
	}
}

func TestClock(t *testing.T) {
	out := &bytes.Buffer{}
	w := New(out)

	at := time.Date(2026, 12, 4, 5, 6, 7, 0, time.UTC)
	w.Clock = func() time.Time {
		at = at.Add(time.Second)

		return at
	}

	w.Write([]byte("one\r\n\x1b[1mtwo\x1b[0m\r\nthree"))
	w.Flush()

	want := "2026-12-04 05:06:08 one\n2026-12-04 05:06:09 two\n2026-12-04 05:06:10 three"
	if out.String() != want {
		t.Errorf("%q, want %q", out.String(), want)
	}
}
