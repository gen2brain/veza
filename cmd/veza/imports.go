package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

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

var errImportCanceled = errors.New("import canceled")

func importInto(title, where string, passwords map[string]string, read func() ([]*store.Node, error)) {
	nodes, err := read()

	switch {
	case errors.Is(err, errImportCanceled):
		return
	case errors.Is(err, fs.ErrNotExist):
		iup.Message(appName, fmt.Sprintf("Nothing to import: %s does not exist.", where))

		return
	case err != nil:
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return
	case leaves(nodes) == 0:
		iup.Message(appName, fmt.Sprintf("No connections were found in %s.", where))

		return
	}

	group := &store.Node{Kind: store.Group, Name: title, Children: nodes}
	if err := connections.Add(connections.Root, group); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return
	}

	note := "Passwords are not imported."

	if len(passwords) > 0 {
		note = keepImported(passwords)
	}

	save()
	fillTree()
	updateStatus()

	iup.Message(appName, fmt.Sprintf("%d connections were imported into the group \"%s\". %s", leaves(nodes), title, note))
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

	return fmt.Sprintf("%d passwords were put into the keyring.", kept)
}

func importFiles(title string, files []string, read func(path string) ([]*store.Node, error)) {
	if len(files) == 0 {
		return
	}

	importInto(title, files[0], nil, func() ([]*store.Node, error) {
		var (
			nodes []*store.Node
			first error
		)

		for _, file := range files {
			got, err := read(file)
			if err != nil && first == nil {
				first = err
			}

			nodes = append(nodes, got...)
		}

		if len(nodes) == 0 {
			return nil, first
		}

		return nodes, nil
	})
}

func importMenu() iup.Ihandle {
	home, _ := os.UserHomeDir()
	putty := filepath.Join(home, ".putty", "sessions")
	remmina := filepath.Join(home, ".local", "share", "remmina")

	return iup.Menu(
		item("Ásbrú or PAC Manager", func() {
			file := filepath.Join(home, ".config", "asbru", "asbru.yml")
			if _, err := os.Stat(file); err != nil {
				file = filepath.Join(home, ".config", "pac", "pac.yml")
			}

			if _, err := os.Stat(file); err != nil {
				if file = chooseFile("Ásbrú or PAC configuration (asbru.yml, pac.yml)", filepath.Join(home, ".config")); file == "" {
					return
				}
			}

			importInto("Ásbrú", file, nil, func() ([]*store.Node, error) { return importer.Asbru(file) })
		}),
		item("PuTTY sessions", func() {
			importInto("PuTTY", putty, nil, func() ([]*store.Node, error) { return importer.PuTTY(putty) })
		}),
		item("Remmina profiles", func() {
			importInto("Remmina", remmina, nil, func() ([]*store.Node, error) { return importer.Remmina(remmina) })
		}),
		item("MobaXterm...", func() {
			importFiles("MobaXterm", chooseFiles("MobaXterm sessions", home, "*.mxtsessions;*.ini;*.MXTSESSIONS;*.INI", "MobaXterm sessions (.mxtsessions, MobaXterm.ini)"), importer.MobaXterm)
		}),
		item("mRemoteNG...", func() {
			file := chooseFile("mRemoteNG connections (confCons.xml)", home)
			if file == "" {
				return
			}

			passwords := map[string]string{}

			importInto("mRemoteNG", file, passwords, func() ([]*store.Node, error) {
				master := ""

				for {
					nodes, err := importer.MRemoteNG(file, master, func(id, password string) { passwords[id] = password })
					if !errors.Is(err, importer.ErrMasterPassword) {
						return nodes, err
					}

					label := "Master password of " + filepath.Base(file)
					if master != "" {
						label = "That was not it. " + label
					}

					value, ok := askText("mRemoteNG", label, true)
					if !ok {
						return nil, errImportCanceled
					}

					master = value
				}
			})
		}),
		item("Remote Desktop Connection Manager...", func() {
			importFiles("RDCMan", chooseFiles("Remote Desktop Connection Manager files", home, "*.rdg;*.RDG", "RDCMan files (.rdg)"), importer.RDCMan)
		}),
		item("Remote Desktop files...", func() {
			importFiles("Remote Desktop files", chooseFiles("Remote Desktop files", home, "*.rdp;*.RDP", "Remote Desktop files (.rdp)"), importer.RDPFile)
		}),
		item("SSH config...", func() {
			if file := chooseFile("SSH client configuration", filepath.Join(home, ".ssh")); file != "" {
				importInto("SSH config", file, nil, func() ([]*store.Node, error) { return importer.SSHConfig(file) })
			}
		}),
	)
}
