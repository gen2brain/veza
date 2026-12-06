package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gen2brain/iup-go/iup"
	"github.com/gen2brain/secret"

	"github.com/gen2brain/veza/internal/expect"
	"github.com/gen2brain/veza/internal/serial"
	"github.com/gen2brain/veza/internal/store"
)

var (
	editorPage int
	groupPage  int
)

func hint(text string) iup.Ihandle {
	return iup.Label(text).SetAttributes(`FGCOLOR="128 128 128"`)
}

func editNode(n, parent *store.Node) bool {
	group := n.Kind == store.Group

	inherited := (&store.Node{Kind: store.Group}).Resolve()
	if parent != nil {
		inherited = parent.Resolve()
	}

	name := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Name)

	tabTitle := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.TabTitle)
	tabTitle.SetAttribute("TIP", "What the tab shows. <NAME> is this name, <WINDOW> the title the remote program reports, also <USER>, <HOST>, <PORT>. "+
		"For example \"<NAME>\" keeps the name whatever the remote sets, \"<NAME>: <WINDOW>\" shows both. Empty takes the title of the group, then of the preferences.")

	if inherited.TabTitle != "" {
		tabTitle.SetAttribute("CUEBANNER", inherited.TabTitle)
	} else {
		tabTitle.SetAttribute("CUEBANNER", settings.TabTitle)
	}

	protocol := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=8, EXPAND=HORIZONTAL")
	iup.SetAttributeId(protocol, "", 1, fmt.Sprintf("Inherited (%s)", inherited.Protocol))

	selected := 1
	for i, p := range store.Protocols {
		iup.SetAttributeId(protocol, "", i+2, p)

		if p == n.Protocol {
			selected = i + 2
		}
	}

	protocol.SetAttribute("VALUE", selected)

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

	proxy := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.ProxyCommand)
	proxy.SetAttribute("CUEBANNER", cmp.Or(inherited.ProxyCommand, "none"))

	key := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Key)
	if inherited.Key != "" {
		key.SetAttribute("CUEBANNER", inherited.Key)
	} else {
		key.SetAttribute("CUEBANNER", "the keys in ~/.ssh")
	}

	browse := iup.Button("...").SetAttributes("PADDING=6x2")
	browse.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		home, _ := os.UserHomeDir()

		if file := chooseFile("Private key", filepath.Join(home, ".ssh")); file != "" {
			key.SetAttribute("VALUE", file)
		}

		return iup.DEFAULT
	}))

	agent := choice(n.Agent, "Inherited ("+inherited.Agent+")", store.On, "Use the agent", store.Off, "Do not use the agent")

	forwardAgent := choice(n.ForwardAgent, "Inherited ("+inherited.ForwardAgent+")", store.On, "Forward the agent", store.Off, "Do not forward")

	forwardX11 := choice(n.ForwardX11, "Inherited ("+inherited.ForwardX11+")", store.On, "Forward X11", store.Off, "Do not forward")

	how := inherited.Password
	if how == store.KeePass {
		how = "KeePass"
	}

	mode := choice(n.Password, "Inherited ("+how+")", store.Ask, "Ask every time", store.Keyring, "Keep in the keyring", store.KeePass, "Read from KeePass")

	password := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL, PASSWORD=YES")
	if n.Password == store.Keyring {
		password.SetAttribute("CUEBANNER", "unchanged")
	}

	entryID := n.Entry
	entryName := iup.Label("").SetAttributes("EXPAND=HORIZONTAL, ELLIPSIS=YES")

	nameEntry := func() {
		keepass.mu.Lock()
		db := keepass.db
		keepass.mu.Unlock()

		switch {
		case entryID == "":
			entryName.SetAttribute("TITLE", "none chosen")
		case db == nil:
			entryName.SetAttribute("TITLE", "chosen (the database is locked)")
		default:
			if e, err := db.Entry(entryID); err == nil {
				entryName.SetAttribute("TITLE", entryTitle(e))
			} else {
				entryName.SetAttribute("TITLE", "not in the database any more")
			}
		}
	}

	nameEntry()

	missing := keyringMissing()
	if missing != "" {
		password.SetAttribute("CUEBANNER", "no keyring")
	}

	typed := func() {
		password.SetAttribute("ACTIVE", yesNo(mode.value() == store.Keyring && missing == ""))
	}

	typed()
	mode.list.SetCallback("ACTION", iup.ListActionFunc(func(_ iup.Ihandle, _ string, _, state int) int {
		if state == 1 {
			typed()
		}

		return iup.DEFAULT
	}))

	pick := iup.Button("Choose...").SetAttributes("PADDING=6x2")
	pick.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		if e, ok := chooseEntry(); ok {
			entryID = e.ID
			nameEntry()
			mode.list.SetAttribute("VALUE", len(mode.values))
			typed()
		}

		return iup.DEFAULT
	}))

	jumpIDs := []string{"", store.None}
	jumpTitles := []string{"Inherited (" + jumpName(inherited.Jump) + ")", "None"}

	connections.Root.Walk(func(c *store.Node) {
		if c != n && c.Kind == store.Connection && c.Resolve().Protocol == "ssh" {
			jumpIDs = append(jumpIDs, c.ID)
			jumpTitles = append(jumpTitles, strings.Join(c.Path(), " / "))
		}
	})

	jump := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=10, EXPAND=HORIZONTAL")

	for i, title := range jumpTitles {
		iup.SetAttributeId(jump, "", i+1, title)

		if jumpIDs[i] == n.Jump {
			jump.SetAttribute("VALUE", i+1)
		}
	}

	legacy := choice(n.Legacy, "Inherited ("+inherited.Legacy+")", store.On, "Offer old algorithms", store.Off, "Modern algorithms only")

	var lines []string
	for _, f := range n.Forwards {
		lines = append(lines, f.String())
	}

	forwards := iup.Text().SetAttributes("MULTILINE=YES, VISIBLECOLUMNS=36, VISIBLELINES=6, EXPAND=YES, FONTFACE=Monospace")
	forwards.SetAttribute("VALUE", strings.Join(lines, "\n"))

	reconnect := choice(n.Reconnect, "Inherited ("+inherited.Reconnect+")", store.On, "Reconnect by itself", store.Off, "Wait for Enter")
	logging := choice(n.Log, "Inherited ("+inherited.Log+")", store.On, "Write the session to a file", store.Off, "No log")

	cluster := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Cluster)
	cluster.SetAttribute("CUEBANNER", inherited.Cluster)
	cluster.SetAttribute("TIP", "Sessions with the same cluster name receive what is typed into any of them.")

	pairs := []string{}
	for _, name := range schemeNames() {
		pairs = append(pairs, name, name)
	}

	scheme := choice(n.Scheme, "Inherited ("+cmp.Or(inherited.Scheme, cmp.Or(settings.Scheme, schemeNames()[0]))+")", pairs...)
	backspace := choice(n.Backspace, "Inherited ("+map[string]string{"del": "Delete", "bs": "Control+H"}[cmp.Or(inherited.Backspace, settings.Backspace)]+")", "del", "Delete (0x7F)", "bs", "Control+H (0x08)")
	backspace.list.SetAttribute("TIP", "Old devices often want Control+H; Ctrl+Backspace sends the other one.")

	font := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Font)
	font.SetAttribute("CUEBANNER", cmp.Or(inherited.Font, settings.Font))

	domain := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Domain)
	domain.SetAttribute("CUEBANNER", inherited.Domain)
	domain.SetAttribute("TIP", "The Windows domain of an RDP login; it can also be written in the user name as DOMAIN\\user.")

	watching := "keyboard and mouse"
	if inherited.ViewOnly == store.On {
		watching = "view only"
	}

	viewOnly := choice(n.ViewOnly, "Inherited ("+watching+")", store.Off, "Keyboard and mouse", store.On, "View only")

	hearing := "here"
	if inherited.Sound == store.Off {
		hearing = "remote"
	}

	sound := choice(n.Sound, "Inherited ("+hearing+")", store.On, "Play here", store.Off, "Leave on the remote computer")

	macros := iup.Text().SetAttributes("MULTILINE=YES, VISIBLECOLUMNS=36, VISIBLELINES=6, EXPAND=YES, FONTFACE=Monospace")
	macros.SetAttribute("VALUE", store.FormatMacros(n.Macros))

	before := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.Before)
	after := iup.Text().SetAttributes("VISIBLECOLUMNS=24, EXPAND=HORIZONTAL").SetAttribute("VALUE", n.After)
	keep := iup.Toggle("Keep it running while connected")
	if n.BeforeKeep {
		keep.SetAttribute("VALUE", "ON")
	}

	keep.SetAttribute("TIP", "For a tunnel or VPN client: it is started, the connection follows, and it is stopped when the session ends.")
	wait := number(n.BeforeWait, 0, 3600)
	wait.SetAttribute("TIP", "How long the command may take, 0 for no limit. When it keeps running: how long to wait before connecting.")
	rules := iup.Text().SetAttributes("MULTILINE=YES, VISIBLECOLUMNS=36, VISIBLELINES=5, EXPAND=YES, FONTFACE=Monospace")
	rules.SetAttribute("VALUE", store.FormatExpect(n.Expect))

	device := iup.List().SetAttributes("DROPDOWN=YES, EDITBOX=YES, VISIBLEITEMS=8, EXPAND=HORIZONTAL")
	for i, d := range serial.Devices() {
		iup.SetAttributeId(device, "", i+1, d)
	}

	device.SetAttribute("VALUE", n.Device)

	baud := iup.List().SetAttributes("DROPDOWN=YES, EDITBOX=YES, VISIBLEITEMS=12, VISIBLECOLUMNS=8, MASK=/d*")
	for i, b := range serial.Bauds {
		iup.SetAttributeId(baud, "", i+1, b)
	}

	baud.SetAttribute("CUEBANNER", cmp.Or(inherited.Baud, serial.DefaultBaud))
	if n.Baud != 0 {
		baud.SetAttribute("VALUE", n.Baud)
	}

	inheritedFraming := inherited.Framing
	if inheritedFraming == "" {
		inheritedFraming = serial.DefaultFraming
	}

	var framings []string
	for _, f := range serial.Framings {
		framings = append(framings, f, f)
	}

	framing := choice(n.Framing, "Inherited ("+inheritedFraming+")", framings...)

	line := []any{"Speed", baud, "Framing", framing.list}
	if !group {
		line = append([]any{"Device", device}, line...)
	}

	for field, text := range map[iup.Ihandle]string{
		host:              "A name or an address. For SSH it can be a Host of ~/.ssh/config, whose options then apply.",
		port:              "Empty takes the usual port of the protocol, or the one the group sets.",
		user:              "Empty takes the group's user, the KeePass entry's, ~/.ssh/config's, or your own name.",
		key:               "A private key file tried before the agent and the password. Empty tries the usual keys in ~/.ssh.",
		forwardX11.list:   "Graphical programs started on the remote host show their windows here, like ssh -X. Needs an X display on this computer.",
		forwardAgent.list: "Lets programs on the remote host use your local SSH agent, like ssh -A. Only for hosts you trust.",
		agent.list:        "Whether keys offered by the SSH agent (ssh-agent, a keyring, KeePassXC) are tried.",
		mode.list:         "Where the password comes from when the server asks for one.",
		password:          "Typed here, it is stored in the system keyring, never in the connections file.",
		jump:              "Another SSH connection to go through first, like ssh -J. Its own jump host is followed too.",
		proxy:             "A command on this computer that carries the connection, like ProxyCommand of ssh: %h, %p, %r and %n become the host, port, user and name. A jump host takes precedence; none turns off the group's.",
		legacy.list:       "Old switches and routers need key exchanges and ciphers that are otherwise refused.",
		reconnect.list:    "When the connection is lost: try again with growing pauses, or wait until Enter is pressed.",
		logging.list:      "Writes everything the session prints to a text file in the logs folder of the preferences.",
		device:            "The serial device, for example /dev/ttyUSB0 or COM3.",
		baud:              "Bits per second. Empty takes 9600 or the group's speed.",
		framing.list:      "Data bits, parity and stop bits, for example 8N1.",
		viewOnly.list:     "View only shows a remote desktop without sending the keyboard or the mouse.",
		before:            "A command run on this computer before connecting. If it fails, the connection is not opened.",
		after:             "A command run on this computer when the session has ended.",
	} {
		field.SetAttribute("TIP", text)
	}

	if missing != "" {
		password.SetAttribute("TIP", missing)
	}

	frameLabels = nil

	network := []any{"Port", port, "User", user}
	if !group {
		network = append([]any{"Host", host}, network...)
	}

	networkFrame := frame("Network", network...)
	lineFrame := frame("Serial line", line...)

	var target iup.Ihandle

	if group {
		target = iup.Vbox(networkFrame, lineFrame).SetAttributes("GAP=10")
	} else {
		target = iup.Zbox(networkFrame, lineFrame).SetAttributes("ALIGNMENT=NW")

		adapt := func() {
			effective := inherited.Protocol
			if v := protocol.GetInt("VALUE"); v >= 2 && v-2 < len(store.Protocols) {
				effective = store.Protocols[v-2]
			}

			if effective == "serial" {
				target.SetAttribute("VALUEPOS", 1)
			} else {
				target.SetAttribute("VALUEPOS", 0)
			}

			hint := store.DefaultPort(effective)
			if parent != nil {
				hint = parent.ChildPort(effective)
			}

			port.SetAttribute("CUEBANNER", "")
			if hint != 0 {
				port.SetAttribute("CUEBANNER", hint)
			}
		}

		adapt()
		protocol.SetCallback("ACTION", iup.ListActionFunc(func(_ iup.Ihandle, _ string, _, state int) int {
			if state == 1 {
				adapt()
			}

			return iup.DEFAULT
		}))
	}

	general := "What it is called and where it connects."
	if group {
		general = "Defaults for everything inside this group."
	}

	pages := []page{
		{"General", general, iup.Vbox(
			frame("Connection", "Name", name, "Protocol", protocol, "Tab title", tabTitle),
			target,
		).SetAttributes("GAP=10")},
		{"Login", "Keys, passwords and the way to the host.", iup.Vbox(
			frame("Keys", "Private key", iup.Hbox(key, browse).SetAttributes("NGAP=4, ALIGNMENT=ACENTER"), "Agent", agent.list, "Agent forwarding", forwardAgent.list, "X11 forwarding", forwardX11.list),
			frame("Password", "Password", mode.list, "", password,
				"KeePass entry", iup.Hbox(entryName, pick).SetAttributes("NGAP=4, ALIGNMENT=ACENTER")),
			frame("Route", "Jump host", jump, "Proxy command", proxy, "Old devices", legacy.list),
		).SetAttributes("GAP=10")},
		{"Session", "What happens while it runs.", iup.Vbox(
			frame("Session", "When it drops", reconnect.list, "Session log", logging.list, "Cluster", cluster),
			frame("Terminal", "Colors", scheme.list, "Font", fontPicker(font, cmp.Or(inherited.Font, settings.Font)), "Backspace sends", backspace.list),
			frame("Remote desktop", "Domain", domain, "Input", viewOnly.list, "Sound", sound.list),
		).SetAttributes("GAP=10")},
	}

	inheritedRules, inheritedBefore, inheritedAfter := []expect.Rule(nil), "", ""
	if parent != nil {
		inheritedRules, inheritedBefore, inheritedAfter = parent.Automation()
	}

	before.SetAttribute("CUEBANNER", inheritedBefore)
	after.SetAttribute("CUEBANNER", inheritedAfter)

	rulesHint := "One rule per line: pattern => text to type, for example assword: => <PASS>\n" +
		"Variables: <IP> <PORT> <USER> <PASS> <NAME> <GV:x> <ENV:x> <CMD:x> <ASK:x>"
	if len(inheritedRules) > 0 {
		rulesHint += fmt.Sprintf("\nLeft empty, the %d rules of the group apply.", len(inheritedRules))
	} else if common, _ := store.ParseExpect(settings.Expect); len(common) > 0 {
		rulesHint += fmt.Sprintf("\nLeft empty, the %d common rules of the preferences apply.", len(common))
	}

	onConnect := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=10, EXPAND=HORIZONTAL")
	iup.SetAttributeId(onConnect, "", 1, "None")
	onConnect.SetAttribute("VALUE", 1)

	scriptNames := scripts()
	if n.Script != "" && !slices.Contains(scriptNames, n.Script) {
		scriptNames = append(scriptNames, n.Script)
	}

	for i, name := range scriptNames {
		iup.SetAttributeId(onConnect, "", i+2, name)

		if name == n.Script {
			onConnect.SetAttribute("VALUE", i+2)
		}
	}

	onConnect.SetAttribute("TIP", "A Lua script from "+scriptsDir+" that runs each time the session is connected")

	noExpect := iup.Toggle("Use no rules here, not the group's and not the common ones")
	if n.NoExpect {
		noExpect.SetAttribute("VALUE", "ON")
	}

	if !group {
		pages = append(pages, page{"Forwards", "Ports carried through the SSH connection.", iup.Vbox(
			forwards,
			hint("One per line, as for ssh:\nL 8080:host:80\nR 2222:localhost:22\nD 1080"),
		).SetAttributes("GAP=8")})
	}

	automation := iup.Vbox(
		iup.Hbox(iup.Label("Expect"), helpButton(helpExpect), iup.Fill(), templateButton(rules)).SetAttributes("ALIGNMENT=ACENTER"),
		rules,
		hint(rulesHint),
		noExpect,
		frame("Local commands", "Run before", iup.Hbox(before, helpButton(helpCommands)).SetAttributes("ALIGNMENT=ACENTER, GAP=4"),
			"", keep, "Seconds", wait, "Run after", after),
	).SetAttributes("GAP=8")

	if !group {
		iup.Append(automation, frame("Script", "Run when connected", iup.Hbox(onConnect, helpButton(helpLua)).SetAttributes("ALIGNMENT=ACENTER, GAP=4")))
	} else {
		iup.Destroy(onConnect)
	}

	pages = append(pages, page{"Automation", "Typed answers and local commands.", automation})

	macrosHint := "One per line: name => text to type. They are in the menu of the session tab.\n" +
		"The text takes the same variables as Expect; end it with \\c to leave out Enter."
	if parent != nil {
		if count := len(parent.AllMacros()); count > 0 {
			macrosHint += fmt.Sprintf("\nThe %d macros of the group are added to these.", count)
		}
	}

	pages = append(pages, page{"Macros", "Texts typed into the session on request.", iup.Vbox(
		iup.Hbox(iup.Label("Macros"), helpButton(helpMacros)).SetAttributes("ALIGNMENT=ACENTER"),
		macros,
		hint(macrosHint),
	).SetAttributes("GAP=8")})

	accepted := false

	ok := iup.Button("Save").SetAttributes("PADDING=14x4")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=14x4")

	title := "Connection"
	if group {
		title = "Group"
	}

	position := &editorPage
	if group {
		position = &groupPage
	}

	dlg := iup.Dialog(iup.Vbox(
		iup.Normalizer(frameLabels...).SetAttribute("NORMALIZE", "HORIZONTAL"),
		pagedBody(pages, position),
		iup.Hbox(iup.Fill(), cancel, ok).SetAttributes("GAP=8"),
	).SetAttributes("NMARGIN=10x10, GAP=10"))
	dlg.SetAttributes("MINBOX=NO, MAXBOX=NO").SetAttribute("TITLE", title)
	iup.SetAttributeHandle(dlg, "DEFAULTENTER", ok)
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))

	ok.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		if strings.TrimSpace(iup.GetAttribute(name, "VALUE")) == "" {
			iup.SetFocus(name)

			return iup.DEFAULT
		}

		if _, err := store.ParseExpect(iup.GetAttribute(rules, "VALUE")); err != nil {
			iup.MessageError(iup.GetDialog(name), "An Expect rule is written as: pattern => text to type. "+err.Error())
			iup.SetFocus(rules)

			return iup.DEFAULT
		}

		if _, err := store.ParseMacros(iup.GetAttribute(macros, "VALUE")); err != nil {
			iup.MessageError(iup.GetDialog(name), "A macro is written as: name => text to type, each name once.")
			iup.SetFocus(macros)

			return iup.DEFAULT
		}

		if _, err := store.ParseForwards(iup.GetAttribute(forwards, "VALUE")); err != nil {
			iup.MessageError(iup.GetDialog(name), "A forward is written as L 8080:host:80, R 2222:localhost:22 or D 1080, one per line.")
			iup.SetFocus(forwards)

			return iup.DEFAULT
		}

		if mode.value() == store.KeePass && entryID == "" {
			iup.MessageError(iup.GetDialog(name), "Choose the KeePass entry the password is read from.")

			return iup.DEFAULT
		}

		accepted = true

		return iup.CLOSE
	}))
	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

	if accepted {
		n.Name = strings.TrimSpace(iup.GetAttribute(name, "VALUE"))
		n.TabTitle = strings.TrimSpace(iup.GetAttribute(tabTitle, "VALUE"))
		n.Protocol = ""

		if v := protocol.GetInt("VALUE"); v >= 2 && v-2 < len(store.Protocols) {
			n.Protocol = store.Protocols[v-2]
		}

		if !group {
			n.Host = strings.TrimSpace(iup.GetAttribute(host, "VALUE"))
		}

		n.Port, _ = strconv.Atoi(iup.GetAttribute(port, "VALUE"))
		n.User = strings.TrimSpace(iup.GetAttribute(user, "VALUE"))
		n.Key = strings.TrimSpace(iup.GetAttribute(key, "VALUE"))
		n.ProxyCommand = strings.TrimSpace(iup.GetAttribute(proxy, "VALUE"))
		n.Agent = agent.value()
		n.ForwardAgent = forwardAgent.value()
		n.ForwardX11 = forwardX11.value()
		n.Legacy = legacy.value()
		n.Reconnect = reconnect.value()
		n.Log = logging.value()

		if !group {
			n.Forwards, _ = store.ParseForwards(iup.GetAttribute(forwards, "VALUE"))
		}

		if !group {
			n.Device = strings.TrimSpace(iup.GetAttribute(device, "VALUE"))
		}

		n.Baud, _ = strconv.Atoi(iup.GetAttribute(baud, "VALUE"))
		n.Framing = framing.value()
		n.Domain = strings.TrimSpace(iup.GetAttribute(domain, "VALUE"))
		n.ViewOnly = viewOnly.value()
		n.Sound = sound.value()
		n.Cluster = strings.TrimSpace(iup.GetAttribute(cluster, "VALUE"))
		n.Scheme = scheme.value()
		n.Backspace = backspace.value()
		n.Font = strings.TrimSpace(iup.GetAttribute(font, "VALUE"))
		n.Macros, _ = store.ParseMacros(iup.GetAttribute(macros, "VALUE"))
		n.NoExpect = iup.GetAttribute(noExpect, "VALUE") == "ON"
		n.Script = ""

		if !group {
			if v := onConnect.GetInt("VALUE"); v >= 2 && v-2 < len(scriptNames) {
				n.Script = scriptNames[v-2]
			}
		}
		n.Expect, _ = store.ParseExpect(iup.GetAttribute(rules, "VALUE"))
		n.Before = strings.TrimSpace(iup.GetAttribute(before, "VALUE"))
		n.BeforeKeep, n.BeforeWait = isOn(keep), max(wait.GetInt("SPINVALUE"), 0)
		n.After = strings.TrimSpace(iup.GetAttribute(after, "VALUE"))

		if v := jump.GetInt("VALUE"); v >= 1 && v <= len(jumpIDs) {
			n.Jump = jumpIDs[v-1]
		}

		if n.ID == "" {
			n.ID = store.NewID()
		}

		was := n.Password
		n.Password = mode.value()
		n.Entry = ""

		if n.Password == store.KeePass {
			n.Entry = entryID
		}

		switch typed := iup.GetAttribute(password, "VALUE"); {
		case n.Password == store.Keyring && typed != "":
			if err := savePassword(n.ID, typed); err != nil {
				n.Password = was
				iup.MessageError(iup.GetHandle("dlg"), keyringError(err))
			}
		case n.Password == store.Keyring && was != store.Keyring && missing != "":
			n.Password = was
			iup.MessageError(iup.GetHandle("dlg"), missing)
		case n.Password == store.Keyring && was != store.Keyring:
			n.Password = was
			iup.MessageError(iup.GetHandle("dlg"), "Type the password to keep it in the keyring.")
		case n.Password != store.Keyring && was == store.Keyring:
			forgetPassword(n.ID)
		}
	}

	iup.Destroy(dlg)

	return accepted
}

