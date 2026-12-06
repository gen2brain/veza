package main

import (
	"fmt"
	"strings"

	"github.com/gen2brain/veza/internal/store"

	"github.com/gen2brain/iup-go/iup"
)

func mainDialog() iup.Ihandle {
	tree := iup.Tree().SetAttributes("ADDROOT=NO, ADDEXPANDED=YES, EXPAND=YES, SHOWRENAME=YES, SHOWDRAGDROP=YES, VISIBLECOLUMNS=16, VISIBLELINES=8").SetHandle("tree")
	tree.SetCallback("EXECUTELEAF_CB", iup.ExecuteLeafFunc(func(_ iup.Ihandle, id int) int {
		connect(treeNode(id))

		return iup.DEFAULT
	}))
	tree.SetCallback("RIGHTCLICK_CB", iup.RightClickFunc(treeMenu))
	tree.SetCallback("SHOWRENAME_CB", iup.ShowRenameFunc(treeRenaming))
	tree.SetCallback("RENAME_CB", iup.RenameFunc(treeRenamed))
	tree.SetCallback("DRAGDROP_CB", iup.DragDropFunc(treeDropped))
	tree.SetCallback("SELECTION_CB", iup.SelectionFunc(func(iup.Ihandle, int, int) int {
		updateStatus()

		return iup.DEFAULT
	}))

	tabs := iup.Tabs().SetAttributes("EXPAND=YES, SHOWCLOSE=YES, ALLOWREORDER=YES").SetHandle("tabs")
	tabs.SetCallback("TABCLOSE_CB", iup.TabCloseFunc(tabClosed))
	tabs.SetCallback("RIGHTCLICK_CB", iup.RightClickFunc(tabMenu))
	tabs.SetCallback("REORDER_CB", iup.ReorderFunc(tabReordered))
	tabs.SetCallback("TABCHANGEPOS_CB", iup.TabChangePosFunc(func(_ iup.Ihandle, pos, _ int) int {
		if pos >= 0 && pos < len(sessions) {
			iup.SetFocus(sessions[pos].focus)
			looked(sessions[pos])
		}
		updateStatus()

		return iup.DEFAULT
	}))

	toolbar := iup.Hbox(
		withIcon(button("New connection", func() { newNode(false) }), "add").SetAttribute("TIP", "Add a connection to the selected group"),
		withIcon(button("New group", func() { newNode(true) }), "group").SetAttribute("TIP", "Add a group; its settings are inherited by everything inside it"),
		iup.Label("").SetAttribute("SEPARATOR", "VERTICAL"),
		withIcon(button("Connect", func() { connect(selectedNode()) }), "connect").SetAttribute("TIP", "Open the selected connection in a new tab (a double click does the same)"),
		withIcon(menuButton("Recent", recentMenu), "recent").SetAttribute("TIP", "Favorites and the connections opened last"),
		withIcon(button("Local shell", func() { openShell("Shell", "", nil) }), "prompt").SetAttribute("TIP", "Open a shell on this computer in a new tab"),
		iup.Label("").SetAttribute("SEPARATOR", "VERTICAL"),
		quickConnect(),
		iup.Fill(),
		withIcon(button("Preferences", showSettings), "settings").SetAttribute("TIP", "Appearance, terminal, SSH, KeePass and variables"),
	).SetAttributes("NMARGIN=8x6, NGAP=6, ALIGNMENT=ACENTER")

	search := iup.Text().SetAttributes("EXPAND=HORIZONTAL").SetAttribute("CUEBANNER", "Search connections").SetHandle("search")
	search.SetAttribute("TIP", "Shows only the connections whose name, group, host or user contains every word typed")
	search.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(func(iup.Ihandle) int {
		treeFilter = strings.Fields(strings.ToLower(iup.GetAttribute(search, "VALUE")))
		fillTree()

		return iup.DEFAULT
	}))
	search.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		switch key {
		case iup.K_ESC:
			search.SetAttribute("VALUE", "")
			treeFilter = nil
			fillTree()

			return iup.IGNORE
		case iup.K_CR:
			if tree.GetInt("COUNT") > 0 {
				for id := 0; id < tree.GetInt("COUNT"); id++ {
					if n := treeNode(id); n != nil && n.Kind == store.Connection {
						connect(n)

						break
					}
				}
			}

			return iup.IGNORE
		case iup.K_DOWN:
			iup.SetFocus(tree)

			return iup.IGNORE
		}

		return iup.CONTINUE
	}))
	tree.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		if s := currentSession(); key == iup.K_ESC && s != nil {
			iup.SetFocus(s.focus)

			return iup.IGNORE
		}

		return iup.CONTINUE
	}))

	side := iup.Vbox(search, tree).SetAttributes("NGAP=4, NMARGIN=0x0")

	center := iup.Zbox(tabs, emptyArea()).SetHandle("center")

	panes := iup.Split(side, center).SetAttributes("ORIENTATION=VERTICAL, VALUE=220, MINMAX=100:500, AUTOHIDE=YES").SetHandle("split")

	status := iup.Label("").SetAttributes("EXPAND=HORIZONTAL, RASTERSIZE=10x, ELLIPSIS=YES, PADDING=8x4").SetHandle("status")

	dlg := iup.Dialog(iup.Vbox(toolbar, panes, status).SetAttributes("NGAP=2")).SetHandle("dlg")
	dlg.SetAttributes("TITLE=veza, ICON=appicon")
	dlg.SetAttributeHandle("MENU", mainMenu())
	statusTicker()
	dlg.SetCallback("APPEARANCECHANGED_CB", iup.AppearanceChangedFunc(func(iup.Ihandle, int) int {
		retint()

		return iup.DEFAULT
	}))

	return dlg
}

