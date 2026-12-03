package main

import (
	"fmt"
	"strconv"

	"github.com/gen2brain/iup-go/iup"
)

type scheme struct {
	name       string
	foreground string
	background string
	colors     [16]string
}

var schemes = []scheme{
	{"Default", "e5e5e5", "000000", [16]string{"000000", "cd0000", "00cd00", "cdcd00", "0000ee", "cd00cd", "00cdcd", "e5e5e5",
		"7f7f7f", "ff0000", "00ff00", "ffff00", "5c5cff", "ff00ff", "00ffff", "ffffff"}},
	{"Black on white", "000000", "ffffff", [16]string{"000000", "cd0000", "00cd00", "cdcd00", "0000ee", "cd00cd", "00cdcd", "e5e5e5",
		"7f7f7f", "ff0000", "00ff00", "ffff00", "5c5cff", "ff00ff", "00ffff", "ffffff"}},
	{"Tango", "d3d7cf", "2e3436", [16]string{"2e3436", "cc0000", "4e9a06", "c4a000", "3465a4", "75507b", "06989a", "d3d7cf",
		"555753", "ef2929", "8ae234", "fce94f", "729fcf", "ad7fa8", "34e2e2", "eeeeec"}},
	{"Solarized Dark", "839496", "002b36", [16]string{"073642", "dc322f", "859900", "b58900", "268bd2", "d33682", "2aa198", "eee8d5",
		"002b36", "cb4b16", "586e75", "657b83", "839496", "6c71c4", "93a1a1", "fdf6e3"}},
	{"Solarized Light", "657b83", "fdf6e3", [16]string{"073642", "dc322f", "859900", "b58900", "268bd2", "d33682", "2aa198", "eee8d5",
		"002b36", "cb4b16", "586e75", "657b83", "839496", "6c71c4", "93a1a1", "fdf6e3"}},
	{"Dracula", "f8f8f2", "282a36", [16]string{"21222c", "ff5555", "50fa7b", "f1fa8c", "bd93f9", "ff79c6", "8be9fd", "f8f8f2",
		"6272a4", "ff6e6e", "69ff94", "ffffa5", "d6acff", "ff92df", "a4ffff", "ffffff"}},
	{"Gruvbox Dark", "ebdbb2", "282828", [16]string{"282828", "cc241d", "98971a", "d79921", "458588", "b16286", "689d6a", "a89984",
		"928374", "fb4934", "b8bb26", "fabd2f", "83a598", "d3869b", "8ec07c", "ebdbb2"}},
	{"Nord", "d8dee9", "2e3440", [16]string{"3b4252", "bf616a", "a3be8c", "ebcb8b", "81a1c1", "b48ead", "88c0d0", "e5e9f0",
		"4c566a", "bf616a", "a3be8c", "ebcb8b", "81a1c1", "b48ead", "8fbcbb", "eceff4"}},
}

func schemeNames() []string {
	names := make([]string, len(schemes))
	for i, s := range schemes {
		names[i] = s.name
	}

	return names
}

func rgb(hex string) string {
	n, _ := strconv.ParseUint(hex, 16, 32)

	return fmt.Sprintf("%d %d %d", n>>16&0xFF, n>>8&0xFF, n&0xFF)
}

func paint(term iup.Ihandle, name string) {
	chosen := schemes[0]

	for _, s := range schemes {
		if s.name == name {
			chosen = s
		}
	}

	term.SetAttribute("FGCOLOR", rgb(chosen.foreground))
	term.SetAttribute("BGCOLOR", rgb(chosen.background))

	for i, c := range chosen.colors {
		iup.SetAttributeId(term, "COLOR", i, rgb(c))
	}
}
