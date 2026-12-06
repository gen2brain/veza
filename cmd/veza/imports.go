package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/importer"
	"github.com/gen2brain/veza/internal/store"
)

func leaves(nodes []*store.Node) int {
	total := 0

	for _, n := range nodes {
		if n.Kind == store.Connection {
			total++
		}

		total += leaves(n.Children)
	}

	return total
}

func groups(nodes []*store.Node) int {
	total := 0

	for _, n := range nodes {
		if n.Kind == store.Group {
			total += 1 + groups(n.Children)
		}
	}

	return total
}

func importInto(title, where string, passwords map[string]string, read func() ([]*store.Node, error)) bool {
	nodes, err := read()

	switch {
	case errors.Is(err, fs.ErrNotExist):
		iup.Message(appName, fmt.Sprintf("Nothing to import: %s does not exist.", where))

		return false
	case err != nil:
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return false
	case leaves(nodes) == 0:
		iup.Message(appName, fmt.Sprintf("No connections were found in %s.", where))

		return false
	}

	group := &store.Node{Kind: store.Group, Name: title, Children: nodes}
	if err := connections.Add(connections.Root, group); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return false
	}

	note := "Passwords are not imported."

	if len(passwords) > 0 {
		note = keepImported(passwords)
	}

	save()
	fillTree()
	updateStatus()

	iup.Message(appName, fmt.Sprintf("%s imported into the group \"%s\". %s", wasWere(leaves(nodes), "connection"), title, note))

	return true
}

func keepImported(passwords map[string]string) string {
	if missing := keyringMissing(); missing != "" {
		return "Passwords are not imported: " + missing
	}

	kept := 0

	for id, password := range passwords {
		if n := connections.Find(id); n != nil && savePassword(id, password) == nil {
			n.Password = store.Keyring
			kept++
		}
	}

	return wasWere(kept, "password") + " put into the keyring."
}

const (
	oneFile = iota
	someFiles
	oneFolder
)

type importSource struct {
	name    string
	summary string
	about   string
	group   string
	choose  int
	filter  string
	info    string
	start   string
	usual   []string
	keyring bool
	read    func(path, master string, keep func(id, password string)) ([]*store.Node, error)
}

func plain(read func(path string) ([]*store.Node, error)) func(string, string, func(string, string)) ([]*store.Node, error) {
	return func(path, _ string, _ func(string, string)) ([]*store.Node, error) { return read(path) }
}

func importSources() []importSource {
	home, _ := os.UserHomeDir()
	config, _ := os.UserConfigDir()
	documents := filepath.Join(home, "Documents")

	return []importSource{
		{
			name: "SSH config", group: "SSH config", choose: oneFile, start: filepath.Join(home, ".ssh"),
			summary: "Hosts of an OpenSSH client configuration.",
			about:   "Each Host is imported with the values ssh would use:\nhost name, user, port, key, forwards and jump hosts.",
			usual:   []string{filepath.Join(home, ".ssh", "config")},
			read:    plain(importer.SSHConfig),
		},
		{
			name: "PuTTY", group: "PuTTY", choose: oneFolder, start: filepath.Join(home, ".putty"),
			summary: "Saved sessions of PuTTY for Unix.",
			about:   "The folder holds one file per saved session.",
			usual:   []string{filepath.Join(home, ".putty", "sessions")},
			read:    plain(importer.PuTTY),
		},
		{
			name: "Remmina", group: "Remmina", choose: oneFolder, start: filepath.Join(home, ".local", "share"),
			summary: "Connection profiles of Remmina.",
			about:   "The folder holds one .remmina file per profile.",
			usual:   []string{filepath.Join(home, ".local", "share", "remmina")},
			read:    plain(importer.Remmina),
		},
		{
			name: "Ásbrú and PAC", group: "Ásbrú", choose: oneFile, start: filepath.Join(home, ".config"),
			summary: "Connections of Ásbrú Connection Manager and PAC Manager.",
			about:   "Groups, connections and their settings are imported from asbru.yml or pac.yml.",
			usual:   []string{filepath.Join(home, ".config", "asbru", "asbru.yml"), filepath.Join(home, ".config", "pac", "pac.yml")},
			read:    plain(importer.Asbru),
		},
		{
			name: "mRemoteNG", group: "mRemoteNG", choose: oneFile, start: documents, filter: "*.xml;*.XML", info: "mRemoteNG connections (confCons.xml)",
			summary: "Connections of mRemoteNG.",
			about:   "Folders and SSH, Telnet, RDP and VNC connections are imported. Passwords go into the keyring\nwhen the encryption of the file can be verified; a master password is asked for if there is one.",
			usual:   []string{filepath.Join(config, "mRemoteNG", "confCons.xml")},
			keyring: true,
			read:    importer.MRemoteNG,
		},
		{
			name: "MobaXterm", group: "MobaXterm", choose: someFiles, start: documents, filter: "*.mxtsessions;*.ini;*.MXTSESSIONS;*.INI", info: "MobaXterm sessions (.mxtsessions, MobaXterm.ini)",
			summary: "Sessions of MobaXterm.",
			about:   "Folders and SSH, Telnet, RDP, VNC and serial sessions are imported from MobaXterm.ini\nor an exported .mxtsessions file. Passwords stay in MobaXterm.",
			usual:   []string{filepath.Join(config, "MobaXterm", "MobaXterm.ini"), filepath.Join(documents, "MobaXterm", "MobaXterm.ini")},
			read:    plain(importer.MobaXterm),
		},
		{
			name: "RDCMan", group: "RDCMan", choose: someFiles, start: documents, filter: "*.rdg;*.RDG", info: "RDCMan files (.rdg)",
			summary: "Files of Remote Desktop Connection Manager.",
			about:   "Groups and servers are imported with their port, user and domain.\nPasswords are encrypted for Windows and stay out.",
			read:    plain(importer.RDCMan),
		},
		{
			name: "Remote Desktop", group: "Remote Desktop files", choose: someFiles, start: documents, filter: "*.rdp;*.RDP", info: "Remote Desktop files (.rdp)",
			summary: "Remote Desktop files (.rdp) of Windows and of Windows App on macOS.",
			about:   "Each file becomes an RDP connection with its address, port, user and domain.",
			read:    plain(importer.RDPFile),
		},
	}
}

