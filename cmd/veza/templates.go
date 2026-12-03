package main

import (
	"strings"

	"github.com/gen2brain/iup-go/iup"
)

type template struct {
	name  string
	rules []string
}

var templates = []template{
	{"Password prompt", []string{`(?i)password:\s*$ => <PASS>`}},
	{"Login and password prompts", []string{`(?i)(login|username):\s*$ => <USER>`, `(?i)password:\s*$ => <PASS>`}},
	{"Become root with sudo", []string{`[$#>] ?$ => sudo -i`, `(?i)\[sudo\].*:\s*$ => <PASS>`}},
	{"Cisco: enable and no paging", []string{`>\s*$ => enable`, `(?i)password:\s*$ => <PASS>`, `#\s*$ => terminal length 0`}},
	{"Accept a yes/no question", []string{`\(yes/no(/\[fingerprint\])?\)\?\s*$ => yes`}},
}

func templateButton(target iup.Ihandle) iup.Ihandle {
	b := iup.Button("Insert a template...").SetAttributes("PADDING=6x2")
	b.SetAttribute("TIP", "Adds ready-made rules for common prompts to the end of the list")
	b.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		var entries []iup.Ihandle

		for _, t := range templates {
			entries = append(entries, item(t.name, func() {
				text := strings.TrimRight(iup.GetAttribute(target, "VALUE"), "\n")
				if text != "" {
					text += "\n"
				}

				target.SetAttribute("VALUE", text+strings.Join(t.rules, "\n"))
			}))
		}

		menu := iup.Menu(entries...)
		iup.Popup(menu, iup.MOUSEPOS, iup.MOUSEPOS)
		iup.Destroy(menu)

		return iup.DEFAULT
	}))

	return b
}
