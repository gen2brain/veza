package main

import (
	"fmt"

	"github.com/gen2brain/iup-go/iup"
)

func mainDialog() iup.Ihandle {
	tree := iup.Tree().SetAttributes("ADDROOT=NO, ADDEXPANDED=YES, EXPAND=YES, SHOWRENAME=YES, SHOWDRAGDROP=YES, VISIBLECOLUMNS=22, VISIBLELINES=20").SetHandle("tree")
	tree.SetCallback("EXECUTELEAF_CB", iup.ExecuteLeafFunc(func(_ iup.Ihandle, id int) int {
		connect(treeNode(id))

		return iup.DEFAULT
	}))
	tree.SetCallback("RIGHTCLICK_CB", iup.RightClickFunc(treeMenu))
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
	tabs.SetCallback("TABCHANGE_CB", iup.TabChangeFunc(func(_, current, _ iup.Ihandle) int {
		iup.SetFocus(current)
		updateStatus()

		return iup.DEFAULT
	}))

	toolbar := iup.Hbox(
		withIcon(button("New connection", func() { newNode(false) }), "add"),
		withIcon(button("New group", func() { newNode(true) }), "group"),
		iup.Label("").SetAttribute("SEPARATOR", "VERTICAL"),
		withIcon(button("Connect", func() { connect(selectedNode()) }), "connect"),
		withIcon(button("Local shell", func() { openShell("Shell", "") }), "prompt"),
		iup.Label("").SetAttribute("SEPARATOR", "VERTICAL"),
		quickConnect(),
		iup.Fill(),
		withIcon(button("Preferences", showSettings), "settings"),
	).SetAttributes("NMARGIN=8x6, NGAP=6, ALIGNMENT=ACENTER")

	panes := iup.Split(tree, tabs).SetAttributes("ORIENTATION=VERTICAL, VALUE=220, MINMAX=100:500").SetHandle("split")

	status := iup.Label("").SetAttributes("EXPAND=HORIZONTAL, PADDING=8x4").SetHandle("status")

	dlg := iup.Dialog(iup.Vbox(toolbar, panes, status).SetAttributes("NGAP=2")).SetHandle("dlg")
	dlg.SetAttributes("TITLE=veza, SHRINK=YES, ICON=appicon")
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

func item(title string, action func()) iup.Ihandle {
	it := iup.MenuItem(title)
	it.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		action()

		return iup.DEFAULT
	}))

	return it
}

func updateStatus() {
	text := fmt.Sprintf("%d open", len(sessions))

	if n := selectedNode(); n != nil && n != connections.Root {
		text = describe(n) + "    " + text
	}

	iup.GetHandle("status").SetAttribute("TITLE", text)
}

func quickConnect() iup.Ihandle {
	text := iup.Text().SetAttributes("VISIBLECOLUMNS=18").SetAttribute("CUEBANNER", "user@host:port")
	text.SetAttribute("TIP", "Quick connect over SSH: type user@host or user@host:port and press Enter")
	text.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		if key != iup.K_CR {
			return iup.CONTINUE
		}

		n, err := quickNode(iup.GetAttribute(text, "VALUE"))
		if err != nil {
			iup.GetHandle("status").SetAttribute("TITLE", err.Error())

			return iup.IGNORE
		}

		text.SetAttribute("VALUE", "")
		connect(n)

		return iup.IGNORE
	}))

	return text
}
