package main

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/gen2brain/iup-go/iup"
)

type command struct {
	title   string
	key     string
	mac     string
	run     func()
	enabled func() bool
	appmenu string
	item    iup.Ihandle
}

var commands []*command

func (c *command) shortcut() string {
	if runtime.GOOS == "darwin" {
		return c.mac
	}

	return c.key
}

func (c *command) shown() string {
	key := c.shortcut()
	if runtime.GOOS == "darwin" {
		key = strings.ReplaceAll(key, "Ctrl+", "Cmd+")
	}

	return key
}

func (c *command) menuItem() iup.Ihandle {
	title := c.title
	if key := c.shortcut(); key != "" {
		title += "\t" + key
	}

	c.item = item(title, func() {
		if c.enabled == nil || c.enabled() {
			c.run()
		}
	})
	if c.appmenu != "" {
		c.item.SetAttribute("APPMENU", c.appmenu)
	}
	commands = append(commands, c)

	return c.item
}

func entries(list ...any) []iup.Ihandle {
	var out []iup.Ihandle

	for _, e := range list {
		switch e := e.(type) {
		case *command:
			out = append(out, e.menuItem())
		case iup.Ihandle:
			out = append(out, e)
		}
	}

	return out
}

func mainMenu() iup.Ihandle {
	hasSession := func() bool { return currentSession() != nil }
	hasTerminal := func() bool { return currentTerminal() != 0 }
	several := func() bool { return len(sessions) > 1 }

	var goTo []any
	for i := range 9 {
		goTo = append(goTo, &command{
			title: fmt.Sprintf("Tab %d", i+1), key: fmt.Sprintf("Alt+%d", i+1), mac: fmt.Sprintf("Ctrl+%d", i+1),
			run: func() { showTab(i) }, enabled: func() bool { return i < len(sessions) },
		})
	}

	connection := iup.Menu(entries(
		&command{title: "New connection", key: "Ctrl+Shift+N", mac: "Ctrl+N", run: func() { newNode(false) }},
		&command{title: "New group", run: func() { newNode(true) }},
		&command{title: "Import...", run: showImport},
		iup.Separator(),
		&command{title: "Connect", run: func() { connect(selectedNode()) }},
		&command{title: "Quick connect", key: "Ctrl+Shift+L", mac: "Ctrl+L", run: func() { iup.SetFocus(iup.GetHandle("quick")) }},
		&command{title: "Search connections", key: "Ctrl+Shift+K", mac: "Ctrl+K", run: func() { iup.SetFocus(iup.GetHandle("search")) }},
		&command{title: "Local shell", key: "Ctrl+Shift+T", mac: "Ctrl+T", run: func() { openShell("Shell", "", nil) }},
		iup.Separator(),
		&command{title: "Preferences", key: "Ctrl+,", mac: "Ctrl+,", run: showSettings, appmenu: "PREFERENCES"},
		quitEntry(),
	)...)

	edit := iup.Menu(entries(
		&command{title: "Cut", key: "Ctrl+Shift+X", mac: "Ctrl+X", run: func() { clipboard("CUT") }},
		&command{title: "Copy", key: "Ctrl+Shift+C", mac: "Ctrl+C", run: func() { clipboard("COPY") }},
		&command{title: "Paste", key: "Ctrl+Shift+V", mac: "Ctrl+V", run: func() { clipboard("PASTE") }},
		&command{title: "Select all", key: "Ctrl+Shift+A", mac: "Ctrl+A", run: selectAll},
		iup.Separator(),
		&command{title: "Find", key: "Ctrl+Shift+F", mac: "Ctrl+F", run: func() { showFind(currentTerminal()) }, enabled: hasTerminal},
	)...)

	view := iup.Menu(entries(
		&command{title: "Full screen", key: "F11", mac: "Ctrl+Shift+F", run: toggleFullScreen},
		&command{title: "Connection list", key: "Ctrl+Shift+B", mac: "Ctrl+Shift+B", run: toggleConnections},
	)...)

	session := iup.Menu(entries(
		&command{title: "Next tab", key: "Ctrl+PgDn", mac: "Ctrl+Alt+Right", run: func() { stepTab(1) }, enabled: several},
		&command{title: "Previous tab", key: "Ctrl+PgUp", mac: "Ctrl+Alt+Left", run: func() { stepTab(-1) }, enabled: several},
		iup.Submenu("Go to tab", iup.Menu(entries(goTo...)...)),
		iup.Separator(),
		&command{title: "Duplicate", key: "Ctrl+Shift+D", mac: "Ctrl+D", run: func() { duplicate(currentSession()) }, enabled: duplicable},
		&command{title: "Files", key: "Ctrl+Shift+E", mac: "Ctrl+E", run: func() { currentSession().files() }, enabled: func() bool {
			s := currentSession()

			return s != nil && s.files != nil
		}},
		&command{title: "Details", key: "Ctrl+Shift+I", mac: "Ctrl+I", run: func() { showDetails(currentSession()) }, enabled: hasSession},
		iup.Separator(),
		&command{title: "Close", key: "Ctrl+Shift+W", mac: "Ctrl+W", run: func() { closeAsked(currentSession()) }, enabled: hasSession},
	)...)

	help := iup.Menu(entries(
		&command{title: "Welcome", run: openWelcome},
		&command{title: "Automation", run: openAutomation},
		&command{title: "Lua scripts", run: openScripts},
		&command{title: "Keyboard shortcuts", key: "F1", mac: "Ctrl+?", run: showShortcuts},
		&command{title: "About veza", run: showAbout, appmenu: "ABOUT"},
	)...)

	menu := iup.Menu(
		iup.Submenu("", connection).SetHandle("menu-connection"),
		iup.Submenu("", edit).SetHandle("menu-edit"),
		iup.Submenu("", view).SetHandle("menu-view"),
		iup.Submenu("", session).SetHandle("menu-session"),
		iup.Submenu("", help).SetHandle("menu-help"),
	).SetHandle("mainmenu")

	menuTitles()

	return menu
}

