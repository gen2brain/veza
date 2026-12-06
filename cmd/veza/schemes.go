package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/prefs"
)

var builtinSchemes = []prefs.Scheme{
	{Name: "Default", Text: "e5e5e5", Background: "000000", Colors: [16]string{"000000", "cd0000", "00cd00", "cdcd00", "0000ee", "cd00cd", "00cdcd", "e5e5e5", "7f7f7f", "ff0000", "00ff00", "ffff00", "5c5cff", "ff00ff", "00ffff", "ffffff"}},
	{Name: "Black on white", Text: "000000", Background: "ffffff", Colors: [16]string{"000000", "cd0000", "00cd00", "cdcd00", "0000ee", "cd00cd", "00cdcd", "e5e5e5", "7f7f7f", "ff0000", "00ff00", "ffff00", "5c5cff", "ff00ff", "00ffff", "ffffff"}},
	{Name: "Tango", Text: "d3d7cf", Background: "2e3436", Colors: [16]string{"2e3436", "cc0000", "4e9a06", "c4a000", "3465a4", "75507b", "06989a", "d3d7cf", "555753", "ef2929", "8ae234", "fce94f", "729fcf", "ad7fa8", "34e2e2", "eeeeec"}},
	{Name: "Solarized Dark", Text: "839496", Background: "002b36", Colors: [16]string{"073642", "dc322f", "859900", "b58900", "268bd2", "d33682", "2aa198", "eee8d5", "002b36", "cb4b16", "586e75", "657b83", "839496", "6c71c4", "93a1a1", "fdf6e3"}},
	{Name: "Solarized Light", Text: "657b83", Background: "fdf6e3", Colors: [16]string{"073642", "dc322f", "859900", "b58900", "268bd2", "d33682", "2aa198", "eee8d5", "002b36", "cb4b16", "586e75", "657b83", "839496", "6c71c4", "93a1a1", "fdf6e3"}},
	{Name: "Dracula", Text: "f8f8f2", Background: "282a36", Colors: [16]string{"21222c", "ff5555", "50fa7b", "f1fa8c", "bd93f9", "ff79c6", "8be9fd", "f8f8f2", "6272a4", "ff6e6e", "69ff94", "ffffa5", "d6acff", "ff92df", "a4ffff", "ffffff"}},
	{Name: "Gruvbox Dark", Text: "ebdbb2", Background: "282828", Colors: [16]string{"282828", "cc241d", "98971a", "d79921", "458588", "b16286", "689d6a", "a89984", "928374", "fb4934", "b8bb26", "fabd2f", "83a598", "d3869b", "8ec07c", "ebdbb2"}},
	{Name: "Nord", Text: "d8dee9", Background: "2e3440", Colors: [16]string{"3b4252", "bf616a", "a3be8c", "ebcb8b", "81a1c1", "b48ead", "88c0d0", "e5e9f0", "4c566a", "bf616a", "a3be8c", "ebcb8b", "81a1c1", "b48ead", "8fbcbb", "eceff4"}},
}

var schemeItems = []string{
	"Text", "Background", "Cursor", "Selected text", "Selected background",
	"Black", "Red", "Green", "Yellow", "Blue", "Magenta", "Cyan", "White",
	"Bright black", "Bright red", "Bright green", "Bright yellow", "Bright blue", "Bright magenta", "Bright cyan", "Bright white",
}

func allSchemes(own []prefs.Scheme) []prefs.Scheme {
	return append(slices.Clone(builtinSchemes), own...)
}

func schemeNames() []string {
	return namesOf(allSchemes(settings.Schemes))
}

func namesOf(list []prefs.Scheme) []string {
	names := make([]string, len(list))
	for i, s := range list {
		names[i] = s.Name
	}

	return names
}

func findScheme(list []prefs.Scheme, name string) prefs.Scheme {
	for _, s := range list {
		if s.Name == name {
			return s
		}
	}

	return list[0]
}

func builtin(name string) bool {
	return slices.Contains(namesOf(builtinSchemes), name)
}

func schemeColor(s *prefs.Scheme, item int) *string {
	switch item {
	case 0:
		return &s.Text
	case 1:
		return &s.Background
	case 2:
		return &s.Cursor
	case 3:
		return &s.SelectedText
	case 4:
		return &s.SelectedBackground
	}

	return &s.Colors[item-5]
}

func shownColor(s prefs.Scheme, item int) string {
	if c := *schemeColor(&s, item); c != "" {
		return c
	}

	switch item {
	case 2, 4:
		return s.Text
	case 3:
		return s.Background
	}

	return "000000"
}

func rgb(hex string) string {
	n, _ := strconv.ParseUint(hex, 16, 32)

	return fmt.Sprintf("%d %d %d", n>>16&0xFF, n>>8&0xFF, n&0xFF)
}

