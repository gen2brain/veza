package importer

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/gen2brain/veza/internal/store"
)

func rdpText(data []byte) string {
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) {
		data = data[2:]
		units := make([]uint16, len(data)/2)

		for i := range units {
			units[i] = binary.LittleEndian.Uint16(data[2*i:])
		}

		return string(utf16.Decode(units))
	}

	return string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
}

// RDPFile reads a Remote Desktop connection file of Windows (.rdp).
func RDPFile(path string) ([]*store.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	values := map[string]string{}

	for line := range strings.SplitSeq(rdpText(data), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(parts) == 3 && len(parts[1]) == 1 {
			values[strings.ToLower(strings.TrimSpace(parts[0]))] = parts[2]
		}
	}

	address := values["full address"]
	if address == "" {
		address = values["alternate full address"]
	}

	if address == "" {
		return nil, fmt.Errorf("%s has no full address", filepath.Base(path))
	}

	n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))}
	n.Protocol = "rdp"
	n.Host, n.Port = hostPort(address)

	if port, err := strconv.Atoi(values["server port"]); err == nil && port > 0 && port < 65536 {
		n.Port = port
	}

	if n.Port == store.DefaultPort("rdp") {
		n.Port = 0
	}

	n.User, n.Domain = values["username"], values["domain"]
	if domain, user, ok := strings.Cut(n.User, `\`); ok {
		n.Domain, n.User = domain, user
	}

	if mode := values["audiomode"]; mode == "1" || mode == "2" {
		n.Sound = store.Off
	}

	return []*store.Node{n}, nil
}