func menuTitles() {
	for _, title := range []string{"Connection", "Edit", "View", "Session", "Help"} {
		shown := title
		if settings.MenuKeys {
			shown = "&" + title
		}

		if ih := iup.GetHandle("menu-" + strings.ToLower(title)); ih != 0 {
			ih.SetAttribute("TITLE", shown)
		}
	}
}

func quitEntry() any {
	if runtime.GOOS == "darwin" {
		return nil
	}

	return &command{title: "Quit", key: "Ctrl+Shift+Q", run: quitAsked}
}

func withKey(title string) string {
	for _, c := range commands {
		if c.title == title && c.shortcut() != "" {
			return title + "\t" + c.shortcut()
		}
	}

	return title
}

func quitAsked() {
	if settings.ConfirmClose && openSessions() > 1 &&
		iup.Alarm(appName, fmt.Sprintf("Close %d open sessions?", openSessions()), "Close", "Cancel", "") != 1 {
		return
	}

	quit()
}

func refreshMenu() {
	for _, c := range commands {
		on := c.enabled == nil || c.enabled()
		c.item.SetAttribute("ACTIVE", yesNo(on))
	}
}

func leaveKey(key, press int) bool {
	return press == 1 && iup.XKeyBase(key) == iup.K_HOME && iup.IsCtrlXKey(key) && iup.IsAltXKey(key)
}

func leave() {
	iup.SetFocus(iup.GetHandle("tree"))
}

func grabbing(s *session, canvas iup.Ihandle, got func()) {
	canvas.SetAttribute("KEYBOARDGRAB", yesNo(settings.GrabKeyboard))
	canvas.SetCallback("KEYBOARDGRAB_CB", iup.KeyboardGrabFunc(func(_ iup.Ihandle, granted int) int {
		s.keyboard.Store(granted == 1)
		showStatus()

		return iup.DEFAULT
	}))
	canvas.SetCallback("GETFOCUS_CB", iup.GetFocusFunc(func(iup.Ihandle) int {
		if got != nil {
			got()
		}

		return iup.DEFAULT
	}))
}

func currentSession() *session {
	pos := iup.GetHandle("tabs").GetInt("VALUEPOS")
	if pos < 0 || pos >= len(sessions) {
		return nil
	}

	return sessions[pos]
}

func currentTerminal() iup.Ihandle {
	if s := currentSession(); s != nil && iup.GetClassName(s.focus) == "terminal" {
		return s.focus
	}

	return 0
}

func showTab(pos int) {
	if pos >= 0 && pos < len(sessions) {
		iup.GetHandle("tabs").SetAttribute("VALUEPOS", pos)
		iup.SetFocus(sessions[pos].focus)
		seen()
		updateStatus()
	}
}

func stepTab(step int) {
	if n := len(sessions); n > 0 {
		pos := iup.GetHandle("tabs").GetInt("VALUEPOS")
		showTab(((pos+step)%n + n) % n)
	}
}

func duplicable() bool {
	s := currentSession()

	return s != nil && (s.node != nil || s.local)
}

func duplicate(s *session) {
	switch {
	case s == nil:
	case s.node != nil:
		connect(s.node)
	case s.local:
		openShell("Shell", "", nil)
	}
}

func editable() iup.Ihandle {
	f := iup.GetFocus()
	if f == 0 {
		return currentTerminal()
	}

	switch iup.GetClassName(f) {
	case "text", "terminal":
		return f
	case "list":
		if f.GetBool("EDITBOX") {
			return f
		}
	}

	if iup.GetDialog(f) != iup.GetHandle("dlg") {
		return 0
	}

	return currentTerminal()
}

var edits = map[iup.Ihandle]func(iup.Ihandle) int{}

func onEdit(field iup.Ihandle, changed func(iup.Ihandle) int) {
	edits[field] = changed
	field.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(changed))
	field.SetCallback("DESTROY_CB", iup.DestroyFunc(func(gone iup.Ihandle) int {
		delete(edits, gone)

		return iup.DEFAULT
	}))
}

