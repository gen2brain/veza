package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/script"
	"github.com/gen2brain/veza/internal/sshconn"
	"github.com/gen2brain/veza/internal/store"
	"github.com/gen2brain/veza/internal/subst"
)

type session struct {
	title   string
	name    string
	window  string
	view    iup.Ihandle
	close   func()
	cluster string
	typeIn  func(data []byte)
	actions []action
	icon    string
	node    *store.Node
	since   atomic.Int64
	facts   func() [][2]string
	remote  func() *sshconn.Client
	play    func(name string)
	focus   iup.Ihandle
	offer   func()
	files   func()
	act     func(i int)

	alerts       bool
	alertOutput  atomic.Bool
	alertSilence atomic.Bool
	alerted      atomic.Bool

	onConnect string
	macros    []store.Macro
	lookup    subst.Lookup

	local    bool
	page     bool
	phase    atomic.Value
	dims     atomic.Value
	summary  func() string
	flags    func() []string
	scripted func(ctx context.Context) *script.Session
	rang     atomic.Bool
	fresh    atomic.Bool
	keep     keeper
	keyboard atomic.Bool
}

type action struct {
	title string
	run   func()
}

var sessions []*session

func openSessions() int {
	count := 0

	for _, s := range sessions {
		if !s.page {
			count++
		}
	}

	return count
}

func connect(n *store.Node) {
	if n == nil || n.Kind != store.Connection {
		return
	}

	remember(n)

	e := engine.Load()
	if e == nil || !e.Has("before_connect") {
		openNode(n)

		return
	}

	resolved := n.Resolve()
	c := script.Connection{Name: n.Name, Path: nodePath(n), Address: resolved.Host, User: loginUser(n), Protocol: resolved.Protocol}

	e.BeforeConnect(c, func(ok bool, reason string, change script.Change) {
		onMain(func() {
			if !ok {
				if reason == "" {
					reason = "refused by " + startupScript
				}

				say(n.Name + " was not opened: " + reason)

				return
			}

			openNode(changed(n, change))
		})
	})
}

func changed(n *store.Node, change script.Change) *store.Node {
	if change == (script.Change{}) {
		return n
	}

	c := *n
	c.Children = nil

	if change.Host != "" {
		c.Host = change.Host
	}

	if change.User != "" {
		c.User = change.User
	}

	if change.Port > 0 {
		c.Port = change.Port
	}

	return &c
}

func openNode(n *store.Node) {
	s := n.Resolve()

	switch s.Protocol {
	case "shell":
		openShell(n.Name, s.Host, n)

		return
	case "ssh":
		openSSH(n, launch{})

		return
	case "telnet":
		openTelnet(n, launch{})

		return
	case "serial":
		openSerial(n, launch{})

		return
	case "rdp":
		openRDP(n)

		return
	case "vnc":
		openVNC(n)

		return
	}

	say(fmt.Sprintf("%s is not implemented yet", s.Protocol))
}

