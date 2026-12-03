package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/store"
)

func rows(pairs ...any) iup.Ihandle {
	cells := make([]iup.Ihandle, 0, len(pairs))
	for i := 0; i+1 < len(pairs); i += 2 {
		cells = append(cells, iup.Label(pairs[i].(string)).SetAttributes("ALIGNMENT=ALEFT:ACENTER"), pairs[i+1].(iup.Ihandle))
	}

	return iup.GridBox(cells...).SetAttributes(
		"ORIENTATION=HORIZONTAL, NUMDIV=2, GAPLIN=6, GAPCOL=10, ALIGNMENTLIN=ACENTER, SIZECOL=1, SIZELIN=-1")
}

func editNode(n, parent *store.Node) bool {
	group := n.Kind == store.Group

	inherited := (&store.Node{Kind: store.Group}).Resolve()
	if parent != nil {
		inherited = parent.Resolve()
	}

	name := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Name)

	protocol := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=8, EXPAND=HORIZONTAL")
	iup.SetAttributeId(protocol, "", 1, fmt.Sprintf("Inherited (%s)", inherited.Protocol))

	choice := 1
	for i, p := range store.Protocols {
		iup.SetAttributeId(protocol, "", i+2, p)

		if p == n.Protocol {
			choice = i + 2
		}
	}

	protocol.SetAttribute("VALUE", choice)

	host := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Host)
	port := iup.Text().SetAttributes("VISIBLECOLUMNS=6, MASK=/d*")
	if inherited.Port != 0 {
		port.SetAttribute("CUEBANNER", inherited.Port)
	}
	user := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("CUEBANNER", inherited.User)

	if n.Port != 0 {
		port.SetAttribute("VALUE", n.Port)
	}

	user.SetAttribute("VALUE", n.User)

	pairs := []any{"Name", name, "Protocol", protocol}
	if !group {
		pairs = append(pairs, "Host", host)
	}

	pairs = append(pairs, "Port", port, "User", user)

	accepted := false

	ok := iup.Button("Save").SetAttributes("PADDING=10x3")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=10x3")

	title := "Connection"
	if group {
		title = "Group"
	}

	dlg := iup.Dialog(iup.Vbox(
		rows(pairs...),
		iup.Hbox(iup.Fill(), cancel, ok).SetAttributes("NGAP=8"),
	).SetAttributes("NMARGIN=14x12, NGAP=14"))
	dlg.SetAttributes("RESIZE=NO, MINBOX=NO, MAXBOX=NO").SetAttribute("TITLE", title)
	iup.SetAttributeHandle(dlg, "DEFAULTENTER", ok)
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))

	ok.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		if strings.TrimSpace(iup.GetAttribute(name, "VALUE")) == "" {
			iup.SetFocus(name)

			return iup.DEFAULT
		}

		accepted = true

		return iup.CLOSE
	}))
	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

	if accepted {
		n.Name = strings.TrimSpace(iup.GetAttribute(name, "VALUE"))
		n.Protocol = ""

		if v := protocol.GetInt("VALUE"); v >= 2 && v-2 < len(store.Protocols) {
			n.Protocol = store.Protocols[v-2]
		}

		if !group {
			n.Host = strings.TrimSpace(iup.GetAttribute(host, "VALUE"))
		}

		n.Port, _ = strconv.Atoi(iup.GetAttribute(port, "VALUE"))
		n.User = strings.TrimSpace(iup.GetAttribute(user, "VALUE"))
	}

	iup.Destroy(dlg)

	return accepted
}
