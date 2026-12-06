package main

import (
	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
)

var tray iup.Ihandle

func showWindow() {
	dlg := iup.GetHandle("dlg")
	if dlg.GetBool("VISIBLE") {
		dlg.SetAttribute("HIDETASKBAR", "NO")
		iup.Show(dlg)
	} else {
		iup.ConfigDialogShow(windowConfig, dlg, mainWindow)
	}
	dlg.SetAttribute("BRINGFRONT", "YES")
}

func hideWindow() {
	iup.GetHandle("dlg").SetAttribute("HIDETASKBAR", "YES")
}

func quit() {
	saveState()
	closeSessions()
	removeTray()
	iup.ExitLoop()
}

func nodeMenu(parent *store.Node) []iup.Ihandle {
	var entries []iup.Ihandle

	for _, n := range parent.Children {
		if n.Kind == store.Group {
			if children := nodeMenu(n); len(children) > 0 {
				entries = append(entries, iup.Submenu(literal(n.Name), iup.Menu(children...)))
			}

			continue
		}

		entries = append(entries, item(n.Name, func() {
			showWindow()
			connect(n)
		}))
	}

	return entries
}

func trayMenu() {
	if tray == 0 {
		return
	}

	entries := []iup.Ihandle{item("Show veza", showWindow), iup.Separator()}

	if quick := quickEntries(func(n *store.Node) {
		showWindow()
		connect(n)
	}); len(quick) > 0 {
		entries = append(append(entries, quick...), iup.Separator())
	}

	if nodes := nodeMenu(connections.Root); len(nodes) > 0 {
		entries = append(append(entries, nodes...), iup.Separator())
	}

	entries = append(entries,
		item("Local shell", func() {
			showWindow()
			openShell("Shell", "", nil)
		}),
		iup.Separator(),
		item("Quit", quit),
	)

	old := iup.GetHandle("traymenu")

	iup.Menu(entries...).SetHandle("traymenu")
	tray.SetAttribute("MENU", "traymenu")

	if old != 0 {
		iup.Destroy(old)
	}
}

func addTray() {
	if tray != 0 || !settings.Tray {
		return
	}

	tray = iup.Tray()
	tray.SetAttribute("IMAGE", "appicon")
	tray.SetAttribute("TIP", appName)
	tray.SetCallback("TRAYCLICK_CB", iup.TrayClickFunc(func(_ iup.Ihandle, button, pressed, _ int) int {
		if pressed != 1 {
			return iup.DEFAULT
		}

		switch button {
		case 1:
			if dlg := iup.GetHandle("dlg"); dlg.GetInt("VISIBLE") == 1 && dlg.GetInt("MINIMIZED") != 1 {
				hideWindow()
			} else {
				showWindow()
			}
		case 3:
			if menu := iup.GetHandle("traymenu"); menu != 0 && tray.GetAttribute("MENU") == "" {
				iup.Popup(menu, iup.MOUSEPOS, iup.MOUSEPOS)
			}
		}

		return iup.DEFAULT
	}))

	trayMenu()
	tray.SetAttribute("VISIBLE", "YES")
}

func removeTray() {
	if tray == 0 {
		return
	}

	tray.SetAttribute("VISIBLE", "NO")
	iup.Destroy(tray)
	tray = 0

	if menu := iup.GetHandle("traymenu"); menu != 0 {
		iup.Destroy(menu)
	}
}

func inTray() bool {
	return tray != 0 && settings.CloseToTray && tray.GetAttribute("AVAILABLE") == "YES"
}
