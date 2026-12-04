package main

import (
	"context"
	"fmt"

	"github.com/gen2brain/iup-go/iup"
)

const silence = 30

var (
	notifications bool
	focused       iup.Ihandle
)

func initNotify() {
	probe := iup.Notify()
	notifications = iup.GetAttribute(probe, "AVAILABLE") == "YES"

	if iup.GetAttribute(probe, "PERMISSION") == "PROMPT" {
		probe.SetAttribute("REQUESTPERMISSION", "YES")
	}

	iup.Destroy(probe)
}

func trackFocus(dlg iup.Ihandle) {
	dlg.SetCallback("FOCUS_CB", iup.FocusFunc(func(_ iup.Ihandle, focus int) int {
		if focus != 0 {
			focused = dlg

			if dlg == iup.GetHandle("dlg") {
				seen()
			}
		} else if focused == dlg {
			focused = 0
		}

		return iup.DEFAULT
	}))
}

func watching(s *session) bool {
	tabs := iup.GetHandle("tabs")
	pos := position(s)

	return focused == iup.GetHandle("dlg") && pos >= 0 && pos == tabs.GetInt("VALUEPOS")
}

const freshColor = "40 120 220"

func markFresh(s *session) {
	tabs := iup.GetHandle("tabs")

	pos := position(s)
	if pos < 0 {
		return
	}

	if pos == tabs.GetInt("VALUEPOS") {
		s.fresh.Store(false)

		return
	}

	iup.SetAttributeId(tabs, "TABFORECOLOR", pos, freshColor)
}

func seen() {
	if pos := iup.GetHandle("tabs").GetInt("VALUEPOS"); pos >= 0 && pos < len(sessions) {
		looked(sessions[pos])
	}
}

func looked(s *session) {
	if pos := position(s); pos >= 0 {
		s.alerted.Store(false)

		if s.fresh.Swap(false) {
			iup.SetAttributeId(iup.GetHandle("tabs"), "TABFORECOLOR", pos, nil)
		}

		if s.rang.Swap(false) {
			retitle(s)
		}
	}
}

func notify(title, body string, actions []string, chosen func(action int)) bool {
	if !notifications {
		return false
	}

	n := iup.Notify()
	n.SetAttribute("TITLE", title)
	n.SetAttribute("BODY", body)
	n.SetAttribute("APPICON", "appicon")
	n.SetAttribute("ICON", "appicon")

	for i, action := range actions {
		iup.SetAttributeId(n, "ACTION", i+1, action)
	}

	done := false
	finish := func(action int) int {
		if done {
			return iup.DEFAULT
		}

		done = true

		onMain(func() {
			iup.Destroy(n)

			if chosen != nil {
				chosen(action)
			}
		})

		return iup.DEFAULT
	}

	n.SetCallback("NOTIFY_CB", iup.NotifyFunc(func(_ iup.Ihandle, action int) int { return finish(action) }))
	n.SetCallback("DISMISS_CB", iup.NotifyDismissFunc(func(iup.Ihandle, int) int { return finish(-1) }))
	n.SetAttribute("SHOW", "YES")

	return true
}

func reveal(s *session) {
	showWindow()

	if pos := position(s); pos >= 0 {
		iup.GetHandle("tabs").SetAttribute("VALUEPOS", pos)
		iup.SetFocus(s.focus)
		seen()
		updateStatus()
	}
}

func (t *streamTab) tell(body string, actions []string, chosen func(action int)) {
	onMain(func() {
		if !settings.Notify || position(t.session) < 0 {
			return
		}

		if watching(t.session) {
			t.alerted.Store(false)

			return
		}

		title := t.title
		if t.node != nil {
			title = t.node.Name
		}

		notify(title, body, actions, func(action int) {
			if action < 0 {
				return
			}

			reveal(t.session)

			if chosen != nil {
				chosen(action)
			}
		})
	})
}

func scriptNotify(ctx context.Context, title, body string, actions []string) int {
	answer := make(chan int, 1)

	shown := askMain(func() bool {
		return notify(title, body, actions, func(action int) { answer <- max(action, 0) })
	})

	if !shown {
		return askMain(func() int {
			if len(actions) == 0 || len(actions) > 3 {
				iup.Message(title, body)

				return 0
			}

			buttons := append(append([]string{}, actions...), "", "")

			return max(iup.Alarm(title, body, buttons[0], buttons[1], buttons[2]), 0)
		})
	}

	if len(actions) == 0 {
		return 0
	}

	select {
	case action := <-answer:
		return action
	case <-ctx.Done():
		return 0
	}
}

func alertEntries(s *session) iup.Ihandle {
	output := item("When there is new output", func() { s.alertOutput.Store(!s.alertOutput.Load()) })
	quiet := item(fmt.Sprintf("After %d seconds of silence", silence), func() { s.alertSilence.Store(!s.alertSilence.Load()) })

	if s.alertOutput.Load() {
		output.SetAttribute("VALUE", "ON")
	}

	if s.alertSilence.Load() {
		quiet.SetAttribute("VALUE", "ON")
	}

	return iup.Submenu("Notify", iup.Menu(output, quiet))
}