func wasWere(n int, noun string) string {
	if n == 1 {
		return plural(n, noun) + " was"
	}

	return plural(n, noun) + " were"
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", n, noun)
}

func (s importSource) found() []string {
	for _, path := range s.usual {
		if _, err := os.Stat(path); err == nil {
			return []string{path}
		}
	}

	return nil
}

func splitPaths(value string) []string {
	var out []string

	for path := range strings.SplitSeq(value, ";") {
		if path = strings.TrimSpace(path); path != "" {
			out = append(out, path)
		}
	}

	return out
}

func (s importSource) readAll(paths []string, master string, keep func(id, password string)) ([]*store.Node, error) {
	var (
		nodes []*store.Node
		first error
	)

	for _, path := range paths {
		got, err := s.read(path, master, keep)
		if err != nil && first == nil {
			first = err
		}

		nodes = append(nodes, got...)
	}

	if len(nodes) == 0 {
		return nil, first
	}

	return nodes, nil
}

type importPage struct {
	source  importSource
	path    iup.Ihandle
	into    iup.Ihandle
	keep    iup.Ihandle
	preview iup.Ihandle
	master  string
}

func (p *importPage) paths() []string { return splitPaths(iup.GetAttribute(p.path, "VALUE")) }

func (p *importPage) unlock(paths []string) error {
	for {
		_, err := p.source.readAll(paths, p.master, nil)
		if !errors.Is(err, importer.ErrMasterPassword) {
			return err
		}

		label := "Master password of " + filepath.Base(paths[0])
		if p.master != "" {
			label = "That was not it. " + label
		}

		value, ok := askText(p.source.name, label, true)
		if !ok {
			return err
		}

		p.master = value
	}
}

func (p *importPage) refresh(ask bool) {
	paths := p.paths()
	if len(paths) == 0 {
		p.preview.SetAttribute("TITLE", "Nothing chosen yet.")

		return
	}

	if ask && p.source.keyring {
		p.unlock(paths)
	}

	secrets := 0

	nodes, err := p.source.readAll(paths, p.master, func(string, string) { secrets++ })

	var text string

	switch {
	case errors.Is(err, importer.ErrMasterPassword):
		text = "The file is protected by a master password; it is asked for when importing."
	case errors.Is(err, fs.ErrNotExist):
		text = "Not found."
	case err != nil:
		text = err.Error()
	case leaves(nodes) == 0:
		text = "No connections found."
	default:
		text = "Found " + plural(leaves(nodes), "connection")
		if g := groups(nodes); g > 0 {
			text += " in " + plural(g, "group")
		}

		if secrets > 0 {
			text += " and " + plural(secrets, "password")
		}

		text += "."
	}

	p.preview.SetAttribute("TITLE", text)
}

