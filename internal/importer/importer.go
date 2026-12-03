// Package importer reads the connections of other programs.
package importer

import (
	"bufio"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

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
