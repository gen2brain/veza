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

func itemCount(shown, hidden int) string {
	text := fmt.Sprintf("%d items", shown)
	if hidden > 0 {
		text += fmt.Sprintf(", %d hidden", hidden)
	}

	return text
}

func fileCell(e os.FileInfo, col int) string {
	switch col {
	case 1:
		return e.Name()
	case 2:
		if e.IsDir() {
			return ""
		}

		return size(e.Size())
	case 3:
		return e.ModTime().Format("2006-01-02 15:04")
	case 4:
		return e.Mode().String()
	}

	return ""
}

func sortEntries(list []os.FileInfo, col int, descending bool) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.IsDir() != b.IsDir() {
			return a.IsDir()
		}

		var less, equal bool

		switch col {
		case 2:
			less, equal = a.Size() < b.Size(), a.Size() == b.Size()
		case 3:
			less, equal = a.ModTime().Before(b.ModTime()), a.ModTime().Equal(b.ModTime())
		case 4:
			less, equal = a.Mode() < b.Mode(), a.Mode() == b.Mode()
		}

		if col == 1 || equal {
			x, y := strings.ToLower(a.Name()), strings.ToLower(b.Name())
			less, equal = x < y, x == y

			if col != 1 {
				return less
			}
		}

		if descending {
			return !less && !equal
		}

		return less
	})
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
	table := iup.Table().SetAttributes(`NUMCOL=4, VIRTUALMODE=YES, SHOWIMAGE=YES, SELECTIONMODE=MULTIPLE, SORTABLE=YES,
		USERRESIZE=YES, SHOWGRID=NO, FOCUSFEEDBACK=NO, EXPAND=YES`)
	table.SetAttributes(map[string]string{
		"TITLE1": "Name", "TITLE2": "Size", "TITLE3": "Modified", "TITLE4": "Permissions",
		"ALIGNMENT2": "ARIGHT", "RASTERWIDTH1": "180", "RASTERWIDTH2": "70", "RASTERWIDTH3": "125",
	})
	status := iup.Label("").SetAttributes(`EXPAND=HORIZONTAL, FGCOLOR="128 128 128"`)

	var (
		all, entries []os.FileInfo
		busy, hidden bool
		sortColumn   = 1
		descending   bool
	)

	arrange := func(keep map[string]bool) {
		entries = entries[:0]

		for _, e := range all {
			if hidden || !strings.HasPrefix(e.Name(), ".") {
				entries = append(entries, e)
			}
		}

		sortEntries(entries, sortColumn, descending)
		table.SetAttribute("NUMLIN", len(entries))

		marks := make([]byte, len(entries))
		for i, e := range entries {
			marks[i] = '-'
			if keep[e.Name()] {
				marks[i] = '+'
			}
		}

		table.SetAttribute("SELECTEDLINES", string(marks))
		table.SetAttribute("REDRAW", "YES")
	}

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

		dir, all = target, found
		where.SetAttribute("VALUE", dir)
		arrange(nil)

		say(itemCount(len(entries), len(all)-len(entries)))
	}

	chosen := func() []os.FileInfo {
		var out []os.FileInfo

		for i, c := range iup.GetAttribute(table, "SELECTEDLINES") {
			if c == '+' && i < len(entries) {
				out = append(out, entries[i])
			}
		}

		return out
	}

	selected := func() os.FileInfo {
		if list := chosen(); len(list) == 1 {
			return list[0]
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
		list := chosen()
		if len(list) == 0 {
			say("Choose what to download first.")

			return
		}

		if len(list) > 1 {
			into := chooseFolder(fmt.Sprintf("Download %d items into", len(list)), "")
			if into == "" {
				return
			}

			run(fmt.Sprintf("Download of %d items", len(list)), func(progress func(string, int64)) error {
				for _, e := range list {
					if err := sshconn.Download(ctx, files, path.Join(dir, e.Name()), filepath.Join(into, e.Name()), progress); err != nil {
						return err
					}
				}

				return nil
			})

			return
		}

		e := list[0]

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
		list := chosen()
		if len(list) == 0 {
			return
		}

		what := list[0].Name()

		question := "Delete " + what + " on the remote host?"
		if list[0].IsDir() {
			question = "Delete the folder " + what + " and everything in it on the remote host?"
		}

		if len(list) > 1 {
			what = fmt.Sprintf("%d items", len(list))
			question = "Delete " + what + " on the remote host? Folders are deleted with everything in them."
		}

		if iup.Alarm("Delete", question, "Cancel", "Delete", "") != 2 {
			return
		}

		run("Deleting "+what, func(func(string, int64)) error {
			for _, e := range list {
				if err := sshconn.Remove(files, path.Join(dir, e.Name())); err != nil {
					return err
				}
			}

			return nil
		})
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

	names := func() map[string]bool {
		keep := map[string]bool{}
		for _, e := range chosen() {
			keep[e.Name()] = true
		}

		return keep
	}

	toggleHidden := func() {
		hidden = !hidden
		arrange(names())
		say(itemCount(len(entries), len(all)-len(entries)))
	}

	actions := func() {
		count := len(chosen())
		showHidden := "Show hidden files"
		if hidden {
			showHidden = "Hide hidden files"
		}

		menu := []iup.Ihandle{
			item("Refresh", func() { p.open(dir) }),
			item(showHidden, toggleHidden),
			iup.Separator(),
			item("Download...", download),
			item("Upload a file...", func() { upload(chooseFile("Upload a file", "")) }),
			item("Upload a folder...", func() { upload(chooseFolder("Upload a folder", "")) }),
			iup.Separator(),
			item("New folder...", folder),
			item("Rename...", rename),
			item("Delete", remove),
		}

		if count == 0 {
			for _, i := range []int{3, 9} {
				menu[i].SetAttribute("ACTIVE", "NO")
			}
		}

		if count != 1 {
			menu[8].SetAttribute("ACTIVE", "NO")
		}

		popup(menu)
	}

	enter := func() {
		if e := selected(); e != nil && (e.IsDir() || e.Mode()&os.ModeSymlink != 0) {
			p.open(path.Join(dir, e.Name()))
		} else if e != nil {
			download()
		}
	}

	table.SetCallback("VALUE_CB", iup.TableValueFunc(func(_ iup.Ihandle, lin, col int) string {
		if lin < 1 || lin > len(entries) {
			return ""
		}

		return fileCell(entries[lin-1], col)
	}))
	table.SetCallback("IMAGE_CB", iup.TableImageFunc(func(_ iup.Ihandle, lin, col int) string {
		if col != 1 || lin < 1 || lin > len(entries) {
			return ""
		}

		if entries[lin-1].IsDir() {
			return icon("folder")
		}

		return icon("file")
	}))
	table.SetCallback("SORT_CB", iup.TableSortFunc(func(_ iup.Ihandle, col int) int {
		if col == sortColumn {
			descending = !descending
		} else {
			sortColumn, descending = col, false
		}

		arrange(names())
		table.SetAttributeId("SORTSIGN", col, map[bool]string{false: "UP", true: "DOWN"}[descending])

		return iup.IGNORE
	}))
	table.SetCallback("CLICK_CB", iup.ClickFunc(func(_ iup.Ihandle, lin, _ int, status string) int {
		if iup.IsDouble(status) && lin >= 1 && lin <= len(entries) {
			enter()
		}

		return iup.DEFAULT
	}))
	table.SetCallback("RIGHTCLICK_CB", iup.TableRightClickFunc(func(iup.Ihandle, int, int) int {
		actions()

		return iup.DEFAULT
	}))
	table.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		switch key {
		case iup.K_CR:
			enter()
		case iup.K_BS:
			p.open(path.Dir(dir))
		case iup.K_DEL:
			remove()
		default:
			return iup.CONTINUE
		}

		return iup.IGNORE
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
		button("Actions", actions).SetAttribute("TIP", "Download, upload, new folder, rename, delete, hidden files (also a right click in the list)"),
		p.follow,
		iup.Fill(),
		button("Close", closed).SetAttribute("TIP", "Close the file pane; a running transfer is stopped"),
	).SetAttributes("NGAP=6, ALIGNMENT=ACENTER")

	p.box = iup.Vbox(top, bar, table, status).SetAttributes("NMARGIN=6x6, NGAP=6")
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
