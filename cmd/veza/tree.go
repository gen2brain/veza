package main

import (
	"fmt"
	"strings"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
)

var (
	treeNodes = map[uintptr]*store.Node{}
	treeKeys  = map[*store.Node]uintptr{}
	treeNext  uintptr

	treeFilter []string

	treeCollapsed = map[*store.Node]bool{}
	treeFiltered  bool
)

func fillTree() {
	tree := iup.GetHandle("tree")
	selected := selectedNode()

	if !treeFiltered {
		for n := range treeKeys {
			if n.Kind == store.Group {
				treeCollapsed[n] = iup.GetAttributeId(tree, "STATE", treeID(n)) == "COLLAPSED"
			}
		}
	}

	tree.SetAttribute("DELNODE0", "ALL")
	clear(treeNodes)
	clear(treeKeys)

	addChildren(tree, connections.Root, -1)

	treeFiltered = len(treeFilter) > 0

	if !treeFiltered {
		for n, collapsed := range treeCollapsed {
			if id := treeID(n); collapsed && id >= 0 {
				iup.SetAttributeId(tree, "STATE", id, "COLLAPSED")
			} else if id < 0 {
				delete(treeCollapsed, n)
			}
		}
	}

	if id := treeID(selected); id >= 0 {
		tree.SetAttribute("VALUE", id)
	}

	trayMenu()
}

func addChildren(tree iup.Ihandle, parent *store.Node, parentID int) {
	last := -1

	for _, n := range parent.Children {
		if !shown(n, treeFilter) {
			continue
		}

		kind := "LEAF"
		if n.Kind == store.Group {
			kind = "BRANCH"
		}

		if last < 0 {
			tree.SetAttribute(fmt.Sprintf("ADD%s%d", kind, parentID), n.Name)
		} else {
			tree.SetAttribute(fmt.Sprintf("INSERT%s%d", kind, last), n.Name)
		}

		last = tree.GetInt("LASTADDNODE")

		if n.Kind == store.Group {
			iup.SetAttributeId(tree, "IMAGE", last, icon("folder"))
			iup.SetAttributeId(tree, "IMAGEEXPANDED", last, icon("folder"))
		} else {
			iup.SetAttributeId(tree, "IMAGE", last, nodeIcon(n.Resolve().Protocol))

			if n.Favorite {
				iup.SetAttributeId(tree, "TITLE", last, n.Name+"  ★")
			}
		}

		treeNext++
		treeNodes[treeNext] = n
		treeKeys[n] = treeNext
		iup.TreeSetUserId(tree, last, treeNext)

		addChildren(tree, n, last)
	}
}

func favoriteItem(n *store.Node) iup.Ihandle {
	if n.Kind != store.Connection {
		return iup.Separator()
	}

	title := "Add to favorites"
	if n.Favorite {
		title = "Remove from favorites"
	}

	return item(title, func() {
		n.Favorite = !n.Favorite
		save()
		fillTree()
	})
}

func matches(n *store.Node, words []string) bool {
	if len(words) == 0 {
		return true
	}

	s := n.Resolve()
	text := strings.ToLower(strings.Join(n.Path(), " ") + " " + s.Host + " " + s.User + " " + s.Protocol + " " + s.Device)

	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}

	return true
}

func shown(n *store.Node, words []string) bool {
	if n.Kind == store.Connection {
		return matches(n, words)
	}

	if len(words) == 0 {
		return true
	}

	for _, c := range n.Children {
		if shown(c, words) {
			return true
		}
	}

	return false
}

func treeNode(id int) *store.Node {
	if id < 0 {
		return nil
	}

	return treeNodes[iup.TreeGetUserId(iup.GetHandle("tree"), id)]
}

func treeID(n *store.Node) int {
	key, ok := treeKeys[n]
	if !ok {
		return -1
	}

	return iup.TreeGetId(iup.GetHandle("tree"), key)
}

func selectedNode() *store.Node {
	tree := iup.GetHandle("tree")
	if tree.GetInt("COUNT") == 0 {
		return nil
	}

	return treeNode(tree.GetInt("VALUE"))
}

func describe(n *store.Node) string {
	path := strings.Join(n.Path(), " / ")
	if n.Kind == store.Group {
		return path
	}

	s := n.Resolve()
	if s.Protocol == "shell" {
		return path + "    local shell"
	}

	if s.Protocol == "serial" {
		return fmt.Sprintf("%s    %s", path, serialTitle(s))
	}

	target := s.Host
	if s.User != "" {
		target = s.User + "@" + target
	}

	return fmt.Sprintf("%s    %s://%s:%d", path, s.Protocol, target, s.Port)
}

