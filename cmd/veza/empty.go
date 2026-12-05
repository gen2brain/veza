package main

import (
	"math"

	"github.com/gen2brain/iup-go/iup"
)

const emptyLogoSize = 160

func emptyHints() []string {
	hints := []string{"Double-click a connection to open it"}

	if key := keyOf("Quick connect"); key != "" {
		hints = append(hints, "Quick connect: type user@host above ("+key+")")
	}

	if key := keyOf("New connection"); key != "" {
		hints = append(hints, "New connection ("+key+")")
	}

	if key := keyOf("Local shell"); key != "" {
		hints = append(hints, "Local shell ("+key+")")
	}

	return hints
}

func emptyArea() iup.Ihandle {
	canvas := iup.Canvas().SetAttributes("BORDER=NO, EXPAND=YES, CANFOCUS=NO").SetHandle("empty")
	canvas.SetCallback("ACTION", iup.ActionFunc(drawEmpty))

	return canvas
}

func drawEmpty(ih iup.Ihandle) int {
	iup.DrawBegin(ih)
	defer iup.DrawEnd(ih)

	w, h := iup.DrawGetSize(ih)
	iup.DrawParentBackground(ih)

	size := int(math.Round(emptyLogoSize * screenScale()))
	if iup.GetHandle("logo-empty") == 0 {
		iup.ImageFromImage(renderSVG(svgLogo, size)).SetHandle("logo-empty")
	}

	hints := emptyHints()
	_, line := iup.DrawGetTextSize(ih, "Xg")
	gap := line / 2
	block := size + 2*line + len(hints)*(line+gap)
	top := max((h-block)/2, 8)

	iup.DrawSaveLayer(ih, 40)
	iup.DrawImage(ih, "logo-empty", (w-size)/2, top, size, size)
	iup.DrawRestore(ih)

	ih.SetAttribute("DRAWCOLOR", iup.GetGlobal("DLGFGCOLOR"))
	ih.SetAttribute("DRAWTEXTALIGNMENT", "ACENTER")

	iup.DrawSaveLayer(ih, 110)

	y := top + size + 2*line
	for _, hint := range hints {
		iup.DrawText(ih, hint, 0, y, w, line)
		y += line + gap
	}

	iup.DrawRestore(ih)

	return iup.DEFAULT
}

func showEmpty() {
	zbox := iup.GetHandle("center")
	if zbox == 0 {
		return
	}

	want := "tabs"
	if len(sessions) == 0 {
		want = "empty"
	}

	if iup.GetAttribute(zbox, "VALUE") != want {
		zbox.SetAttribute("VALUE", want)
		iup.Refresh(zbox)
	}

	if want == "empty" {
		iup.Update(iup.GetHandle("empty"))
	}
}
