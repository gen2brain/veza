package importer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"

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

func TestAsbru(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "asbru.yml", `---
config version: 1
defaults:
  version: 6.4.0
environments:
  __PAC__ROOT__:
    children:
      1e0d0a3c-aaaa: 1
      2f7c4b9e-bbbb: 1
      5a5a5a5a-ffff: 1
  __PAC_SHELL__:
    _is_group: 0
    method: SSH
    name: PACShell
  1e0d0a3c-aaaa:
    _is_group: 1
    _protected: 0
    children:
      3b3b3b3b-cccc: 1
      4d4d4d4d-dddd: 1
      6c6c6c6c-eeee: 1
    description: Connection group 'Lab'
    name: Lab
    parent: __PAC__ROOT__
  3b3b3b3b-cccc:
    _is_group: 0
    auth type: publickey
    expect:
      - active: 1
        expect: 'assword:\s*$'
        hidden: 1
        send: <PASS>
      - active: 0
        expect: never
        send: nothing
      - active: 1
        expect: '[#>] $'
        send: terminal length 0
    ip: 10.0.0.2
    local after: []
    local before:
      - ask: 0
        command: logger connecting to <NAME>
        default: 1
      - ask: 0
        command: date
        default: 1
    macros:
      - confirm: 0
        intro: 1
        txt: show running-config
      - confirm: 0
        intro: 0
        txt: q
    method: SSH
    name: core switch
    parent: 1e0d0a3c-aaaa
    pass: 53616c7465645f5f
    port: 2222
    public key: /home/a/.ssh/id_lab
    title: core switch
    user: admin
  4d4d4d4d-dddd:
    _is_group: 0
    auth type: userpass
    ip: win.lab
    method: RDP (xfreerdp)
    name: Windows
    parent: 1e0d0a3c-aaaa
    port: 3389
    user: milan
  6c6c6c6c-eeee:
    _is_group: 0
    ip: files.lab
    method: SFTP
    name: files
    parent: 1e0d0a3c-aaaa
  2f7c4b9e-bbbb:
    _is_group: 0
    auth type: manual
    ip: 10.0.0.9
    method: Telnet
    name: old router
    parent: __PAC__ROOT__
    port: 23
    public key: /not/used
    user: ''
  5a5a5a5a-ffff:
    _is_group: 0
    ip: /dev/ttyUSB0
    method: Serial (cu)
    name: console
    parent: __PAC__ROOT__
`)

	got, err := Asbru(filepath.Join(dir, "asbru.yml"))
	if err != nil || len(got) != 3 {
		t.Fatalf("top level: %+v, %v", got, err)
	}

	lab, console, router := got[0], got[1], got[2]

	if lab.Kind != store.Group || lab.Name != "Lab" || len(lab.Children) != 2 {
		t.Fatalf("group: %+v", lab)
	}

	sw, win := lab.Children[0], lab.Children[1]

	if sw.Name != "core switch" || sw.Protocol != "ssh" || sw.Host != "10.0.0.2" || sw.Port != 2222 || sw.User != "admin" ||
		sw.Key != "/home/a/.ssh/id_lab" || sw.Password != "" {
		t.Errorf("ssh: %+v", sw.Settings)
	}

	if len(sw.Expect) != 2 || sw.Expect[0].Send != "<PASS>" || sw.Expect[1].Pattern != "[#>] $" {
		t.Errorf("expect: %+v", sw.Expect)
	}

	if sw.Before != "logger connecting to <NAME> && date" || sw.After != "" {
		t.Errorf("local commands: %q %q", sw.Before, sw.After)
	}

	if len(sw.Macros) != 2 || sw.Macros[0].Text != "show running-config" || sw.Macros[0].NoEnter || !sw.Macros[1].NoEnter {
		t.Errorf("macros: %+v", sw.Macros)
	}

	if win.Protocol != "rdp" || win.Host != "win.lab" || win.Port != 0 || win.User != "milan" {
		t.Errorf("rdp: %+v", win.Settings)
	}

	if console.Protocol != "serial" || console.Device != "/dev/ttyUSB0" {
		t.Errorf("serial: %+v", console.Settings)
	}

	if router.Protocol != "telnet" || router.Port != 0 || router.Key != "" || router.User != "" {
		t.Errorf("telnet: %+v", router.Settings)
	}

	write(t, dir, "other.yml", "defaults: {}\n")

	if _, err := Asbru(filepath.Join(dir, "other.yml")); err == nil {
		t.Error("a file without connections was accepted")
	}

	write(t, dir, "bad.yml", "environments: [\n")

	if _, err := Asbru(filepath.Join(dir, "bad.yml")); err == nil {
		t.Error("damaged YAML was accepted")
	}
}

func TestSSHConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	write(t, filepath.Join(home, ".ssh"), "id_work", "key")
	write(t, filepath.Join(home, ".ssh"), "shared.conf", "Host shared\n    HostName 10.0.0.9\n")

	dir := t.TempDir()
	write(t, dir, "config", `Include shared.conf
Host bastion
    HostName bastion.example.com
    User admin
    Port 2222

Host web db
    HostName %h.internal
    User deploy
    IdentityFile ~/.ssh/missing
    IdentityFile ~/.ssh/id_work
    ProxyJump bastion
    ForwardAgent yes
    LocalForward 8080 localhost:80

Host deep
    HostName 10.1.1.1
    ProxyJump ops@gate.example.com:2200,bastion

Host inner
    HostName 10.2.2.2
    ProxyJump bastion

Host target
    HostName 10.3.3.3
    ProxyJump bastion,inner

Host plain
    Port 22
    ForwardX11 no
    ProxyCommand nc -X 5 -x proxy:1080 %h %p

Host *
    User fallback
`)

	nodes, err := SSHConfig(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}

	byName := map[string]*store.Node{}
	for _, n := range nodes {
		byName[n.Name] = n
	}

	names := []string{"shared", "bastion", "web", "db", "deep", "inner", "target", "plain", "ops@gate.example.com:2200", "bastion via ops@gate.example.com:2200"}
	if len(nodes) != len(names) {
		t.Fatalf("got %d connections, want %d", len(nodes), len(names))
	}

	for _, name := range names {
		if byName[name] == nil {
			t.Fatalf("no connection %q", name)
		}
	}

	if s := byName["shared"]; s.Host != "10.0.0.9" || s.User != "fallback" {
		t.Errorf("shared from the Include under ~/.ssh: %+v", s.Settings)
	}

	b := byName["bastion"]
	if b.Host != "bastion.example.com" || b.User != "admin" || b.Port != 2222 || b.Jump != "" {
		t.Errorf("bastion: %+v", b.Settings)
	}

	w := byName["web"]
	if w.ProxyCommand != "" {
		t.Errorf("web has a proxy command: %q", w.ProxyCommand)
	}

	if w.Host != "web.internal" || w.User != "deploy" || w.Key != filepath.Join(home, ".ssh", "id_work") ||
		w.Jump != b.ID || w.ForwardAgent != store.On || len(w.Forwards) != 1 {
		t.Errorf("web: %+v %+v", w.Settings, w.Forwards)
	}

	if d := byName["db"]; d.Host != "db.internal" || d.Jump != b.ID {
		t.Errorf("db: %+v", d.Settings)
	}

	gate := byName["ops@gate.example.com:2200"]
	if gate.Host != "gate.example.com" || gate.User != "ops" || gate.Port != 2200 || gate.Jump != "" {
		t.Errorf("first hop of deep: %+v", gate.Settings)
	}

	second := byName["bastion via ops@gate.example.com:2200"]
	if second.Host != b.Host || second.Port != b.Port || second.User != b.User || second.Jump != gate.ID {
		t.Errorf("second hop of deep: %+v", second.Settings)
	}

	if deep := byName["deep"]; deep.Jump != second.ID {
		t.Errorf("deep goes through %q, want the second hop", deep.Jump)
	}

	if in, tg := byName["inner"], byName["target"]; in.Jump != b.ID || tg.Jump != in.ID {
		t.Errorf("a chain whose later hop already goes that way: inner %q, target %q", in.Jump, tg.Jump)
	}

	if p := byName["plain"]; p.Port != 0 || p.Host != "plain" || p.ForwardX11 != store.Off || p.ProxyCommand != "nc -X 5 -x proxy:1080 %h %p" {
		t.Errorf("plain: %+v", p.Settings)
	}

	if _, err := SSHConfig(filepath.Join(dir, "none")); !os.IsNotExist(err) {
		t.Errorf("missing file: %v", err)
	}
}

func utf16File(t *testing.T, path, text string) {
	t.Helper()

	data := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(text)) {
		data = binary.LittleEndian.AppendUint16(data, u)
	}

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRDPFile(t *testing.T) {
	dir := t.TempDir()

	utf16File(t, filepath.Join(dir, "Office PC.rdp"), "screen mode id:i:2\r\nfull address:s:pc.example.com:3390\r\n"+
		"username:s:CONTOSO\\anna\r\naudiomode:i:1\r\npassword 51:b:01000000D08C9DDF0115D1118C7A00C04FC297EB\r\nunknown line\r\n")
	write(t, dir, "v6.rdp", "\xEF\xBB\xBFfull address:s:[fe80::1]:3391\nserver port:i:3392\nusername:s:root\ndomain:s:LAB\n")
	write(t, dir, "plain.rdp", "Full Address:s:10.0.0.7:3389\nalternate full address:s:other\n")
	write(t, dir, "fallback.rdp", "alternate full address:s:alt.example.com\n")
	write(t, dir, "empty.rdp", "screen mode id:i:1\n")

	for _, c := range []struct {
		file, name, host, user, domain, sound string
		port                                  int
	}{
		{"Office PC.rdp", "Office PC", "pc.example.com", "anna", "CONTOSO", store.Off, 3390},
		{"v6.rdp", "v6", "fe80::1", "root", "LAB", "", 3392},
		{"plain.rdp", "plain", "10.0.0.7", "", "", "", 0},
		{"fallback.rdp", "fallback", "alt.example.com", "", "", "", 0},
	} {
		nodes, err := RDPFile(filepath.Join(dir, c.file))
		if err != nil || len(nodes) != 1 {
			t.Fatalf("%s: %v %v", c.file, nodes, err)
		}

		n := nodes[0]
		if n.Name != c.name || n.Protocol != "rdp" || n.Host != c.host || n.Port != c.port || n.User != c.user || n.Domain != c.domain || n.Sound != c.sound {
			t.Errorf("%s: %q %+v", c.file, n.Name, n.Settings)
		}
	}

	if _, err := RDPFile(filepath.Join(dir, "empty.rdp")); err == nil {
		t.Error("a file without an address was accepted")
	}
}
