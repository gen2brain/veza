package script

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTap(t *testing.T) {
	tap := NewTap()
	ctx := context.Background()
	any := []*regexp.Regexp{regexp.MustCompile(`login: $`), regexp.MustCompile(`[#>] $`)}

	go func() {
		time.Sleep(20 * time.Millisecond)
		tap.Feed([]byte("banner\r\nrouter"))
		tap.Feed([]byte("> more"))
	}()

	i, matched, before, err := tap.Expect(ctx, any, 100*time.Millisecond)
	if err == nil {
		t.Fatalf("matched %d %q %q although the prompt is not at the end", i, matched, before)
	}

	tap.Feed([]byte("\r\nrouter# "))

	i, matched, before, err = tap.Expect(ctx, any, time.Second)
	if err != nil || i != 1 || matched != "# " || !strings.HasSuffix(before, "router") {
		t.Fatalf("prompt: %d %q %q %v", i, matched, before, err)
	}

	if _, _, _, err := tap.Expect(ctx, any, 30*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Errorf("consumed output matched again: %v", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()

	if _, _, _, err := tap.Expect(canceled, any, time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}

	tap.Feed([]byte("\x1b]0;title\x07\x1b[01;32mrou\x1b"))
	tap.Feed([]byte("[0mter\x1b[?2004h\x1b]3008;start=1;cwd=/home\x1b"))
	tap.Feed([]byte("\\\x1b(B\x1b=> \x1bPq#0\x1b"))

	if _, matched, before, err := tap.Expect(ctx, any, time.Second); err != nil || before != "router" || matched != "> " {
		t.Errorf("escape sequences: %q %q %v", before, matched, err)
	}

	tap.Feed([]byte("\\\r\nnext\x00\x07# "))

	if _, _, before, err := tap.Expect(ctx, any, time.Second); err != nil || before != "\nnext" {
		t.Errorf("control characters: %q %v", before, err)
	}

	tap.Feed([]byte("left# "))
	tap.Close()
	tap.Feed([]byte("late# "))

	if _, _, before, err := tap.Expect(ctx, any, time.Second); err != nil || before != "left" {
		t.Errorf("output from before the end: %q %v", before, err)
	}

	if _, _, _, err := tap.Expect(ctx, any, time.Second); !errors.Is(err, ErrEnded) {
		t.Errorf("after the end: %v", err)
	}
}

type device struct {
	mu   sync.Mutex
	got  []string
	logs []string
	tap  *Tap
}

func (d *device) session() *Session {
	return &Session{
		Name: "core", Address: "10.0.0.2", User: "admin", Tap: d.tap,
		Write: func(data []byte) error {
			line := strings.TrimSuffix(string(data), "\r")

			d.mu.Lock()
			d.got = append(d.got, line)
			d.mu.Unlock()

			switch line {
			case "admin":
				d.tap.Feed([]byte("Password: "))
			case "s3cret":
				d.tap.Feed([]byte("\r\ncore> "))
			case "enable":
				d.tap.Feed([]byte("\r\ncore# "))
			case "show version":
				d.tap.Feed([]byte("show version\r\nuptime is 3 days\r\ncore# "))
			}

			return nil
		},
		Secret: func(text string) (string, error) { return strings.ReplaceAll(text, "<PASS>", "s3cret"), nil },
	}
}

func (d *device) host() Host {
	return Host{
		Session: d.session(),
		Log: func(text string) {
			d.mu.Lock()
			d.logs = append(d.logs, text)
			d.mu.Unlock()
		},
	}
}

func (d *device) logged() string {
	d.mu.Lock()
	defer d.mu.Unlock()

	return strings.Join(d.logs, "|")
}

func TestRun(t *testing.T) {
	d := &device{tap: NewTap()}
	d.tap.Feed([]byte("login: "))

	source := `
session:expect("login: $")
session:send(session.user)
session:expect("[Pp]assword: $")
session:send(secret("<PASS>"))
if session:expect({"> $", "# $"}, 5) == 1 then
  session:send("enable")
  session:expect("# $")
end
session:send("show version")
local text = session:read_until("core# $")
veza.log(session.name, string.match(text, "uptime is (%d+) days"))
local i, why = session:expect("never", 0.05)
print(i, why)
`

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := Run(ctx, "login.lua", source, d.host()); err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(d.got, "|"); got != "admin|s3cret|enable|show version" {
		t.Errorf("sent %q", got)
	}

	if len(d.logs) != 2 || d.logs[0] != "core 3" || d.logs[1] != "nil timeout" {
		t.Errorf("logged %q", d.logs)
	}
}

func TestSandbox(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	h := (&device{tap: NewTap()}).host()

	for _, source := range []string{`os.execute("true")`, `io.open("/etc/passwd")`, `dofile("/etc/passwd")`, `require("os")`, `this is not lua`, `session:expect("(")`} {
		if err := Run(ctx, "bad.lua", source, h); err == nil {
			t.Errorf("%q ran", source)
		}
	}

	h.Unsafe = true

	if err := Run(ctx, "ok.lua", `assert(os.time() > 0); assert(io.open("/nonexistent") == nil)`, h); err != nil {
		t.Errorf("with the libraries allowed: %v", err)
	}

	endless, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()

	if err := Run(endless, "loop.lua", `while true do end`, h); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("an endless script: %v", err)
	}
}

func TestGroup(t *testing.T) {
	d := &device{tap: NewTap()}
	saved := map[string]string{}
	opened := map[string]bool{}

	h := d.host()
	h.Session = nil
	h.Target = "Lab"
	h.Notify = func(_ context.Context, title, body string, actions []string) int {
		d.logs = append(d.logs, title+"/"+body+"/"+strings.Join(actions, ","))

		return len(actions)
	}
	h.Connections = func(group string) ([]Connection, error) {
		all := []Connection{{"core", "Lab/core", "10.0.0.2", "admin", "ssh"}, {"edge", "Lab/edge", "10.0.0.3", "admin", "ssh"}, {"web", "Web/web", "10.1.0.1", "root", "ssh"}}

		var out []Connection

		for _, c := range all {
			if group == "" || strings.HasPrefix(c.Path, group+"/") {
				out = append(out, c)
			}
		}

		if len(out) == 0 {
			return nil, errors.New("there is no group " + group)
		}

		return out, nil
	}
	h.Open = func(_ context.Context, path string, background bool) (*Session, error) {
		opened[path] = background

		if path == "Lab/edge" {
			return nil, errors.New("no route to host")
		}

		return d.session(), nil
	}
	h.Save = func(name, text string) (string, error) {
		saved[name] = text

		return "/out/" + name, nil
	}

	source := `
assert(session == nil)
for _, c in ipairs(veza.group(veza.target):connections()) do
  local s, why = c:open{ background = true }
  if s then
    s:send("show version")
    veza.log(c.name, veza.save(s:read_until("core# $"), c.name .. ".txt"))
    s:close()
  else
    veza.log(c.name, c.host, why)
  end
end
veza.log(#veza.group():connections(), veza.connection("Web/web").user)
veza.connection("Web/web"):open()
veza.notify("plain", 2)
veza.log(veza.notify{ title = "Tunnel", body = "lost", actions = {"Reconnect", "Ignore"} }, veza.notify{ body = "only text" })
`

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := Run(ctx, "group.lua", source, h); err != nil {
		t.Fatal(err)
	}

	if got := d.logged(); got != "core /out/core.txt|edge 10.0.0.3 no route to host|3 root|/plain 2/|Tunnel/lost/Reconnect,Ignore|/only text/|2 nil" {
		t.Errorf("logged %q", got)
	}

	if !strings.Contains(saved["core.txt"], "uptime is 3 days") {
		t.Errorf("saved %q", saved)
	}

	if !opened["Lab/core"] || !opened["Lab/edge"] || opened["Web/web"] {
		t.Errorf("background: %v", opened)
	}

	for _, source := range []string{`veza.group("Nowhere")`, `veza.connection("Lab/none")`, `veza.on("connect", function() end)`, `veza.action("x", function() end)`} {
		if err := Run(ctx, "bad.lua", source, h); err == nil {
			t.Errorf("%q ran", source)
		}
	}
}

func TestEngine(t *testing.T) {
	d := &device{tap: NewTap()}

	source := `
veza.on("connect", function(s) veza.log("up", s.name) end)
veza.on("connect", function(s) veza.log("second") end)
veza.on("disconnect", function(s) veza.log("down", s.name) end)
veza.on("output", "refused", function(s, match) veza.log("first", match) end)
veza.on("output", "link (\\w+)", function(s, match) s:send("enable"); veza.log("link", match) end)
veza.action("Version", function(s) s:send("show version"); veza.log(string.match(s:read_until("core# $"), "uptime is (%d+)")) end)
veza.action("Broken", function(s) error("boom") end)
`

	ctx := t.Context()

	e, err := Start(ctx, "init.lua", source, d.host())
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(e.Actions(), "|"); got != "Version|Broken" {
		t.Errorf("actions %q", got)
	}

	if len(e.Outputs()) != 2 || !e.Has("connect") || e.Has("timer") {
		t.Errorf("hooks: %v", e.Outputs())
	}

	done := make(chan string, 8)
	wait := func(name string) {
		t.Helper()

		select {
		case got := <-done:
			if got != name {
				t.Fatalf("finished %q, want %q", got, name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not finish", name)
		}
	}

	e.Fire("connect", d.session(), func() { done <- "connect" })
	wait("connect")
	e.Match(1, d.session(), "link down", func() { done <- "match" })
	wait("match")
	e.Act(0, d.session(), func() { done <- "act" })
	wait("act")
	e.Act(1, d.session(), func() { done <- "broken" })
	wait("broken")
	e.Act(7, d.session(), func() { done <- "none" })
	wait("none")
	own, said := d.session(), ""
	own.Log = func(text string) { said = text }

	e.Fire("disconnect", own, func() { done <- "disconnect" })
	wait("disconnect")

	if said != "down core" {
		t.Errorf("the session was told %q", said)
	}
	e.Fire("timer", d.session(), func() { done <- "unknown" })
	wait("unknown")

	logs := d.logged()
	if !strings.HasPrefix(logs, "up core|second|link link down|3|") || strings.Contains(logs, "down core") || !strings.Contains(logs, "boom") {
		t.Errorf("logged %q", logs)
	}

	if got := strings.Join(d.got, "|"); got != "enable|show version" {
		t.Errorf("sent %q", got)
	}

	for _, source := range []string{`veza.on("output", "(", function() end)`, `veza.on("timer", function() end)`, `veza.on("connect")`} {
		if _, err := Start(ctx, "bad.lua", source, d.host()); err == nil {
			t.Errorf("%q started", source)
		}
	}
}

func TestHostFunctions(t *testing.T) {
	d := &device{tap: NewTap()}
	h := d.host()

	clip := "from the clipboard"
	vars := map[string]string{"site": "berlin"}
	focused := ""

	var asked []string

	h.Ask = func(_ context.Context, title, label string, secret bool) (string, bool) {
		asked = append(asked, fmt.Sprintf("%s|%s|%v", title, label, secret))

		return "42", label != "cancel"
	}
	h.Choose = func(_ context.Context, title string, items []string) int {
		if title == "none" {
			return 0
		}

		return len(items)
	}
	h.Clipboard = func() string { return clip }
	h.SetClipboard = func(text string) { clip = text }
	h.Variable = func(name string) (string, bool) {
		v, ok := vars[name]

		return v, ok
	}
	h.SetVariable = func(name, value string) error {
		if name == "" {
			return errors.New("no name")
		}

		vars[name] = value

		return nil
	}
	h.Sessions = func(context.Context) []*Session {
		desk := &Session{Name: "desk", Kind: "desktop", Write: func([]byte) error { return nil }, Focus: func() { focused = "desk" }}

		return []*Session{d.session(), desk}
	}

	source := `
assert(veza.ask("Q", "how many") == "42")
assert(veza.ask("Q", "cancel", true) == nil)
local i, item = veza.choose("Pick", {"a", "b", "c"})
assert(i == 3 and item == "c")
assert(veza.choose("none", {"a"}) == nil)
assert(veza.clipboard() == "from the clipboard")
veza.clipboard("copied")
assert(veza.var("site") == "berlin")
assert(veza.var("missing") == nil)
veza.var("room", "12")
local list = veza.sessions()
assert(#list == 2 and list[1].kind == "terminal" and list[2].kind == "desktop" and list[2].name == "desk")
list[2]:focus()
local ok, message = pcall(function() list[2]:expect("x", 0.1) end)
assert(not ok and string.find(tostring(message), "no text output"), tostring(message))
assert(not pcall(function() veza.every(1, function() end) end))
`

	if err := Run(context.Background(), "host.lua", source, h); err != nil {
		t.Fatal(err)
	}

	if clip != "copied" || vars["room"] != "12" || focused != "desk" {
		t.Errorf("clipboard %q, room %q, focused %q", clip, vars["room"], focused)
	}

	if strings.Join(asked, ",") != "Q|how many|false,Q|cancel|true" {
		t.Errorf("asked %v", asked)
	}

	if err := Run(context.Background(), "bad.lua", `veza.var("", "x")`, h); err == nil {
		t.Error("a variable without a name was accepted")
	}
}

func TestBeforeConnect(t *testing.T) {
	d := &device{tap: NewTap()}

	source := `
veza.on("before_connect", function(c)
  if c.name == "blocked" then return false, "not on this network" end
  if c.name == "moved" then return {host = "10.9.9.9", port = 2222} end
end)
veza.on("before_connect", function(c)
  if c.host == "10.9.9.9" then return {user = "ops"} end
  if c.name == "broken" then error("boom") end
end)
ticks = 0
timer = veza.every(0.1, function()
  ticks = ticks + 1
  veza.log("tick " .. ticks)
  if ticks == 3 then sleep(0.35); timer.stop(); veza.log("three ticks") end
end)
`

	ctx := t.Context()

	e, err := Start(ctx, "init.lua", source, d.host())
	if err != nil {
		t.Fatal(err)
	}

	type verdict struct {
		ok     bool
		reason string
		change Change
	}

	ask := func(name string) verdict {
		t.Helper()

		got := make(chan verdict, 1)
		e.BeforeConnect(Connection{Name: name, Address: "10.0.0.1", User: "me"}, func(ok bool, reason string, change Change) {
			got <- verdict{ok, reason, change}
		})

		select {
		case v := <-got:
			return v
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no verdict", name)
		}

		return verdict{}
	}

	if v := ask("plain"); !v.ok || v.change != (Change{}) {
		t.Errorf("plain: %+v", v)
	}

	if v := ask("blocked"); v.ok || v.reason != "not on this network" {
		t.Errorf("blocked: %+v", v)
	}

	if v := ask("moved"); !v.ok || v.change != (Change{Host: "10.9.9.9", Port: 2222, User: "ops"}) {
		t.Errorf("moved: %+v", v)
	}

	if v := ask("broken"); v.ok || !strings.HasPrefix(v.reason, "init.lua:") || !strings.HasSuffix(v.reason, "boom") {
		t.Errorf("a failing hook let the connection go: %+v", v)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		logs := strings.Join(d.logs, "|")
		d.mu.Unlock()

		if strings.Contains(logs, "three ticks") {
			break
		}

		time.Sleep(50 * time.Millisecond)
	}

	time.Sleep(400 * time.Millisecond)

	d.mu.Lock()
	logs := strings.Join(d.logs, "|")
	d.mu.Unlock()

	if strings.Count(logs, "three ticks") != 1 || strings.Contains(logs, "tick 4") {
		t.Errorf("logs %q", logs)
	}
}

func TestEngineStop(t *testing.T) {
	d := &device{tap: NewTap()}

	source := `
veza.on("connect", function(s) while true do end end)
veza.on("before_connect", function(c) return false, "never asked" end)
added = 0
veza.every(0.1, function()
  added = added + 1
  veza.on("disconnect", function(s) end)
  veza.action("Late " .. added, function(s) end)
end)
`

	ctx, cancel := context.WithCancel(t.Context())

	e, err := Start(ctx, "init.lua", source, d.host())
	if err != nil {
		t.Fatal(err)
	}

	for range 30 {
		e.Has("disconnect")
		e.Actions()
		time.Sleep(10 * time.Millisecond)
	}

	if !e.Has("disconnect") || len(e.Actions()) == 0 {
		t.Fatalf("hooks added by a timer: %v %q", e.Has("disconnect"), e.Actions())
	}

	busy := make(chan struct{})
	e.Fire("connect", d.session(), func() { close(busy) })

	answered := make(chan bool, 1)
	e.BeforeConnect(Connection{Name: "queued"}, func(ok bool, reason string, change Change) { answered <- ok })

	cancel()

	select {
	case ok := <-answered:
		if !ok {
			t.Error("a hook ran after the engine stopped")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a queued before_connect was never answered after the engine stopped")
	}

	select {
	case <-busy:
	case <-time.After(2 * time.Second):
		t.Error("the stopped hook never finished")
	}

	late := make(chan bool, 1)
	e.BeforeConnect(Connection{Name: "late"}, func(ok bool, reason string, change Change) { late <- ok })

	select {
	case <-late:
	case <-time.After(time.Second):
		t.Error("before_connect on a stopped engine was never answered")
	}
}

func TestBeforeConnectBusy(t *testing.T) {
	d := &device{tap: NewTap()}

	source := `
veza.on("connect", function(s) sleep(0.3) end)
veza.on("disconnect", function(s) end)
veza.on("before_connect", function(c) return false, "asked" end)
`

	e, err := Start(t.Context(), "init.lua", source, d.host())
	if err != nil {
		t.Fatal(err)
	}

	e.Fire("connect", d.session(), nil)

	for range 2 * cap(e.calls) {
		e.Fire("disconnect", d.session(), nil)
	}

	got := make(chan string, 1)
	e.BeforeConnect(Connection{Name: "busy"}, func(ok bool, reason string, change Change) {
		if ok {
			reason = "let through"
		}

		got <- reason
	})

	select {
	case reason := <-got:
		if reason != "asked" {
			t.Errorf("a busy engine answered %q", reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no verdict from a busy engine")
	}
}
