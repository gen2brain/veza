package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
)

type windowState struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized"`
	Tree      int  `json:"tree"`
	TreeOff   bool `json:"tree_hidden"`
}

type appState struct {
	Window windowState `json:"window"`
	Open   []string    `json:"open,omitempty"`
}

func statePath() string {
	return filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "state.json")
}

func loadState() appState {
	var s appState

	if data, err := os.ReadFile(statePath()); err == nil {
		json.Unmarshal(data, &s)
	}

	return s
}

func (s appState) save() {
	data, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return
	}

	path := statePath()
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}

	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, path)
	}
}

func openIDs() []string {
	var ids []string

	for _, s := range sessions {
		if s.node != nil && !s.node.Volatile && nodeByID(s.node.ID) != nil {
			ids = append(ids, s.node.ID)
		}
	}

	return ids
}

func nodeByID(id string) *store.Node {
	if n := connections.Find(id); n != nil && n.Kind == store.Connection {
		return n
	}

	return nil
}

func windowSize() string {
	if runtime.GOOS == "windows" {
		return "RASTERSIZE"
	}

	return "CLIENTSIZE"
}

func currentWindow() windowState {
	dlg := iup.GetHandle("dlg")
	split := iup.GetHandle("split")

	w := windowState{Maximized: dlg.GetBool("MAXIMIZED")}
	fmt.Sscanf(iup.GetAttribute(dlg, "SCREENPOSITION"), "%d,%d", &w.X, &w.Y)
	fmt.Sscanf(iup.GetAttribute(dlg, windowSize()), "%dx%d", &w.Width, &w.Height)

	w.Tree = split.GetInt("VALUE")
	if treeWidth != 0 {
		w.Tree, w.TreeOff = treeWidth, true
	}

	return w
}

func saveState() {
	s := loadState()

	if dlg := iup.GetHandle("dlg"); settings.RememberWindow && dlg.GetBool("VISIBLE") {
		w := currentWindow()
		if w.Maximized && s.Window.Width > 0 {
			w.X, w.Y, w.Width, w.Height = s.Window.X, s.Window.Y, s.Window.Width, s.Window.Height
		}

		s.Window = w
	}

	s.Open = openIDs()
	s.save()
}

func clampToScreens(x, y int) (int, int) {
	var left, top, width, height int

	if iup.GetGlobal("MONITORSCOUNT") != "1" {
		fmt.Sscanf(iup.GetGlobal("VIRTUALSCREEN"), "%d %d %d %d", &left, &top, &width, &height)
	} else {
		fmt.Sscanf(iup.GetGlobal("SCREENSIZE"), "%dx%d", &width, &height)
	}

	if x < left || x > left+width {
		x = left
	}

	if y < top || y > top+height {
		y = top
	}

	return x, y
}

func showMain(dlg iup.Ihandle, s appState, hidden bool) {
	w := s.Window

	if !settings.RememberWindow || w.Width < 200 || w.Height < 150 {
		if hidden {
			iup.Map(dlg)
		} else {
			iup.Show(dlg)
		}

		return
	}

	if runtime.GOOS != "windows" {
		iup.Map(dlg)
	}

	dlg.SetAttribute(windowSize(), fmt.Sprintf("%dx%d", w.Width, w.Height))

	if w.Tree > 0 {
		iup.GetHandle("split").SetAttribute("VALUE", w.Tree)
	}

	switch {
	case hidden:
		iup.Map(dlg)
	case w.Maximized:
		dlg.SetAttribute("PLACEMENT", "MAXIMIZED")
		iup.Show(dlg)
	default:
		x, y := clampToScreens(w.X, w.Y)
		iup.ShowXY(dlg, x, y)
	}

	iup.SetAttribute(dlg, "USERSIZE", nil)

	if w.TreeOff {
		toggleConnections()
		treeWidth = w.Tree
	}
}

func restoreTabs(s appState) {
	if !settings.RestoreTabs {
		return
	}

	for _, id := range s.Open {
		if n := nodeByID(id); n != nil {
			connect(n)
		}
	}
}
