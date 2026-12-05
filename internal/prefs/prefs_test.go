package prefs

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "preferences.json")

	p, err := Load(path)
	if err != nil || !reflect.DeepEqual(p, Default()) {
		t.Fatalf("missing file: %+v, %v", p, err)
	}

	p.Appearance = "dark"
	p.StartPage = "shell"
	p.Font = "Hack, 14"
	p.Keepalive = 0
	p.LogDir = "/var/log/veza"
	p.Variables = map[string]string{"domain": "lab.example"}
	p.RestoreTabs, p.ConfirmTabClose, p.RememberWindow, p.HardwareVideo, p.GrabKeyboard, p.LogTimes = true, true, false, false, false, true
	p.Bell, p.QuickProtocol = "mark", "rdp"

	if err := p.Save(path); err != nil {
		t.Fatal(err)
	}

	again, err := Load(path)
	if err != nil || !reflect.DeepEqual(again, p) {
		t.Errorf("after saving: %+v, %v", again, err)
	}

	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*"))
	if len(left) != 1 {
		t.Errorf("files left: %v", left)
	}

	os.WriteFile(path, []byte(`{"appearance": "pink", "cursor": "dot", "font": " ", "scrollback": -1, "keepalive": 99999, "start_page": "empty", "bell": "gong", "quick_protocol": "ftp"}`), 0o600)

	fixed, err := Load(path)
	want := Default()
	want.StartPage = "empty"

	if err != nil || !reflect.DeepEqual(fixed, want) {
		t.Errorf("out of range values: %+v, %v", fixed, err)
	}

	os.WriteFile(path, []byte(`{"start_page": "lobby"}`), 0o600)

	if bad, _ := Load(path); bad.StartPage != "welcome" {
		t.Errorf("unknown start page kept: %q", bad.StartPage)
	}

	os.WriteFile(path, []byte(`{"font": "Hack, Bold 13"}`), 0o600)

	partial, _ := Load(path)
	if partial.Font != "Hack, Bold 13" || partial.StartPage != "welcome" || !partial.CloseToTray || partial.Scrollback != 10000 || !partial.RememberWindow || !partial.HardwareVideo || !partial.GrabKeyboard ||
		partial.Bell != "off" || partial.QuickProtocol != "ssh" {
		t.Errorf("a partial file loses the defaults: %+v", partial)
	}

	os.WriteFile(path, []byte(`{`), 0o600)

	if broken, err := Load(path); err == nil || !reflect.DeepEqual(broken, Default()) {
		t.Errorf("broken file: %+v, %v", broken, err)
	}
}

func TestNormalize(t *testing.T) {
	d := Default()

	for _, c := range []struct {
		change func(*Prefs)
		check  func(Prefs) bool
	}{
		{func(p *Prefs) { p.Font = "Hack 9" }, func(p Prefs) bool { return p.Font == "Hack 9" }},
		{func(p *Prefs) { p.Font = "" }, func(p Prefs) bool { return p.Font == d.Font }},
		{func(p *Prefs) { p.Scrollback = 0 }, func(p Prefs) bool { return p.Scrollback == 0 }},
		{func(p *Prefs) { p.Scrollback = 1000000 }, func(p Prefs) bool { return p.Scrollback == 1000000 }},
		{func(p *Prefs) { p.Scrollback = 1000001 }, func(p Prefs) bool { return p.Scrollback == d.Scrollback }},
		{func(p *Prefs) { p.Keepalive = 3600 }, func(p Prefs) bool { return p.Keepalive == 3600 }},
		{func(p *Prefs) { p.Keepalive = 3601 }, func(p Prefs) bool { return p.Keepalive == d.Keepalive }},
		{func(p *Prefs) { p.Keepalive = -1 }, func(p Prefs) bool { return p.Keepalive == d.Keepalive }},
		{func(p *Prefs) { p.TabTitle = " \t" }, func(p Prefs) bool { return p.TabTitle == d.TabTitle }},
		{func(p *Prefs) { p.TabTitle = "<NAME>" }, func(p Prefs) bool { return p.TabTitle == "<NAME>" }},
		{func(p *Prefs) { p.Backspace = "nonsense" }, func(p Prefs) bool { return p.Backspace == d.Backspace }},
		{func(p *Prefs) { p.Cursor = "nonsense" }, func(p Prefs) bool { return p.Cursor == d.Cursor }},
	} {
		p := Default()
		c.change(&p)
		p.Normalize()

		if !c.check(p) {
			t.Errorf("normalized to %+v", p)
		}
	}

	for _, c := range []struct {
		list  []string
		field func(*Prefs) *string
	}{
		{Appearances, func(p *Prefs) *string { return &p.Appearance }},
		{Cursors, func(p *Prefs) *string { return &p.Cursor }},
		{Backspaces, func(p *Prefs) *string { return &p.Backspace }},
		{Bells, func(p *Prefs) *string { return &p.Bell }},
		{QuickProtocols, func(p *Prefs) *string { return &p.QuickProtocol }},
	} {
		for _, v := range c.list {
			p := Default()
			*c.field(&p) = v
			p.Normalize()

			if *c.field(&p) != v {
				t.Errorf("%q was replaced", v)
			}
		}
	}
}

func TestDefaultFont(t *testing.T) {
	for goos, want := range map[string]string{"linux": "Monospace, 11", "freebsd": "Monospace, 11", "darwin": "Menlo, 13", "windows": "Consolas, 11"} {
		if got := defaultFont(goos); got != want {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}
