package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
)

const recentLimit = 12

type visit struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
}

var recent []visit

func recentPath() string {
	return filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "recent.json")
}

func loadRecent() {
	data, err := os.ReadFile(recentPath())
	if err != nil {
		return
	}

	json.Unmarshal(data, &recent)
}

func remember(n *store.Node) {
	if n == nil || n.Volatile || n.ID == "" || connections.Find(n.ID) == nil {
		return
	}

	recent = slices.DeleteFunc(recent, func(v visit) bool { return v.ID == n.ID })
	recent = append([]visit{{ID: n.ID, Time: time.Now()}}, recent...)

	if len(recent) > recentLimit {
		recent = recent[:recentLimit]
	}

	data, err := json.MarshalIndent(recent, "", "\t")
	if err != nil {
		return
	}

	path := recentPath()
	os.MkdirAll(filepath.Dir(path), 0o700)

	tmp := path + ".new"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, path)
	}

	trayMenu()
}

func favorites() []*store.Node {
	var out []*store.Node

	connections.Root.Walk(func(n *store.Node) {
		if n.Kind == store.Connection && n.Favorite {
			out = append(out, n)
		}
	})

	return out
}

func ago(t time.Time) string {
	d := time.Since(t)

	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", d/time.Minute)
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", d/time.Hour)
	}

	return t.Format("2 Jan")
}

func quickEntries(open func(n *store.Node)) []iup.Ihandle {
	var entries []iup.Ihandle

	for _, n := range favorites() {
		entries = append(entries, item("★ "+n.Name, func() { open(n) }))
	}

	added := false

	for _, v := range recent {
		n := connections.Find(v.ID)
		if n == nil || n.Favorite {
			continue
		}

		if !added && len(entries) > 0 {
			entries = append(entries, iup.Separator())
		}

		added = true
		entries = append(entries, item(n.Name+"    "+ago(v.Time), func() { open(n) }))
	}

	return entries
}

func recentMenu() iup.Ihandle {
	entries := quickEntries(connect)
	if len(entries) == 0 {
		entries = []iup.Ihandle{iup.MenuItem("Nothing opened yet").SetAttribute("ACTIVE", "NO")}
	}

	return iup.Menu(entries...)
}