type chooser struct {
	list   iup.Ihandle
	values []string
}

func choice(current string, inherited string, pairs ...string) *chooser {
	c := &chooser{list: iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=6, EXPAND=HORIZONTAL"), values: []string{""}}
	iup.SetAttributeId(c.list, "", 1, inherited)
	c.list.SetAttribute("VALUE", 1)

	for i := 0; i+1 < len(pairs); i += 2 {
		c.values = append(c.values, pairs[i])
		iup.SetAttributeId(c.list, "", len(c.values), pairs[i+1])

		if pairs[i] == current {
			c.list.SetAttribute("VALUE", len(c.values))
		}
	}

	return c
}

func (c *chooser) value() string {
	if v := c.list.GetInt("VALUE"); v >= 1 && v <= len(c.values) {
		return c.values[v-1]
	}

	return ""
}

func jumpName(id string) string {
	if n := connections.Find(id); n != nil {
		return n.Name
	}

	return "none"
}

func chooseFile(title, directory string) string {
	dlg := iup.FileDlg().SetAttributes("DIALOGTYPE=OPEN, SHOWHIDDEN=YES, NOCHANGEDIR=YES").SetAttribute("TITLE", title)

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

func chooseFiles(title, directory, filter, info string) []string {
	dlg := iup.FileDlg().SetAttributes("DIALOGTYPE=OPEN, SHOWHIDDEN=YES, NOCHANGEDIR=YES, MULTIPLEFILES=YES, MULTIVALUEPATH=YES").SetAttribute("TITLE", title)
	dlg.SetAttribute("FILTER", filter)
	dlg.SetAttribute("FILTERINFO", info)

	if stat, err := os.Stat(directory); err == nil && stat.IsDir() {
		dlg.SetAttribute("DIRECTORY", directory)
	}

	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))
	defer iup.Destroy(dlg)

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

	if dlg.GetInt("STATUS") == -1 {
		return nil
	}

	count := dlg.GetInt("MULTIVALUECOUNT")
	if count < 2 {
		return []string{iup.GetAttribute(dlg, "VALUE")}
	}

	files := make([]string, 0, count-1)

	for i := 1; i < count; i++ {
		files = append(files, iup.GetAttributeId(dlg, "MULTIVALUE", i))
	}

	return files
}

func keyringError(err error) string {
	if errors.Is(err, secret.ErrUnsupported) {
		return "This system has no keyring service, so the password was not saved. It will be asked for when connecting."
	}

	if errors.Is(err, secret.ErrLocked) {
		return "The keyring is locked, so the password was not saved."
	}

	return "The password was not saved: " + err.Error()
}
