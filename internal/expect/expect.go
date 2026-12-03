// Package expect answers prompts in terminal output with prepared input.
package expect

import (
	"fmt"
	"regexp"
	"time"
)

const (
	tailLimit      = 8192
	defaultTimeout = 30 * time.Second
)

// Rule sends text when a pattern shows up in the output.
type Rule struct {
	// Pattern is a regular expression matched against the output without escape sequences.
	Pattern string `json:"pattern"`
	// Send is the input to type; Enter is added unless NoEnter is set.
	Send string `json:"send"`
	// NoEnter leaves out the Enter after Send.
	NoEnter bool `json:"no_enter,omitempty"`
	// Timeout is the number of seconds to wait for the pattern; 0 means 30.
	Timeout int `json:"timeout,omitempty"`
}

// Matcher runs rules in order over a stream of output.
type Matcher struct {
	rules   []Rule
	exprs   []*regexp.Regexp
	next    int
	tail    []byte
	state   int
	started time.Time
	now     func() time.Time
}

// New compiles the rules.
func New(rules []Rule) (*Matcher, error) {
	m := &Matcher{rules: rules, now: time.Now}

	for i, r := range rules {
		e, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("expect: rule %d: %w", i+1, err)
		}

		m.exprs = append(m.exprs, e)
	}

	m.started = m.now()

	return m, nil
}

// Done reports if every rule has fired or the waiting one timed out.
func (m *Matcher) Done() bool {
	return m == nil || m.next >= len(m.rules)
}

// Waiting returns the pattern being waited for, or "".
func (m *Matcher) Waiting() string {
	if m.Done() {
		return ""
	}

	return m.rules[m.next].Pattern
}

// Expired reports if the waiting rule has run out of time; the matcher is then done.
func (m *Matcher) Expired() bool {
	if m.Done() {
		return false
	}

	limit := defaultTimeout
	if t := m.rules[m.next].Timeout; t > 0 {
		limit = time.Duration(t) * time.Second
	}

	if m.now().Sub(m.started) < limit {
		return false
	}

	m.next = len(m.rules)

	return true
}

func (m *Matcher) strip(output []byte) {
	for _, b := range output {
		switch m.state {
		case 0:
			switch {
			case b == 0x1b:
				m.state = 1
			case b == '\n' || b == '\t' || b >= ' ' && b != 0x7f:
				m.tail = append(m.tail, b)
			}
		case 1:
			switch b {
			case '[':
				m.state = 2
			case ']', 'P', '^', '_', 'X':
				m.state = 3
			case '(', ')', '*', '+', '#', '%':
				m.state = 5
			default:
				m.state = 0
			}
		case 2:
			if b >= 0x40 && b <= 0x7e {
				m.state = 0
			}
		case 3:
			if b == 0x07 {
				m.state = 0
			} else if b == 0x1b {
				m.state = 4
			}
		case 4:
			if b == '\\' {
				m.state = 0
			} else if b != 0x1b {
				m.state = 3
			}
		case 5:
			m.state = 0
		}
	}

	if len(m.tail) > tailLimit {
		m.tail = append(m.tail[:0], m.tail[len(m.tail)-tailLimit:]...)
	}
}

// Feed takes output and returns the inputs to send for the rules that matched, in order.
func (m *Matcher) Feed(output []byte) [][]byte {
	if m.Done() {
		return nil
	}

	m.strip(output)

	var out [][]byte

	for !m.Done() {
		loc := m.exprs[m.next].FindIndex(m.tail)
		if loc == nil {
			break
		}

		send := []byte(m.rules[m.next].Send)
		if !m.rules[m.next].NoEnter {
			send = append(send, '\r')
		}

		out = append(out, send)
		m.tail = append(m.tail[:0], m.tail[loc[1]:]...)
		m.next++
		m.started = m.now()
	}

	return out
}
