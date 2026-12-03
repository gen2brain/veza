// Package script runs Lua scripts that drive a session.
package script

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const (
	tapLimit       = 4 << 20
	defaultTimeout = 30 * time.Second
)

// ErrTimeout is returned by Tap.Expect when nothing matched in time.
var ErrTimeout = errors.New("script: timeout")

// Tap collects the output of a session for a script to wait on.
type Tap struct {
	mu      sync.Mutex
	buf     []byte
	changed chan struct{}
}

// NewTap returns an empty tap.
func NewTap() *Tap {
	return &Tap{changed: make(chan struct{})}
}

// Feed adds output of the session.
func (t *Tap) Feed(data []byte) {
	t.mu.Lock()
	t.buf = append(t.buf, data...)

	if len(t.buf) > tapLimit {
		t.buf = t.buf[len(t.buf)-tapLimit:]
	}

	close(t.changed)
	t.changed = make(chan struct{})
	t.mu.Unlock()
}

// Expect waits until one of the patterns matches the collected output and returns its position in the list, the matched text and the text before it; the output up to the end of the match is consumed.
func (t *Tap) Expect(ctx context.Context, patterns []*regexp.Regexp, timeout time.Duration) (int, string, string, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		t.mu.Lock()

		best, start, end := -1, 0, 0

		for i, p := range patterns {
			if loc := p.FindIndex(t.buf); loc != nil && (best < 0 || loc[0] < start) {
				best, start, end = i, loc[0], loc[1]
			}
		}

		if best >= 0 {
			before, matched := string(t.buf[:start]), string(t.buf[start:end])
			t.buf = append([]byte(nil), t.buf[end:]...)
			t.mu.Unlock()

			return best, matched, before, nil
		}

		changed := t.changed
		t.mu.Unlock()

		select {
		case <-changed:
		case <-timer.C:
			return -1, "", "", ErrTimeout
		case <-ctx.Done():
			return -1, "", "", ctx.Err()
		}
	}
}

// Host is what a script can reach.
type Host struct {
	// Name, Address and User describe the session.
	Name, Address, User string
	// Write sends bytes to the session.
	Write func(data []byte) error
	// Tap receives the output of the session.
	Tap *Tap
	// Secret replaces variables such as <PASS> in text.
	Secret func(text string) (string, error)
	// Log shows a line to the user; Notify shows a message that asks for attention.
	Log    func(text string)
	Notify func(text string)
	// Close ends the session.
	Close func()
	// Unsafe also gives the script the io and os libraries.
	Unsafe bool
}

func open(L *lua.LState, name string, f lua.LGFunction) {
	L.Push(L.NewFunction(f))
	L.Push(lua.LString(name))
	L.Call(1, 0)
}

func patterns(L *lua.LState, v lua.LValue) []*regexp.Regexp {
	var texts []string

	switch v := v.(type) {
	case lua.LString:
		texts = []string{string(v)}
	case *lua.LTable:
		v.ForEach(func(_, item lua.LValue) { texts = append(texts, item.String()) })
	default:
		L.RaiseError("a pattern or a list of patterns is expected")
	}

	out := make([]*regexp.Regexp, 0, len(texts))

	for _, text := range texts {
		re, err := regexp.Compile(text)
		if err != nil {
			L.RaiseError("bad pattern %q: %v", text, err)
		}

		out = append(out, re)
	}

	if len(out) == 0 {
		L.RaiseError("no pattern given")
	}

	return out
}

func seconds(L *lua.LState, at int) time.Duration {
	if n, ok := L.Get(at).(lua.LNumber); ok && n > 0 {
		return time.Duration(float64(n) * float64(time.Second))
	}

	return defaultTimeout
}

