package main

import (
	"context"
	"errors"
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

func transferText(name string, done, total int64, spent time.Duration) string {
	if total <= 0 {
		return name + ", " + size(done)
	}

	text := fmt.Sprintf("%d%%, %s of %s", min(done*100/total, 100), size(done), size(total))

	if spent >= time.Second && done > 0 {
		rate := float64(done) / spent.Seconds()
		left := time.Duration(float64(max(total-done, 0)) / rate * float64(time.Second))
		text += fmt.Sprintf(", %s/s, %s left", size(int64(rate)), elapsed(left.Round(time.Second)))
	}

	return text
}

func countText(name string, done, total int64, _ time.Duration) string {
	return fmt.Sprintf("%s, %d of %d", name, done, total)
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

func replaceQuestion(names []string) string {
	if len(names) == 1 {
		return names[0] + " is already there. Replace it?"
	}

	shown := names
	if len(shown) > 5 {
		shown = shown[:5]
	}

	text := fmt.Sprintf("%d of these are already there: %s", len(names), strings.Join(shown, ", "))
	if len(names) > len(shown) {
		text += fmt.Sprintf(" and %d more", len(names)-len(shown))
	}

	return text + ". Replace them?"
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

func newFilePane(title string, files *sftp.Client, dir string, closed func(), typeIn func(text string)) *filePane {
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
		reading      int
		stopJob      context.CancelFunc
		downloaded   string
	)

	bar := iup.ProgressBar().SetAttributes("EXPAND=HORIZONTAL")
	stopButton := button("Cancel", func() {
		if stopJob != nil {
			stopJob()
		}
	}).SetAttribute("TIP", "Stop the transfer")
	progress := iup.Hbox(bar, stopButton).SetAttributes("NGAP=6, ALIGNMENT=ACENTER, VISIBLE=NO, FLOATING=YES")

	showProgress := func(on bool) {
		progress.SetAttribute("VISIBLE", yesNo(on))
		progress.SetAttribute("FLOATING", yesNo(!on))
		iup.Refresh(progress)
	}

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

	say := func(text string) {
		lines := strings.Count(iup.GetAttribute(status, "TITLE"), "\n")
		status.SetAttribute("TITLE", text)

		if strings.Count(text, "\n") != lines {
			iup.Refresh(status)
		}
	}
	p.say = say
	announce := func(text string) {
		if settings.Notify && !iup.GetHandle("dlg").GetBool("ACTIVEWINDOW") {
			notify(title, text, nil, nil)
		}
	}

	load := func(target, after string) {
		reading++
		mine := reading

		if !busy && after == "" {
			say("Reading " + target + "...")
		}

		go func() {
			found, err := files.ReadDir(target)

			onMain(func() {
				if ctx.Err() != nil || mine != reading {
					return
				}

				if err != nil {
					say(err.Error())

					return
				}

				dir, all = target, found
				where.SetAttribute("VALUE", dir)
				arrange(nil)

				switch {
				case after != "":
					say(after)
				case !busy:
					say(itemCount(len(entries), len(all)-len(entries)))
				}
			})
		}()
	}

	p.open = func(target string) { load(target, "") }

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

	run := func(what string, total func(context.Context) (int64, error), describe func(name string, done, total int64, spent time.Duration) string,
		work func(context.Context, func(name string, done int64)) error) {
		if busy {
			say("A transfer is running; wait for it to finish or cancel it.")

			return
		}

		job, cancel := context.WithCancel(ctx)
		busy, stopJob = true, cancel

		bar.SetAttribute("VALUE", 0)
		showProgress(true)
		say(what + "...")

		go func() {
			size := int64(-1)
			if total != nil {
				if n, err := total(job); err == nil {
					size = n
				}
			}

			start := time.Now()

			var last time.Time

			err := work(job, func(name string, done int64) {
				if time.Since(last) < 200*time.Millisecond {
					return
				}

				last = time.Now()
				text := describe(name, done, size, time.Since(start))

				onMain(func() {
					if job.Err() != nil {
						return
					}

					say(what + "\n" + text)

					if size > 0 {
						bar.SetAttribute("VALUE", min(float64(done)/float64(size), 1))
					}
				})
			})

			onMain(func() {
				cancel()

				if ctx.Err() != nil {
					return
				}

				busy, stopJob = false, nil
				showProgress(false)

				switch {
				case errors.Is(err, context.Canceled):
					load(dir, what+" stopped")
				case err != nil:
					load(dir, what+" failed: "+err.Error())
					announce(what + " failed: " + err.Error())
				default:
					load(dir, what+" finished")
					announce(what + " finished")
				}
			})
		}()
	}

	transfer := func(what string, total func(context.Context) (int64, error), work func(context.Context, func(string, int64)) error) {
		run(what, total, transferText, work)
	}

	download := func() {
		list := chosen()
		if len(list) == 0 {
			say("Choose what to download first.")

			return
		}

		for _, e := range list {
			if !sshconn.LocalName(e.Name()) {
				say(fmt.Sprintf("%q cannot be saved under that name here.", e.Name()))

				return
			}
		}

		if len(list) > 1 {
			into := chooseFolder(fmt.Sprintf("Download %d items into", len(list)), "")
			if into == "" {
				return
			}

			here := dir
			downloaded = into

			transfer(fmt.Sprintf("Download of %d items", len(list)), func(job context.Context) (int64, error) {
				var sum int64

				for _, e := range list {
					n, err := sshconn.RemoteSize(job, files, path.Join(here, e.Name()))
					if err != nil {
						return 0, err
					}

					sum += n
				}

				return sum, nil
			}, func(job context.Context, progress func(string, int64)) error {
				var base int64

				for _, e := range list {
					var last int64

					if err := sshconn.Download(job, files, path.Join(here, e.Name()), filepath.Join(into, e.Name()), func(name string, done int64) {
						last = done
						progress(name, base+done)
					}); err != nil {
						return err
					}

					base += last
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
		downloaded = filepath.Dir(local)

		transfer("Download of "+e.Name(), func(job context.Context) (int64, error) {
			return sshconn.RemoteSize(job, files, remote)
		}, func(job context.Context, progress func(string, int64)) error {
			return sshconn.Download(job, files, remote, local, progress)
		})
	}

	upload := func(locals ...string) {
		var list []string

		for _, local := range locals {
			if local != "" {
				list = append(list, local)
			}
		}

		if len(list) == 0 {
			return
		}

		here := dir

		what := "Upload of " + filepath.Base(list[0])
		if len(list) > 1 {
			what = fmt.Sprintf("Upload of %d items", len(list))
		}

		go func() {
			var there []string

			for _, local := range list {
				if _, err := files.Stat(path.Join(here, filepath.Base(local))); err == nil {
					there = append(there, filepath.Base(local))
				}
			}

			onMain(func() {
				if ctx.Err() != nil {
					return
				}

				if len(there) > 0 && iup.Alarm("Upload", replaceQuestion(there), "Cancel", "Replace", "") != 2 {
					return
				}

				transfer(what, func(context.Context) (int64, error) {
					var sum int64

					for _, local := range list {
						n, err := sshconn.LocalSize(local)
						if err != nil {
							return 0, err
						}

						sum += n
					}

					return sum, nil
				}, func(job context.Context, progress func(string, int64)) error {
					var base int64

					for _, local := range list {
						var last int64

						if err := sshconn.Upload(job, files, local, path.Join(here, filepath.Base(local)), func(name string, done int64) {
							last = done
							progress(name, base+done)
						}); err != nil {
							return err
						}

						base += last
					}

					return nil
				})
			})
		}()
	}

	var dropped []string

	table.SetCallback("MAP_CB", iup.MapFunc(func(ih iup.Ihandle) int {
		ih.SetAttribute("DROPFILESTARGET", "YES")

		return iup.DEFAULT
	}))

	table.SetCallback("DROPFILES_CB", iup.DropFilesFunc(func(_ iup.Ihandle, name string, num, _, _ int) int {
		dropped = append(dropped, name)

		if num == 0 {
			list := dropped
			dropped = nil

			onMain(func() { upload(list...) })
		}

		return iup.DEFAULT
	}))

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

		here := dir

		run("Deleting "+what, func(context.Context) (int64, error) { return int64(len(list)), nil }, countText,
			func(job context.Context, progress func(string, int64)) error {
				for i, e := range list {
					if err := sshconn.Remove(job, files, path.Join(here, e.Name())); err != nil {
						return err
					}

					progress(e.Name(), int64(i+1))
				}

				return nil
			})
	}

	folder := func() {
		name, ok := askText("New folder", "Name of the folder in "+dir, false)
		if !ok || strings.TrimSpace(name) == "" {
			return
		}

		here := dir

		go func() {
			err := files.Mkdir(path.Join(here, strings.TrimSpace(name)))

			onMain(func() {
				if ctx.Err() != nil {
					return
				}

				if err != nil {
					say(err.Error())

					return
				}

				p.open(here)
			})
		}()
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

		here := dir

		go func() {
			err := files.Rename(path.Join(here, e.Name()), path.Join(here, name))

			onMain(func() {
				if ctx.Err() != nil {
					return
				}

				if err != nil {
					say(err.Error())

					return
				}

				p.open(here)
			})
		}()
	}

	names := func() map[string]bool {
		keep := map[string]bool{}
		for _, e := range chosen() {
			keep[e.Name()] = true
		}

		return keep
	}

	target := func() string {
		if e := selected(); e != nil {
			return path.Join(dir, e.Name())
		}

		return dir
	}

	copyPath := func() {
		clipboard := iup.Clipboard()
		clipboard.SetAttribute("TEXT", target())
		iup.Destroy(clipboard)
		say("Copied " + target())
	}

	goThere := func() {
		there := dir
		if e := selected(); e != nil && e.IsDir() {
			there = path.Join(dir, e.Name())
		}

		typeIn("cd " + shellQuote(there) + "\r")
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
			iup.Separator(),
			item("Copy path", copyPath),
			item("Go there in the terminal", goThere),
			item("Open the download folder", func() { iup.Help(downloaded) }),
		}

		if downloaded == "" {
			menu[len(menu)-1].SetAttribute("ACTIVE", "NO")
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

	actionBar := iup.Hbox(
		button("Actions", actions).SetAttribute("TIP", "Download, upload, new folder, rename, delete, hidden files (also a right click in the list); drop files on the list to upload them"),
		p.follow,
		iup.Fill(),
		button("Close", closed).SetAttribute("TIP", "Close the file pane; a running transfer is stopped"),
	).SetAttributes("NGAP=6, ALIGNMENT=ACENTER")

	p.box = iup.Vbox(top, actionBar, table, progress, status).SetAttributes("NMARGIN=6x6, NGAP=6")
	p.open(dir)

	return p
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

		if pos := position(t.session); pos >= 0 && pos == iup.GetHandle("tabs").GetInt("VALUEPOS") {
			iup.SetFocus(t.term)
		}
	}

	if t.pane != nil {
		closePane()

		return
	}

	client := t.remote()
	if client == nil || !t.connected.Load() {
		say("The session is not connected.")

		return
	}

	if t.opening {
		return
	}

	t.opening = true
	start, host := iup.GetAttribute(t.term, "CURRENTDIR"), iup.GetAttribute(t.term, "CURRENTHOST")

	go func() {
		files, err := client.Files()

		dir := start
		if err == nil && dir == "" {
			if dir, err = files.Getwd(); err != nil {
				dir, err = ".", nil
			}
		}

		onMain(func() {
			t.opening = false

			if err != nil {
				if position(t.session) >= 0 && t.connected.Load() {
					iup.MessageError(iup.GetHandle("dlg"), "The host does not offer file transfer: "+err.Error())
				}

				return
			}

			if t.pane != nil || position(t.session) < 0 || !t.connected.Load() || t.remote() != client {
				files.Close()

				return
			}

			pane := newFilePane(t.title, files, dir, closePane, func(text string) {
				if t.typeIn != nil {
					t.typeIn([]byte(text))
					iup.SetFocus(t.term)
				}
			})

			if start != "" {
				pane.host, pane.pinned = host, true
			}

			pane.follow.SetCallback("ACTION", iup.ToggleActionFunc(func(_ iup.Ihandle, state int) int {
				if dir := iup.GetAttribute(t.term, "CURRENTDIR"); state == 1 && dir != "" {
					pane.track(dir, iup.GetAttribute(t.term, "CURRENTHOST"))
				}

				return iup.DEFAULT
			}))

			t.pane = pane

			iup.Append(t.holder, pane.box)
			iup.Map(pane.box)
			split.SetAttribute("BARSIZE", 5)
			split.SetAttribute("VALUE", 600)
			iup.Refresh(split)
		})
	}()
}
