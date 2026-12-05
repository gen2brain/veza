package importer

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

	write(t, dir, "empty.yml", "environments:\n  __PAC__ROOT__:\n")

	if _, err := Asbru(filepath.Join(dir, "empty.yml")); err == nil {
		t.Error("an empty connections tree was accepted")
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

func mrngSeal(t *testing.T, password string, iterations int, plain string) string {
	t.Helper()

	salt, nonce := make([]byte, 16), make([]byte, 16)
	rand.Read(salt)
	rand.Read(nonce)

	key, err := pbkdf2.Key(sha1.New, password, salt, iterations, 32)
	if err != nil {
		t.Fatal(err)
	}

	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCMWithNonceSize(block, 16)

	return base64.StdEncoding.EncodeToString(append(append(salt, nonce...), gcm.Seal(nil, nonce, []byte(plain), salt)...))
}

func mrngLegacySeal(password, plain string) string {
	key := md5.Sum([]byte(password))
	block, _ := aes.NewCipher(key[:])

	pad := aes.BlockSize - len(plain)%aes.BlockSize
	data := append([]byte(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	iv := make([]byte, 16)
	rand.Read(iv)

	out := make([]byte, len(data))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, data)

	return base64.StdEncoding.EncodeToString(append(iv, out...))
}

func mrngNodes(t *testing.T, seal func(string) string) string {
	t.Helper()

	return `<Node Name="Top" Type="Connection" Hostname="top.example" Protocol="SSH2" Port="22" Username="own" InheritUsername="true"/>
<Node Name="Office" Type="Container" Username="team" Domain="CORP" Password="` + seal("shared") + `" Protocol="RDP" Port="3389">
  <PluginData Plugin="x">ignored</PluginData>
  <Node Name="Desk" Type="Connection" Hostname="desk.example" Protocol="RDP" Port="3390" InheritUsername="true" InheritDomain="true" InheritPassword="true"/>
  <Node Name="Lab" Type="Container" Username="lab" InheritProtocol="true">
    <Node Name="Switch" Type="Connection" Hostname="10.0.0.2" Protocol="Telnet" Port="23" Username="admin" Password="` + seal("enable") + `"/>
    <Node Name="Screen" Type="Connection" Hostname="10.0.0.3" Protocol="VNC" Port="5901" InheritUsername="True"/>
    <Node Name="Old" Type="Connection" Hostname="10.0.0.4" Protocol="SSH1" Port="22"/>
  </Node>
  <Node Name="Web" Type="Connection" Hostname="intranet" Protocol="HTTPS" Port="443"/>
  <Node Name="Empty" Type="Container"><Node Name="Site" Type="Connection" Hostname="site" Protocol="HTTP"/></Node>
  <Node Name="Nowhere" Type="Connection" Hostname="" Protocol="RDP"/>
</Node>`
}

func TestMRemoteNG(t *testing.T) {
	dir := t.TempDir()
	seal := func(password string) func(string) string {
		return func(plain string) string { return mrngSeal(t, password, 1000, plain) }
	}

	root := func(attrs, body string) string {
		return `<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<mrng:Connections xmlns:mrng="http://mremoteng.org" Name="Connections" ` + attrs + `>` + body + `</mrng:Connections>`
	}

	write(t, dir, "default.xml", root(`EncryptionEngine="AES" BlockCipherMode="GCM" KdfIterations="1000" FullFileEncryption="false" Protected="`+seal("mR3m")("ThisIsNotProtected")+`" ConfVersion="2,8"`, mrngNodes(t, seal("mR3m"))))
	write(t, dir, "master.xml", root(`EncryptionEngine="AES" BlockCipherMode="GCM" KdfIterations="1000" FullFileEncryption="false" Protected="`+seal("s3cret")("ThisIsProtected")+`" ConfVersion="2.9"`, mrngNodes(t, seal("s3cret"))))
	write(t, dir, "full.xml", root(`EncryptionEngine="AES" BlockCipherMode="GCM" KdfIterations="1000" FullFileEncryption="true" Protected="`+seal("mR3m")("ThisIsNotProtected")+`" ConfVersion="2.6"`, seal("mR3m")(mrngNodes(t, seal("mR3m")))))
	write(t, dir, "ccm.xml", root(`EncryptionEngine="AES" BlockCipherMode="CCM" KdfIterations="1000" FullFileEncryption="false" ConfVersion="2.6"`, mrngNodes(t, seal("mR3m"))))
	write(t, dir, "legacy.xml", mrngLegacySeal("mR3m", root(`ConfVersion="2.5"`, mrngNodes(t, func(s string) string { return mrngLegacySeal("mR3m", s) }))))

	check := func(file, password string, wantSecrets bool) {
		t.Helper()

		secrets := map[string]string{}

		nodes, err := MRemoteNG(filepath.Join(dir, file), password, func(id, pw string) { secrets[id] = pw })
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}

		if len(nodes) != 2 || nodes[0].Name != "Top" || nodes[1].Kind != store.Group || nodes[1].Name != "Office" {
			t.Fatalf("%s: top level %v", file, nodes)
		}

		top, office := nodes[0], nodes[1]
		if top.Protocol != "ssh" || top.User != "own" || top.Port != 0 {
			t.Errorf("%s: a node directly under the root inherits nothing: %+v", file, top.Settings)
		}

		if len(office.Children) != 2 || office.Children[1].Kind != store.Group || len(office.Children[1].Children) != 3 {
			t.Fatalf("%s: Office has %d children", file, len(office.Children))
		}

		desk, lab := office.Children[0], office.Children[1].Children
		if desk.Protocol != "rdp" || desk.User != "team" || desk.Domain != "CORP" || desk.Port != 3390 {
			t.Errorf("%s: desk %+v", file, desk.Settings)
		}

		if sw := lab[0]; sw.Protocol != "telnet" || sw.User != "admin" || sw.Port != 0 {
			t.Errorf("%s: switch %+v", file, sw.Settings)
		}

		if screen := lab[1]; screen.Protocol != "vnc" || screen.User != "lab" || screen.Port != 5901 {
			t.Errorf("%s: screen %+v", file, screen.Settings)
		}

		if old := lab[2]; old.Protocol != "ssh" {
			t.Errorf("%s: SSH1 %+v", file, old.Settings)
		}

		want := map[string]string{}
		if wantSecrets {
			want = map[string]string{desk.ID: "shared", lab[0].ID: "enable"}
		}

		if !reflect.DeepEqual(secrets, want) {
			t.Errorf("%s: passwords %v, want %v", file, secrets, want)
		}
	}

	check("default.xml", "", true)
	check("master.xml", "s3cret", true)
	check("full.xml", "", true)
	check("ccm.xml", "", false)
	check("legacy.xml", "", false)

	for _, password := range []string{"", "wrong"} {
		if _, err := MRemoteNG(filepath.Join(dir, "master.xml"), password, nil); !errors.Is(err, ErrMasterPassword) {
			t.Errorf("master password %q: %v", password, err)
		}
	}
}

func TestRDCMan(t *testing.T) {
	dir := t.TempDir()

	write(t, dir, "new.rdg", "\xEF\xBB\xBF"+`<?xml version="1.0" encoding="utf-8"?>
<RDCMan programVersion="2.7" schemaVersion="3">
  <file>
    <credentialsProfiles>
      <credentialsProfile inherit="None">
        <profileName scope="Local">ops</profileName>
        <userName>LAB\operator</userName>
        <password>AQAAANCMnd8B</password>
        <domain />
      </credentialsProfile>
    </credentialsProfiles>
    <properties><expanded>True</expanded><name>new</name></properties>
    <smartGroup><properties><name>All</name></properties><ruleGroup operator="All" /></smartGroup>
    <group>
      <properties><expanded>True</expanded><name>Office</name></properties>
      <logonCredentials inherit="None">
        <profileName scope="Local">Custom</profileName>
        <userName>anna</userName>
        <password>AQAAANCMnd8B</password>
        <domain>CORP</domain>
      </logonCredentials>
      <server>
        <properties><displayName>Front desk</displayName><name>desk.corp</name></properties>
        <connectionSettings inherit="None"><port>3390</port></connectionSettings>
      </server>
      <server>
        <properties><name>files.corp</name></properties>
        <logonCredentials inherit="FromParent" />
        <connectionSettings inherit="None"><port>3389</port></connectionSettings>
      </server>
      <group>
        <properties><name>Lab</name></properties>
        <server>
          <properties><name>bench</name></properties>
          <logonCredentials inherit="None"><profileName scope="File">ops</profileName></logonCredentials>
        </server>
        <server>
          <properties><name>global</name></properties>
          <logonCredentials inherit="None"><profileName scope="Global">shared</profileName><userName>stale</userName></logonCredentials>
        </server>
        <server>
          <properties><name>self</name></properties>
          <logonCredentials inherit="None"><profileName scope="Local">Custom</profileName><userName>me</userName><domain>[server]</domain></logonCredentials>
        </server>
      </group>
      <group><properties><name>Empty</name></properties></group>
    </group>
  </file>
  <connected /><favorites /><recentlyUsed />
</RDCMan>`)

	write(t, dir, "old.rdg", `<?xml version="1.0" encoding="utf-8"?>
<RDCMan schemaVersion="1">
  <version>2.2</version>
  <file>
    <properties><name>old</name><logonCredentials inherit="FromParent" /></properties>
    <group>
      <properties>
        <name>Branch</name>
        <logonCredentials inherit="None"><userName>BRANCH\clerk</userName><domain /><password storeAsClearText="False">AQAA</password></logonCredentials>
      </properties>
      <server>
        <name>till</name>
        <displayName>Till 1</displayName>
        <connectionSettings inherit="None"><port>3400</port></connectionSettings>
      </server>
    </group>
  </file>
</RDCMan>`)

	write(t, dir, "other.xml", `<?xml version="1.0"?><settings><file /></settings>`)

	nodes, err := RDCMan(filepath.Join(dir, "new.rdg"))
	if err != nil || len(nodes) != 1 || nodes[0].Name != "Office" || len(nodes[0].Children) != 3 {
		t.Fatalf("new layout: %v %v", nodes, err)
	}

	office := nodes[0].Children
	desk, files, lab := office[0], office[1], office[2].Children

	if desk.Name != "Front desk" || desk.Host != "desk.corp" || desk.Protocol != "rdp" || desk.Port != 3390 || desk.User != "anna" || desk.Domain != "CORP" {
		t.Errorf("desk: %q %+v", desk.Name, desk.Settings)
	}

	if files.Name != "files.corp" || files.Port != 0 || files.User != "anna" {
		t.Errorf("files: %q %+v", files.Name, files.Settings)
	}

	if len(lab) != 3 || lab[0].User != "operator" || lab[0].Domain != "LAB" || lab[1].User != "" || lab[2].User != "me" || lab[2].Domain != "self" {
		t.Errorf("lab: %+v", lab)
	}

	old, err := RDCMan(filepath.Join(dir, "old.rdg"))
	if err != nil || len(old) != 1 || old[0].Name != "Branch" || len(old[0].Children) != 1 {
		t.Fatalf("old layout: %v %v", old, err)
	}

	if till := old[0].Children[0]; till.Name != "Till 1" || till.Host != "till" || till.Port != 3400 || till.User != "clerk" || till.Domain != "BRANCH" {
		t.Errorf("till: %q %+v", till.Name, till.Settings)
	}

	if _, err := RDCMan(filepath.Join(dir, "other.xml")); err == nil {
		t.Error("an XML file of another program was accepted")
	}
}

func TestMobaXterm(t *testing.T) {
	dir := t.TempDir()

	text := "[Misc]\r\nLastSession=old|#109#0%old.example%22%%\r\n" +
		"[Bookmarks]\r\nSubRep=\r\nImgNum=42\r\n" +
		"Caf\xe9 \x80 box = #109#0%cafe.example%22%<default>%%-1%-1%ls__PTVIRG__ pwd%%%%0%0%0%%%-1%0%0%0%%1080%%0%0%1%#MobaFont%10#0# #-1\r\n" +
		"Admin__DIEZE__1=;  logout#132#0%10.0.0.1%2222%root%%0%-1%%gw.example%2200%ops%0%0%0%%%-1#MobaFont#0# #-1\r\n" +
		"Admin 2=#109#0%10.0.0.2%22%root%%0%-1%%gw.example%2200%ops%0%0%0%%%-1#MobaFont#0# #-1\r\n" +
		"Deep=#109#0%10.0.0.3%22%%%0%-1%%gw.example__PIPE__inner%2200__PIPE__22%ops__PIPE__<default>%0#MobaFont#0# #-1\r\n" +
		"No host=#109#0%%22%%\r\n" +
		"Files=#140#7%files.example%22%me%\r\n" +
		"[Bookmarks_1]\r\nSubRep=Office\\Windows\r\nImgNum=41\r\n" +
		"Desk=#91#4%desk.corp%3390%CORP\\anna%0%0%0%0%-1%#MobaFont#0# #-1\r\n" +
		"Screen=#128#5%10.0.0.9%5901%-1%-1%%%%%-1#MobaFont#0# #-1\r\n" +
		"[Bookmarks_2]\r\nSubRep=Office\r\nImgNum=41\r\n" +
		"Switch=#98#1%10.0.0.10%23%%%2%%%%%0%0%%1080%#MobaFont#0# #-1\r\n" +
		"COM5  (USB-SERIAL CH340 (COM5))=#131#8%0%1115200%3%0%0%1%2%COM5  (USB-SERIAL CH340 (COM5))#MobaFont#0# #-1\r\n" +
		"Old serial=#131#8%COM3%9600%0%0%0%1%2#MobaFont#0# #-1\r\n" +
		"COM7  (Prolific)=#131#8%-1%7%3%0%0%1%2#MobaFont#0# #-1\r\n" +
		"Lost serial=#131#8%-1%7%3%0%0%1%2#MobaFont#0# #-1\r\n" +
		"[Bookmarks_3]\r\nSubRep=Empty\r\nImgNum=41\r\n" +
		"[Bookmarks_4]\r\nSubRep=Web only\r\nImgNum=41\r\nIntranet=#313#11%http://intranet%\r\n" +
		"[Passwords]\r\nroot@10.0.0.1=encrypted\r\n"

	if err := os.WriteFile(filepath.Join(dir, "MobaXterm.ini"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	nodes, err := MobaXterm(filepath.Join(dir, "MobaXterm.ini"))
	if err != nil {
		t.Fatal(err)
	}

	byName := map[string]*store.Node{}

	var walk func([]*store.Node, string)

	walk = func(list []*store.Node, path string) {
		for _, n := range list {
			byName[path+n.Name] = n
			walk(n.Children, path+n.Name+"/")
		}
	}

	walk(nodes, "")

	want := []string{"Café € box", "Admin#1", "Admin 2", "Deep", "ops@gw.example", "inner", "Office", "Office/Windows",
		"Office/Windows/Desk", "Office/Windows/Screen", "Office/Switch", "Office/COM5  (USB-SERIAL CH340 (COM5))",
		"Office/Old serial", "Office/COM7  (Prolific)"}
	if len(byName) != len(want) {
		t.Errorf("imported %d nodes, want %d: %v", len(byName), len(want), slices.Sorted(maps.Keys(byName)))
	}

	for _, name := range want {
		if byName[name] == nil {
			t.Fatalf("no %q in %v", name, slices.Sorted(maps.Keys(byName)))
		}
	}

	if c := byName["Café € box"]; c.Protocol != "ssh" || c.Host != "cafe.example" || c.User != "" || c.Port != 0 || c.ForwardX11 != store.On || c.Jump != "" {
		t.Errorf("cafe: %+v", c.Settings)
	}

	gw := byName["ops@gw.example"]
	if gw.Host != "gw.example" || gw.User != "ops" || gw.Port != 2200 || gw.Jump != "" {
		t.Errorf("gateway: %+v", gw.Settings)
	}

	a1, a2 := byName["Admin#1"], byName["Admin 2"]
	if a1.Host != "10.0.0.1" || a1.Port != 2222 || a1.User != "root" || a1.ForwardX11 != store.Off || a1.Jump != gw.ID || a2.Jump != gw.ID {
		t.Errorf("admins: %+v / %+v", a1.Settings, a2.Settings)
	}

	if inner, deep := byName["inner"], byName["Deep"]; inner.Jump != gw.ID || inner.User != "" || deep.Jump != inner.ID {
		t.Errorf("gateway chain: inner %+v, deep %+v", inner.Settings, deep.Settings)
	}

	if d := byName["Office/Windows/Desk"]; d.Protocol != "rdp" || d.Host != "desk.corp" || d.Port != 3390 || d.User != "anna" || d.Domain != "CORP" {
		t.Errorf("desk: %+v", d.Settings)
	}

	if s := byName["Office/Windows/Screen"]; s.Protocol != "vnc" || s.Port != 5901 || s.ViewOnly != store.On || s.User != "" {
		t.Errorf("screen: %+v", s.Settings)
	}

	if s := byName["Office/Switch"]; s.Protocol != "telnet" || s.Host != "10.0.0.10" || s.Port != 0 {
		t.Errorf("switch: %+v", s.Settings)
	}

	for name, want := range map[string][2]any{
		"Office/COM5  (USB-SERIAL CH340 (COM5))": {"COM5", 115200},
		"Office/Old serial":                      {"COM3", 9600},
		"Office/COM7  (Prolific)":                {"COM7", 0},
	} {
		if s := byName[name]; s.Protocol != "serial" || s.Device != want[0] || s.Baud != want[1] {
			t.Errorf("%s: %+v", name, s.Settings)
		}
	}
}

func TestMRemoteNGEdges(t *testing.T) {
	dir := t.TempDir()
	seal := func(password, plain string) string { return mrngSeal(t, password, 1000, plain) }
	root := func(attrs, body string) string {
		return `<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<mrng:Connections xmlns:mrng="http://mremoteng.org" Name="Connections" ConfVersion="2.6" ` + attrs + `>` + body + `</mrng:Connections>`
	}
	body := `<Node Name="Box" Type="Connection" Hostname="box" Port="70000" Password="` + seal("mR3m", "pw") + `"/>`

	write(t, dir, "nokdf.xml", root(`Protected="`+seal("mR3m", "ThisIsNotProtected")+`"`, body))
	write(t, dir, "dpapi.xml", root(`KeyProtection="Dpapi" Protected="`+seal("mR3m", "ThisIsNotProtected")+`"`, body))
	write(t, dir, "unmarked.xml", root(``, body))
	write(t, dir, "latin.xml", root(`Protected="`+seal("g", "ThisIsProtected")+`"`, body))
	write(t, dir, "slow.xml", root(`KdfIterations="2147483647" Protected="`+seal("mR3m", "ThisIsNotProtected")+`"`, body))

	if _, err := MRemoteNG(filepath.Join(dir, "slow.xml"), "", nil); err == nil {
		t.Error("a file asking for 2^31 key derivation iterations was read")
	}

	for file, want := range map[string]int{"nokdf.xml": 1, "dpapi.xml": 0, "unmarked.xml": 0} {
		kept := 0

		nodes, err := MRemoteNG(filepath.Join(dir, file), "", func(id, pw string) {
			if pw == "pw" {
				kept++
			}
		})
		if err != nil || len(nodes) != 1 || kept != want {
			t.Errorf("%s: %v, %v, kept %d passwords, want %d", file, nodes, err, kept, want)

			continue
		}

		if n := nodes[0]; n.Protocol != "rdp" || n.Port != 0 || n.Host != "box" {
			t.Errorf("%s: %+v", file, n.Settings)
		}
	}

	if _, err := MRemoteNG(filepath.Join(dir, "latin.xml"), "ŧ", nil); !errors.Is(err, ErrMasterPassword) {
		t.Errorf("a password outside Latin-1 opened a file: %v", err)
	}

	if _, err := MRemoteNG(filepath.Join(dir, "latin.xml"), "g", nil); err != nil {
		t.Errorf("the right master password: %v", err)
	}

	legacy := func(plain []byte) string {
		key := md5.Sum([]byte("mR3m"))
		block, _ := aes.NewCipher(key[:])
		out := make([]byte, 16+len(plain))
		cipher.NewCBCEncrypter(block, out[:16]).CryptBlocks(out[16:], plain)

		return base64.StdEncoding.EncodeToString(out)
	}

	document := []byte(`<?xml version="1.0"?><c ConfVersion="2.5"></c>`)
	zero := append(bytes.Clone(document), make([]byte, 16-len(document)%16)...)
	odd := append(bytes.Clone(document), bytes.Repeat([]byte{7}, 16-len(document)%16)...)
	odd[len(odd)-1] = 2

	write(t, dir, "zero.xml", legacy(zero))
	write(t, dir, "odd.xml", legacy(odd))
	write(t, dir, "short.xml", base64.StdEncoding.EncodeToString(make([]byte, 40)))

	for _, file := range []string{"zero.xml", "odd.xml"} {
		if _, err := MRemoteNG(filepath.Join(dir, file), "", nil); !errors.Is(err, ErrMasterPassword) {
			t.Errorf("%s: bad padding: %v", file, err)
		}
	}

	if _, err := MRemoteNG(filepath.Join(dir, "short.xml"), "", nil); err == nil {
		t.Error("a file cut inside a block was accepted")
	}
}

func TestImportEdges(t *testing.T) {
	dir := t.TempDir()

	write(t, dir, "bom.ini", "\xEF\xBB\xBF[Bookmarks]\r\nSubRep=\r\nBox=#109#0%box.example%70000%%\r\n")

	if nodes, err := MobaXterm(filepath.Join(dir, "bom.ini")); err != nil || len(nodes) != 1 || nodes[0].Host != "box.example" || nodes[0].Port != 0 {
		t.Errorf("MobaXterm file with a byte order mark: %v, %v", nodes, err)
	}

	write(t, dir, "a.rdp", "full address:s:a.example\nserver port:i:70000\naudiomode:i:2\nusername:sx:bob\n")

	if nodes, err := RDPFile(filepath.Join(dir, "a.rdp")); err != nil || nodes[0].Port != 0 || nodes[0].Sound != store.Off || nodes[0].User != "" {
		t.Errorf("RDP file: %+v, %v", nodes[0].Settings, err)
	}

	write(t, dir, "display.rdg", `<?xml version="1.0"?><RDCMan><file><server><properties><displayName>Front</displayName><name>f.corp</name></properties>
<logonCredentials inherit="None"><profileName scope="Local">Custom</profileName><userName>me</userName><domain>[display]</domain></logonCredentials></server></file></RDCMan>`)

	if nodes, err := RDCMan(filepath.Join(dir, "display.rdg")); err != nil || len(nodes) != 1 || nodes[0].Domain != "Front" {
		t.Errorf("[display] domain: %v, %v", nodes, err)
	}

	write(t, dir, "ssh_config", "Host far\n    Port 70000\n    ProxyCommand none\nHost near\n    ProxyJump NONE\nHost hop\n    ProxyJump me@gate:22\n")

	nodes, err := SSHConfig(filepath.Join(dir, "ssh_config"))
	if err != nil || len(nodes) != 4 {
		t.Fatalf("ssh config: %v, %v", nodes, err)
	}

	if far, near := nodes[0], nodes[1]; far.Port != 0 || far.ProxyCommand != "" || far.Jump != "" || near.Jump != "" {
		t.Errorf("far: %+v, near: %+v", far.Settings, near.Settings)
	}

	if gate := nodes[3]; gate.Host != "gate" || gate.User != "me" || gate.Port != 0 || nodes[2].Jump != gate.ID {
		t.Errorf("gate: %+v", gate.Settings)
	}

	write(t, dir, "asbru.yml", `environments:
  __PAC__ROOT__:
    children:
      g1: 1
  g1:
    _is_group: 1
    name: Loop
    children:
      g1: 1
      c1: 1
  c1:
    _is_group: 0
    title: from title
    method: SSH
    ip: h
    macros:
      - txt: echo one two three four five six seven eight
      - txt: echo one two three four five six seven eight nine
      - txt: ls
      - txt: ls
        intro: 0
`)

	got, err := Asbru(filepath.Join(dir, "asbru.yml"))
	if err != nil || len(got) != 1 || len(got[0].Children) != 1 {
		t.Fatalf("Ásbrú with a loop: %v, %v", got, err)
	}

	c := got[0].Children[0]
	want := []store.Macro{{Name: "echo one two three four five s", Text: "echo one two three four five six seven eight"}, {Name: "ls", Text: "ls"}}

	if c.Name != "from title" || !reflect.DeepEqual(c.Macros, want) {
		t.Errorf("Ásbrú connection %q: %+v", c.Name, c.Macros)
	}
}
