package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/script"
	"github.com/gen2brain/veza/internal/store"
)

const startupScript = "init.lua"

var scriptsDir, savedDir string

func scripts() []string {
	list, _ := filepath.Glob(filepath.Join(scriptsDir, "*.lua"))
	sort.Strings(list)

	names := make([]string, 0, len(list))

	for _, file := range list {
		if name := filepath.Base(file); name != startupScript {
			names = append(names, name)
		}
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

func (t *streamTab) scriptSession(tap *script.Tap) (*script.Session, func()) {
	if tap == nil {
		tap = t.addTap()
	}

	s := &script.Session{
		Name: t.title, Tap: tap,
		Write: func(data []byte) error {
			if !t.connected.Load() {
				return errors.New("the session is not connected")
			}

			return t.sendWait(t.ctx, func(s stream) { s.Write(data) })
		},
		Secret: func(text string) (string, error) {
			if t.fill == nil {
				return text, nil
			}

			return t.fill(text)
		},
		Log: func(text string) { t.print("\r\n\033[2m" + crlf(text) + "\033[0m\r\n") },
		Close: func() {
			onMain(func() {
				if position(t.session) >= 0 {
					closeSession(t.session)
				} else {
					t.stop()
				}
			})
		},
		Reconnect: t.again,
	}

	if t.node != nil {
		resolved := t.node.Resolve()
		s.Name, s.Address, s.User = t.node.Name, resolved.Host, loginUser(t.node)
	}

	return s, func() { t.dropTap(tap) }
}

func nodePath(n *store.Node) string {
	return strings.Join(n.Path(), "/")
}

func nodeAt(path string, kind store.Kind) *store.Node {
	var found *store.Node

	connections.Root.Walk(func(n *store.Node) {
		if found == nil && n.Kind == kind && nodePath(n) == path {
			found = n
		}
	})

	return found
}

func scriptSessions(ctx context.Context) []*script.Session {
	return askMain(func() []*script.Session {
		var list []*script.Session

		for _, s := range sessions {
			if s.scripted == nil {
				continue
			}

			one := s.scripted(ctx)
			one.Focus = func() { onMain(func() { showTab(position(s)) }) }
			list = append(list, one)
		}

		return list
	})
}

func scriptChoose(_ context.Context, title string, items []string) int {
	return askMain(func() int {
		return iup.ListDialog(1, title, items, 1, 50, min(len(items), 12), nil) + 1
	})
}

func setVariable(name, value string) error {
	if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "<>: ") {
		return fmt.Errorf("%q is not a variable name", name)
	}

	return askMain(func() error {
		next := make(map[string]string, len(settings.Variables)+1)
		maps.Copy(next, settings.Variables)

		next[name] = value
		settings.Variables = next

		return settings.Save(settingsPath())
	})
}

func scriptHost(name string, log func(text string)) script.Host {
	return script.Host{
		Unsafe:   settings.ScriptsUnsafe,
		Log:      log,
		Sessions: scriptSessions,
		Ask: func(_ context.Context, title, label string, secret bool) (string, bool) {
			return askMain(func() answer {
				v, ok := askText(title, label, secret)

				return answer{v, ok}
			}).unpack()
		},
		Choose: scriptChoose,
		Clipboard: func() string {
			return askMain(func() string {
				clipboard := iup.Clipboard()
				defer iup.Destroy(clipboard)

				return iup.GetAttribute(clipboard, "TEXT")
			})
		},
		SetClipboard: func(text string) {
			onMain(func() {
				clipboard := iup.Clipboard()
				clipboard.SetAttribute("TEXT", text)
				iup.Destroy(clipboard)
			})
		},
		Variable: func(name string) (string, bool) {
			type found struct {
				value string
				ok    bool
			}

			v := askMain(func() found {
				value, ok := settings.Variables[name]

				return found{value, ok}
			})

			return v.value, v.ok
		},
		SetVariable: setVariable,
		Notify: func(ctx context.Context, title, body string, actions []string) int {
			if title == "" {
				title = strings.TrimSuffix(name, ".lua")
			}

			return scriptNotify(ctx, title, body, actions)
		},
		Connections: func(group string) ([]script.Connection, error) {
			return askMain(func() listed {
				top := connections.Root
				if group != "" {
					if top = nodeAt(group, store.Group); top == nil {
						return listed{nil, fmt.Errorf("there is no group %q", group)}
					}
				}

				var list []script.Connection

				top.Walk(func(n *store.Node) {
					if n.Kind == store.Connection {
						resolved := n.Resolve()
						list = append(list, script.Connection{Name: n.Name, Path: nodePath(n), Address: resolved.Host, User: loginUser(n), Protocol: resolved.Protocol})
					}
				})

				return listed{list, nil}
			}).unpack()
		},
		Open: func(ctx context.Context, path string, background bool) (*script.Session, error) {
			tap := script.NewTap()

			t := askMain(func() *streamTab {
				n := nodeAt(path, store.Connection)
				if n == nil {
					return nil
				}

				with := launch{background: background, tap: tap}

				switch n.Resolve().Protocol {
				case "ssh":
					return openSSH(n, with)
				case "telnet":
					return openTelnet(n, with)
				case "serial":
					return openSerial(n, with)
				}

				return nil
			})
			if t == nil {
				return nil, fmt.Errorf("%s was not opened; scripts drive SSH, Telnet and serial connections", path)
			}

			end := func() {
				if background {
					t.stop()
				} else {
					onMain(func() { closeSession(t.session) })
				}
			}

			select {
			case err := <-t.ready:
				if err != nil {
					end()

					return nil, err
				}
			case <-ctx.Done():
				end()

				return nil, ctx.Err()
			}

			s, release := t.scriptSession(tap)
			s.Close = end

			context.AfterFunc(ctx, func() {
				release()

				if background {
					t.stop()
				}
			})

			return s, nil
		},
		Save: func(name, text string) (string, error) {
			if err := os.MkdirAll(savedDir, 0o700); err != nil {
				return "", err
			}

			path := filepath.Join(savedDir, filepath.Base(name))

			return path, os.WriteFile(path, []byte(text), 0o600)
		},
	}
}

type listed struct {
	list []script.Connection
	err  error
}

func (l listed) unpack() ([]script.Connection, error) {
	return l.list, l.err
}

func (t *streamTab) runScript(ctx context.Context, name string) {
	source, err := os.ReadFile(filepath.Join(scriptsDir, filepath.Base(name)))
	if err != nil {
		t.print("\r\n\033[31mScript: " + err.Error() + "\033[0m\r\n")

		return
	}

	s, release := t.scriptSession(nil)
	defer release()

	host := scriptHost(name, func(text string) { t.print("\r\n\033[2m" + name + ": " + crlf(text) + "\033[0m\r\n") })
	host.Session = s

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	if err := script.Run(ctx, name, string(source), host); err != nil && !errors.Is(err, context.Canceled) {
		t.print("\r\n\033[31m" + crlf(err.Error()) + "\033[0m\r\n")
	}
}

func runOn(n *store.Node, name string) {
	source, err := os.ReadFile(filepath.Join(scriptsDir, filepath.Base(name)))
	if err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return
	}

	term := iup.Terminal().SetAttributes("EXPAND=YES, VISIBLECOLUMNS=20, VISIBLELINES=4")
	styleTerminal(term, nil)

	ctx, cancel := context.WithCancel(context.Background())
	s := &session{title: strings.TrimSuffix(name, ".lua"), view: term, icon: "prompt", close: cancel}
	s.since.Store(time.Now().Unix())
	s.facts = func() [][2]string { return [][2]string{{"Kind", "Script"}, {"Started on", nodePath(n)}} }

	addSession(s)

	say := func(text string) {
		onMain(func() {
			if position(s) >= 0 {
				term.SetAttribute("WRITE", text)
			}
		})
	}

	host := scriptHost(name, func(text string) { say(crlf(text) + "\r\n") })
	host.Target = nodePath(n)

	go func() {
		defer cancel()
		defer func() {
			s.since.Store(0)
			onMain(updateStatus)
		}()

		switch err := script.Run(ctx, name, string(source), host); {
		case errors.Is(err, context.Canceled):
		case err != nil:
			say("\033[31m" + crlf(err.Error()) + "\033[0m\r\n")
		default:
			say("\033[2mThe script has finished.\033[0m\r\n")
		}
	}()
}

