package sshconfig

import (
	"os"
	"path/filepath"
	"reflect"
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
	c, err := Parse(strings.NewReader(sample), "/nowhere", "/home/me", "me")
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

	if got := b.All("identityfile"); len(got) != 3 || c.Expand(got[0], b) != "/home/me/.ssh/bastion_key" ||
		c.Expand(got[1], b) != "/home/me/.ssh/second key" || c.Expand(got[2], b) != "/home/me/.ssh/id_jump@bastion.example.com:2222" {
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
		if _, err := Parse(strings.NewReader(text), dir, "/h", "u"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
