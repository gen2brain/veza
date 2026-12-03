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

func importInto(title, where string, read func() ([]*store.Node, error)) {
	nodes, err := read()

	switch {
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

	save()
	fillTree()
	updateStatus()

	iup.Message(appName, fmt.Sprintf("%d connections were imported into the group \"%s\". Passwords are not imported.", leaves(nodes), title))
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

			importInto("Ásbrú", file, func() ([]*store.Node, error) { return importer.Asbru(file) })
		}),
		item("PuTTY sessions", func() {
			importInto("PuTTY", putty, func() ([]*store.Node, error) { return importer.PuTTY(putty) })
		}),
		item("Remmina profiles", func() {
			importInto("Remmina", remmina, func() ([]*store.Node, error) { return importer.Remmina(remmina) })
		}),
		item("Hosts of ~/.ssh/config", func() {
			importInto("SSH config", "~/.ssh/config", func() ([]*store.Node, error) {
				if sshFile == nil {
					return nil, fs.ErrNotExist
				}

				var nodes []*store.Node

				for _, alias := range sshFile.Hosts() {
					n := &store.Node{ID: store.NewID(), Kind: store.Connection, Name: alias}
					n.Protocol = "ssh"
					n.Host = alias
					nodes = append(nodes, n)
				}

				return nodes, nil
			})
		}),
	)
}
