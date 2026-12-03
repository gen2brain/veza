package main

import (
	"flag"
	"log"
	"path/filepath"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
)

const (
	appName = "veza"
	appID   = "io.github.gen2brain.veza"
)

var connections *store.Store

func init() { iup.EntryPoint(main) }

type names []string

func (n *names) String() string { return "" }

func (n *names) Set(v string) error {
	*n = append(*n, v)

	return nil
}

func main() {
	var start names

	flag.Var(&start, "connect", "open the connection with this name or identifier at start, can be repeated")
	flag.Parse()

	iup.Open()
	defer iup.Close()

	iup.SetGlobal("UTF8MODE", "YES")
	iup.SetGlobal("APPNAME", appName)
	iup.SetGlobal("APPID", appID)

	var err error

	connections, err = store.Open(filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "connections.json"))
	if err != nil {
		log.Fatal(err)
	}

	dlg := mainDialog()
	initMainLoop(dlg)
	dlg.SetCallback("CLOSE_CB", iup.CloseFunc(func(iup.Ihandle) int {
		closeSessions()

		return iup.CLOSE
	}))

	openShell("Shell", "")

	iup.Show(dlg)
	fillTree()

	for _, name := range start {
		if n := lookup(name); n != nil {
			connect(n)
		} else {
			log.Printf("no connection named %q", name)
		}
	}

	updateStatus()

	iup.MainLoop()
}

func save() {
	if err := connections.Save(); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())
	}
}

func lookup(name string) *store.Node {
	if n := connections.Find(name); n != nil {
		return n
	}

	var found *store.Node

	connections.Root.Walk(func(n *store.Node) {
		if found == nil && n.Kind == store.Connection && n.Name == name {
			found = n
		}
	})

	return found
}