func hexOf(r, g, b int) string {
	return fmt.Sprintf("%02x%02x%02x", r&0xFF, g&0xFF, b&0xFF)
}

func optional(hex string) any {
	if hex == "" {
		return nil
	}

	return rgb(hex)
}

func paint(term iup.Ihandle, name string) {
	paintScheme(term, findScheme(allSchemes(settings.Schemes), name))
}

func paintScheme(term iup.Ihandle, s prefs.Scheme) {
	term.SetAttribute("FGCOLOR", rgb(s.Text))
	term.SetAttribute("BGCOLOR", rgb(s.Background))
	term.SetAttribute("CURSORCOLOR", optional(s.Cursor))
	term.SetAttribute("TEXTPSCOLOR", optional(s.SelectedText))
	term.SetAttribute("PSCOLOR", optional(s.SelectedBackground))

	for i, c := range s.Colors {
		iup.SetAttributeId(term, "COLOR", i, rgb(c))
	}
}

func previewText() string {
	var b strings.Builder

	b.WriteString("\033[H\033[2J\033[0mText on the background. Select some to see the selection.\r\n\r\n")

	for _, bright := range []int{30, 90} {
		for i := range 8 {
			fmt.Fprintf(&b, "\033[%dm%-8s", bright+i, strings.ToLower(schemeItems[5+i]))
		}

		b.WriteString("\033[0m\r\n")
	}

	for _, back := range []int{40, 100} {
		for i := range 8 {
			fmt.Fprintf(&b, "\033[%dm        ", back+i)
		}

		b.WriteString("\033[0m\r\n")
	}

	b.WriteString("\r\n$ ")

	return b.String()
}

func swatch(item int, hex string) string {
	name := fmt.Sprintf("veza-swatch-%d", item)
	size := max(12, int(14*screenScale()))
	n, _ := strconv.ParseUint(hex, 16, 32)

	pixels := make([]byte, size*size*4)
	for i := 0; i < len(pixels); i += 4 {
		x, y := i/4%size, i/4/size
		if x == 0 || y == 0 || x == size-1 || y == size-1 {
			pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = 128, 128, 128, 255

			continue
		}

		pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = byte(n>>16), byte(n>>8), byte(n), 255
	}

	old := iup.GetHandle(name)
	iup.ImageRGBA(size, size, pixels).SetHandle(name)

	if old != 0 {
		iup.Destroy(old)
	}

	return name
}

