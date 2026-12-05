package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/kdbx"
	"github.com/gen2brain/veza/internal/store"
)

const keepassTries = 3

var keepass struct {
	mu       sync.Mutex
	db       *kdbx.DB
	file     string
	key      string
	stamp    time.Time
	password string
}

type asker func(label string) (string, bool)

func askHere(label string) (string, bool) {
	return askText("KeePass", label, true)
}

func askFromSession(label string) (string, bool) {
	return askMain(func() answer {
		v, ok := askText("KeePass", label, true)

		return answer{v, ok}
	}).unpack()
}

func keepassDB(ask asker) (*kdbx.DB, error) {
	file, key := settings.KeePassFile, settings.KeePassKey
	if file == "" {
		return nil, errors.New("No KeePass database is set in the preferences.")
	}

	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}

	keepass.mu.Lock()
	db, known, password := keepass.db, keepass.db != nil && keepass.file == file && keepass.key == key, keepass.password
	fresh := known && keepass.stamp.Equal(info.ModTime())
	keepass.mu.Unlock()

	if fresh {
		return db, nil
	}

	keep := func(db *kdbx.DB, password string) {
		keepass.mu.Lock()
		keepass.db, keepass.file, keepass.key, keepass.stamp, keepass.password = db, file, key, info.ModTime(), password
		keepass.mu.Unlock()
	}

	if known {
		if db, err := kdbx.Open(file, password, key); err == nil {
			keep(db, password)

			return db, nil
		}
	}

	keepass.mu.Lock()
	keepass.db = nil
	keepass.mu.Unlock()

	label := "Master password of " + filepath.Base(file)

	for range keepassTries {
		password, ok := ask(label)
		if !ok {
			return nil, context.Canceled
		}

		db, err := kdbx.Open(file, password, key)
		if errors.Is(err, kdbx.ErrCredentials) {
			label = "That did not open it. Master password of " + filepath.Base(file)

			continue
		}

		if err != nil {
			return nil, err
		}

		keep(db, password)

		return db, nil
	}

	return nil, kdbx.ErrCredentials
}

func keepassPassword(n *store.Node, ask asker) (string, error) {
	id := n.Resolve().Entry
	if id == "" {
		return "", errors.New("No KeePass entry is chosen for " + n.Name + ".")
	}

	db, err := keepassDB(ask)
	if err != nil {
		return "", err
	}

	entry, err := db.Entry(id)
	if err != nil {
		return "", errors.New("The KeePass entry chosen for " + n.Name + " is not in the database any more.")
	}

	return entry.Password, nil
}

func keepassReady(nodes ...*store.Node) bool {
	for _, n := range nodes {
		if n.Resolve().Password != store.KeePass {
			continue
		}

		if _, err := keepassDB(askHere); err != nil {
			if !errors.Is(err, context.Canceled) {
				iup.MessageError(iup.GetHandle("dlg"), keepassError(err))
			}

			return false
		}

		break
	}

	return true
}

func keepassUser(s store.Settings) string {
	if s.Password != store.KeePass || s.Entry == "" {
		return ""
	}

	keepass.mu.Lock()
	db := keepass.db
	keepass.mu.Unlock()

	if db == nil {
		return ""
	}

	entry, _ := db.Entry(s.Entry)

	return entry.User
}

func loginUser(n *store.Node) string {
	s := n.Resolve()
	if s.User != "" {
		return s.User
	}

	return keepassUser(s)
}

func entryTitle(e kdbx.Entry) string {
	title := strings.Join(e.Path, " / ")
	if e.User != "" {
		title += "  (" + e.User + ")"
	}

	return title
}

func chooseEntry() (kdbx.Entry, bool) {
	db, err := keepassDB(askHere)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			iup.MessageError(iup.GetHandle("dlg"), keepassError(err))
		}

		return kdbx.Entry{}, false
	}

	filter := iup.Text().SetAttributes("EXPAND=HORIZONTAL").SetAttribute("CUEBANNER", "Search by name, user or address")
	list := iup.List().SetAttributes("EXPAND=YES, VISIBLELINES=12, VISIBLECOLUMNS=36")

	var shown []kdbx.Entry

	fill := func() {
		shown = db.Find(iup.GetAttribute(filter, "VALUE"))
		list.SetAttribute("REMOVEITEM", "ALL")

		for i, e := range shown {
			iup.SetAttributeId(list, "", i+1, entryTitle(e))
		}

		if len(shown) > 0 {
			list.SetAttribute("VALUE", 1)
		}
	}

	fill()

	filter.SetCallback("VALUECHANGED_CB", iup.ValueChangedFunc(func(iup.Ihandle) int {
		fill()

		return iup.DEFAULT
	}))

	var picked *kdbx.Entry

	accept := func() int {
		if v := list.GetInt("VALUE"); v >= 1 && v <= len(shown) {
			picked = &shown[v-1]

			return iup.CLOSE
		}

		return iup.DEFAULT
	}

	ok := iup.Button("Choose").SetAttributes("PADDING=14x4")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=14x4")

	ok.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return accept() }))
	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))
	list.SetCallback("DBLCLICK_CB", iup.DblclickFunc(func(iup.Ihandle, int, string) int { return accept() }))

	dlg := iup.Dialog(iup.Vbox(
		filter,
		list,
		iup.Hbox(iup.Fill(), cancel, ok).SetAttributes("GAP=8"),
	).SetAttributes("NMARGIN=10x10, GAP=8"))
	dlg.SetAttributes("MINBOX=NO, MAXBOX=NO, SHRINK=YES").SetAttribute("TITLE", "KeePass entry")
	iup.SetAttributeHandle(dlg, "DEFAULTENTER", ok)
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
	iup.Destroy(dlg)

	if picked == nil {
		return kdbx.Entry{}, false
	}

	return *picked, true
}

func keepassError(err error) string {
	if errors.Is(err, kdbx.ErrCredentials) {
		return "The KeePass database did not open with that password."
	}

	return err.Error()
}