func openShell(title, command string, n *store.Node) {
	term := iup.Terminal().SetAttributes("EXPAND=YES, VISIBLECOLUMNS=20, VISIBLELINES=4")
	styleTerminal(term, n)

	if iup.GetAttribute(term, "AVAILABLE") != "YES" {
		iup.Destroy(term)
		iup.MessageError(iup.GetHandle("dlg"), "This system cannot run a local shell.")

		return
	}

	s := &session{name: title, view: term, icon: "prompt", node: n, local: true}
	s.compose()
	s.scripted = func(context.Context) *script.Session {
		return &script.Session{
			Name: s.title, Kind: "terminal",
			Write: func(data []byte) error {
				onMain(func() { s.typeIn(data) })

				return nil
			},
			Log:   func(text string) { onMain(func() { say(s.title + ": " + text) }) },
			Close: func() { onMain(func() { closeSession(s) }) },
		}
	}
	term.SetCallback("TERMSIZE_CB", iup.TerminalSizeFunc(func(_ iup.Ihandle, cols, rows int) int {
		s.dims.Store(fmt.Sprintf("%d×%d", cols, rows))

		return iup.DEFAULT
	}))
	term.SetCallback("BELL_CB", bellCallback(s))
	term.SetCallback("OUTPUT_CB", iup.TerminalOutputFunc(func(iup.Ihandle, []byte) int {
		if !s.fresh.Swap(true) {
			markFresh(s)
		}

		return iup.DEFAULT
	}))
	s.typeIn = func(data []byte) {
		if len(data) > 0 {
			term.SetAttribute("INPUTDATASIZE", len(data))
			term.SetAttribute("INPUTDATA", uintptr(unsafe.Pointer(&data[0])))
			runtime.KeepAlive(data)
		}
	}

	if n != nil {
		s.macros = allMacros(n)
		s.cluster = n.Resolve().Cluster
	} else {
		s.macros, _ = store.ParseMacros(settings.Macros)
	}
	s.since.Store(time.Now().Unix())
	s.facts = func() [][2]string {
		rows := [][2]string{{"Kind", "Local shell"}}

		if dir := iup.GetAttribute(term, "CURRENTDIR"); dir != "" {
			rows = append(rows, [2]string{"Folder", dir})
		}

		return rows
	}

	term.SetCallback("TITLECHANGED_CB", iup.TerminalTitleChangedFunc(func(_ iup.Ihandle, text string) int {
		if text != "" {
			s.window = text
			s.compose()
			retitle(s)
		}

		return iup.DEFAULT
	}))
	term.SetCallback("EXECEXIT_CB", iup.TerminalExecExitFunc(func(iup.Ihandle, int) int {
		closeSession(s)

		return iup.DEFAULT
	}))

	if home, err := os.UserHomeDir(); err == nil {
		term.SetAttribute("EXECDIR", home)
	}

	if command = cmp.Or(command, settings.Shell); command == "" {
		term.SetAttribute("EXEC", nil)
	} else {
		term.SetAttribute("EXEC", command)
	}

	report := func() {
		if err := iup.GetAttribute(term, "PTYERROR"); err != "" {
			term.SetAttribute("WRITE", "\033[31m"+err+"\033[0m\r\n")
		}
	}

	term.SetCallback("MAP_CB", iup.MapFunc(func(iup.Ihandle) int {
		report()

		return iup.DEFAULT
	}))

	addSession(s)
}

func addSession(s *session) {
	tabs := iup.GetHandle("tabs")
	pos := len(sessions)
	sessions = append(sessions, s)

	if s.focus == 0 {
		s.focus = s.view
	}

	iup.Append(tabs, s.view)

	if iup.GetAttribute(tabs, "WID") != "" {
		iup.Map(s.view)
		iup.Refresh(iup.GetDialog(tabs))
	}

	if iup.GetClassName(s.focus) == "terminal" {
		s.focus.SetCallback("RIGHTCLICK_CB", iup.TerminalRightClickFunc(func(term iup.Ihandle, _, _ int) int {
			entries := []iup.Ihandle{
				item(withKey("Copy"), func() { term.SetAttribute("CLIPBOARD", "COPY") }),
				item(withKey("Paste"), func() { term.SetAttribute("CLIPBOARD", "PASTE") }),
				item(withKey("Select all"), func() { term.SetAttribute("SELECTION", "ALL") }),
				iup.Separator(),
			}

			if iup.GetAttribute(term, "SELECTEDTEXT") == "" {
				entries[0].SetAttribute("ACTIVE", "NO")
			}

			popup(append(entries, sessionEntries(s)...))

			return iup.DEFAULT
		}))
	}

	iup.SetAttributeId(tabs, "TABTITLE", pos, tabTitle(s))
	iup.SetAttributeId(tabs, "TABIMAGE", pos, icon(s.icon))
	tabs.SetAttribute("VALUEPOS", pos)
	iup.SetFocus(s.focus)

	updateStatus()
}

func position(s *session) int {
	for i, o := range sessions {
		if o == s {
			return i
		}
	}

	return -1
}

const titleLimit = 28

func short(title string) string {
	r := []rune(title)
	if len(r) <= titleLimit {
		return title
	}

	return string(r[:titleLimit-1]) + "…"
}

