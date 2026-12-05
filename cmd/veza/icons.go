package main

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"

	"github.com/gen2brain/folio/raster"
	"github.com/gen2brain/folio/svg"
	"github.com/gen2brain/iup-go/iup"
)

const (
	iconSize    = 18
	iconGrid    = 24
	appIconSize = 64
)

//go:embed images/veza.svg
var svgLogo []byte

var iconShapes = map[string]string{
	"add":      `<path d="M12 5v14M5 12h14"/>`,
	"help":     `<circle cx="12" cy="12" r="9"/><path d="M9.5 9.5a2.5 2.5 0 1 1 3.5 2.3c-.6.3-1 .8-1 1.4V14M12 17.5v.01"/>`,
	"file":     `<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/>`,
	"folder":   `<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`,
	"group":    `<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M12 11v5M9.5 13.5h5"/>`,
	"import":   `<path d="M12 4v10M8 10l4 4 4-4M5 19h14"/>`,
	"recent":   `<circle cx="12" cy="12" r="8"/><path d="M12 8v4l3 2"/>`,
	"connect":  `<path d="M8 5l11 7-11 7z"/>`,
	"terminal": `<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 9l3 3-3 3M12 15h5"/>`,
	"prompt":   `<path d="M5 7l5 5-5 5M12 17h7"/>`,
	"monitor":  `<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>`,
	"window":   `<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18M12 9v11M3 14.5h18"/>`,
	"serial":   `<path d="M4 8h16l-2 8H6z"/><path d="M8.5 11h7M9.5 13.5h5"/>`,
	"settings": `<path d="M4 7h9M17 7h3M4 12h3M11 12h9M4 17h11M19 17h1"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="12" r="2"/><circle cx="17" cy="17" r="2"/>`,
}

var protocolIcons = map[string]string{
	"ssh": "terminal", "telnet": "terminal", "shell": "prompt", "vnc": "monitor", "rdp": "window", "serial": "serial",
}

var tinted = map[iup.Ihandle]string{}

func screenScale() float64 {
	if s, err := strconv.ParseFloat(iup.GetGlobal("SCREENSCALE"), 64); err == nil && s > 0 {
		return s
	}

	return 1
}

func scaledImage(img image.Image) iup.Ihandle {
	return iup.ImageFromImage(img).SetAttribute("SCALE", strconv.FormatFloat(screenScale(), 'g', -1, 64))
}

func renderSVG(data []byte, size int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))

	d, err := svg.Load(data)
	if err != nil {
		return dst
	}

	defer d.Close()

	p, err := d.Page(0)
	if err != nil {
		return dst
	}

	b := p.Bounds()
	scale := min(float32(size)/(b.X1-b.X0), float32(size)/(b.Y1-b.Y0))
	p.RenderTo(dst, raster.Matrix{A: scale, D: scale, E: -b.X0 * scale, F: -b.Y0 * scale}, &svg.Options{Alpha: true})

	return dst
}

func textColor() color.RGBA {
	var r, g, b uint8

	fmt.Sscanf(iup.GetGlobal("DLGFGCOLOR"), "%d %d %d", &r, &g, &b)

	return color.RGBA{r, g, b, 255}
}

func icon(name string) string {
	shape, ok := iconShapes[name]
	if !ok {
		return ""
	}

	fg := textColor()
	handle := fmt.Sprintf("icon-%s-%02x%02x%02x", name, fg.R, fg.G, fg.B)

	if iup.GetHandle(handle) == 0 {
		doc := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" fill="none" stroke="#%02x%02x%02x" `+
			`stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">%s</svg>`, iconGrid, iconGrid, fg.R, fg.G, fg.B, shape)
		size := int(math.Round(iconSize * screenScale()))
		scaledImage(renderSVG([]byte(doc), size)).SetHandle(handle)
	}

	return handle
}

func nodeIcon(protocol string) string {
	if name, ok := protocolIcons[protocol]; ok {
		return icon(name)
	}

	return icon("terminal")
}

func withIcon(ih iup.Ihandle, name string) iup.Ihandle {
	tinted[ih] = name
	ih.SetAttribute("IMAGE", icon(name))
	ih.SetCallback("DESTROY_CB", iup.DestroyFunc(func(gone iup.Ihandle) int {
		delete(tinted, gone)

		return iup.DEFAULT
	}))

	return ih
}

func retint() {
	for ih, name := range tinted {
		ih.SetAttribute("IMAGE", icon(name))
	}

	fillTree()

	if logo := iup.GetHandle("logo-empty"); logo != 0 {
		iup.Destroy(logo)
	}

	if empty := iup.GetHandle("empty"); empty != 0 {
		iup.Update(empty)
	}

	tabs := iup.GetHandle("tabs")
	for pos, s := range sessions {
		iup.SetAttributeId(tabs, "TABIMAGE", pos, icon(s.icon))
	}
}

func loadAppIcon() {
	iup.ImageFromImage(renderSVG(svgLogo, appIconSize)).SetHandle("appicon")
}
