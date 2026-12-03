package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/script"
)

var scriptsDir string

func scripts() []string {
	list, _ := filepath.Glob(filepath.Join(scriptsDir, "*.lua"))
	sort.Strings(list)

	names := make([]string, len(list))
	for i, file := range list {
		names[i] = filepath.Base(file)
	}

	return names
}

func (t *streamTab) addTap() *script.Tap {
	tap := script.NewTap()

	t.mu.Lock()
	t.taps = append(t.taps, tap)
	t.mu.Unlock()

	return tap
}

func (t *streamTab) dropTap(tap *script.Tap) {
	t.mu.Lock()
	defer t.mu.Unlock()

	for i, other := range t.taps {
		if other == tap {
			t.taps = append(t.taps[:i], t.taps[i+1:]...)

			return
		}
	}
}

func (t *streamTab) feedTaps(data []byte) {
	t.mu.Lock()
	taps := append([]*script.Tap(nil), t.taps...)
	t.mu.Unlock()

	for _, tap := range taps {
		tap.Feed(data)
	}
}

func (t *streamTab) runScript(ctx context.Context, name string) {
	source, err := os.ReadFile(filepath.Join(scriptsDir, filepath.Base(name)))
	if err != nil {
		t.print("\r\n\033[31mScript: " + err.Error() + "\033[0m\r\n")

		return
	}

	tap := t.addTap()
	defer t.dropTap(tap)

	host := script.Host{
		Name: t.title, Tap: tap, Unsafe: settings.ScriptsUnsafe,
		Write: func(data []byte) error {
			if !t.connected.Load() {
				return errors.New("the session is not connected")
			}

			t.send(func(s stream) { s.Write(data) })

			return nil
		},
		Secret: func(text string) (string, error) {
			if t.fill == nil {
				return text, nil
			}

			return t.fill(text)
		},
		Log:    func(text string) { t.print("\r\n\033[2m" + name + ": " + crlf(text) + "\033[0m\r\n") },
		Notify: func(text string) { onMain(func() { iup.Message(strings.TrimSuffix(name, ".lua"), text) }) },
		Close:  t.cancel,
	}

	if t.node != nil {
		resolved := t.node.Resolve()
		host.Name, host.Address, host.User = t.node.Name, resolved.Host, loginUser(t.node)
	}

	if err := script.Run(ctx, name, string(source), host); err != nil && !errors.Is(err, context.Canceled) {
		t.print("\r\n\033[31m" + crlf(err.Error()) + "\033[0m\r\n")
	}
}