func tabTitle(s *session) string {
	title := short(s.title)

	if s.cluster != "" {
		title = "[" + s.cluster + "] " + title
	}

	if s.rang.Load() {
		title = "🔔 " + title
	}

	return literal(title)
}

func (s *session) compose() {
	template := settings.TabTitle

	if s.node != nil {
		if own := s.node.Resolve().TabTitle; own != "" {
			template = own
		}
	}

	s.title = subst.Title(template, s.name, s.window, s.lookup)
}

func retitle(s *session) {
	if pos := position(s); pos >= 0 {
		tabs := iup.GetHandle("tabs")
		iup.SetAttributeId(tabs, "TABTITLE", pos, tabTitle(s))
		iup.SetAttributeId(tabs, "TABTIP", pos, s.title)
	}
}

func closeSession(s *session) {
	pos := position(s)
	if pos < 0 {
		return
	}

	sessions = append(sessions[:pos], sessions[pos+1:]...)

	if s.close != nil {
		s.close()
	}

	dropFind(s.view)
	iup.Destroy(s.view)
	iup.Refresh(iup.GetHandle("dlg"))
	updateStatus()
}

func closeSessions() {
	for len(sessions) > 0 {
		closeSession(sessions[len(sessions)-1])
	}
}

func mayClose(s *session) bool {
	if !settings.ConfirmTabClose || s.since.Load() == 0 {
		return true
	}

	still := "Its session is still connected."
	if s.local {
		still = "Its shell is still running."
	}

	return iup.Alarm(appName, fmt.Sprintf("Close %s? %s", short(s.title), still), "Close", "Cancel", "") == 1
}

func closeAsked(s *session) {
	if s != nil && mayClose(s) {
		closeSession(s)
	}
}

func tabClosed(_ iup.Ihandle, pos int) int {
	if pos < 0 || pos >= len(sessions) || !mayClose(sessions[pos]) {
		return iup.IGNORE
	}

	if s := sessions[pos]; s.close != nil {
		s.close()
	}

	dropFind(sessions[pos].view)
	sessions = append(sessions[:pos], sessions[pos+1:]...)
	updateStatus()

	return iup.CONTINUE
}

func tabReordered(_ iup.Ihandle, from, to int) int {
	if from < 0 || from >= len(sessions) || to < 0 || to >= len(sessions) {
		return iup.IGNORE
	}

	s := sessions[from]
	sessions = append(sessions[:from], sessions[from+1:]...)
	sessions = append(sessions[:to], append([]*session{s}, sessions[to:]...)...)

	return iup.DEFAULT
}

func mirror(from *session, data []byte) {
	if from.cluster == "" {
		return
	}

	for _, o := range sessions {
		if o != from && o.cluster == from.cluster && o.typeIn != nil {
			o.typeIn(data)
		}
	}
}

func clusters() []string {
	var names []string

	for _, s := range sessions {
		if s.cluster != "" && !slices.Contains(names, s.cluster) {
			names = append(names, s.cluster)
		}
	}

	slices.Sort(names)

	return names
}

func join(s *session, cluster string) {
	s.cluster = cluster
	retitle(s)
}

func runMacro(s *session, m store.Macro) {
	text := m.Text

	if s.lookup != nil {
		expanded, err := subst.Expand(text, s.lookup)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				iup.MessageError(iup.GetHandle("dlg"), err.Error())
			}

			return
		}

		text = expanded
	}

	if !m.NoEnter {
		text += "\r"
	}

	s.typeIn([]byte(text))
	mirror(s, []byte(text))
}

func tabMenu(_ iup.Ihandle, pos int) int {
	if pos < 0 || pos >= len(sessions) {
		return iup.DEFAULT
	}

	popup(sessionEntries(sessions[pos]))

	return iup.DEFAULT
}

func popup(entries []iup.Ihandle) {
	menu := iup.Menu(entries...)
	iup.Popup(menu, iup.MOUSEPOS, iup.MOUSEPOS)
	iup.Destroy(menu)
}

