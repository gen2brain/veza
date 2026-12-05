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

// ErrEnded is returned by Tap.Expect after Close.
var ErrEnded = errors.New("script: the session has ended")

const (
	ground = iota
	escape
	control
	text
	textEscape
)

// Tap collects the output of a session, as plain text without escape sequences, for a script to wait on.
type Tap struct {
	mu      sync.Mutex
	buf     []byte
	state   int
	ended   bool
	changed chan struct{}
}

// NewTap returns an empty tap.
func NewTap() *Tap {
	return &Tap{changed: make(chan struct{})}
}

// Feed adds output of the session.
func (t *Tap) Feed(data []byte) {
	t.mu.Lock()

	if t.ended {
		t.mu.Unlock()

		return
	}

	for _, c := range data {
		switch t.state {
		case ground:
			switch {
			case c == 0x1B:
				t.state = escape
			case c == '\n' || c == '\t' || c >= 0x20 && c != 0x7F:
				t.buf = append(t.buf, c)
			}
		case escape:
			switch c {
			case '[':
				t.state = control
			case ']', 'P', '_', '^', 'X':
				t.state = text
			case 0x1B:
			default:
				if c < 0x20 || c > 0x2F {
					t.state = ground
				}
			}
		case control:
			if c >= 0x40 && c <= 0x7E {
				t.state = ground
			}
		case text:
			switch c {
			case 0x07:
				t.state = ground
			case 0x1B:
				t.state = textEscape
			}
		case textEscape:
			if c == '\\' {
				t.state = ground
			} else if c != 0x1B {
				t.state = text
			}
		}
	}

	if len(t.buf) > tapLimit {
		t.buf = t.buf[len(t.buf)-tapLimit:]
	}

	close(t.changed)
	t.changed = make(chan struct{})
	t.mu.Unlock()
}

// Close makes every Expect that finds no match fail with ErrEnded.
func (t *Tap) Close() {
	t.mu.Lock()

	if !t.ended {
		t.ended = true
		close(t.changed)
		t.changed = make(chan struct{})
	}

	t.mu.Unlock()
}

// Expect waits for one of the patterns and returns its index, the match and the text before it.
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

		if t.ended {
			t.mu.Unlock()

			return -1, "", "", ErrEnded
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

// Session is one session a script talks to.
type Session struct {
	// Name, Address and User describe the session.
	Name, Address, User string
	// Write sends bytes to the session.
	Write func(data []byte) error
	// Tap receives the output of the session.
	Tap *Tap
	// Secret replaces variables such as <PASS> in text.
	Secret func(text string) (string, error)
	// Log shows a line to the user in the session, for hooks and menu actions.
	Log func(text string)
	// Close ends the session.
	Close func()
	// Reconnect connects an ended session again.
	Reconnect func()
	// Kind is "terminal" for text sessions and "desktop" for RDP and VNC.
	Kind string
	// Focus shows the tab of the session.
	Focus func()
}

// Connection is a stored connection a script can open.
type Connection struct {
	Name, Path, Address, User, Protocol string
}

// Host is what a script can reach.
type Host struct {
	// Session is the session the script was started for, if any.
	Session *Session
	// Target is the path of the group or connection the script was started on, if any.
	Target string
	// Connections lists the connections below a group path; an empty path means all of them.
	Connections func(group string) ([]Connection, error)
	// Open connects a stored connection, with or without a tab, and waits until it is connected.
	Open func(ctx context.Context, path string, background bool) (*Session, error)
	// Save stores text under a file name and returns the full path.
	Save func(name, text string) (string, error)
	// Log shows a line to the user.
	Log func(text string)
	// Notify shows a desktop notification and returns the position of the chosen action, from 1, or 0.
	Notify func(ctx context.Context, title, body string, actions []string) int
	// Unsafe also gives the script the io and os libraries.
	Unsafe bool
	// Sessions lists the open sessions in the order of their tabs.
	Sessions func(ctx context.Context) []*Session
	// Ask shows a question and returns the answer, false when it was canceled.
	Ask func(ctx context.Context, title, label string, secret bool) (string, bool)
	// Choose shows a list and returns the position of the chosen item, from 1, or 0.
	Choose func(ctx context.Context, title string, items []string) int
	// Clipboard returns the text of the clipboard; SetClipboard replaces it.
	Clipboard    func() string
	SetClipboard func(text string)
	// Variable returns a global variable, <GV:name>; SetVariable changes and stores it.
	Variable    func(name string) (string, bool)
	SetVariable func(name, value string) error
}

// Change holds what a before_connect hook changed: the host, port and user of this connection only.
type Change struct {
	Host, User string
	Port       int
}

type hook struct {
	event   string
	pattern *regexp.Regexp
	f       *lua.LFunction
}

type menuAction struct {
	title string
	f     *lua.LFunction
}

// Engine keeps a startup script alive for its hooks and menu actions.
type Engine struct {
	state   *lua.LState
	ctx     context.Context
	host    Host
	hooks   []hook
	actions []menuAction
	calls   chan func()
	current *Session

	listMu  sync.Mutex
	mu      sync.RWMutex
	stopped bool
}

func (e *Engine) lists() ([]hook, []menuAction) {
	e.listMu.Lock()
	defer e.listMu.Unlock()

	return e.hooks, e.actions
}

func (e *Engine) enqueue(f func()) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if e.stopped {
		return false
	}

	select {
	case e.calls <- f:
		return true
	default:
		return false
	}
}

