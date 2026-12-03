package store

import (
	"fmt"
	"strings"

	"github.com/gen2brain/veza/internal/expect"
)

const (
	arrow   = "=>"
	noEnter = `\c`
)

// FormatExpect writes rules one per line as "pattern => text"; a text ending in \c is sent without Enter.
func FormatExpect(rules []expect.Rule) string {
	lines := make([]string, len(rules))

	for i, r := range rules {
		lines[i] = r.Pattern + " " + arrow + " " + r.Send
		if r.NoEnter {
			lines[i] += noEnter
		}
	}

	return strings.Join(lines, "\n")
}

// ParseExpect reads rules written one per line as "pattern => text" and checks the patterns.
func ParseExpect(text string) ([]expect.Rule, error) {
	var rules []expect.Rule

	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		pattern, send, ok := strings.Cut(line, arrow)
		if !ok || strings.TrimSpace(pattern) == "" {
			return nil, fmt.Errorf("store: cannot read the rule %q", strings.TrimSpace(line))
		}

		r := expect.Rule{Pattern: strings.TrimSpace(pattern), Send: strings.TrimPrefix(strings.TrimRight(send, "\r"), " ")}
		if strings.HasSuffix(r.Send, noEnter) {
			r.Send = strings.TrimSuffix(r.Send, noEnter)
			r.NoEnter = true
		}

		rules = append(rules, r)
	}

	if _, err := expect.New(rules); err != nil {
		return nil, err
	}

	return rules, nil
}
