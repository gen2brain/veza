package store

import (
	"fmt"
	"strings"
)

// Macro is a named text typed into a session on request.
type Macro struct {
	Name string `json:"name"`
	Text string `json:"text"`
	// NoEnter leaves out the Enter after the text.
	NoEnter bool `json:"no_enter,omitempty"`
}

// FormatMacros writes macros one per line as "name => text"; a text ending in \c is sent without Enter.
func FormatMacros(macros []Macro) string {
	lines := make([]string, len(macros))

	for i, m := range macros {
		lines[i] = m.Name + " " + arrow + " " + m.Text
		if m.NoEnter {
			lines[i] += noEnter
		}
	}

	return strings.Join(lines, "\n")
}

// ParseMacros reads macros written one per line as "name => text".
func ParseMacros(text string) ([]Macro, error) {
	var macros []Macro

	seen := map[string]bool{}

	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		name, body, ok := strings.Cut(line, arrow)
		name = strings.TrimSpace(name)

		if !ok || name == "" || strings.TrimSpace(body) == "" {
			return nil, fmt.Errorf("store: cannot read the macro %q", strings.TrimSpace(line))
		}

		if seen[name] {
			return nil, fmt.Errorf("store: the macro %q is there twice", name)
		}

		seen[name] = true

		m := Macro{Name: name, Text: strings.TrimPrefix(strings.TrimRight(body, "\r"), " ")}
		if strings.HasSuffix(m.Text, noEnter) {
			m.Text = strings.TrimSuffix(m.Text, noEnter)
			m.NoEnter = true
		}

		macros = append(macros, m)
	}

	return macros, nil
}

// AllMacros returns the macros of n and of its groups, the outermost first; a nearer one replaces one of the same name.
func (n *Node) AllMacros() []Macro {
	var chain []*Node
	for p := n; p != nil; p = p.parent {
		chain = append(chain, p)
	}

	var out []Macro

	at := map[string]int{}

	for i := len(chain) - 1; i >= 0; i-- {
		for _, m := range chain[i].Macros {
			if pos, ok := at[m.Name]; ok {
				out[pos] = m

				continue
			}

			at[m.Name] = len(out)
			out = append(out, m)
		}
	}

	return out
}