func (e *Engine) enqueueWait(f func()) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if e.stopped {
		return false
	}

	select {
	case e.calls <- f:
		return true
	case <-e.ctx.Done():
		return false
	}
}

func open(L *lua.LState, name string, f lua.LGFunction) {
	L.Push(L.NewFunction(f))
	L.Push(lua.LString(name))
	L.Call(1, 0)
}

func compile(L *lua.LState, text string) *regexp.Regexp {
	re, err := regexp.Compile(text)
	if err != nil {
		L.RaiseError("bad pattern %q: %v", text, err)
	}

	return re
}

func patterns(L *lua.LState, v lua.LValue) []*regexp.Regexp {
	var out []*regexp.Regexp

	switch v := v.(type) {
	case lua.LString:
		out = append(out, compile(L, string(v)))
	case *lua.LTable:
		v.ForEach(func(_, item lua.LValue) { out = append(out, compile(L, item.String())) })
	default:
		L.RaiseError("a pattern or a list of patterns is expected")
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

func failure(L *lua.LState, err error) int {
	L.Push(lua.LNil)

	switch {
	case errors.Is(err, ErrTimeout):
		L.Push(lua.LString("timeout"))
	case errors.Is(err, ErrEnded):
		L.Push(lua.LString("ended"))
	default:
		L.RaiseError("%v", err)
	}

	return 2
}

func sessionTable(ctx context.Context, L *lua.LState, s *Session) *lua.LTable {
	t := L.NewTable()
	t.RawSetString("name", lua.LString(s.Name))
	t.RawSetString("host", lua.LString(s.Address))
	t.RawSetString("user", lua.LString(s.User))

	kind := s.Kind
	if kind == "" {
		kind = "terminal"
	}

	t.RawSetString("kind", lua.LString(kind))

	write := func(L *lua.LState, text string) {
		if err := s.Write([]byte(text)); err != nil {
			L.RaiseError("%v", err)
		}
	}

	method := func(key string, f func(L *lua.LState) int) {
		t.RawSetString(key, L.NewFunction(f))
	}

	method("send", func(L *lua.LState) int {
		write(L, L.CheckString(2)+"\r")

		return 0
	})
	method("write", func(L *lua.LState) int {
		write(L, L.CheckString(2))

		return 0
	})
	tap := func(L *lua.LState) *Tap {
		if s.Tap == nil {
			L.RaiseError("the session has no text output")
		}

		return s.Tap
	}

	method("expect", func(L *lua.LState) int {
		i, matched, before, err := tap(L).Expect(ctx, patterns(L, L.Get(2)), seconds(L, 3))
		if err != nil {
			return failure(L, err)
		}

		L.Push(lua.LNumber(i + 1))
		L.Push(lua.LString(matched))
		L.Push(lua.LString(before))

		return 3
	})
	method("read_until", func(L *lua.LState) int {
		_, _, before, err := tap(L).Expect(ctx, patterns(L, L.Get(2)), seconds(L, 3))
		if err != nil {
			return failure(L, err)
		}

		L.Push(lua.LString(before))

		return 1
	})
	method("secret", func(L *lua.LState) int {
		text := L.CheckString(2)

		if s.Secret != nil {
			value, err := s.Secret(text)
			if err != nil {
				L.RaiseError("%v", err)
			}

			text = value
		}

		L.Push(lua.LString(text))

		return 1
	})
	method("close", func(L *lua.LState) int {
		if s.Close != nil {
			s.Close()
		}

		return 0
	})
	method("reconnect", func(L *lua.LState) int {
		if s.Reconnect != nil {
			s.Reconnect()
		}

		return 0
	})
	method("focus", func(L *lua.LState) int {
		if s.Focus != nil {
			s.Focus()
		}

		return 0
	})

	return t
}

func connectionTable(ctx context.Context, L *lua.LState, h Host, c Connection) *lua.LTable {
	t := L.NewTable()
	t.RawSetString("name", lua.LString(c.Name))
	t.RawSetString("path", lua.LString(c.Path))
	t.RawSetString("host", lua.LString(c.Address))
	t.RawSetString("user", lua.LString(c.User))
	t.RawSetString("protocol", lua.LString(c.Protocol))
	t.RawSetString("open", L.NewFunction(func(L *lua.LState) int {
		background := false
		if options, ok := L.Get(2).(*lua.LTable); ok {
			background = lua.LVAsBool(options.RawGetString("background"))
		}

		if h.Open == nil {
			L.RaiseError("connections cannot be opened here")
		}

		s, err := h.Open(ctx, c.Path, background)
		if err != nil {
			if ctx.Err() != nil {
				L.RaiseError("%v", ctx.Err())
			}

			L.Push(lua.LNil)
			L.Push(lua.LString(err.Error()))

			return 2
		}

		L.Push(sessionTable(ctx, L, s))

		return 1
	}))

	return t
}

func connections(L *lua.LState, h Host, group string) []Connection {
	if h.Connections == nil {
		L.RaiseError("connections cannot be listed here")
	}

	list, err := h.Connections(group)
	if err != nil {
		L.RaiseError("%v", err)
	}

	return list
}

func setup(ctx context.Context, h Host, e *Engine) *lua.LState {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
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

	if h.Session != nil {
		L.SetGlobal("session", sessionTable(ctx, L, h.Session))
	}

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

		if h.Session != nil && h.Session.Secret != nil {
			value, err := h.Session.Secret(text)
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

	log := func(text string) {
		if e != nil && e.current != nil && e.current.Log != nil {
			e.current.Log(text)
		} else if h.Log != nil {
			h.Log(text)
		}
	}

	veza := L.NewTable()
	veza.RawSetString("log", L.NewFunction(say(log)))
	veza.RawSetString("notify", L.NewFunction(func(L *lua.LState) int {
		if h.Notify == nil {
			return 0
		}

		options, ok := L.Get(1).(*lua.LTable)
		if !ok {
			return say(func(text string) { h.Notify(ctx, "", text, nil) })(L)
		}

		var actions []string

		if list, ok := options.RawGetString("actions").(*lua.LTable); ok {
			list.ForEach(func(_, item lua.LValue) { actions = append(actions, item.String()) })
		}

		chosen := h.Notify(ctx, lua.LVAsString(options.RawGetString("title")), lua.LVAsString(options.RawGetString("body")), actions)
		if chosen == 0 {
			L.Push(lua.LNil)
		} else {
			L.Push(lua.LNumber(chosen))
		}

		return 1
	}))

	if h.Target != "" {
		veza.RawSetString("target", lua.LString(h.Target))
	}

	veza.RawSetString("group", L.NewFunction(func(L *lua.LState) int {
		path := L.OptString(1, "")
		connections(L, h, path)

		group := L.NewTable()
		group.RawSetString("path", lua.LString(path))
		group.RawSetString("connections", L.NewFunction(func(L *lua.LState) int {
			list := L.NewTable()
			for _, c := range connections(L, h, path) {
				list.Append(connectionTable(ctx, L, h, c))
			}

			L.Push(list)

			return 1
		}))
		L.Push(group)

		return 1
	}))
	veza.RawSetString("connection", L.NewFunction(func(L *lua.LState) int {
		path := L.CheckString(1)

		for _, c := range connections(L, h, "") {
			if c.Path == path {
				L.Push(connectionTable(ctx, L, h, c))

				return 1
			}
		}

		L.RaiseError("there is no connection %q", path)

		return 0
	}))
	veza.RawSetString("save", L.NewFunction(func(L *lua.LState) int {
		text, name := L.CheckString(1), L.CheckString(2)

		if h.Save == nil {
			L.RaiseError("nothing can be saved here")
		}

		path, err := h.Save(name, text)
		if err != nil {
			L.RaiseError("%v", err)
		}

		L.Push(lua.LString(path))

		return 1
	}))
	veza.RawSetString("on", L.NewFunction(func(L *lua.LState) int {
		if e == nil {
			L.RaiseError("veza.on belongs in init.lua")
		}

		var h hook

		switch event := L.CheckString(1); event {
		case "output":
			h = hook{event, compile(L, L.CheckString(2)), L.CheckFunction(3)}
		case "connect", "disconnect", "before_connect":
			h = hook{event, nil, L.CheckFunction(2)}
		default:
			L.RaiseError("unknown event %q", event)
		}

		e.listMu.Lock()
		e.hooks = append(e.hooks[:len(e.hooks):len(e.hooks)], h)
		e.listMu.Unlock()

		return 0
	}))
	veza.RawSetString("action", L.NewFunction(func(L *lua.LState) int {
		if e == nil {
			L.RaiseError("veza.action belongs in init.lua")
		}

		a := menuAction{L.CheckString(1), L.CheckFunction(2)}

		e.listMu.Lock()
		e.actions = append(e.actions[:len(e.actions):len(e.actions)], a)
		e.listMu.Unlock()

		return 0
	}))

	veza.RawSetString("every", L.NewFunction(func(L *lua.LState) int {
		if e == nil {
			L.RaiseError("veza.every belongs in init.lua")
		}

		every := seconds(L, 1)
		if every < 100*time.Millisecond {
			L.RaiseError("veza.every needs at least 0.1 seconds")
		}

		L.Push(e.repeat(every, L.CheckFunction(2)))

		return 1
	}))
	veza.RawSetString("sessions", L.NewFunction(func(L *lua.LState) int {
		list := L.NewTable()

		if h.Sessions != nil {
			for _, s := range h.Sessions(ctx) {
				list.Append(sessionTable(ctx, L, s))
			}
		}

		L.Push(list)

		return 1
	}))
	veza.RawSetString("ask", L.NewFunction(func(L *lua.LState) int {
		if h.Ask == nil {
			L.RaiseError("nothing can be asked here")
		}

		answer, ok := h.Ask(ctx, L.CheckString(1), L.OptString(2, ""), L.ToBool(3))
		if !ok {
			L.Push(lua.LNil)
		} else {
			L.Push(lua.LString(answer))
		}

		return 1
	}))
	veza.RawSetString("choose", L.NewFunction(func(L *lua.LState) int {
		if h.Choose == nil {
			L.RaiseError("nothing can be chosen here")
		}

		var items []string

		L.CheckTable(2).ForEach(func(_, item lua.LValue) { items = append(items, item.String()) })

		if len(items) == 0 {
			L.RaiseError("veza.choose needs a list of items")
		}

		if chosen := h.Choose(ctx, L.CheckString(1), items); chosen >= 1 && chosen <= len(items) {
			L.Push(lua.LNumber(chosen))
			L.Push(lua.LString(items[chosen-1]))

			return 2
		}

		L.Push(lua.LNil)

		return 1
	}))
	veza.RawSetString("clipboard", L.NewFunction(func(L *lua.LState) int {
		if L.GetTop() >= 1 {
			if h.SetClipboard == nil {
				L.RaiseError("the clipboard cannot be changed here")
			}

			h.SetClipboard(L.CheckString(1))

			return 0
		}

		if h.Clipboard == nil {
			L.RaiseError("the clipboard cannot be read here")
		}

		L.Push(lua.LString(h.Clipboard()))

		return 1
	}))
	veza.RawSetString("var", L.NewFunction(func(L *lua.LState) int {
		name := L.CheckString(1)

		if L.GetTop() >= 2 {
			if h.SetVariable == nil {
				L.RaiseError("variables cannot be changed here")
			}

			if err := h.SetVariable(name, L.CheckString(2)); err != nil {
				L.RaiseError("%v", err)
			}

			return 0
		}

		if h.Variable == nil {
			L.RaiseError("variables cannot be read here")
		}

		if value, ok := h.Variable(name); ok {
			L.Push(lua.LString(value))
		} else {
			L.Push(lua.LNil)
		}

		return 1
	}))

	L.SetGlobal("veza", veza)
	L.SetGlobal("print", L.NewFunction(say(log)))

	return L
}

func load(ctx context.Context, L *lua.LState, name, source string) error {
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

// Run runs the Lua source for the host until it ends, fails or ctx is done.
func Run(ctx context.Context, name, source string, h Host) error {
	L := setup(ctx, h, nil)
	defer L.Close()

	return load(ctx, L, name, source)
}

// Start runs a startup script and keeps its hooks and menu actions until ctx is done.
func Start(ctx context.Context, name, source string, h Host) (*Engine, error) {
	e := &Engine{ctx: ctx, host: h, calls: make(chan func(), 64)}
	e.state = setup(ctx, h, e)

	if err := load(ctx, e.state, name, source); err != nil {
		e.state.Close()

		return nil, err
	}

	go func() {
		defer e.state.Close()

		for {
			select {
			case f := <-e.calls:
				f()
			case <-ctx.Done():
				e.mu.Lock()
				e.stopped = true
				e.mu.Unlock()

				for {
					select {
					case f := <-e.calls:
						f()
					default:
						return
					}
				}
			}
		}
	}()

	return e, nil
}

// Actions returns the titles of the menu actions.
func (e *Engine) Actions() []string {
	_, actions := e.lists()

	titles := make([]string, len(actions))
	for i, a := range actions {
		titles[i] = a.title
	}

	return titles
}

// Outputs returns the patterns of the output hooks.
func (e *Engine) Outputs() []*regexp.Regexp {
	var out []*regexp.Regexp

	hooks, _ := e.lists()

	for _, h := range hooks {
		if h.event == "output" {
			out = append(out, h.pattern)
		}
	}

	return out
}

// Has reports whether a hook exists for the event.
func (e *Engine) Has(event string) bool {
	hooks, _ := e.lists()

	for _, h := range hooks {
		if h.event == event {
			return true
		}
	}

	return false
}

func (e *Engine) call(f *lua.LFunction, s *Session, done func(), args ...lua.LValue) {
	queued := func() {
		if done != nil {
			defer done()
		}

		if e.ctx.Err() != nil {
			return
		}

		values := append([]lua.LValue{sessionTable(e.ctx, e.state, s)}, args...)

		e.current = s
		err := e.state.CallByParam(lua.P{Fn: f, NRet: 0, Protect: true}, values...)
		e.current = nil

		if err != nil && e.ctx.Err() == nil && e.host.Log != nil {
			e.host.Log(err.Error())
		}
	}

	if !e.enqueue(queued) && done != nil {
		done()
	}
}

// Fire calls the hooks of the "connect" or "disconnect" event with the session; done runs after the last one.
func (e *Engine) Fire(event string, s *Session, done func()) {
	var last *lua.LFunction

	hooks, _ := e.lists()

	for _, h := range hooks {
		if h.event != event {
			continue
		}

		if last != nil {
			e.call(last, s, nil)
		}

		last = h.f
	}

	if last != nil {
		e.call(last, s, done)
	} else if done != nil {
		done()
	}
}

// Match calls the output hook at the position of Outputs with the session and the matched text.
func (e *Engine) Match(i int, s *Session, matched string, done func()) {
	hooks, _ := e.lists()

	for _, h := range hooks {
		if h.event != "output" {
			continue
		}

		if i == 0 {
			e.call(h.f, s, done, lua.LString(matched))

			return
		}

		i--
	}

	if done != nil {
		done()
	}
}

func (e *Engine) repeat(every time.Duration, f *lua.LFunction) *lua.LTable {
	ctx, stop := context.WithCancel(e.ctx)

	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				e.enqueue(func() {
					if ctx.Err() != nil {
						return
					}

					if err := e.state.CallByParam(lua.P{Fn: f, NRet: 0, Protect: true}); err != nil && e.ctx.Err() == nil && e.host.Log != nil {
						e.host.Log(err.Error())
					}
				})
			case <-ctx.Done():
				return
			}
		}
	}()

	t := e.state.NewTable()
	t.RawSetString("stop", e.state.NewFunction(func(*lua.LState) int {
		stop()

		return 0
	}))

	return t
}

// BeforeConnect calls the before_connect hooks with c and passes their verdict and changes to done.
func (e *Engine) BeforeConnect(c Connection, done func(ok bool, reason string, change Change)) {
	var fns []*lua.LFunction

	hooks, _ := e.lists()

	for _, h := range hooks {
		if h.event == "before_connect" {
			fns = append(fns, h.f)
		}
	}

	if len(fns) == 0 {
		done(true, "", Change{})

		return
	}

	queued := func() {
		var change Change

		if e.ctx.Err() != nil {
			done(true, "", change)

			return
		}

		for _, f := range fns {
			L := e.state
			table := connectionTable(e.ctx, L, e.host, c)

			if err := L.CallByParam(lua.P{Fn: f, NRet: 2, Protect: true}, table); err != nil {
				if e.ctx.Err() != nil {
					done(true, "", change)

					return
				}

				reason := err.Error()
				if failed, ok := errors.AsType[*lua.ApiError](err); ok {
					reason = failed.Object.String()
				}

				done(false, reason, Change{})

				return
			}

			verdict, reason := L.Get(-2), L.Get(-1)
			L.Pop(2)

			switch v := verdict.(type) {
			case lua.LBool:
				if !bool(v) {
					text := ""
					if reason != lua.LNil {
						text = reason.String()
					}

					done(false, text, Change{})

					return
				}
			case *lua.LTable:
				if host, ok := v.RawGetString("host").(lua.LString); ok {
					change.Host, c.Address = string(host), string(host)
				}

				if user, ok := v.RawGetString("user").(lua.LString); ok {
					change.User, c.User = string(user), string(user)
				}

				if port, ok := v.RawGetString("port").(lua.LNumber); ok && port > 0 && port < 65536 {
					change.Port = int(port)
				}
			}
		}

		done(true, "", change)
	}

	go func() {
		if !e.enqueueWait(queued) {
			done(true, "", Change{})
		}
	}()
}

// Act calls the menu action at the position of Actions with the session.
func (e *Engine) Act(i int, s *Session, done func()) {
	_, actions := e.lists()

	if i < 0 || i >= len(actions) {
		if done != nil {
			done()
		}

		return
	}

	e.call(actions[i].f, s, done)
}
