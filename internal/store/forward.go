package store

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Kinds of port forwarding.
const (
	Local   = "local"
	Remote  = "remote"
	Dynamic = "dynamic"
)

// Forward is one forwarded port of an SSH connection.
type Forward struct {
	// Kind is local, remote or dynamic.
	Kind string `json:"kind"`
	// Listen is the address and port that accepts connections.
	Listen string `json:"listen"`
	// Target is the host and port the connections go to; empty for dynamic.
	Target string `json:"target,omitempty"`
}

var letters = map[string]string{"L": Local, "R": Remote, "D": Dynamic}

// String returns the forward in the form of the ssh options: "L 8080:host:80", "R 2222:localhost:22", "D 1080".
func (f Forward) String() string {
	letter := "L"

	switch f.Kind {
	case Remote:
		letter = "R"
	case Dynamic:
		letter = "D"
	}

	listen := f.Listen
	if host, port, err := net.SplitHostPort(listen); err == nil && host == "127.0.0.1" {
		listen = port
	}

	if f.Kind == Dynamic {
		return letter + " " + listen
	}

	return letter + " " + listen + ":" + f.Target
}

// ParseForward reads one forward in the form of the ssh options.
func ParseForward(text string) (Forward, error) {
	text = strings.TrimPrefix(strings.TrimSpace(text), "-")

	var fields []string
	if text != "" {
		fields = []string{text[:1], strings.TrimSpace(text[1:])}
	}

	bad := fmt.Errorf("store: cannot read the forward %q", text)

	if len(fields) != 2 || strings.ContainsAny(fields[1], " \t") {
		return Forward{}, bad
	}

	kind, ok := letters[strings.ToUpper(fields[0])]
	if !ok {
		return Forward{}, bad
	}

	parts, err := split(fields[1])
	if err != nil {
		return Forward{}, bad
	}

	f := Forward{Kind: kind}

	want := 2
	if kind == Dynamic {
		want = 0
	}

	switch len(parts) - want {
	case 1:
		f.Listen = net.JoinHostPort("127.0.0.1", parts[0])
	case 2:
		host := parts[0]
		if host == "" || host == "*" {
			host = "0.0.0.0"
		}

		f.Listen = net.JoinHostPort(host, parts[1])
	default:
		return Forward{}, bad
	}

	if kind != Dynamic {
		f.Target = net.JoinHostPort(parts[len(parts)-2], parts[len(parts)-1])
	}

	for _, address := range []string{f.Listen, f.Target} {
		if address == "" {
			continue
		}

		host, port, err := net.SplitHostPort(address)
		if n, convErr := strconv.Atoi(port); err != nil || convErr != nil || n < 1 || n > 65535 || host == "" {
			return Forward{}, bad
		}
	}

	return f, nil
}

func split(text string) ([]string, error) {
	var parts []string

	for text != "" {
		if text[0] == '[' {
			end := strings.IndexByte(text, ']')
			if end < 0 {
				return nil, fmt.Errorf("unclosed bracket")
			}

			parts = append(parts, text[1:end])
			text = text[end+1:]

			if text != "" && text[0] != ':' {
				return nil, fmt.Errorf("text after a bracket")
			}

			text = strings.TrimPrefix(text, ":")

			continue
		}

		part, rest, _ := strings.Cut(text, ":")
		parts = append(parts, part)
		text = rest
	}

	return parts, nil
}

// ParseForwards reads one forward per line; empty lines are skipped.
func ParseForwards(text string) ([]Forward, error) {
	var out []Forward

	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		f, err := ParseForward(strings.TrimSpace(line))
		if err != nil {
			return nil, err
		}

		out = append(out, f)
	}

	return out, nil
}
