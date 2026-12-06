package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/prefs"
	"github.com/gen2brain/veza/internal/store"
)

const (
	appName = "veza"
	appID   = "io.github.gen2brain.veza"
)

var connections *store.Store

func init() { iup.EntryPoint(main) }

type names []string

func (n *names) String() string { return "" }

func (n *names) Set(v string) error {
	*n = append(*n, v)

	return nil
}

func main() {
	var (
		start                        names
		installEntry, uninstallEntry bool
		atLogin, version             bool
	)

	flag.Var(&start, "connect", "Open the connection with this name or identifier at start, can be repeated.")
	flag.BoolVar(&installEntry, "install", false, "Add veza to the desktop menu of this user and exit.")
	flag.BoolVar(&uninstallEntry, "uninstall", false, "Remove veza from the desktop menu of this user and exit.")
	flag.BoolVar(&atLogin, "autostart", false, "Started at login: stays in the tray when Preferences say so.")
	flag.BoolVar(&version, "version", false, "Print the version and exit.")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [<flags>]\n", appName)

		for _, name := range []string{"connect", "install", "uninstall", "autostart", "version"} {
			f := flag.Lookup(name)

			arg := ""
			if name == "connect" {
				arg = " <name>"
			}

			fmt.Fprintf(os.Stderr, "    --%s%s\n    \t%v\n", f.Name, arg, f.Usage)
		}
	}
	flag.Parse()

	switch {
	case version:
		fmt.Println(appName, appVersion)

		return
	case installEntry, uninstallEntry:
		action, done := install, "Added veza to the desktop menu."
		if uninstallEntry {
			action, done = uninstall, "Removed veza from the desktop menu."
		}

		if err := action(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		fmt.Println(done)

		return
	}

	iup.Open()
	defer iup.Close()

	iup.SetGlobal("UTF8MODE", "YES")
	iup.SetGlobal("APPNAME", appName)
	iup.SetGlobal("APPID", appID)

	var err error

	connections, err = store.Open(filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "connections.json"))
	if err != nil {
		log.Fatal(err)
	}

	loadSSHConfig()

	settings, err = prefs.Load(settingsPath())
	if err != nil {
		log.Print(err)
	}

	iup.SetGlobal("APPEARANCE", strings.ToUpper(settings.Appearance))

	loadAppIcon()
	loadRecent()

	scriptsDir = filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "scripts")
	savedDir = filepath.Join(iup.GetGlobal("DATADIR"), appName, "saved")

	dlg := mainDialog()
	iup.SetGlobal("PARENTDIALOG", "dlg")
	iup.SetGlobal("ICON", "appicon")
	initMainLoop(dlg)
	initNotify()
	trackFocus(dlg)
	iup.SetFunction("CLIPBOARDCHANGED_CB", iup.ClipboardChangedFunc(func() int {
		for _, s := range sessions {
			if s.offer != nil {
				s.offer()
			}
		}

		return iup.DEFAULT
	}))
	dlg.SetCallback("CLOSE_CB", iup.CloseFunc(func(iup.Ihandle) int {
		saveState()

		if inTray() && iup.GetGlobal("QUITTING") != "YES" {
			hideWindow()

			return iup.IGNORE
		}

		if settings.ConfirmClose && openSessions() > 1 &&
			iup.Alarm(appName, fmt.Sprintf("Close %d open sessions?", openSessions()), "Close", "Cancel", "") != 1 {
			return iup.IGNORE
		}

		closeSessions()
		removeTray()

		return iup.CLOSE
	}))

	state := loadState()
	reopens := len(start) > 0 || settings.RestoreTabs && slices.ContainsFunc(state.Open, func(id string) bool { return nodeByID(id) != nil })

	if !reopens && settings.StartPage == "shell" {
		openShell("Shell", "", nil)
	}

	hidden := atLogin && settings.StartHidden && settings.Tray
	loadWindowConfig()
	showMain(dlg, state, hidden)

	fillTree()
	addTray()

	if hidden && (tray == 0 || tray.GetAttribute("AVAILABLE") != "YES") {
		showWindow()
	}
	loadEngine()

	if len(sessions) > 0 {
		iup.SetFocus(sessions[len(sessions)-1].focus)
	}

	restoreTabs(state)

	for _, name := range start {
		if n := lookup(name); n != nil {
			connect(n)
		} else {
			log.Printf("no connection named %q", name)
		}
	}

	if !reopens && len(sessions) == 0 && settings.StartPage == "welcome" {
		openWelcome()
	}

	updateStatus()

	iup.MainLoop()
}

func save() {
	if err := connections.Save(); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())
	}
}

func lookup(name string) *store.Node {
	if n := connections.Find(name); n != nil {
		return n
	}

	var found *store.Node

	connections.Root.Walk(func(n *store.Node) {
		if found == nil && n.Kind == store.Connection && n.Name == name {
			found = n
		}
	})

	return found
}
