package main

import (
	"fmt"

	"github.com/gen2brain/iup-go/iup"
)

var findDialog, findTerm iup.Ihandle

func dropFind(view iup.Ihandle) {
	if findDialog == 0 {
		return
	}

	for ih := findTerm; ih != 0; ih = iup.GetParent(ih) {
		if ih == view {
			iup.Destroy(findDialog)
			findDialog, findTerm = 0, 0

			return
		}
	}
}

func showFind(term iup.Ihandle) {
	if findDialog != 0 {
		iup.Destroy(findDialog)
		findDialog = 0
	}

	findTerm = term

	text := iup.Text().SetAttributes("VISIBLECOLUMNS=20, EXPAND=HORIZONTAL").SetAttribute("CUEBANNER", "Text to find")
	text.SetAttribute("VALUE", iup.GetAttribute(term, "SELECTEDTEXT"))

	found := iup.Label("").SetAttributes(`SIZE=70x, FGCOLOR="128 128 128"`)
	matchCase := iup.Toggle("Match case")

	search := func(direction string) {
		term.SetAttribute("FINDMATCHCASE", yesNo(isOn(matchCase)))
		term.SetAttribute("FINDDIRECTION", direction)
		term.SetAttribute("FIND", iup.GetAttribute(text, "VALUE"))

		switch count := term.GetInt("FINDCOUNT"); {
		case iup.GetAttribute(text, "VALUE") == "":
			found.SetAttribute("TITLE", "")
		case count == 0:
			found.SetAttribute("TITLE", "Not found")
		default:
			found.SetAttribute("TITLE", fmt.Sprintf("%d found", count))
		}
	}

	up := button("Previous", func() { search("UP") })
	down := button("Next", func() { search("DOWN") })
	up.SetAttribute("TIP", "Towards the older lines")
	down.SetAttribute("TIP", "Towards the newer lines")

	text.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		switch key {
		case iup.K_ESC:
			term.SetAttribute("FIND", "")
			iup.Hide(findDialog)
			iup.SetFocus(term)

			return iup.IGNORE
		}

		return iup.CONTINUE
	}))

	findDialog = iup.Dialog(iup.Hbox(text, up, down, matchCase, found).SetAttributes("NMARGIN=8x8, NGAP=6, ALIGNMENT=ACENTER"))
	findDialog.SetAttributes("TITLE=Find, RESIZE=NO, MINBOX=NO, MAXBOX=NO")
	iup.SetAttributeHandle(findDialog, "PARENTDIALOG", iup.GetHandle("dlg"))
	iup.SetAttributeHandle(findDialog, "DEFAULTENTER", up)
	findDialog.SetCallback("CLOSE_CB", iup.CloseFunc(func(iup.Ihandle) int {
		term.SetAttribute("FIND", "")
		iup.Hide(findDialog)

		return iup.IGNORE
	}))

	iup.ShowXY(findDialog, iup.CENTERPARENT, iup.CENTERPARENT)
	iup.SetFocus(text)
}
