package main

import (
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

func main() {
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
	updateStatus()

	iup.MainLoop()
}

func save() {
	if err := connections.Save(); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())
	}
}
