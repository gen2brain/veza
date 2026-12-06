package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
)

type windowState struct {
	Tree    int  `json:"tree"`
	TreeOff bool `json:"tree_hidden"`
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

const mainWindow = "MainWindow"

var windowConfig iup.Ihandle

func loadWindowConfig() {
	windowConfig = iup.Config()
	if settings.RememberWindow {
		iup.ConfigLoad(windowConfig)
	}

	if iup.ConfigGetVariableInt(windowConfig, mainWindow, "Width") == 0 {
		width, height := 1100, 720

		var sw, sh int
		if _, err := fmt.Sscanf(iup.GetGlobal("SCREENSIZE"), "%dx%d", &sw, &sh); err == nil && sw > 0 && sh > 0 {
			width, height = min(width, sw*8/10), min(height, sh*8/10)
		}

		iup.ConfigSetVariableInt(windowConfig, mainWindow, "Width", width)
		iup.ConfigSetVariableInt(windowConfig, mainWindow, "Height", height)
		iup.ConfigSetVariableInt(windowConfig, mainWindow, "Maximized", 0)
	}
}

func saveState() {
	s := loadState()

	if dlg := iup.GetHandle("dlg"); settings.RememberWindow && dlg.GetBool("VISIBLE") {
		iup.ConfigDialogClosed(windowConfig, dlg, mainWindow)
		iup.ConfigSave(windowConfig)

		s.Window = windowState{Tree: iup.GetHandle("split").GetInt("VALUE")}
		if treeWidth != 0 {
			s.Window = windowState{Tree: treeWidth, TreeOff: true}
		}
	}

	s.Open = openIDs()
	s.save()
}

func showMain(dlg iup.Ihandle, s appState, hidden bool) {
	if s.Window.Tree > 0 {
		iup.GetHandle("split").SetAttribute("VALUE", s.Window.Tree)
	}

	if hidden {
		iup.Map(dlg)
	} else {
		iup.ConfigDialogShow(windowConfig, dlg, mainWindow)
	}

	if s.Window.TreeOff {
		toggleConnections()
		treeWidth = s.Window.Tree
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
