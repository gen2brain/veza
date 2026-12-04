// Package importer reads the connections of other programs.
package importer

import (
	"bufio"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gen2brain/veza/internal/sshconfig"
	"github.com/gen2brain/veza/internal/store"
)

func files(dir, pattern string) ([]string, error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, err
	}

	list, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		return nil, err
	}

	sort.Strings(list)

	return list, nil
}

func pairs(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer f.Close()

	out := map[string]string{}
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 64<<10), 4<<20)

	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || line[0] == '#' || line[0] == ';' || line[0] == '[' {
			continue
		}

		if key, value, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}

	return out, lines.Err()
}

func hostPort(server string) (string, int) {
	if host, port, err := net.SplitHostPort(server); err == nil {
		n, _ := strconv.Atoi(port)

		return host, n
	}

	return strings.Trim(server, "[]"), 0
}

func group(root *store.Node, path string) *store.Node {
	at := root

next:
	for _, name := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		for _, c := range at.Children {
			if c.Kind == store.Group && c.Name == name {
				at = c

				continue next
			}
		}

		g := &store.Node{ID: store.NewID(), Kind: store.Group, Name: name}
		at.Children = append(at.Children, g)
		at = g
	}

	return at
}

// PuTTY reads the saved sessions of PuTTY for Unix from dir, usually ~/.putty/sessions.
func PuTTY(dir string) ([]*store.Node, error) {
	list, err := files(dir, "*")
	if err != nil {
		return nil, err
	}

	protocols := map[string]string{"ssh": "ssh", "telnet": "telnet", "serial": "serial"}

	var out []*store.Node

	for _, file := range list {
		if info, err := os.Stat(file); err != nil || info.IsDir() {
			continue
		}

		values, err := pairs(file)
		if err != nil {
			return nil, err
		}

		protocol, ok := protocols[values["Protocol"]]
		if !ok || protocol != "serial" && values["HostName"] == "" {
			continue
		}

		name := filepath.Base(file)
		if decoded, err := url.PathUnescape(name); err == nil {
			name = decoded
		}

		n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: name}
		n.Protocol = protocol

		if protocol == "serial" {
			n.Device = values["SerialLine"]
			n.Baud, _ = strconv.Atoi(values["SerialSpeed"])
		} else {
			n.Host = values["HostName"]
			n.User = values["UserName"]
			n.Key = values["PublicKeyFile"]

			if user, host, ok := strings.Cut(n.Host, "@"); ok {
				n.User, n.Host = user, host
			}

			if port, _ := strconv.Atoi(values["PortNumber"]); port != 0 && port != store.DefaultPort(protocol) {
				n.Port = port
			}
		}

		out = append(out, n)
	}

	return out, nil
}

// Remmina reads the connection profiles of Remmina from dir, usually ~/.local/share/remmina.
func Remmina(dir string) ([]*store.Node, error) {
	list, err := files(dir, "*.remmina")
	if err != nil {
		return nil, err
	}

	protocols := map[string]string{"SSH": "ssh", "SFTP": "ssh", "RDP": "rdp", "VNC": "vnc"}
	root := &store.Node{Kind: store.Group}

	for _, file := range list {
		values, err := pairs(file)
		if err != nil {
			return nil, err
		}

		protocol, ok := protocols[values["protocol"]]
		if !ok || values["server"] == "" {
			continue
		}

		n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: values["name"]}
		if n.Name == "" {
			n.Name = strings.TrimSuffix(filepath.Base(file), ".remmina")
		}

		n.Protocol = protocol
		n.Host, n.Port = hostPort(values["server"])
		n.User = values["username"]

		if n.Port == store.DefaultPort(protocol) {
			n.Port = 0
		}

		switch protocol {
		case "ssh":
			n.Key = values["ssh_privatekey"]
		case "rdp":
			n.Domain = values["domain"]
		}

		if values["viewonly"] == "1" {
			n.ViewOnly = store.On
		}

		parent := group(root, values["group"])
		parent.Children = append(parent.Children, n)
	}

	return root.Children, nil
}

func sshSwitch(value string) string {
	switch strings.ToLower(value) {
	case "yes":
		return store.On
	case "no":
		return store.Off
	}

	return ""
}

// SSHConfig reads the hosts of an OpenSSH client configuration file with the values ssh would use for them.
func SSHConfig(path string) ([]*store.Node, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}

	c, err := sshconfig.Load(path)
	if err != nil {
		return nil, err
	}

	var out []*store.Node

	byAlias := map[string]*store.Node{}
	jumps := map[*store.Node][]string{}

	for _, alias := range c.Hosts() {
		o := c.Lookup(alias, "")

		n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: alias}
		n.Protocol = "ssh"
		n.Host = sshconfig.HostName(o)
		n.User = o.Get("user")
		n.ForwardAgent = sshSwitch(o.Get("forwardagent"))
		n.ForwardX11 = sshSwitch(o.Get("forwardx11"))

		if port, _ := strconv.Atoi(o.Get("port")); port > 0 && port < 65536 && port != store.DefaultPort("ssh") {
			n.Port = port
		}

		for _, file := range o.All("identityfile") {
			if file = c.Expand(file, o); file != "" {
				if _, err := os.Stat(file); err == nil {
					n.Key = file

					break
				}
			}
		}

		for kind, key := range map[string]string{"L": "localforward", "R": "remoteforward", "D": "dynamicforward"} {
			for _, value := range o.All(key) {
				if f, err := store.ParseForward(kind + " " + strings.Join(strings.Fields(value), ":")); err == nil {
					n.Forwards = append(n.Forwards, f)
				}
			}
		}

		if command := o.Get("proxycommand"); !strings.EqualFold(command, store.None) {
			n.ProxyCommand = command
		}

		if jump := o.Get("proxyjump"); jump != "" && !strings.EqualFold(jump, store.None) {
			jumps[n] = strings.Split(jump, ",")
		}

		byAlias[alias] = n
		out = append(out, n)
	}

	hops := map[string]*store.Node{}

	resolve := func(chain []string) *store.Node {
		var previous *store.Node

		for i, spec := range chain {
			spec = strings.TrimSpace(spec)

			key := spec + "\x00"
			if previous != nil {
				key += previous.ID
			}

			if hop, ok := hops[key]; ok {
				previous = hop

				continue
			}

			alias, known := byAlias[spec]

			hop := alias
			if !known || !slices.Equal(jumps[alias], chain[:i]) {
				hop = &store.Node{ID: store.NewID(), Kind: store.Connection, Name: spec}

				if known {
					hop.Settings = alias.Settings
					hop.Jump = ""
				} else {
					hop.Protocol = "ssh"
					hop.Host = spec

					if user, rest, found := strings.Cut(spec, "@"); found {
						hop.User, hop.Host = user, rest
					}

					hop.Host, hop.Port = hostPort(hop.Host)
					if hop.Port == store.DefaultPort("ssh") {
						hop.Port = 0
					}
				}

				if previous != nil {
					hop.Name += " via " + previous.Name
					hop.Jump = previous.ID
				}

				out = append(out, hop)
			}

			hops[key] = hop
			previous = hop
		}

		return previous
	}

	for _, n := range slices.Clone(out) {
		if chain := jumps[n]; len(chain) > 0 {
			if last := resolve(chain); last != nil && last != n {
				n.Jump = last.ID
			}
		}
	}

	return out, nil
}
