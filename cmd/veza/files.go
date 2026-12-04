package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gen2brain/iup-go/iup"
	"github.com/pkg/sftp"

	"github.com/gen2brain/veza/internal/sshconn"
)

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f kB", float64(n)/(1<<10))
	}

	return fmt.Sprintf("%d B", n)
}

type filePane struct {
	box    iup.Ihandle
	files  *sftp.Client
	stop   context.CancelFunc
	follow iup.Ihandle
	open   func(target string)
	say    func(text string)
	host   string
	pinned bool
}

func (p *filePane) shut() {
	p.stop()
	p.files.Close()
}

func (p *filePane) track(dir, host string) {
	if !p.pinned {
		p.host, p.pinned = host, true
	}

	switch {
	case !isOn(p.follow):
	case host != p.host && host == "":
		p.say("Not following: the shell is on this computer")
	case host != p.host:
		p.say("Not following: the shell is on " + host)
	default:
		p.open(dir)
	}
}

func chooseFolder(title, directory string) string {
	dlg := iup.FileDlg().SetAttributes("DIALOGTYPE=DIR, SHOWHIDDEN=YES, NOCHANGEDIR=YES").SetAttribute("TITLE", title)

	if info, err := os.Stat(directory); err == nil && info.IsDir() {
		dlg.SetAttribute("DIRECTORY", directory)
	}

	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))

	defer iup.Destroy(dlg)

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

	if dlg.GetInt("STATUS") == -1 {
		return ""
	}

	return iup.GetAttribute(dlg, "VALUE")
}