func sessionEntries(s *session) []iup.Ihandle {
	var entries []iup.Ihandle

	if s.typeIn != nil {
		if len(s.macros) > 0 {
			var macros []iup.Ihandle
			for _, m := range s.macros {
				macros = append(macros, item(m.Name, func() { runMacro(s, m) }))
			}

			entries = append(entries, iup.Submenu("Send", iup.Menu(macros...)))
		}

		none := item("None", func() { join(s, "") })
		if s.cluster == "" {
			none.SetAttribute("VALUE", "ON")
		}

		choices := []iup.Ihandle{none}

		for _, name := range clusters() {
			it := item(name, func() { join(s, name) })
			if name == s.cluster {
				it.SetAttribute("VALUE", "ON")
			}

			choices = append(choices, it)
		}

		choices = append(choices, iup.Separator(), item("New cluster...", func() {
			if name, ok := askText("Cluster", "Sessions of a cluster receive what is typed into any of them.", false); ok && strings.TrimSpace(name) != "" {
				join(s, strings.TrimSpace(name))
			}
		}))

		entries = append(entries, iup.Submenu("Cluster", iup.Menu(choices...)), iup.Separator())
	}

	if len(s.actions) > 0 {
		for _, a := range s.actions {
			entries = append(entries, item(a.title, a.run))
		}

		entries = append(entries, iup.Separator())
	}

	if iup.GetClassName(s.focus) == "terminal" {
		entries = append(entries, item(withKey("Find"), func() { showFind(s.focus) }))
	}

	if s.alerts {
		entries = append(entries, alertEntries(s))
	}

	if names := scripts(); s.play != nil && len(names) > 0 {
		var list []iup.Ihandle
		for _, name := range names {
			list = append(list, item(strings.TrimSuffix(name, ".lua"), func() { s.play(name) }))
		}

		entries = append(entries, iup.Submenu("Run script", iup.Menu(list...)))
	}

	if act := s.act; engine.Load() != nil && (act != nil || s.scripted != nil) {
		if act == nil {
			e := engine.Load()
			act = func(i int) { e.Act(i, s.scripted(context.Background()), nil) }
		}

		for i, title := range engine.Load().Actions() {
			entries = append(entries, item(title, func() { act(i) }))
		}
	}

	if s.files != nil {
		entries = append(entries, item(withKey("Files"), s.files))
	}

	if s.node != nil || s.local {
		entries = append(entries, item(withKey("Duplicate"), func() { duplicate(s) }))
	}

	entries = append(entries, item(withKey("Details"), func() { showDetails(s) }), item(withKey("Close"), func() { closeAsked(s) }))

	return entries
}

func systemShell() string {
	if runtime.GOOS == "windows" {
		return cmp.Or(os.Getenv("COMSPEC"), "cmd.exe")
	}

	return cmp.Or(os.Getenv("SHELL"), "/bin/sh")
}

func installedShells() []string {
	if runtime.GOOS != "windows" {
		data, _ := os.ReadFile("/etc/shells")

		return listedShells(string(data), func(path string) bool {
			info, err := os.Stat(path)

			return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
		})
	}

	var out []string

	for _, name := range []string{"cmd.exe", "powershell.exe", "pwsh.exe", "wsl.exe"} {
		if path, err := exec.LookPath(name); err == nil {
			out = append(out, quoteArg(path))
		}
	}

	for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432")} {
		bash := filepath.Join(dir, "Git", "bin", "bash.exe")
		if _, err := os.Stat(bash); dir == "" || err != nil {
			continue
		}

		if entry := quoteArg(bash) + " --login -i"; !slices.Contains(out, entry) {
			out = append(out, entry)
		}
	}

	return out
}

func listedShells(text string, usable func(string) bool) []string {
	var out []string

	seen := map[string]bool{}

	for line := range strings.Lines(text) {
		path := strings.TrimSpace(line)
		if path == "" || strings.HasPrefix(path, "#") || !usable(path) {
			continue
		}

		target := path
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			target = resolved
		}

		if !seen[target] {
			seen[target] = true
			out = append(out, quoteArg(path))
		}
	}

	return out
}

func quoteArg(path string) string {
	if strings.ContainsRune(path, ' ') {
		return `"` + path + `"`
	}

	return path
}
