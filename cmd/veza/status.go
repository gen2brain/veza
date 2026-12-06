package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/gen2brain/iup-go/iup"
)

const messageTime = 5 * time.Second

type phase struct {
	text  string
	retry time.Time
}

var message struct {
	text  string
	until time.Time
}

func (s *session) setPhase(text string) {
	s.phase.Store(phase{text: text})
}

func (s *session) retryAfter(delay time.Duration) {
	s.phase.Store(phase{text: "reconnecting", retry: time.Now().Add(delay)})
}

func roughly(d time.Duration) string {
	if d < time.Minute {
		return ""
	}

	return elapsed(d.Truncate(time.Minute))
}

func sessionStatus(s *session, now time.Time) string {
	var parts []string

	if since := s.since.Load(); since > 0 {
		verb := "connected"
		if s.local {
			verb = "running"
		}

		parts = append(parts, strings.TrimSpace(verb+" "+roughly(now.Sub(time.Unix(since, 0)))))
	} else if p, ok := s.phase.Load().(phase); ok && p.text != "" {
		switch left := p.retry.Sub(now); {
		case p.retry.IsZero():
			parts = append(parts, p.text)
		case left > 0:
			parts = append(parts, fmt.Sprintf("reconnecting in %d s", int((left+time.Second-1)/time.Second)))
		default:
			parts = append(parts, "reconnecting")
		}
	}

	if s.summary != nil {
		if text := s.summary(); text != "" {
			parts = append(parts, text)
		}
	}

	if size, ok := s.dims.Load().(string); ok && size != "" {
		parts = append(parts, size)
	}

	if s.cluster != "" {
		parts = append(parts, "cluster "+s.cluster)
	}

	if s.keyboard.Load() {
		parts = append(parts, "keyboard grabbed")
	}

	if s.alertOutput.Load() {
		parts = append(parts, "notify on output")
	}

	if s.alertSilence.Load() {
		parts = append(parts, "notify on silence")
	}

	if s.flags != nil {
		parts = append(parts, s.flags()...)
	}

	return strings.Join(parts, ", ")
}

func say(text string) {
	message.text, message.until = text, time.Now().Add(messageTime)
	showStatus()
}

func showStatus() {
	status := iup.GetHandle("status")
	if status == 0 {
		return
	}

	now := time.Now()
	if now.Before(message.until) {
		status.SetAttribute("TITLE", literal(message.text))

		return
	}

	var parts []string

	if s := currentSession(); s != nil {
		text := short(s.title)
		if state := sessionStatus(s, now); state != "" {
			text += ": " + state
		}

		parts = append(parts, text)
	}

	if n := selectedNode(); n != nil && n != connections.Root {
		parts = append(parts, describe(n))
	}

	parts = append(parts, fmt.Sprintf("%d open", openSessions()))

	status.SetAttribute("TITLE", literal(strings.Join(parts, "    |    ")))
}

func statusTicker() iup.Ihandle {
	timer := iup.Timer().SetAttribute("TIME", 1000)
	timer.SetCallback("ACTION_CB", iup.TimerActionFunc(func(iup.Ihandle) int {
		showStatus()

		return iup.DEFAULT
	}))
	timer.SetAttribute("RUN", "YES")

	return timer
}