func button(title string, action func()) iup.Ihandle {
	b := iup.Button(title).SetAttributes("PADDING=6x3, CANFOCUS=NO, IMAGEPOSITION=LEFT, SPACING=6")
	b.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		action()

		return iup.DEFAULT
	}))

	return b
}

func popupBelow(anchor, menu iup.Ihandle) {
	var x, y, w, h int
	fmt.Sscanf(iup.GetAttribute(anchor, "SCREENPOSITION"), "%d,%d", &x, &y)
	fmt.Sscanf(iup.GetAttribute(anchor, "RASTERSIZE"), "%dx%d", &w, &h)

	iup.Popup(menu, x, y+h)
	iup.Destroy(menu)
}

func menuButton(title string, menu func() iup.Ihandle) iup.Ihandle {
	b := iup.Button(title).SetAttributes("PADDING=6x3, CANFOCUS=NO, IMAGEPOSITION=LEFT, SPACING=6")
	b.SetCallback("ACTION", iup.ActionFunc(func(ih iup.Ihandle) int {
		popupBelow(ih, menu())

		return iup.DEFAULT
	}))

	return b
}

func literal(text string) string {
	return strings.ReplaceAll(text, "&", "&&")
}

func item(title string, action func()) iup.Ihandle {
	it := iup.MenuItem(literal(title))
	it.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		action()

		return iup.DEFAULT
	}))

	return it
}

func updateStatus() {
	showStatus()
	refreshMenu()
	showEmpty()
}

func quickConnect() iup.Ihandle {
	text := iup.Text().SetAttributes("VISIBLECOLUMNS=18").SetAttribute("CUEBANNER", "user@host:port").SetHandle("quick")
	text.SetAttribute("TIP", "Quick connect: type user@host or user@host:port and press Enter. It uses the protocol chosen in Preferences; rdp://, vnc://, telnet:// or ssh:// in front choose another.")
	text.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		if key != iup.K_CR {
			return iup.CONTINUE
		}

		n, err := quickNode(iup.GetAttribute(text, "VALUE"), settings.QuickProtocol)
		if err != nil {
			say(err.Error())

			return iup.IGNORE
		}

		text.SetAttribute("VALUE", "")
		connect(n)

		return iup.IGNORE
	}))

	return text
}