var (
	engine     atomic.Pointer[script.Engine]
	stopEngine context.CancelFunc
)

func loadEngine() {
	if stopEngine != nil {
		stopEngine()
	}

	engine.Store(nil)
	stopEngine = nil

	source, err := os.ReadFile(filepath.Join(scriptsDir, startupScript))
	if err != nil {
		return
	}

	status := func(text string) {
		onMain(func() {
			say(startupScript + ": " + strings.ReplaceAll(text, "\n", " "))
		})
	}

	ctx, cancel := context.WithCancel(context.Background())

	e, err := script.Start(ctx, startupScript, string(source), scriptHost(startupScript, status))
	if err != nil {
		cancel()
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return
	}

	engine.Store(e)
	stopEngine = cancel
}

func (t *streamTab) fire(event string) {
	if e := engine.Load(); e != nil && e.Has(event) {
		s, release := t.scriptSession(nil)
		e.Fire(event, s, release)
	}
}

func (t *streamTab) hooks(ctx context.Context) {
	e := engine.Load()
	if e == nil {
		return
	}

	t.fire("connect")

	patterns := e.Outputs()
	if len(patterns) == 0 {
		return
	}

	tap := t.addTap()

	go func() {
		defer t.dropTap(tap)

		for {
			i, matched, _, err := tap.Expect(ctx, patterns, time.Hour)
			if errors.Is(err, script.ErrTimeout) {
				continue
			}

			if err != nil {
				return
			}

			s, release := t.scriptSession(nil)
			e.Match(i, s, matched, release)
		}
	}()
}

func (t *streamTab) runAction(i int) {
	if e := engine.Load(); e != nil {
		s, release := t.scriptSession(nil)
		e.Act(i, s, release)
	}
}
