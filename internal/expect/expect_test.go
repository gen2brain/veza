package expect

import (
	"bytes"
	"reflect"
	"testing"
	"time"
)

func TestMatcher(t *testing.T) {
	m, err := New([]Rule{
		{Pattern: `(?i)login:\s*$`, Send: "admin"},
		{Pattern: `(?i)password:\s*$`, Send: "secret"},
		{Pattern: `[$#>] $`, Send: "terminal length 0"},
		{Pattern: `[$#>] $`, Send: "q", NoEnter: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	var sent []string

	for _, chunk := range []string{
		"Welcome\r\nLog", "in: ", "\x1b[1mPass", "word:\x1b[0m ", "Last login: yesterday\r\n",
		"\x1b]0;title\x07router", "> ", "router> ",
	} {
		for _, s := range m.Feed([]byte(chunk)) {
			sent = append(sent, string(s))
		}
	}

	if want := []string{"admin\r", "secret\r", "terminal length 0\r", "q"}; !reflect.DeepEqual(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}

	if !m.Done() || m.Feed([]byte("login: ")) != nil || m.Waiting() != "" {
		t.Error("the matcher goes on after the last rule")
	}

	both, _ := New([]Rule{{Pattern: "a", Send: "1"}, {Pattern: "b", Send: "2"}, {Pattern: "a", Send: "3"}})
	if got := both.Feed([]byte("xaxbx")); len(got) != 2 || both.Waiting() != "a" {
		t.Errorf("two rules in one chunk: %q, waiting %q", got, both.Waiting())
	}

	if _, err := New([]Rule{{Pattern: "("}}); err == nil {
		t.Error("a bad pattern was accepted")
	}

	var none *Matcher
	if !none.Done() || none.Feed([]byte("x")) != nil {
		t.Error("a nil matcher is not done")
	}
}

func TestTimeout(t *testing.T) {
	m, _ := New([]Rule{{Pattern: "never", Send: "x", Timeout: 5}, {Pattern: "later", Send: "y"}})

	at := time.Now()
	m.now = func() time.Time { return at }
	m.started = at

	if m.Expired() {
		t.Error("expired at once")
	}

	at = at.Add(4 * time.Second)

	if m.Expired() || m.Done() {
		t.Error("expired before the timeout")
	}

	at = at.Add(2 * time.Second)

	if !m.Expired() || !m.Done() || m.Feed([]byte("never later")) != nil {
		t.Error("not expired after the timeout")
	}

	if m.Expired() {
		t.Error("expired twice")
	}
}

func TestStrip(t *testing.T) {
	for _, c := range []struct{ output, pattern string }{
		{"a\tb", "^a\tb$"},
		{"a\x7fb\x00c\x07d", "^abcd$"},
		{"\x1bP1$r0m\x1b\\x", "^x$"},
		{"\x1b^private\x07\x1b_app\x1b\\\x1bXsos\x07x", "^x$"},
		{"\x1b)0\x1b*B\x1b+B\x1b#8\x1b%Gx", "^x$"},
		{"\x1b[2@a\x1b[3~b\x1b[?25lc", "^abc$"},
		{"\x1b]0;one\x1b\\x\x1b]0;two\x07y", "^xy$"},
		{"\x1b]0;a\x1b\x1b\\x", "^x$"},
		{"\x1b]0;a\x1bzb\x07x", "^x$"},
		{"\x1b7a\x1b8b", "^ab$"},
	} {
		m, err := New([]Rule{{Pattern: c.pattern, Send: "ok", NoEnter: true}})
		if err != nil {
			t.Fatal(err)
		}

		var got [][]byte
		for i := range len(c.output) {
			got = append(got, m.Feed([]byte{c.output[i]})...)
		}

		if len(got) != 1 || string(got[0]) != "ok" {
			t.Errorf("%q byte by byte against %q: %q", c.output, c.pattern, got)
		}

		whole, _ := New([]Rule{{Pattern: c.pattern, Send: "ok", NoEnter: true}})
		if got := whole.Feed([]byte(c.output)); len(got) != 1 {
			t.Errorf("%q against %q: %q", c.output, c.pattern, got)
		}
	}
}

func TestConsumedOutput(t *testing.T) {
	m, _ := New([]Rule{{Pattern: `\$ $`, Send: "one"}, {Pattern: `\$ $`, Send: "two"}})

	if got := m.Feed([]byte("host$ ")); len(got) != 1 || string(got[0]) != "one\r" {
		t.Fatalf("first prompt: %q", got)
	}

	if got := m.Feed([]byte("output\r\n")); got != nil {
		t.Errorf("the matched prompt matched again: %q", got)
	}

	if got := m.Feed([]byte("host$ ")); len(got) != 1 || string(got[0]) != "two\r" {
		t.Errorf("second prompt: %q", got)
	}

	long, _ := New([]Rule{{Pattern: "^start", Send: "x"}})
	long.Feed([]byte("star"))
	long.Feed(bytes.Repeat([]byte("z"), 8192))

	if got := long.Feed([]byte("t")); got != nil || len(long.tail) != 8192 {
		t.Errorf("the tail grows past its limit: %d, %q", len(long.tail), got)
	}
}

func TestTimeoutRestarts(t *testing.T) {
	m, _ := New([]Rule{{Pattern: "a", Send: "1", Timeout: 5}, {Pattern: "b", Send: "2", Timeout: 5}, {Pattern: "c", Send: "3"}})

	at := time.Now()
	m.now = func() time.Time { return at }
	m.started = at

	at = at.Add(4 * time.Second)
	m.Feed([]byte("a"))

	at = at.Add(4 * time.Second)

	if m.Expired() {
		t.Error("the clock did not restart when the first rule fired")
	}

	at = at.Add(time.Second)

	if !m.Expired() {
		t.Error("not expired exactly at the timeout")
	}

	d, _ := New([]Rule{{Pattern: "c", Send: "3"}})
	d.now = func() time.Time { return at }
	d.started = at

	at = at.Add(29 * time.Second)

	if d.Expired() {
		t.Error("the default timeout is shorter than 30 seconds")
	}

	at = at.Add(time.Second)

	if !d.Expired() {
		t.Error("the default timeout is longer than 30 seconds")
	}
}
