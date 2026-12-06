package main

import (
	"fmt"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza"
)

const fence = "```"

const helpExpect = `## Expect rules

Rules answer prompts of the session, one after another:

` + fence + `
pattern => text to type
` + fence + `

The rules run in order: veza waits up to 30 seconds for the pattern of the first rule, types its answer, then waits for the pattern of the next one. A pattern is a regular expression.

` + fence + `
assword: => <PASS>
(yes/no)\? => yes
\$ $ => cd /srv
` + fence + `

**Variables** in the answer: ` + "`<IP>` `<PORT>` `<USER>` `<PASS>` `<NAME>`" + `, global variables ` + "`<GV:name>`" + `, environment variables ` + "`<ENV:name>`" + `, the output of a local command ` + "`<CMD:command>`" + `, and a question asked when the rule fires ` + "`<ASK:label>`" + `.

End an answer with ` + "`\\c`" + ` to leave out Enter. A connection without rules takes those of its group, and then the common rules of Preferences.

[The complete reference](AUTOMATION.md)`

const helpMacros = `## Macros

Texts typed into the session on request, from the **Send** menu of the tab:

` + fence + `
name => text to type
` + fence + `

They take the same variables as Expect rules, such as ` + "`<PASS>`" + ` or ` + "`<GV:name>`" + `. End the text with ` + "`\\c`" + ` to leave out Enter.

The macros of a connection are added to those of its groups and the common ones of Preferences.

[The complete reference](AUTOMATION.md)`

const helpCommands = `## Local commands

**Run before** runs on this computer before connecting; when it fails, the connection is not opened. **Run after** runs when a session that was connected has ended.

**Keep it running while connected** is for a tunnel or a VPN client: it is started, the connection follows, and it is stopped with everything it started when the session ends.

**Seconds** is how long the command may take, 0 for no limit; when it keeps running, how long to wait before connecting. The commands take the same variables as Expect rules.

[The complete reference](AUTOMATION.md)`

const helpLua = `## Lua scripts

Scripts are Lua files in the scripts folder. A script started for a session talks to it:

` + fence + `
session:expect("[Pp]assword: $")
session:send(secret("<PASS>"))
` + fence + `

**init.lua** runs at start and can add hooks and menu actions:

` + fence + `
veza.on("connect", function(s) s:send("uptime") end)
veza.on("output", "refused", function(s, text) veza.notify(s.name .. " " .. text) end)
veza.on("before_connect", function(c) return c.host ~= "old.lan" end)
veza.action("Uptime", function(s) s:send("uptime") end)
veza.every(60, function() end)
` + fence + `

Also: ` + "`veza.sessions()`" + `, ` + "`veza.connection(path):open()`" + `, ` + "`veza.ask`" + `, ` + "`veza.choose`" + `, ` + "`veza.notify`" + `, ` + "`veza.clipboard`" + `, ` + "`veza.var`" + `, ` + "`veza.save`" + `, ` + "`sleep`" + `.

Local files and commands are allowed only when Preferences say so.

[The complete reference](SCRIPTS.md)`

const helpVariables = `## Variables

Values shared by every connection, one per line:

` + fence + `
name = value
` + fence + `

Use them as ` + "`<GV:name>`" + ` in Expect rules, macros and local commands, and from Lua with ` + "`veza.var(name)`" + `.

The file is not encrypted: passwords belong in the keyring, as ` + "`<PASS>`" + `.

[The complete reference](AUTOMATION.md)`

var helpPopover iup.Ihandle

func markdownText(markdown string, columns, lines int) iup.Ihandle {
	text := iup.Text().SetAttributes("MULTILINE=YES, READONLY=YES, FORMATTING=YES, WORDWRAP=YES, BORDER=NO, CANFOCUS=NO")
	text.SetAttribute("VISIBLECOLUMNS", columns)
	text.SetAttribute("VISIBLELINES", lines)
	text.SetAttribute("MARKDOWNVALUE", markdown)
	followLinks(text)

	return text
}