func nodeTip(n *store.Node) string {
	if n == nil {
		return ""
	}

	if n.Kind == store.Group {
		return fmt.Sprintf("%s\n%d connections", strings.Join(n.Path(), " / "), leaves(n.Children))
	}

	s := n.Resolve()
	lines := []string{n.Name}

	switch s.Protocol {
	case "shell":
		lines = append(lines, "Local shell")
	case "serial":
		lines = append(lines, "Serial line "+serialTitle(s))
	default:
		address := fmt.Sprintf("%s://%s:%d", s.Protocol, s.Host, s.Port)
		if s.User != "" {
			address = fmt.Sprintf("%s://%s@%s:%d", s.Protocol, s.User, s.Host, s.Port)
		}

		lines = append(lines, address)

		if jump := connections.Find(s.Jump); jump != nil {
			lines = append(lines, "Through "+jump.Name)
		}

		switch s.Password {
		case store.Keyring:
			lines = append(lines, "Password from the keyring")
		case store.KeePass:
			lines = append(lines, "Password from KeePass")
		}

		if len(n.Forwards) > 0 {
			lines = append(lines, fmt.Sprintf("%d forwarded ports", len(n.Forwards)))
		}
	}

	if s.Cluster != "" {
		lines = append(lines, "Cluster "+s.Cluster)
	}

	if n.Volatile {
		lines = append(lines, "From ~/.ssh/config")
	}

	return strings.Join(lines, "\n")
}

func target() *store.Node {
	n := selectedNode()
	if n == nil {
		return connections.Root
	}

	if n.Volatile {
		return connections.Root
	}

	if n.Kind == store.Connection {
		return n.Parent()
	}

	return n
}

func newNode(group bool) {
	n := &store.Node{Kind: store.Connection, Name: "New connection"}
	if group {
		n = &store.Node{Kind: store.Group, Name: "New group"}
	}

	parent := target()
	n.Protocol = ""

	if !editNode(n, parent) {
		return
	}

	if err := connections.Add(parent, n); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return
	}

	save()
	fillTree()

	if id := treeID(n); id >= 0 {
		iup.GetHandle("tree").SetAttribute("VALUE", id)
	}

	updateStatus()
}

func treeMenu(tree iup.Ihandle, id int) int {
	tree.SetAttribute("VALUE", id)

	n := treeNode(id)
	if n == nil {
		return iup.DEFAULT
	}

	if n.Volatile {
		if n.Kind == store.Connection {
			popup([]iup.Ihandle{item("Connect", func() { connect(n) })})
		}

		return iup.DEFAULT
	}

	var first iup.Ihandle
	if n.Kind == store.Connection {
		first = item("Connect", func() { connect(n) })
	} else {
		first = item("New connection here", func() { newNode(false) })
	}

	entries := []iup.Ihandle{first}

	if names := scripts(); len(names) > 0 {
		var list []iup.Ihandle
		for _, name := range names {
			list = append(list, item(strings.TrimSuffix(name, ".lua"), func() { runOn(n, name) }))
		}

		entries = append(entries, iup.Submenu("Run script", iup.Menu(list...)))
	}

	entries = append(entries,
		iup.MenuSeparator(),
		item("Edit", func() {
			if editNode(n, n.Parent()) {
				save()
				fillTree()
				updateStatus()
			}
		}),
		item("Rename", func() { tree.SetAttribute("RENAME", "YES") }),
		favoriteItem(n),
		item("Delete", func() { deleteNode(n) }),
	)

	popup(entries)
	updateStatus()

	return iup.DEFAULT
}

func deleteNode(n *store.Node) {
	what := "connection"
	if n.Kind == store.Group {
		what = fmt.Sprintf("group and the %d items in it", count(n))
	}

	if iup.Alarm("Delete", fmt.Sprintf("Delete the %s \"%s\"?", what, n.Name), "Delete", "Cancel", "") != 1 {
		return
	}

	if n.Password == store.Keyring {
		forgetPassword(n.ID)
	}

	n.Walk(func(c *store.Node) {
		if c.Password == store.Keyring {
			forgetPassword(c.ID)
		}
	})

	if err := connections.Remove(n); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), err.Error())

		return
	}

	save()
	fillTree()
}

func count(n *store.Node) int {
	total := len(n.Children)
	for _, c := range n.Children {
		total += count(c)
	}

	return total
}

func treeRenaming(ih iup.Ihandle, id int) int {
	if n := treeNode(id); n != nil {
		ih.SetAttribute("RENAMETEXT", n.Name)
	}

	return iup.DEFAULT
}

func treeRenamed(_ iup.Ihandle, id int, title string) int {
	n := treeNode(id)
	if n == nil || n.Volatile || strings.TrimSpace(title) == "" {
		return iup.IGNORE
	}

	title = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(title), "★"))
	if title == "" {
		return iup.IGNORE
	}

	n.Name = title
	save()
	updateStatus()

	if n.Favorite {
		onMain(fillTree)
	} else {
		onMain(trayMenu)
	}

	return iup.DEFAULT
}

func treeDropped(_ iup.Ihandle, dragID, dropID, _, _ int) int {
	n, onto := treeNode(dragID), treeNode(dropID)
	if n == nil || onto == nil || n == onto || n.Volatile || onto.Volatile {
		return iup.IGNORE
	}

	parent, pos := onto, 0
	if onto.Kind == store.Connection {
		parent = onto.Parent()

		for i, c := range parent.Children {
			if c == onto {
				pos = i + 1
			}
		}
	}

	if err := connections.Move(n, parent, pos); err != nil {
		return iup.IGNORE
	}

	save()
	fillTree()

	if id := treeID(n); id >= 0 {
		iup.GetHandle("tree").SetAttribute("VALUE", id)
	}

	return iup.IGNORE
}