func clipboard(op string) {
	f := editable()
	if f == 0 || op == "CUT" && iup.GetClassName(f) == "terminal" {
		return
	}

	f.SetAttribute("CLIPBOARD", op)

	if changed := edits[f]; changed != nil && op != "COPY" {
		changed(f)
	}
}

func selectAll() {
	switch f := editable(); {
	case f == 0:
	case iup.GetClassName(f) == "terminal":
		f.SetAttribute("SELECTION", "ALL")
	default:
		f.SetAttribute("SELECTIONPOS", "ALL")
	}
}

func toggleFullScreen() {
	dlg := iup.GetHandle("dlg")
	dlg.SetAttribute("FULLSCREEN", yesNo(!dlg.GetBool("FULLSCREEN")))
}

var treeWidth int

func toggleConnections() {
	split := iup.GetHandle("split")

	if treeWidth == 0 {
		treeWidth = split.GetInt("VALUE")
		split.SetAttributes("MINMAX=0:500, BARSIZE=0")
		split.SetAttribute("VALUE", 0)
	} else {
		split.SetAttribute("VALUE", treeWidth)
		split.SetAttributes("MINMAX=100:500, BARSIZE=5")
		treeWidth = 0
	}

	iup.Refresh(split)
}

func shortcutText() string {
	var b strings.Builder

	for _, c := range commands {
		if key := c.shown(); key != "" && !strings.HasPrefix(c.title, "Tab ") {
			fmt.Fprintf(&b, "%-22s %s\n", c.title, key)
		}
	}

	first, last := "Alt+1", "Alt+9"
	if runtime.GOOS == "darwin" {
		first, last = "Cmd+1", "Cmd+9"
	}

	fmt.Fprintf(&b, "%-22s %s ... %s\n", "Go to tab 1 to 9", first, last)
	fmt.Fprintf(&b, "%-22s %s\n", "Leave a remote desktop", "Ctrl+Alt+Home")

	return b.String()
}

func showShortcuts() {
	text := iup.Text().SetAttributes("MULTILINE=YES, READONLY=YES, VISIBLECOLUMNS=44, VISIBLELINES=24, FONTFACE=Monospace")
	text.SetAttribute("VALUE", shortcutText())

	closeButton := iup.Button("Close").SetAttributes("PADDING=12x3")
	dlg := iup.Dialog(iup.Vbox(text, iup.Hbox(iup.Fill(), closeButton)).SetAttributes("NMARGIN=10x10, NGAP=8"))
	dlg.SetAttributes(`TITLE="Keyboard shortcuts", DIALOGFRAME=YES`)
	dlg.SetAttributeHandle("DEFAULTESC", closeButton)
	dlg.SetAttributeHandle("PARENTDIALOG", iup.GetHandle("dlg"))
	closeButton.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
	iup.Destroy(dlg)
}

const (
	projectURL = "https://github.com/gen2brain/veza"
	licenseURL = "https://www.gnu.org/licenses/gpl-3.0.txt"
)

var appVersion string

func init() {
	if appVersion != "" {
		return
	}

	appVersion = "devel"

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}

	if v := info.Main.Version; v != "" && v != "(devel)" {
		appVersion = v
	}

	for _, kv := range info.Settings {
		if kv.Key == "vcs.revision" && kv.Value != "" {
			appVersion = kv.Value[:min(len(kv.Value), 7)]
		}
	}
}

func showAbout() {
	if iup.GetHandle("logo-large") == 0 {
		iup.ImageFromImage(renderSVG(svgLogo, 96)).SetHandle("logo-large")
	}

	text := iup.Vbox(
		iup.Label("veza "+appVersion).SetAttributes("FONTSTYLE=Bold, FONTSIZE=14"),
		iup.Label("Connection manager for SSH, Telnet, serial lines, RDP and VNC."),
		iup.Link(projectURL, projectURL),
		iup.Label("Author: Milan Nikolić (gen2brain)"),
		iup.Label("This program is released under the terms of the"),
		iup.Link(licenseURL, "GNU General Public License version 3"),
	).SetAttributes("GAP=6")

	version := iup.Button("Version").SetAttributes("PADDING=14x4")
	closeButton := iup.Button("Close").SetAttributes("PADDING=14x4")

	dlg := iup.Dialog(iup.Vbox(
		iup.Hbox(iup.Label("").SetAttribute("IMAGE", "logo-large"), text).SetAttributes("GAP=16, ALIGNMENT=ACENTER"),
		iup.Hbox(iup.Fill(), version, closeButton).SetAttributes("GAP=8"),
	).SetAttributes("NMARGIN=14x14, GAP=14"))
	dlg.SetAttributes(`TITLE="About veza", DIALOGFRAME=YES, MINBOX=NO, MAXBOX=NO`)
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))
	iup.SetAttributeHandle(dlg, "DEFAULTESC", closeButton)

	version.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		iup.VersionShow()

		return iup.DEFAULT
	}))
	closeButton.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
	iup.Destroy(dlg)
}