func (p *importPage) choose() {
	s := p.source

	var paths []string

	switch s.choose {
	case oneFolder:
		if dir := chooseFolder(s.name, s.start); dir != "" {
			paths = []string{dir}
		}
	case someFiles:
		paths = chooseFiles(s.name, s.start, s.filter, s.info)
	default:
		if file := chooseFile(s.name, s.start); file != "" {
			paths = []string{file}
		}
	}

	if len(paths) == 0 {
		return
	}

	p.path.SetAttribute("VALUE", strings.Join(paths, "; "))
	p.master = ""
	p.refresh(true)
}

func (p *importPage) run() bool {
	paths := p.paths()
	if len(paths) == 0 {
		iup.Message(appName, "Choose what to import first.")

		return false
	}

	if p.source.keyring {
		if err := p.unlock(paths); errors.Is(err, importer.ErrMasterPassword) {
			return false
		}
	}

	title := strings.TrimSpace(iup.GetAttribute(p.into, "VALUE"))
	if title == "" {
		title = p.source.group
	}

	var (
		passwords map[string]string
		keep      func(id, password string)
	)

	if p.keep != 0 && isOn(p.keep) {
		passwords = map[string]string{}
		keep = func(id, password string) { passwords[id] = password }
	}

	return importInto(title, paths[0], passwords, func() ([]*store.Node, error) { return p.source.readAll(paths, p.master, keep) })
}

var importAt = -1

func showImport() {
	frameLabels = nil

	sources := importSources()
	pages := make([]page, len(sources))
	states := make([]*importPage, len(sources))

	for i, s := range sources {
		p := &importPage{source: s}
		states[i] = p

		p.path = iup.Text().SetAttributes("VISIBLECOLUMNS=30, EXPAND=HORIZONTAL")
		p.path.SetAttribute("VALUE", strings.Join(s.found(), "; "))
		p.path.SetCallback("KILLFOCUS_CB", iup.KillFocusFunc(func(iup.Ihandle) int {
			p.refresh(false)

			return iup.DEFAULT
		}))

		p.into = iup.Text().SetAttributes("VISIBLECOLUMNS=20, EXPAND=HORIZONTAL").SetAttribute("VALUE", s.group)
		p.into.SetAttribute("TIP", "The name of the new group the connections are put into")
		p.preview = hint("").SetAttribute("EXPAND", "HORIZONTAL")

		what := "File"

		switch s.choose {
		case oneFolder:
			what = "Folder"
		case someFiles:
			what = "Files"
			p.path.SetAttribute("TIP", "Several files are separated by ;")
		}

		pairs := []any{what, iup.Hbox(p.path, button("...", p.choose)).SetAttributes("NGAP=4, ALIGNMENT=ACENTER"), "Into the group", p.into}

		if s.keyring {
			p.keep = iup.Toggle("Put them into the keyring").SetAttribute("VALUE", "ON")

			if missing := keyringMissing(); missing != "" {
				p.keep.SetAttributes("VALUE=OFF, ACTIVE=NO").SetAttribute("TIP", missing)
			}

			pairs = append(pairs, "Passwords", p.keep)
		}

		body := iup.Vbox(
			hint(s.about),
			frame("Source", pairs...),
			p.preview,
		).SetAttributes("GAP=10")

		pages[i] = page{name: s.name, summary: s.summary, body: body}

		p.refresh(false)

		if importAt < 0 && len(s.found()) > 0 {
			importAt = i
		}
	}

	if importAt < 0 {
		importAt = 0
	}

	run := iup.Button("Import").SetAttributes("PADDING=14x4")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=14x4")

	normalizer := iup.Normalizer(frameLabels...).SetAttribute("NORMALIZE", "HORIZONTAL")

	dlg := iup.Dialog(iup.Vbox(
		normalizer,
		pagedBody(pages, &importAt),
		iup.Hbox(iup.Fill(), cancel, run).SetAttributes("GAP=8"),
	).SetAttributes("NMARGIN=10x10, GAP=10"))
	dlg.SetAttributes("MINBOX=NO, MAXBOX=NO").SetAttribute("TITLE", "Import connections")
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)

	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))
	run.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		if states[importAt].run() {
			return iup.CLOSE
		}

		return iup.DEFAULT
	}))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
	iup.Destroy(dlg)
}
