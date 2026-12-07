package sshconfig

import (
	"crypto/sha1"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const sample = `
# global defaults come last in OpenSSH files, first value wins
Host bastion
    HostName bastion.example.com
    User jump
    Port 2222
    IdentityFile ~/.ssh/bastion_key
    IdentityFile "~/.ssh/second key"

Host web-* !web-old
    User deploy
    ProxyJump bastion
    LocalForward 8080 localhost:80
    LocalForward 8443 localhost:443

Host web-01
    HostName 10.0.0.1
    User ignored

Host *.lab
    HostName %h.example.org
    DynamicForward=1080

Match host *.example.org user admin
    Port 2022

Match originalhost db !localuser nobody
    HostName db.internal
    RemoteForward 9000 localhost:9000

Match exec "test -f /tmp/x"
    User from-exec

Host *
    User fallback
    ServerAliveInterval 30
    IdentityFile ~/.ssh/id_%r@%h:%p
`

func TestLookup(t *testing.T) {
	c, err := parseText(strings.NewReader(sample), "/nowhere", "/home/me", "me")
	if err != nil {
		t.Fatal(err)
	}

	if got := c.Hosts(); !reflect.DeepEqual(got, []string{"bastion", "web-01"}) {
		t.Errorf("hosts: %v", got)
	}

	if !reflect.DeepEqual(c.Skipped, []string{"exec"}) {
		t.Errorf("skipped: %v", c.Skipped)
	}

	b := c.Lookup("bastion", "")
	if b.Get("HostName") != "bastion.example.com" || b.Get("user") != "jump" || b.Get("port") != "2222" || b.Get("serveraliveinterval") != "30" {
		t.Errorf("bastion: %v", b.values)
	}

	if got := b.All("identityfile"); len(got) != 3 || c.Expand(got[0], b) != filepath.FromSlash("/home/me/.ssh/bastion_key") ||
		c.Expand(got[1], b) != filepath.FromSlash("/home/me/.ssh/second key") || c.Expand(got[2], b) != filepath.FromSlash("/home/me/.ssh/id_jump@bastion.example.com:2222") {
		t.Errorf("bastion keys: %v", got)
	}

	w := c.Lookup("web-01", "")
	if w.Get("user") != "deploy" || w.Get("hostname") != "10.0.0.1" || w.Get("proxyjump") != "bastion" ||
		!reflect.DeepEqual(w.All("localforward"), []string{"8080 localhost:80", "8443 localhost:443"}) {
		t.Errorf("web-01: %v", w.values)
	}

	if old := c.Lookup("web-old", ""); old.Get("user") != "fallback" || old.Get("proxyjump") != "" {
		t.Errorf("web-old: %v", old.values)
	}

	lab := c.Lookup("node.lab", "admin")
	if HostName(lab) != "node.lab.example.org" || lab.Get("port") != "2022" || lab.Get("dynamicforward") != "1080" {
		t.Errorf("node.lab as admin: %v", lab.values)
	}

	if other := c.Lookup("node.lab", "someone"); other.Get("port") != "" {
		t.Errorf("node.lab as someone: %v", other.values)
	}

	if db := c.Lookup("db", ""); db.Get("hostname") != "db.internal" || db.Get("remoteforward") != "9000 localhost:9000" || db.Get("user") != "fallback" {
		t.Errorf("db: %v", db.values)
	}

	plain := c.Lookup("unknown.host", "")
	if c.Expand("%n %h %p %r %u %d %% %x", plain) != "unknown.host unknown.host 22 fallback me /home/me % %x" {
		t.Errorf("tokens: %q", c.Expand("%n %h %p %r %u %d %% %x", plain))
	}
}

func TestMatchPattern(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"*", "", true}, {"*", "a", true}, {"a*", "a", true}, {"a*b", "axxb", true}, {"a*b", "axxc", false},
		{"?", "", false}, {"?", "a", true}, {"a?c", "abc", true}, {"a?c", "ac", false}, {"**a", "ba", true},
		{"192.168.0.*", "192.168.0.12", true}, {"192.168.0.?", "192.168.0.12", false}, {"abc", "abcd", false},
	} {
		if Match(c.pattern, c.name) != c.want {
			t.Errorf("%q against %q: want %v", c.pattern, c.name, c.want)
		}
	}
}

func TestIncludeAndErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	dir := filepath.Join(home, ".ssh")

	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o700)
	os.WriteFile(filepath.Join(dir, "config"), []byte("Include conf.d/*.conf missing.conf\nHost inner\n    Include inner.conf\nHost *\n    User last\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "conf.d", "a.conf"), []byte("Host alpha\n    User from-a\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "conf.d", "b.conf"), []byte("Host beta\n    Port 2200 # comment\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "inner.conf"), []byte("Port 2300\nHost other\n    Port 2400\n"), 0o600)

	c, err := Load(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}

	if got := c.Hosts(); !reflect.DeepEqual(got, []string{"alpha", "beta", "inner", "other"}) {
		t.Errorf("hosts: %v", got)
	}

	if a := c.Lookup("alpha", ""); a.Get("user") != "from-a" {
		t.Errorf("alpha: %v", a.values)
	}

	if b := c.Lookup("beta", ""); b.Get("port") != "2200" || b.Get("user") != "last" {
		t.Errorf("beta: %v", b.values)
	}

	if in := c.Lookup("inner", ""); in.Get("port") != "2300" {
		t.Errorf("inner: %v", in.values)
	}

	if o := c.Lookup("other", ""); o.Get("port") != "" {
		t.Errorf("a Host inside an Include of another Host applied: %v", o.values)
	}

	elsewhere := filepath.Join(t.TempDir(), "config")
	os.WriteFile(elsewhere, []byte("Include conf.d/a.conf\nHost gamma\n    HostName 10.0.0.3\n"), 0o600)

	if e, err := Load(elsewhere); err != nil || !reflect.DeepEqual(e.Hosts(), []string{"alpha", "gamma"}) {
		t.Errorf("a relative Include of a file outside ~/.ssh: %v, %v", e, err)
	}

	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "abs.conf"), []byte("Host absolute\n    Port 2500\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "chain1"), []byte("Include chain2\nInclude "+filepath.Join(other, "abs.conf")+"\nInclude %d/.ssh/conf.d/a.conf\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "chain2"), []byte("Include chain3\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "chain3"), []byte("Host third\n    Port 2600\n"), 0o600)

	if ch, err := Load(filepath.Join(dir, "chain1")); err != nil || !reflect.DeepEqual(ch.Hosts(), []string{"third", "absolute", "alpha"}) || ch.Lookup("absolute", "").Get("port") != "2500" {
		t.Errorf("nested, absolute and %%d Include: %v, %v", ch, err)
	}

	if empty, err := Load(filepath.Join(dir, "none")); err != nil || len(empty.Hosts()) != 0 {
		t.Errorf("missing file: %v, %v", empty, err)
	}

	os.WriteFile(filepath.Join(dir, "loop"), []byte("Include loop\n"), 0o600)

	if _, err := Load(filepath.Join(dir, "loop")); err == nil {
		t.Error("an Include loop was accepted")
	}

	for name, text := range map[string]string{
		"quote":     "Host a\n  User \"x\n",
		"no value":  "Host a\n  User\n",
		"empty":     "Host\n",
		"criterion": "Match weather sunny\n",
		"pattern":   "Match host\n",
	} {
		if _, err := parseText(strings.NewReader(text), dir, "/h", "u"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestOpenSSHRules(t *testing.T) {
	parse := func(text string) *Config {
		t.Helper()

		c, err := parseText(strings.NewReader(text), "/nowhere", "/home/me", "me")
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}

		return c
	}

	for _, want := range []struct {
		config, host, key, value string
	}{
		{"Host Web\n    Port 2201\nHost db\n    Port 2202\n", "Web", "port", "2201"},
		{"Host Web\n    Port 2201\nHost db\n    Port 2202\n", "web", "port", ""},
		{"Host Web\n    Port 2201\nHost db\n    Port 2202\n", "WEB", "port", ""},
		{"Host Web\n    Port 2201\nHost db\n    Port 2202\n", "db", "port", "2202"},
		{"Host Web\n    Port 2201\nHost db\n    Port 2202\n", "DB", "port", ""},
		{"Host x\n    HostName Real.Example\nMatch host real.example\n    Port 2205\nMatch host Real.Example\n    User upper\n", "x", "port", "2205"},
		{"Host x\n    HostName Real.Example\nMatch host real.example\n    Port 2205\nMatch host Real.Example\n    User upper\n", "x", "user", "upper"},
		{"Match final\n    Port 2206\nHost *\n    Port 2207\n", "any", "port", "2207"},
		{"Host first\n    Port 2208\nMatch final host first\n    User fin\n    Port 2209\n", "first", "port", "2208"},
		{"Host first\n    Port 2208\nMatch final host first\n    User fin\n    Port 2209\n", "first", "user", "fin"},
		{"Match canonical\n    Port 2210\n", "any", "port", ""},
		{"Host !only-negated\n    Port 2204\n", "other", "port", ""},
		{"Host a\r\n    Port=2301\r\n    User = \"spaced user\"\r\n", "a", "port", "2301"},
		{"Host a\r\n    Port=2301\r\n    User = \"spaced user\"\r\n", "a", "user", "spaced user"},
		{"Host b\n  Port 2302 # trailing comment\n  ProxyCommand nc %h %p\n  ProxyJump j2\n", "b", "port", "2302"},
		{"Host b\n  Port 2302 # trailing comment\n  ProxyCommand nc %h %p\n  ProxyJump j2\n", "b", "proxycommand", "nc %h %p"},
		{"Host b\n  Port 2302 # trailing comment\n  ProxyCommand nc %h %p\n  ProxyJump j2\n", "b", "proxyjump", ""},
		{"Host c\n  ProxyJump j3\n  ProxyCommand nc %h %p\n", "c", "proxyjump", "j3"},
		{"Host c\n  ProxyJump j3\n  ProxyCommand nc %h %p\n", "c", "proxycommand", ""},
		{"Match localuser me\n    Port 2212\n", "any", "port", "2212"},
		{"Match localuser !me,*\n    Port 2212\n", "any", "port", ""},
		{"Host q\n    User \"a\\\\b\\\"c\"\n", "q", "user", `a\b"c`},
		{"Host q\n    User a#b\n", "q", "user", "a#b"},
	} {
		if got := parse(want.config).Lookup(want.host, "").Get(want.key); got != want.value {
			t.Errorf("%q, host %s: %s is %q, OpenSSH 10.6 says %q", want.config, want.host, want.key, got, want.value)
		}
	}

	if got := HostName(parse("Host x\n    HostName Real.Example\n").Lookup("x", "")); got != "real.example" {
		t.Errorf("host names are lowercased: %q", got)
	}

	if got := HostName(parse("").Lookup("Web", "")); got != "web" {
		t.Errorf("a host without HostName is lowercased: %q", got)
	}

	v := parse("Match version OpenSSH_*\n    User from-version\nHost *\n    Port 2211\n")
	if o := v.Lookup("any", ""); o.Get("user") != "" || o.Get("port") != "2211" || !reflect.DeepEqual(v.Skipped, []string{"version"}) {
		t.Errorf("Match version: %v, skipped %v", o.values, v.Skipped)
	}

	given := parse("Host x\n    User cfg\nMatch user cfg\n    Port 2213\n")
	if a, b := given.Lookup("x", "given").Get("port"), given.Lookup("x", "").Get("port"); a != "" || b != "2213" {
		t.Errorf("Match user with the user given %q, from the file %q", a, b)
	}

	local := parse("Match localuser me\n    Port 2214\nMatch localuser other\n    User wrong\n").Lookup("any", "other")
	if local.Get("port") != "2214" || local.Get("user") != "" {
		t.Errorf("Match localuser with another remote user: %v", local.values)
	}

	if got := HostName(parse("Host p\n    HostName a%%h%h\n").Lookup("p", "")); got != "a%hp" {
		t.Errorf("%%%% in HostName: %q", got)
	}

	many := parse("Host m\n    SendEnv LANG\n    SendEnv LC_*\n    CertificateFile c1\n    CertificateFile c2\n    SetEnv A=1\n    SetEnv B=2\nHost *\n    SendEnv LANG\n").Lookup("m", "")
	if !reflect.DeepEqual(many.All("sendenv"), []string{"LANG", "LC_*"}) || !reflect.DeepEqual(many.All("certificatefile"), []string{"c1", "c2"}) ||
		!reflect.DeepEqual(many.All("setenv"), []string{"A=1", "B=2"}) {
		t.Errorf("repeated keywords: %v", many.values)
	}

	twice := parse("IdentityFile ~/a\nMatch final\n    IdentityFile ~/a\n    IdentityFile ~/b\n").Lookup("any", "")
	if got := twice.All("identityfile"); !reflect.DeepEqual(got, []string{"~/a", "~/b"}) {
		t.Errorf("identity files over the final pass: %v", got)
	}
}

func TestExpandTokens(t *testing.T) {
	t.Setenv("VEZA_KEYS", "/keys")

	c, err := parseText(strings.NewReader("Host t\n    HostName H.Example\n    User u\n    Port 2300\n    ProxyJump j1\n    HostKeyAlias alias\n"), "/nowhere", "/home/me", "me")
	if err != nil {
		t.Fatal(err)
	}

	o := c.Lookup("t", "")
	full, _ := os.Hostname()
	short, _, _ := strings.Cut(full, ".")

	want := strings.Join([]string{full, short, strconv.Itoa(os.Getuid()), "j1", "alias", "t", "h.example", "2300", "u", "me", "/home/me", "%"}, "_")
	if got := c.Expand("%l_%L_%i_%j_%k_%n_%h_%p_%r_%u_%d_%%", o); got != want {
		t.Errorf("tokens: %q, want %q", got, want)
	}

	hash := sha1.Sum([]byte(full + "h.example" + "2300" + "u" + "j1"))
	if got := c.Expand("%C", o); got != hex.EncodeToString(hash[:]) || got == c.Expand("%C", c.Lookup("other", "")) {
		t.Errorf("%%C: %q", got)
	}

	if got := c.Expand("~", o); got != filepath.Join("/home/me") {
		t.Errorf("a lone ~: %q", got)
	}

	if got := c.Expand("${VEZA_KEYS}/id_%r", o); got != "/keys/id_u" {
		t.Errorf("environment variable: %q", got)
	}

	if got := c.Expand("${VEZA_NOT_SET}/id", o); got != "" {
		t.Errorf("unset variable: %q", got)
	}

	if got := c.Expand("~/x %z ${unclosed", o); got != filepath.FromSlash("/home/me/x %z ${unclosed") {
		t.Errorf("unknown token and unclosed variable: %q", got)
	}
}

func parseText(r io.Reader, dir, home, userName string) (*Config, error) {
	c := &Config{home: home, user: userName}

	return c, c.parse(r, "input", dir, nil, 0)
}
