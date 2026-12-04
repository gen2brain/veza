package subst

import (
	"errors"
	"testing"
)

func TestExpand(t *testing.T) {
	lookup := func(kind, argument string) (string, bool, error) {
		switch kind {
		case "IP":
			return "10.0.0.1", true, nil
		case "USER":
			return "admin", true, nil
		case "ENV":
			return "env(" + argument + ")", true, nil
		case "CMD":
			return "", true, errors.New("failed")
		case "LT":
			return "<IP>", true, nil
		case "X11", "MY_VAR":
			return kind, true, nil
		}

		return "", false, nil
	}

	for text, want := range map[string]string{
		"":                           "",
		"plain":                      "plain",
		"ssh <USER>@<IP>":            "ssh admin@10.0.0.1",
		"<ENV:HOME>/x <ENV:a:b>":     "env(HOME)/x env(a:b)",
		"a < b > c <UNKNOWN> <ip>":   "a < b > c <UNKNOWN> <ip>",
		"if [ 1 -lt 2 ]; then <IP>":  "if [ 1 -lt 2 ]; then 10.0.0.1",
		"<<IP>> <IP":                 "<10.0.0.1> <IP",
		"<LT> is not expanded twice": "<IP> is not expanded twice",
		"cat <file >out <USER>":      "cat <file >out admin",
		"<X11> <MY_VAR> <:x> <A-B>":  "X11 MY_VAR <:x> <A-B>",
	} {
		if got, err := Expand(text, lookup); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", text, got, err, want)
		}
	}

	if _, err := Expand("x <CMD:false>", lookup); err == nil {
		t.Error("a failing variable gave no error")
	}
}

func TestTitle(t *testing.T) {
	lookup := func(kind, argument string) (string, bool, error) {
		switch kind {
		case "HOST":
			return "10.0.0.2", true, nil
		case "USER":
			return "admin", true, nil
		case "GV":
			return "", true, errors.New("no such variable")
		case "PASS":
			return "s3cret", true, nil
		case "IP", "PORT", "UUID", "DATE", "TIME", "ENV":
			return kind + argument, true, nil
		}

		return "", false, nil
	}

	for _, tc := range []struct{ template, window, want string }{
		{"<WINDOW>", "", "core"},
		{"<WINDOW>", "vim notes", "vim notes"},
		{"<NAME>", "vim notes", "core"},
		{"<NAME>: <WINDOW>", "top", "core: top"},
		{"<USER>@<HOST>", "x", "admin@10.0.0.2"},
		{"<NAME> <PASS>", "x", "core <PASS>"},
		{"<GV:missing>", "x", "core"},
		{"  ", "x", "core"},
		{"lab <b>", "x", "lab <b>"},
		{"<IP> <PORT> <UUID> <DATE> <TIME> <ENV:HOME>", "x", "IP PORT UUID DATE TIME ENVHOME"},
		{"<TITLE>", "x", "core"},
	} {
		if got := Title(tc.template, "core", tc.window, lookup); got != tc.want {
			t.Errorf("%q with %q: %q, want %q", tc.template, tc.window, got, tc.want)
		}
	}

	if got := Title("<HOST> <NAME>", "Shell", "", nil); got != "<HOST> Shell" {
		t.Errorf("without a lookup: %q", got)
	}
}
