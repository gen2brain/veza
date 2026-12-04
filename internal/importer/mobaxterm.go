package importer

import (
	"bufio"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gen2brain/veza/internal/store"
)

var windows1252 = [32]rune{
	'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8D, 'Ž', 0x8F,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9D, 'ž', 'Ÿ',
}

func ansiText(data []byte) string {
	if utf8.Valid(data) {
		return strings.TrimPrefix(string(data), "\uFEFF")
	}

	var b strings.Builder

	for _, c := range data {
		switch {
		case c < 0x80:
			b.WriteByte(c)
		case c < 0xA0:
			b.WriteRune(windows1252[c-0x80])
		default:
			b.WriteRune(rune(c))
		}
	}

	return b.String()
}

var mobaEscapes = strings.NewReplacer("__PTVIRG__", ";", "__DIEZE__", "#", "__PIPE__", "|", "__PERCENT__", "%", "_CurrentDrive_", "C:")

func mobaField(fields []string, i int) string {
	if i < len(fields) {
		return strings.TrimSpace(mobaEscapes.Replace(fields[i]))
	}

	return ""
}

func mobaPort(value string, protocol string) int {
	if port, _ := strconv.Atoi(value); port > 0 && port < 65536 && port != store.DefaultPort(protocol) {
		return port
	}

	return 0
}

var baudRates = []int{300, 600, 1200, 2400, 4800, 9600, 14400, 19200, 38400, 57600, 115200, 230400, 460800, 921600, 1000000, 1500000, 2000000, 3000000}

func serialDevice(value string) string {
	device, _, _ := strings.Cut(value, " ")
	if strings.HasPrefix(strings.ToUpper(device), "COM") || strings.HasPrefix(device, "/dev/") {
		return device
	}

	return ""
}

func mobaSerial(name string, fields []string) (string, int) {
	device := serialDevice(mobaField(fields, 8))
	if device == "" {
		device = serialDevice(mobaField(fields, 1))
	}

	if device == "" {
		device = serialDevice(name)
	}

	code := mobaField(fields, 2)

	if len(code) == 7 && code[0] == '1' {
		if speed, err := strconv.Atoi(code[1:]); err == nil && speed > 0 {
			return device, speed
		}
	}

	if speed, err := strconv.Atoi(code); err == nil && slices.Contains(baudRates, speed) {
		return device, speed
	}

	return device, 0
}

type mobaImport struct {
	root  *store.Node
	jumps map[string]*store.Node
	group *store.Node
}

func (m *mobaImport) gateway(n *store.Node, fields []string) {
	hosts := strings.Split(mobaField(fields, 8), "|")
	ports := strings.Split(mobaField(fields, 9), "|")
	users := strings.Split(mobaField(fields, 10), "|")

	var previous *store.Node

	for i, host := range hosts {
		host = strings.TrimSpace(host)
		if host == "" {
			continue
		}

		hop := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: host}
		hop.Protocol, hop.Host = "ssh", host

		if i < len(ports) {
			hop.Port = mobaPort(ports[i], "ssh")
		}

		if i < len(users) && users[i] != "<default>" {
			hop.User = strings.TrimSpace(users[i])
		}

		if previous != nil {
			hop.Jump = previous.ID
		}

		key := hop.User + "@" + hop.Host + ":" + strconv.Itoa(hop.Port) + "/" + hop.Jump
		if known, ok := m.jumps[key]; ok {
			hop = known
		} else {
			if hop.User != "" {
				hop.Name = hop.User + "@" + hop.Name
			}

			m.jumps[key] = hop
			m.group.Children = append(m.group.Children, hop)
		}

		previous = hop
	}

	if previous != nil {
		n.Jump = previous.ID
	}
}

func (m *mobaImport) session(name, value string) *store.Node {
	parts := strings.Split(value, "#")
	if len(parts) < 3 {
		return nil
	}

	fields := strings.Split(parts[2], "%")
	name = strings.TrimSpace(mobaEscapes.Replace(name))

	n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: name}

	switch mobaField(fields, 0) {
	case "0":
		n.Protocol = "ssh"
		n.Port = mobaPort(mobaField(fields, 2), "ssh")

		if user := mobaField(fields, 3); user != "<default>" {
			n.User = user
		}

		switch mobaField(fields, 5) {
		case "-1":
			n.ForwardX11 = store.On
		case "0":
			n.ForwardX11 = store.Off
		}

		if key := mobaField(fields, 14); key != "" {
			if _, err := os.Stat(key); err == nil {
				n.Key = key
			}
		}

		m.gateway(n, fields)
	case "1":
		n.Protocol = "telnet"
		n.Port = mobaPort(mobaField(fields, 2), "telnet")
		n.User = mobaField(fields, 3)
	case "4":
		n.Protocol = "rdp"
		n.Port = mobaPort(mobaField(fields, 2), "rdp")
		n.User = mobaField(fields, 3)

		if domain, user, ok := strings.Cut(n.User, `\`); ok {
			n.Domain, n.User = domain, user
		}
	case "5":
		n.Protocol = "vnc"
		n.Port = mobaPort(mobaField(fields, 2), "vnc")

		if mobaField(fields, 4) == "-1" {
			n.ViewOnly = store.On
		}
	case "8":
		n.Protocol = "serial"
		n.Device, n.Baud = mobaSerial(name, fields)

		if n.Device == "" {
			return nil
		}

		return n
	default:
		return nil
	}

	n.Host = mobaField(fields, 1)
	if n.Host == "" {
		return nil
	}

	return n
}

// MobaXterm reads the sessions of MobaXterm from MobaXterm.ini or an exported .mxtsessions file.
func MobaXterm(path string) ([]*store.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	root := &store.Node{Kind: store.Group}
	m := &mobaImport{root: root, jumps: map[string]*store.Node{}}

	var (
		inBookmarks bool
		folder      string
		pending     [][2]string
	)

	flush := func() {
		if len(pending) == 0 {
			return
		}

		m.group = group(root, folder)

		for _, p := range pending {
			if n := m.session(p[0], p[1]); n != nil {
				m.group.Children = append(m.group.Children, n)
			}
		}

		pending = nil
	}

	lines := bufio.NewScanner(strings.NewReader(ansiText(data)))
	lines.Buffer(make([]byte, 64<<10), 4<<20)

	for lines.Scan() {
		line := strings.TrimRight(lines.Text(), "\r")

		if strings.HasPrefix(line, "[") && strings.HasSuffix(strings.TrimSpace(line), "]") {
			flush()

			section := strings.ToLower(strings.Trim(strings.TrimSpace(line), "[]"))
			inBookmarks = section == "bookmarks" || strings.HasPrefix(section, "bookmarks_")
			folder = ""

			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !inBookmarks || !ok {
			continue
		}

		switch strings.TrimSpace(key) {
		case "SubRep":
			folder = mobaEscapes.Replace(strings.TrimSpace(value))
		case "ImgNum":
		default:
			pending = append(pending, [2]string{key, value})
		}
	}

	flush()

	return prune(root.Children), lines.Err()
}

func prune(nodes []*store.Node) []*store.Node {
	var out []*store.Node

	for _, n := range nodes {
		if n.Kind == store.Group {
			if n.Children = prune(n.Children); len(n.Children) == 0 {
				continue
			}
		}

		out = append(out, n)
	}

	return out
}