func editSchemes(parent iup.Ihandle, own []prefs.Scheme, name, font string) ([]prefs.Scheme, string, bool) {
	own = slices.Clone(own)
	current := findScheme(allSchemes(own), name)
	saved := current
	item := 0

	choice := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=12, EXPAND=HORIZONTAL")
	items := iup.List().SetAttributes("SHOWIMAGE=YES, VISIBLELINES=10, VISIBLECOLUMNS=20, EXPAND=VERTICAL")
	preview := iup.Terminal().SetAttributes("VISIBLECOLUMNS=72, VISIBLELINES=8, EXPAND=HORIZONTAL")
	preview.SetAttribute("FONT", font)
	browser := iup.ColorBrowser().SetAttributes("RASTERSIZE=180x180")
	red, green, blue := number(0, 0, 255), number(0, 0, 255), number(0, 0, 255)
	hex := iup.Text().SetAttributes("VISIBLECOLUMNS=7, NC=6")
	remove := iup.Button("Delete").SetAttributes("PADDING=10x3")

	for i, label := range schemeItems {
		iup.SetAttributeId(items, "", i+1, label)
	}

	fill := func() {
		choice.SetAttribute("REMOVEITEM", "ALL")

		for i, n := range namesOf(allSchemes(own)) {
			iup.SetAttributeId(choice, "", i+1, n)

			if n == current.Name {
				choice.SetAttribute("VALUE", i+1)
			}
		}

		remove.SetAttribute("ACTIVE", yesNo(!builtin(current.Name)))
	}

	show := func() {
		c := shownColor(current, item)
		n, _ := strconv.ParseUint(c, 16, 32)

		browser.SetAttribute("RGB", rgb(c))
		red.SetAttribute("SPINVALUE", int(n>>16&0xFF))
		green.SetAttribute("SPINVALUE", int(n>>8&0xFF))
		blue.SetAttribute("SPINVALUE", int(n&0xFF))
		hex.SetAttribute("VALUE", c)
	}

	swatches := func() {
		for i := range schemeItems {
			iup.SetAttributeId(items, "IMAGE", i+1, swatch(i, shownColor(current, i)))
		}

		paintScheme(preview, current)
	}

	refresh := func() {
		swatches()
		show()
	}

	set := func(c string) {
		*schemeColor(&current, item) = c
		swatches()
	}

	browser.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(func(ih iup.Ihandle) int {
		var r, g, b int
		fmt.Sscanf(iup.GetAttribute(ih, "RGB"), "%d %d %d", &r, &g, &b)

		c := hexOf(r, g, b)
		set(c)
		red.SetAttribute("SPINVALUE", r)
		green.SetAttribute("SPINVALUE", g)
		blue.SetAttribute("SPINVALUE", b)
		hex.SetAttribute("VALUE", c)

		return iup.DEFAULT
	}))

	for _, field := range []iup.Ihandle{red, green, blue} {
		field.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(func(iup.Ihandle) int {
			c := hexOf(red.GetInt("VALUE"), green.GetInt("VALUE"), blue.GetInt("VALUE"))
			set(c)
			browser.SetAttribute("RGB", rgb(c))
			hex.SetAttribute("VALUE", c)

			return iup.DEFAULT
		}))
	}

	hex.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(func(ih iup.Ihandle) int {
		c := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(iup.GetAttribute(ih, "VALUE")), "#"))
		if _, err := strconv.ParseUint(c, 16, 32); err != nil || len(c) != 6 {
			return iup.DEFAULT
		}

		set(c)
		n, _ := strconv.ParseUint(c, 16, 32)
		browser.SetAttribute("RGB", rgb(c))
		red.SetAttribute("SPINVALUE", int(n>>16&0xFF))
		green.SetAttribute("SPINVALUE", int(n>>8&0xFF))
		blue.SetAttribute("SPINVALUE", int(n&0xFF))

		return iup.DEFAULT
	}))

	items.SetCallback("ACTION", iup.ListActionFunc(func(_ iup.Ihandle, _ string, i, state int) int {
		if state == 1 {
			item = i - 1
			show()
		}

		return iup.DEFAULT
	}))

	choice.SetCallback("ACTION", iup.ListActionFunc(func(_ iup.Ihandle, text string, _, state int) int {
		if state == 1 {
			current = findScheme(allSchemes(own), text)
			saved = current
			refresh()
			remove.SetAttribute("ACTIVE", yesNo(!builtin(current.Name)))
		}

		return iup.DEFAULT
	}))

	keep := func() bool {
		label := "Name of the scheme"
		for {
			text, ok := askText("Save the colors", label, false)
			if text = strings.TrimSpace(text); !ok {
				return false
			}

			if text != "" && !builtin(text) {
				current.Name = text
				break
			}

			label = "Choose another name; the built-in schemes cannot be changed"
		}

		if i := slices.IndexFunc(own, func(s prefs.Scheme) bool { return s.Name == current.Name }); i >= 0 {
			own[i] = current
		} else {
			own = append(own, current)
		}

		saved = current
		fill()

		return true
	}

	revert := button("Revert", func() {
		current = saved
		refresh()
	})
	saveAs := button("Save as...", func() { keep() })
	remove.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		own = slices.DeleteFunc(own, func(s prefs.Scheme) bool { return s.Name == current.Name })
		current = builtinSchemes[0]
		saved = current
		fill()
		refresh()

		return iup.DEFAULT
	}))

	ok := iup.Button("OK").SetAttributes("PADDING=14x4")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=14x4")
	accepted := false

	ok.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		switch {
		case current == saved:
		case builtin(current.Name):
			if !keep() {
				return iup.DEFAULT
			}
		default:
			own[slices.IndexFunc(own, func(s prefs.Scheme) bool { return s.Name == current.Name })] = current
		}

		accepted = true

		return iup.CLOSE
	}))
	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))

	values := iup.GridBox(
		iup.Label("Red"), red, iup.Label("Green"), green, iup.Label("Blue"), blue, iup.Label("Hex"), hex,
	).SetAttributes("ORIENTATION=HORIZONTAL, NUMDIV=2, GAPLIN=6, GAPCOL=8, ALIGNMENTLIN=ACENTER, SIZECOL=1, SIZELIN=-1")

	dlg := iup.Dialog(iup.Vbox(
		iup.Hbox(iup.Label("Scheme"), choice, remove).SetAttributes("GAP=8, ALIGNMENT=ACENTER"),
		iup.Hbox(items, iup.Vbox(browser, values).SetAttributes("GAP=10")).SetAttributes("GAP=10"),
		preview,
		iup.Hbox(revert, saveAs, iup.Fill(), cancel, ok).SetAttributes("GAP=8"),
	).SetAttributes("NMARGIN=12x12, GAP=10"))
	dlg.SetAttributes("MINBOX=NO, MAXBOX=NO").SetAttribute("TITLE", "Terminal colors")
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", parent)
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)

	fill()
	items.SetAttribute("VALUE", 1)
	iup.Map(dlg)
	preview.SetAttribute("WRITE", previewText())
	refresh()

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
	iup.Destroy(dlg)

	for i := range schemeItems {
		if h := iup.GetHandle(fmt.Sprintf("veza-swatch-%d", i)); h != 0 {
			iup.Destroy(h)
		}
	}

	return own, current.Name, accepted
}
