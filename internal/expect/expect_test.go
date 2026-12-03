package expect

import (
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
