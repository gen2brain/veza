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
	{"Arista: enable and no paging", []string{`>\s*$ => enable`, `#\s*$ => terminal length 0`}},
	{"Juniper: no paging", []string{`>\s*$ => set cli screen-length 0`}},
	{"Huawei: no paging", []string{`>\s*$ => screen-length 0 temporary`}},
	{"HPE Aruba: skip the banner and no paging", []string{`(?i)press any key to continue =>`, `#\s*$ => no page`}},
	{"MikroTik: decline the license question", []string{`(?i)software license\? \[y/n\]:?\s*$ => n`}},
	{"Accept a yes/no question", []string{`\(yes/no(/\[fingerprint\])?\)\?\s*$ => yes`}},
}

func templateButton(target iup.Ihandle) iup.Ihandle {
	b := iup.Button("Insert a template...").SetAttributes("PADDING=6x2")
	b.SetAttribute("TIP", "Adds ready-made rules for common prompts to the end of the list")
	b.SetCallback("ACTION", iup.ActionFunc(func(ih iup.Ihandle) int {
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

		popupBelow(ih, iup.Menu(entries...))

		return iup.DEFAULT
	}))

	return b
}