func newFilePane(title string, client *sshconn.Client, start string, closed func()) (*filePane, error) {
	files, err := client.Files()
	if err != nil {
		return nil, err
	}

	dir := start
	if dir == "" {
		if dir, err = files.Getwd(); err != nil {
			dir = "."
		}
	}

	ctx, stop := context.WithCancel(context.Background())
	p := &filePane{files: files, stop: stop}

	where := iup.Text().SetAttributes("EXPAND=HORIZONTAL, VISIBLECOLUMNS=10")
	list := iup.List().SetAttributes("EXPAND=YES, VISIBLELINES=4, VISIBLECOLUMNS=10, FONTFACE=Monospace")
	status := iup.Label("").SetAttributes(`EXPAND=HORIZONTAL, FGCOLOR="128 128 128"`)

	var (
		entries []os.FileInfo
		busy    bool
	)

	say := func(text string) { status.SetAttribute("TITLE", text) }
	p.say = say
	announce := func(text string) {
		if settings.Notify && focused == 0 {
			notify(title, text, nil, nil)
		}
	}

	p.open = func(target string) {
		if busy {
			return
		}

		found, err := files.ReadDir(target)
		if err != nil {
			say(err.Error())

			return
		}

		sort.Slice(found, func(i, j int) bool {
			if found[i].IsDir() != found[j].IsDir() {
				return found[i].IsDir()
			}

			return strings.ToLower(found[i].Name()) < strings.ToLower(found[j].Name())
		})

		dir, entries = target, found
		where.SetAttribute("VALUE", dir)
		list.SetAttribute("REMOVEITEM", "ALL")

		for i, e := range entries {
			name, detail := e.Name(), size(e.Size())
			if e.IsDir() {
				name, detail = name+"/", ""
			}

			if r := []rune(name); len(r) > 20 {
				name = string(r[:19]) + "…"
			}

			iup.SetAttributeId(list, "", i+1, fmt.Sprintf("%-20s %8s  %s", name, detail, e.ModTime().Format("2006-01-02 15:04")))
		}

		say(fmt.Sprintf("%d items", len(entries)))
	}

	selected := func() os.FileInfo {
		if v := list.GetInt("VALUE"); v >= 1 && v <= len(entries) {
			return entries[v-1]
		}

		return nil
	}

	run := func(what string, work func(progress func(name string, done int64)) error) {
		if busy {
			say("A transfer is running; wait for it to finish.")

			return
		}

		busy = true
		say(what + "...")

		go func() {
			var last time.Time

			err := work(func(name string, done int64) {
				if time.Since(last) < 200*time.Millisecond {
					return
				}

				last = time.Now()

				onMain(func() {
					if ctx.Err() == nil {
						say(fmt.Sprintf("%s: %s, %s", what, name, size(done)))
					}
				})
			})

			onMain(func() {
				if ctx.Err() != nil {
					return
				}

				busy = false

				if err != nil {
					say(what + " failed: " + err.Error())
					announce(what + " failed: " + err.Error())

					return
				}

				p.open(dir)
				say(what + " finished")
				announce(what + " finished")
			})
		}()
	}

	download := func() {
		e := selected()
		if e == nil {
			say("Choose what to download first.")

			return
		}

		var local string

		if e.IsDir() {
			if local = chooseFolder("Download "+e.Name()+" into", ""); local != "" {
				local = filepath.Join(local, e.Name())
			}
		} else {
			dlg := iup.FileDlg().SetAttributes("DIALOGTYPE=SAVE, NOCHANGEDIR=YES").SetAttribute("TITLE", "Download to").SetAttribute("FILE", e.Name())
			iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))

			defer iup.Destroy(dlg)

			iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

			if dlg.GetInt("STATUS") != -1 {
				local = iup.GetAttribute(dlg, "VALUE")
			}
		}

		if local == "" {
			return
		}

		remote := path.Join(dir, e.Name())

		run("Download of "+e.Name(), func(progress func(string, int64)) error {
			return sshconn.Download(ctx, files, remote, local, progress)
		})
	}

	upload := func(local string) {
		if local == "" {
			return
		}

		remote := path.Join(dir, filepath.Base(local))

		if _, err := files.Stat(remote); err == nil &&
			iup.Alarm("Upload", filepath.Base(local)+" is already there. Replace it?", "Cancel", "Replace", "") != 2 {
			return
		}

		run("Upload of "+filepath.Base(local), func(progress func(string, int64)) error {
			return sshconn.Upload(ctx, files, local, remote, progress)
		})
	}

	remove := func() {
		e := selected()
		if e == nil {
			return
		}

		question := "Delete " + e.Name() + " on the remote host?"
		if e.IsDir() {
			question = "Delete the folder " + e.Name() + " and everything in it on the remote host?"
		}

		if iup.Alarm("Delete", question, "Cancel", "Delete", "") != 2 {
			return
		}

		target := path.Join(dir, e.Name())

		run("Deleting "+e.Name(), func(func(string, int64)) error { return sshconn.Remove(files, target) })
	}

	folder := func() {
		name, ok := askText("New folder", "Name of the folder in "+dir, false)
		if !ok || strings.TrimSpace(name) == "" {
			return
		}

		if err := files.Mkdir(path.Join(dir, strings.TrimSpace(name))); err != nil {
			say(err.Error())

			return
		}

		p.open(dir)
	}

	rename := func() {
		e := selected()
		if e == nil {
			return
		}

		name, ok := askText("Rename", "New name of "+e.Name(), false)
		if name = strings.TrimSpace(name); !ok || name == "" || name == e.Name() {
			return
		}

		if err := files.Rename(path.Join(dir, e.Name()), path.Join(dir, name)); err != nil {
			say(err.Error())

			return
		}

		p.open(dir)
	}

	actions := func() {
		entries := []iup.Ihandle{
			item("Refresh", func() { p.open(dir) }),
			item("Download...", download),
			item("Upload a file...", func() { upload(chooseFile("Upload a file", "")) }),
			item("Upload a folder...", func() { upload(chooseFolder("Upload a folder", "")) }),
			iup.Separator(),
			item("New folder...", folder),
			item("Rename...", rename),
			item("Delete", remove),
		}

		if selected() == nil {
			for _, i := range []int{1, 6, 7} {
				entries[i].SetAttribute("ACTIVE", "NO")
			}
		}

		popup(entries)
	}

	list.SetCallback("DBLCLICK_CB", iup.DblclickFunc(func(iup.Ihandle, int, string) int {
		if e := selected(); e != nil && (e.IsDir() || e.Mode()&os.ModeSymlink != 0) {
			p.open(path.Join(dir, e.Name()))
		} else if e != nil {
			download()
		}

		return iup.DEFAULT
	}))
	list.SetCallback("BUTTON_CB", iup.ButtonFunc(func(_ iup.Ihandle, button, pressed, x, y int, _ string) int {
		if button == iup.BUTTON3 && pressed == 0 {
			if pos := iup.ConvertXYToPos(list, x, y); pos >= 1 {
				list.SetAttribute("VALUE", pos)
			}

			actions()
		}

		return iup.DEFAULT
	}))
	where.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		if key == iup.K_CR {
			p.open(strings.TrimSpace(iup.GetAttribute(where, "VALUE")))

			return iup.IGNORE
		}

		return iup.CONTINUE
	}))

	p.follow = iup.Toggle("Follow").SetAttribute("TIP", "Show the folder the terminal is in, when the shell reports it")

	top := iup.Hbox(
		where,
		button("Up", func() { p.open(path.Dir(dir)) }).SetAttribute("TIP", "The folder that contains this one"),
	).SetAttributes("NGAP=4, ALIGNMENT=ACENTER")

	bar := iup.Hbox(
		button("Actions", actions).SetAttribute("TIP", "Download, upload, new folder, rename, delete (also a right click in the list)"),
		p.follow,
		iup.Fill(),
		button("Close", closed).SetAttribute("TIP", "Close the file pane; a running transfer is stopped"),
	).SetAttributes("NGAP=6, ALIGNMENT=ACENTER")

	p.box = iup.Vbox(top, bar, list, status).SetAttributes("NMARGIN=6x6, NGAP=6")
	p.open(dir)

	return p, nil
}

func (t *streamTab) toggleFiles() {
	split := t.view

	closePane := func() {
		if t.pane == nil {
			return
		}

		t.pane.shut()
		iup.Destroy(t.pane.box)
		t.pane = nil

		split.SetAttribute("BARSIZE", 0)
		split.SetAttribute("VALUE", 1000)
		iup.Refresh(split)
		iup.SetFocus(t.term)
	}

	if t.pane != nil {
		closePane()

		return
	}

	client := t.remote()
	if client == nil {
		say("The session is not connected.")

		return
	}

	pane, err := newFilePane(t.title, client, iup.GetAttribute(t.term, "CURRENTDIR"), closePane)
	if err == nil && iup.GetAttribute(t.term, "CURRENTDIR") != "" {
		pane.host, pane.pinned = iup.GetAttribute(t.term, "CURRENTHOST"), true
	}

	if err != nil {
		iup.MessageError(iup.GetHandle("dlg"), "The host does not offer file transfer: "+err.Error())

		return
	}

	t.pane = pane

	iup.Append(t.holder, pane.box)
	iup.Map(pane.box)
	split.SetAttribute("BARSIZE", 5)
	split.SetAttribute("VALUE", 600)
	iup.Refresh(split)
}