func followLinks(text iup.Ihandle) {
	text.SetCallback("LINK_CB", iup.TextLinkFunc(func(_ iup.Ihandle, url string) int {
		open := map[string]func(){"SCRIPTS.md": openScripts, "AUTOMATION.md": openAutomation}[url]
		if open == nil {
			return iup.DEFAULT
		}

		if helpPopover != 0 {
			helpPopover.SetAttribute("VISIBLE", "NO")
		}

		onMain(open)

		return iup.IGNORE
	}))
}

func helpButton(markdown string) iup.Ihandle {
	b := iup.Button("").SetAttributes("FLAT=YES, CANFOCUS=NO, PADDING=2x2").SetAttribute("TIP", "Help")
	withIcon(b, "help")

	b.SetCallback("ACTION", iup.ActionFunc(func(ih iup.Ihandle) int {
		if helpPopover != 0 {
			iup.Destroy(helpPopover)
		}

		helpPopover = iup.Popover(iup.Vbox(markdownText(markdown, 64, 18)).SetAttributes("NMARGIN=12x10"))
		helpPopover.SetAttributes("PLACEMENT=BOTTOM, AUTOHIDE=YES")
		iup.SetAttributeHandle(helpPopover, "ANCHOR", ih)
		helpPopover.SetAttribute("VISIBLE", "YES")

		return iup.DEFAULT
	}))

	return b
}

func keyOf(title string) string {
	for _, c := range commands {
		if c.title == title {
			return c.shown()
		}
	}

	return ""
}

func welcomeText() string {
	return fmt.Sprintf(`# Welcome to veza

veza keeps your SSH, Telnet, serial, RDP and VNC connections together, each in a tab of its own.

## Getting started

- **New connection** (%s) adds a connection to the selected group; a **New group** holds connections that share settings, which everything inside it inherits.
- **Quick connect** (%s): type `+"`user@host`"+` and press Enter; `+"`rdp://host`"+`, `+"`vnc://host`"+` or `+"`telnet://host`"+` open other protocols.
- **Search** (%s) finds connections by name, group, host or user; **Recent** reopens the last ones.
- **Import...** in the **Connection** menu brings connections over from mRemoteNG, MobaXterm, RDCMan, Remote Desktop files, Ásbrú and PAC Manager, PuTTY, Remmina or an SSH config file.
- **Local shell** (%s) opens a terminal on this computer.

## Good to know

- Passwords are kept in the keyring of the system, or read from a KeePass database.
- The hosts of `+"`~/.ssh/config`"+` show up in the list by themselves, in a group of their own.
- Expect rules, macros, Lua scripts and commands before and after a session automate logins and chores; see [Automation](AUTOMATION.md) and [Lua scripts](SCRIPTS.md).
- %s lists the keyboard shortcuts. Preferences choose what shows at start: this page, a local shell or nothing.

[Project page](https://github.com/gen2brain/veza)
`, keyOf("New connection"), keyOf("Quick connect"), keyOf("Search connections"), keyOf("Local shell"), keyOf("Keyboard shortcuts"))
}

func openWelcome() {
	openPage("Welcome", welcomeText())
}

func openScripts() {
	openPage("Lua scripts", veza.Scripts)
}

func openAutomation() {
	openPage("Automation", veza.Automation)
}

func openPage(name, markdown string) {
	for _, s := range sessions {
		if s.page && s.name == name {
			showTab(position(s))

			return
		}
	}

	text := iup.Text().SetAttributes("MULTILINE=YES, READONLY=YES, FORMATTING=YES, WORDWRAP=YES, EXPAND=YES, BORDER=NO, VISIBLECOLUMNS=20, VISIBLELINES=4")
	text.SetAttribute("MARKDOWNVALUE", markdown)
	text.SetAttribute("PADDING", "16x12")
	followLinks(text)

	s := &session{name: name, title: name, view: text, icon: "help", page: true}
	addSession(s)
}
