// Package subst replaces <NAME> and <KIND:argument> variables in text.
package subst

import (
	"fmt"
	"strings"
)

// Lookup returns the value of a variable; ok is false when the variable is not known.
type Lookup func(kind, argument string) (value string, ok bool, err error)

// Expand replaces every variable Lookup knows and leaves the rest of the text as it is.
func Expand(text string, lookup Lookup) (string, error) {
	var out strings.Builder

	for {
		start := strings.IndexByte(text, '<')
		if start < 0 {
			break
		}

		end := strings.IndexByte(text[start:], '>')
		if end < 0 {
			break
		}

		end += start
		inner := text[start+1 : end]
		kind, argument, _ := strings.Cut(inner, ":")

		value, ok, err := "", false, error(nil)
		if name(kind) {
			value, ok, err = lookup(kind, argument)
		}

		if err != nil {
			return "", fmt.Errorf("subst: <%s>: %w", inner, err)
		}

		if !ok {
			out.WriteString(text[:start+1])
			text = text[start+1:]

			continue
		}

		out.WriteString(text[:start])
		out.WriteString(value)
		text = text[end+1:]
	}

	out.WriteString(text)

	return out.String(), nil
}

func name(kind string) bool {
	if kind == "" {
		return false
	}

	for _, r := range kind {
		if (r < 'A' || r > 'Z') && r != '_' && (r < '0' || r > '9') {
			return false
		}
	}

	return true
}

var titleKinds = map[string]bool{"IP": true, "HOST": true, "PORT": true, "USER": true, "UUID": true, "DATE": true, "TIME": true, "GV": true, "ENV": true}

// Title expands the tab title template: <WINDOW> is the title the remote program reports, or the name before it does.
func Title(template, name, window string, lookup Lookup) string {
	if window == "" {
		window = name
	}

	out, err := Expand(template, func(kind, argument string) (string, bool, error) {
		switch {
		case kind == "WINDOW":
			return window, true, nil
		case kind == "NAME" || kind == "TITLE":
			return name, true, nil
		case titleKinds[kind] && lookup != nil:
			return lookup(kind, argument)
		}

		return "", false, nil
	})
	if err != nil || strings.TrimSpace(out) == "" {
		return name
	}

	return out
}
