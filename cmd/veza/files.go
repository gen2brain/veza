package main

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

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

func transfer(dst io.Writer, src io.Reader, total int64, progress func(text string)) error {
	buf := make([]byte, 256<<10)

	var done int64

	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}

			done += int64(n)
			progress(fmt.Sprintf("%s of %s", size(done), size(total)))
		}

		if err == io.EOF {
			return nil
		}

		if err != nil {
			return err
		}
	}
}

func showFiles(title string, client *sshconn.Client) {
	files, err := client.Files()
	if err != nil {
		iup.MessageError(iup.GetHandle("dlg"), "The host does not offer file transfer: "+err.Error())

		return
	}

	dir, err := files.Getwd()
	if err != nil {
		dir = "."
	}

	where := iup.Text().SetAttributes("EXPAND=HORIZONTAL")
	list := iup.List().SetAttributes("EXPAND=YES, VISIBLELINES=18, VISIBLECOLUMNS=60, FONTFACE=Monospace")
	status := iup.Label("").SetAttributes(`EXPAND=HORIZONTAL, FGCOLOR="128 128 128"`)

	var (
		entries []os.FileInfo
		busy    bool
	)

	say := func(text string) { status.SetAttribute("TITLE", text) }
	announce := func(text string) {
		if settings.Notify && focused == 0 {
			notify(title, text, nil, nil)
		}
	}

	var open func(target string)

	open = func(target string) {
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

			if r := []rune(name); len(r) > 38 {
				name = string(r[:37]) + "…"
			}

			iup.SetAttributeId(list, "", i+1, fmt.Sprintf("%-38s %10s  %s", name, detail, e.ModTime().Format("2006-01-02 15:04")))
		}

		say(fmt.Sprintf("%d items", len(entries)))
	}

	selected := func() os.FileInfo {
		if v := list.GetInt("VALUE"); v >= 1 && v <= len(entries) {
			return entries[v-1]
		}

		return nil
	}

	run := func(what string, work func(progress func(string)) error) {
		if busy {
			return
		}

		busy = true
		say(what + "...")

		go func() {
			err := work(func(text string) { onMain(func() { say(what + ": " + text) }) })

			onMain(func() {
				busy = false

				if err != nil {
					say(what + " failed: " + err.Error())
					announce(what + " failed: " + err.Error())

					return
				}

				open(dir)
				say(what + " finished")
				announce(what + " finished")
			})
		}()
	}

	download := func() {
		e := selected()
		if e == nil || e.IsDir() {
			say("Choose a file to download; folders are not transferred yet.")

			return
		}

		dlg := iup.FileDlg().SetAttributes("DIALOGTYPE=SAVE, NOCHANGEDIR=YES").SetAttribute("TITLE", "Download to").SetAttribute("FILE", e.Name())
		defer iup.Destroy(dlg)

		iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

		if dlg.GetInt("STATUS") == -1 {
			return
		}

		local, remote := iup.GetAttribute(dlg, "VALUE"), path.Join(dir, e.Name())

		run("Download of "+e.Name(), func(progress func(string)) error {
			src, err := files.Open(remote)
			if err != nil {
				return err
			}

			defer src.Close()

			dst, err := os.Create(local)
			if err != nil {
				return err
			}

			if err := transfer(dst, src, e.Size(), progress); err != nil {
				dst.Close()

				return err
			}

			return dst.Close()
		})
	}

	upload := func() {
		local := chooseFile("Upload a file", "")
		if local == "" {
			return
		}

		info, err := os.Stat(local)
		if err != nil || info.IsDir() {
			say("Choose a file to upload; folders are not transferred yet.")

			return
		}

		remote := path.Join(dir, filepath.Base(local))

		if _, err := files.Stat(remote); err == nil &&
			iup.Alarm("Upload", filepath.Base(local)+" is already there. Replace it?", "Cancel", "Replace", "") != 2 {
			return
		}

		run("Upload of "+filepath.Base(local), func(progress func(string)) error {
			src, err := os.Open(local)
			if err != nil {
				return err
			}

			defer src.Close()

			dst, err := files.Create(remote)
			if err != nil {
				return err
			}

			if err := transfer(dst, src, info.Size(), progress); err != nil {
				dst.Close()

				return err
			}

			return dst.Close()
		})
	}

	remove := func() {
		e := selected()
		if e == nil || iup.Alarm("Delete", "Delete "+e.Name()+" on the remote host?", "Cancel", "Delete", "") != 2 {
			return
		}

		target := path.Join(dir, e.Name())

		var err error
		if e.IsDir() {
			err = files.RemoveDirectory(target)
		} else {
			err = files.Remove(target)
		}

		if err != nil {
			say(err.Error())

			return
		}

		open(dir)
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

		open(dir)
	}

	list.SetCallback("DBLCLICK_CB", iup.DblclickFunc(func(iup.Ihandle, int, string) int {
		if e := selected(); e != nil && (e.IsDir() || e.Mode()&os.ModeSymlink != 0) {
			open(path.Join(dir, e.Name()))
		} else if e != nil {
			download()
		}

		return iup.DEFAULT
	}))
	where.SetCallback("K_ANY", iup.KAnyFunc(func(_ iup.Ihandle, key int) int {
		if key == iup.K_CR {
			open(strings.TrimSpace(iup.GetAttribute(where, "VALUE")))

			return iup.IGNORE
		}

		return iup.CONTINUE
	}))

	bar := iup.Hbox(
		button("Up", func() { open(path.Dir(dir)) }).SetAttribute("TIP", "The folder that contains this one"),
		button("Go", func() { open(strings.TrimSpace(iup.GetAttribute(where, "VALUE"))) }).SetAttribute("TIP", "Open the folder typed on the left"),
		button("Refresh", func() { open(dir) }),
		iup.Fill(),
		button("Download...", download).SetAttribute("TIP", "Copy the chosen file to this computer (a double click does the same)"),
		button("Upload...", upload).SetAttribute("TIP", "Copy a file from this computer into this folder"),
		button("New folder", folder),
		button("Delete", remove),
	).SetAttributes("NGAP=6, ALIGNMENT=ACENTER")

	dlg := iup.Dialog(iup.Vbox(where, bar, list, status).SetAttributes("NMARGIN=10x10, NGAP=8"))
	dlg.SetAttribute("TITLE", "Files on "+title)
	dlg.SetAttributes("MINBOX=NO, SHRINK=YES")
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))
	dlg.SetCallback("CLOSE_CB", iup.CloseFunc(func(iup.Ihandle) int {
		if busy {
			say("A transfer is running; wait for it to finish.")

			return iup.IGNORE
		}

		closeFiles(files, dlg)

		return iup.IGNORE
	}))

	open(dir)
	trackFocus(dlg)
	iup.ShowXY(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
}

func closeFiles(files *sftp.Client, dlg iup.Ihandle) {
	iup.Hide(dlg)

	if focused == dlg {
		focused = 0
	}

	files.Close()
	onMain(func() { iup.Destroy(dlg) })
}
