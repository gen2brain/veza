package script

import (
	"context"
	"errors"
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
}

type device struct {
	mu   sync.Mutex
	got  []string
	logs []string
	tap  *Tap
}

func (d *device) host() Host {
	return Host{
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
		Log: func(text string) {
			d.mu.Lock()
			d.logs = append(d.logs, text)
			d.mu.Unlock()
		},
	}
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
