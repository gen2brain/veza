package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gen2brain/veza/internal/sshconfig"
	"github.com/gen2brain/veza/internal/store"
)

const (
	configGroup  = "sshconfig"
	configPrefix = "sshconfig:"
	maxHops      = 8
)

var sshFile *sshconfig.Config

func loadSSHConfig() {
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, ".ssh", "config")

	c, err := sshconfig.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}

	sshFile = c

	if old := connections.Find(configGroup); old != nil {
		connections.Remove(old)
	}

	if c == nil || len(c.Hosts()) == 0 {
		return
	}

	group := &store.Node{ID: configGroup, Kind: store.Group, Name: "~/.ssh/config", Volatile: true}
	connections.Add(connections.Root, group)

	for _, alias := range c.Hosts() {
		n := &store.Node{ID: configPrefix + alias, Kind: store.Connection, Name: alias, Volatile: true}
		n.Protocol = "ssh"
		n.Host = alias
		connections.Add(group, n)
	}
}

type endpoint struct {
	store.Settings

	keys     []string
	jump     []string
	forwards []store.Forward
}

func resolveSSH(n *store.Node) endpoint {
	raw := n.Inherit()
	e := endpoint{Settings: raw.Defaults()}

	if raw.User == "" {
		raw.User = keepassUser(e.Settings)
		e.User = raw.User
	}

	if sshFile == nil {
		return finish(e, raw)
	}

	o := sshFile.Lookup(raw.Host, raw.User)
	e.Host = sshconfig.HostName(o)

	if raw.Port == 0 {
		if p, err := strconv.Atoi(o.Get("port")); err == nil && p > 0 && p < 65536 {
			e.Port = p
		}
	}

	if raw.User == "" {
		e.User = o.Get("user")
	}

	if raw.Key == "" {
		for _, file := range o.All("identityfile") {
			if file = sshFile.Expand(file, o); exists(file) {
				e.keys = append(e.keys, file)
			}
		}
	}

	if raw.Jump == "" {
		if jump := o.Get("proxyjump"); jump != "" && !strings.EqualFold(jump, "none") {
			e.jump = strings.Split(jump, ",")
		}
	}

	if raw.ProxyCommand == "" {
		if command := o.Get("proxycommand"); !strings.EqualFold(command, store.None) {
			e.ProxyCommand = command
		}
	}

	for kind, key := range map[string]string{"L": "localforward", "R": "remoteforward", "D": "dynamicforward"} {
		for _, value := range o.All(key) {
			if f, err := store.ParseForward(kind + " " + strings.Join(strings.Fields(value), ":")); err == nil {
				e.forwards = append(e.forwards, f)
			}
		}
	}

	return finish(e, raw)
}

func finish(e endpoint, raw store.Settings) endpoint {
	if e.User == "" {
		if u, err := user.Current(); err == nil {
			e.User = u.Username
		}
	}

	if raw.Key != "" {
		e.keys = []string{raw.Key}
	}

	if len(e.keys) == 0 {
		home, _ := os.UserHomeDir()

		for _, k := range defaultKeys {
			if file := filepath.Join(home, ".ssh", k); exists(file) {
				e.keys = append(e.keys, file)
			}
		}
	}

	return e
}

func hopNode(spec string) (*store.Node, error) {
	n, err := quickNode(strings.TrimSpace(spec), "ssh")
	if err != nil {
		return nil, fmt.Errorf("cannot read the jump host %q", spec)
	}

	n.Volatile = true

	return n, nil
}

func sshHops(n *store.Node) ([]*store.Node, error) {
	saved, err := connections.Jumps(n)
	if err != nil {
		return nil, err
	}

	chain := append(saved, n)

	var out []*store.Node

	for _, hop := range chain {
		before, err := configHops(hop, 0)
		if err != nil {
			return nil, err
		}

		out = append(append(out, before...), hop)
	}

	return out, nil
}

func jumpHops(n *store.Node) ([]*store.Node, error) {
	saved, err := connections.Jumps(n)
	if err != nil {
		return nil, err
	}

	var out []*store.Node

	for _, hop := range saved {
		before, err := configHops(hop, 0)
		if err != nil {
			return nil, err
		}

		out = append(append(out, before...), hop)
	}

	return out, nil
}

func configHops(n *store.Node, depth int) ([]*store.Node, error) {
	if depth > maxHops {
		return nil, fmt.Errorf("too many jump hosts on the way to %q", n.Name)
	}

	var out []*store.Node

	for _, spec := range resolveSSH(n).jump {
		hop, err := hopNode(spec)
		if err != nil {
			return nil, err
		}

		before, err := configHops(hop, depth+1)
		if err != nil {
			return nil, err
		}

		out = append(append(out, before...), hop)
	}

	return out, nil
}
