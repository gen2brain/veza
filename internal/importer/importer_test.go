package importer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gen2brain/veza/internal/store"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPuTTY(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "core%20switch", "HostName=10.0.0.2\nPortNumber=2222\nProtocol=ssh\nUserName=admin\nPublicKeyFile=/home/a/.ssh/k.ppk\n")
	write(t, dir, "old", "HostName=root@10.0.0.3\nPortNumber=23\nProtocol=telnet\nUserName=\n")
	write(t, dir, "console", "HostName=\nProtocol=serial\nSerialLine=/dev/ttyUSB0\nSerialSpeed=115200\n")
	write(t, dir, "raw", "HostName=10.0.0.4\nProtocol=raw\n")
	write(t, dir, "Default%20Settings", "HostName=\nProtocol=ssh\nPortNumber=22\n")
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)

	got, err := PuTTY(dir)
	if err != nil || len(got) != 3 {
		t.Fatalf("sessions: %+v, %v", got, err)
	}

	console, sw, old := got[0], got[1], got[2]

	if console.Protocol != "serial" || console.Device != "/dev/ttyUSB0" || console.Baud != 115200 {
		t.Errorf("serial: %+v", console.Settings)
	}

	if sw.Name != "core switch" || sw.Host != "10.0.0.2" || sw.Port != 2222 || sw.User != "admin" || sw.Key != "/home/a/.ssh/k.ppk" || sw.ID == "" {
		t.Errorf("ssh: %+v", sw)
	}

	if old.Protocol != "telnet" || old.Port != 0 || old.User != "root" || old.Host != "10.0.0.3" {
		t.Errorf("telnet: %+v", old.Settings)
	}

	if _, err := PuTTY(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing folder was read")
	}
}

func TestRemmina(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.remmina", "[remmina]\nname=Windows box\ngroup=Office/Desktops\nprotocol=RDP\nserver=win.lab:3390\nusername=milan\ndomain=LAB\npassword=x==\n")
	write(t, dir, "b.remmina", "[remmina]\nname=Mac\ngroup=Office/Desktops\nprotocol=VNC\nserver=mac.lab:5900\nviewonly=1\n")
	write(t, dir, "c.remmina", "[remmina]\nname=web\ngroup=\nprotocol=SSH\nserver=[2001:db8::1]:22\nusername=deploy\nssh_privatekey=/k\n")
	write(t, dir, "d.remmina", "[remmina]\nname=files\nprotocol=SPICE\nserver=x\n")
	write(t, dir, "notes.txt", "protocol=SSH\nserver=ignored\n")

	got, err := Remmina(dir)
	if err != nil || len(got) != 2 {
		t.Fatalf("top level: %+v, %v", got, err)
	}

	office, web := got[0], got[1]

	if office.Kind != store.Group || office.Name != "Office" || len(office.Children) != 1 || len(office.Children[0].Children) != 2 {
		t.Fatalf("groups: %+v", office)
	}

	win, mac := office.Children[0].Children[0], office.Children[0].Children[1]

	if win.Protocol != "rdp" || win.Host != "win.lab" || win.Port != 3390 || win.User != "milan" || win.Domain != "LAB" || win.Password != "" {
		t.Errorf("rdp: %+v", win.Settings)
	}

	if mac.Protocol != "vnc" || mac.Port != 0 || mac.ViewOnly != store.On {
		t.Errorf("vnc: %+v", mac.Settings)
	}

	if web.Host != "2001:db8::1" || web.Port != 0 || web.Key != "/k" || web.User != "deploy" {
		t.Errorf("ssh: %+v", web.Settings)
	}
}
