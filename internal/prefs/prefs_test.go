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
	p.StartShell = true
	p.Font = "Hack"
	p.FontSize = 14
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

	os.WriteFile(path, []byte(`{"appearance": "pink", "cursor": "dot", "font_size": 500, "scrollback": -1, "keepalive": 99999, "start_shell": true, "bell": "gong", "quick_protocol": "ftp"}`), 0o600)

	fixed, err := Load(path)
	want := Default()
	want.StartShell = true

	if err != nil || !reflect.DeepEqual(fixed, want) {
		t.Errorf("out of range values: %+v, %v", fixed, err)
	}

	os.WriteFile(path, []byte(`{"font_size": 13}`), 0o600)

	partial, _ := Load(path)
	if partial.FontSize != 13 || partial.StartShell || !partial.CloseToTray || partial.Scrollback != 10000 || !partial.RememberWindow || !partial.HardwareVideo || !partial.GrabKeyboard ||
		partial.Bell != "off" || partial.QuickProtocol != "ssh" {
		t.Errorf("a partial file loses the defaults: %+v", partial)
	}

	os.WriteFile(path, []byte(`{`), 0o600)

	if broken, err := Load(path); err == nil || !reflect.DeepEqual(broken, Default()) {
		t.Errorf("broken file: %+v, %v", broken, err)
	}
}
