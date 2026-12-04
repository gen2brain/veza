package main

import (
	"github.com/gen2brain/iup-go/iup"
)

func askText(title, label string, secret bool) (string, bool) {
	text := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL")
	if secret {
		text.SetAttribute("PASSWORD", "YES")
	}

	accepted := false

	ok := iup.Button("OK").SetAttributes("PADDING=10x3")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=10x3")

	dlg := iup.Dialog(iup.Vbox(
		iup.Label(label),
		text,
		iup.Hbox(iup.Fill(), cancel, ok).SetAttributes("NGAP=8"),
	).SetAttributes("NMARGIN=14x12, NGAP=8"))
	dlg.SetAttributes("RESIZE=NO, MINBOX=NO, MAXBOX=NO").SetAttribute("TITLE", title)
	iup.SetAttributeHandle(dlg, "DEFAULTENTER", ok)
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))

	ok.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		accepted = true

		return iup.CLOSE
	}))
	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

	value := iup.GetAttribute(text, "VALUE")
	iup.Destroy(dlg)

	return value, accepted
}

type kept struct {
	value string
	keep  bool
	ok    bool
}

func askKeep(title, label, keepLabel, missing string) kept {
	text := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL, PASSWORD=YES")
	keep := iup.Toggle(keepLabel)

	if missing != "" {
		keep.SetAttribute("ACTIVE", "NO")
		keep.SetAttribute("TIP", missing)
	}

	var reply kept

	ok := iup.Button("OK").SetAttributes("PADDING=10x3")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=10x3")

	dlg := iup.Dialog(iup.Vbox(
		iup.Label(label),
		text,
		keep,
		iup.Hbox(iup.Fill(), cancel, ok).SetAttributes("NGAP=8"),
	).SetAttributes("NMARGIN=14x12, NGAP=8"))
	dlg.SetAttributes("RESIZE=NO, MINBOX=NO, MAXBOX=NO").SetAttribute("TITLE", title)
	iup.SetAttributeHandle(dlg, "DEFAULTENTER", ok)
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))

	ok.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		reply.ok = true

		return iup.CLOSE
	}))
	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

	reply.value = iup.GetAttribute(text, "VALUE")
	reply.keep = iup.GetAttribute(keep, "VALUE") == "ON"
	iup.Destroy(dlg)

	return reply
}