// Run runs the Lua source for the host until it ends, fails or ctx is done.
func Run(ctx context.Context, name, source string, h Host) error {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer L.Close()

	L.SetContext(ctx)

	open(L, lua.BaseLibName, lua.OpenBase)
	open(L, lua.TabLibName, lua.OpenTable)
	open(L, lua.StringLibName, lua.OpenString)
	open(L, lua.MathLibName, lua.OpenMath)

	if h.Unsafe {
		open(L, lua.LoadLibName, lua.OpenPackage)
		open(L, lua.IoLibName, lua.OpenIo)
		open(L, lua.OsLibName, lua.OpenOs)
	} else {
		for _, global := range []string{"dofile", "loadfile", "require", "module"} {
			L.SetGlobal(global, lua.LNil)
		}
	}

	write := func(text string) {
		if err := h.Write([]byte(text)); err != nil {
			L.RaiseError("%v", err)
		}
	}

	session := L.NewTable()
	session.RawSetString("name", lua.LString(h.Name))
	session.RawSetString("host", lua.LString(h.Address))
	session.RawSetString("user", lua.LString(h.User))

	method := func(key string, f func(L *lua.LState) int) {
		session.RawSetString(key, L.NewFunction(f))
	}

	method("send", func(L *lua.LState) int {
		write(L.CheckString(2) + "\r")

		return 0
	})
	method("write", func(L *lua.LState) int {
		write(L.CheckString(2))

		return 0
	})
	method("expect", func(L *lua.LState) int {
		i, matched, before, err := h.Tap.Expect(ctx, patterns(L, L.Get(2)), seconds(L, 3))
		if errors.Is(err, ErrTimeout) {
			L.Push(lua.LNil)
			L.Push(lua.LString("timeout"))

			return 2
		}

		if err != nil {
			L.RaiseError("%v", err)
		}

		L.Push(lua.LNumber(i + 1))
		L.Push(lua.LString(matched))
		L.Push(lua.LString(before))

		return 3
	})
	method("read_until", func(L *lua.LState) int {
		_, _, before, err := h.Tap.Expect(ctx, patterns(L, L.Get(2)), seconds(L, 3))
		if errors.Is(err, ErrTimeout) {
			L.Push(lua.LNil)
			L.Push(lua.LString("timeout"))

			return 2
		}

		if err != nil {
			L.RaiseError("%v", err)
		}

		L.Push(lua.LString(strings.ReplaceAll(before, "\r\n", "\n")))

		return 1
	})
	method("close", func(L *lua.LState) int {
		if h.Close != nil {
			h.Close()
		}

		return 0
	})

	L.SetGlobal("session", session)

	L.SetGlobal("sleep", L.NewFunction(func(L *lua.LState) int {
		select {
		case <-time.After(time.Duration(float64(L.CheckNumber(1)) * float64(time.Second))):
		case <-ctx.Done():
			L.RaiseError("%v", ctx.Err())
		}

		return 0
	}))
	L.SetGlobal("secret", L.NewFunction(func(L *lua.LState) int {
		text := L.CheckString(1)

		if h.Secret != nil {
			value, err := h.Secret(text)
			if err != nil {
				L.RaiseError("%v", err)
			}

			text = value
		}

		L.Push(lua.LString(text))

		return 1
	}))

	say := func(f func(string)) lua.LGFunction {
		return func(L *lua.LState) int {
			parts := make([]string, 0, L.GetTop())
			for i := 1; i <= L.GetTop(); i++ {
				parts = append(parts, L.Get(i).String())
			}

			if f != nil {
				f(strings.Join(parts, " "))
			}

			return 0
		}
	}

	veza := L.NewTable()
	veza.RawSetString("log", L.NewFunction(say(h.Log)))
	veza.RawSetString("notify", L.NewFunction(say(h.Notify)))
	L.SetGlobal("veza", veza)
	L.SetGlobal("print", L.NewFunction(say(h.Log)))

	f, err := L.Load(strings.NewReader(source), name)
	if err != nil {
		return fmt.Errorf("script: %w", err)
	}

	L.Push(f)

	if err := L.PCall(0, 0, nil); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		return fmt.Errorf("script: %w", err)
	}

	return nil
}
