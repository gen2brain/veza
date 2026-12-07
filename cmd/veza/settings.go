package main

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/prefs"
	"github.com/gen2brain/veza/internal/store"
)

var (
	settings     prefs.Prefs
	settingsPage int
)

type page struct {
	name    string
	summary string
	body    iup.Ihandle
}

func windowRows(appearance, rememberWindow, menuKeys, tabTitle iup.Ihandle) []any {
	rows := []any{"Appearance", appearance, "Remember the size and place", rememberWindow}

	if runtime.GOOS != "darwin" {
		rows = append(rows, "Alt and a letter open the menus", menuKeys)
	} else {
		iup.Destroy(menuKeys)
	}

	return append(rows, "Tab title", tabTitle)
}

func settingsPath() string {
	return filepath.Join(iup.GetGlobal("CONFIGDIR"), appName, "preferences.json")
}

func logDir() string {
	if settings.LogDir != "" {
		return settings.LogDir
	}

	return filepath.Join(iup.GetGlobal("DATADIR"), appName, "logs")
}

func styleTerminal(term iup.Ihandle, n *store.Node) {
	font, scheme, backspace := settings.Font, settings.Scheme, settings.Backspace

	if n != nil {
		own := n.Resolve()

		if own.Font != "" {
			font = own.Font
		}

		if own.Scheme != "" {
			scheme = own.Scheme
		}

		if own.Backspace != "" {
			backspace = own.Backspace
		}
	}

	term.SetAttribute("FONT", font)
	if term.GetInt("SCROLLBACKLINES") != settings.Scrollback {
		term.SetAttribute("SCROLLBACKLINES", settings.Scrollback)
	}

	term.SetAttribute("CURSORSTYLE", strings.ToUpper(settings.Cursor))
	term.SetAttribute("CURSORBLINK", yesNo(settings.CursorBlink))
	term.SetAttribute("AUTOCOPY", yesNo(settings.CopyOnSelect))
	term.SetAttribute("BACKSPACEKEY", strings.ToUpper(backspace))
	term.SetAttribute("SCROLLONOUTPUT", yesNo(settings.ScrollOnOutput))
	term.SetAttribute("SCROLLONKEY", yesNo(settings.ScrollOnKey))
	term.SetAttribute("DETECTLINKS", yesNo(settings.Links))
	term.SetAttribute("GRAPHICS", yesNo(settings.Images))
	paint(term, scheme)
}

func yesNo(on bool) string {
	if on {
		return "YES"
	}

	return "NO"
}

func toggle(on bool) iup.Ihandle {
	t := iup.Toggle("")
	if on {
		t.SetAttribute("VALUE", "ON")
	}

	return t
}

func isOn(t iup.Ihandle) bool { return iup.GetAttribute(t, "VALUE") == "ON" }

func dropdown(values []string, current string) iup.Ihandle {
	list := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=6")
	list.SetAttribute("VALUE", 1)

	for i, v := range values {
		iup.SetAttributeId(list, "", i+1, strings.ToUpper(v[:1])+v[1:])

		if v == current {
			list.SetAttribute("VALUE", i+1)
		}
	}

	return list
}

func labeled(labels, values []string, current string) iup.Ihandle {
	list := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=6")
	list.SetAttribute("VALUE", 1)

	for i, label := range labels {
		iup.SetAttributeId(list, "", i+1, label)

		if values[i] == current {
			list.SetAttribute("VALUE", i+1)
		}
	}

	return list
}

func picked(list iup.Ihandle, values []string) string {
	if v := list.GetInt("VALUE"); v >= 1 && v <= len(values) {
		return values[v-1]
	}

	return values[0]
}

func number(value, low, high int) iup.Ihandle {
	return iup.Text().SetAttributes("SPIN=YES, VISIBLECOLUMNS=6").
		SetAttribute("SPINMIN", low).SetAttribute("SPINMAX", high).SetAttribute("SPINVALUE", value)
}

func fontPicker(font iup.Ihandle, fallback string) iup.Ihandle {
	b := iup.Button("...").SetAttributes("PADDING=6x2")
	b.SetCallback("ACTION", iup.ActionFunc(func(ih iup.Ihandle) int {
		dlg := iup.FontDlg().SetAttribute("TITLE", "Terminal font")
		dlg.SetAttribute("VALUE", cmp.Or(strings.TrimSpace(iup.GetAttribute(font, "VALUE")), fallback))
		iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetDialog(ih))
		defer iup.Destroy(dlg)

		iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)

		if dlg.GetInt("STATUS") == 1 {
			font.SetAttribute("VALUE", iup.GetAttribute(dlg, "VALUE"))
		}

		return iup.DEFAULT
	}))

	return iup.Hbox(font, b).SetAttributes("NGAP=4, ALIGNMENT=ACENTER")
}

var frameLabels []iup.Ihandle

func frame(title string, pairs ...any) iup.Ihandle {
	cells := make([]iup.Ihandle, 0, len(pairs))

	for i := 0; i+1 < len(pairs); i += 2 {
		label := iup.Label(pairs[i].(string)).SetAttributes("ALIGNMENT=ALEFT:ACENTER")
		frameLabels = append(frameLabels, label)
		cells = append(cells, label, pairs[i+1].(iup.Ihandle))
	}

	grid := iup.GridBox(cells...).SetAttributes(
		"ORIENTATION=HORIZONTAL, NUMDIV=2, GAPLIN=6, GAPCOL=10, ALIGNMENTLIN=ACENTER, SIZECOL=1, SIZELIN=-1")

	return iup.Frame(iup.Hbox(grid, iup.Fill()).SetAttributes("NMARGIN=10x8")).SetAttribute("TITLE", title)
}

func pagedBody(pages []page, position *int) iup.Ihandle {
	sidebar := iup.List().SetAttributes("SPACING=4, VISIBLECOLUMNS=12, EXPAND=VERTICAL").
		SetAttribute("VISIBLELINES", len(pages))
	title := iup.Label("").SetAttributes("FONTSTYLE=Bold, FONTSIZE=16, EXPAND=HORIZONTAL")
	summary := iup.Label("").SetAttributes(`FGCOLOR="128 128 128", EXPAND=HORIZONTAL`)

	bodies := make([]iup.Ihandle, len(pages))
	for i, p := range pages {
		iup.SetAttributeId(sidebar, "", i+1, p.name)
		bodies[i] = p.body
	}

	stack := iup.Zbox(bodies...).SetAttributes("ALIGNMENT=NW, EXPAND=YES")

	show := func(i int) {
		*position = i
		stack.SetAttribute("VALUEPOS", i)
		title.SetAttribute("TITLE", pages[i].name)
		summary.SetAttribute("TITLE", pages[i].summary)
	}

	sidebar.SetCallback("ACTION", iup.ListActionFunc(func(_ iup.Ihandle, _ string, item, state int) int {
		if state == 1 {
			show(item - 1)
		}

		return iup.DEFAULT
	}))

	if *position >= len(pages) {
		*position = 0
	}

	sidebar.SetAttribute("VALUE", *position+1)
	show(*position)

	content := iup.Vbox(title, summary, stack).SetAttributes("GAP=8, NMARGIN=12x0, EXPAND=YES")

	return iup.Hbox(sidebar, iup.Label("").SetAttribute("SEPARATOR", "VERTICAL"), content).SetAttributes("GAP=8")
}

func showSettings() {
	frameLabels = nil

	appearance := dropdown(prefs.Appearances, settings.Appearance)
	startPage := labeled([]string{"The welcome page", "A local shell", "Nothing"}, prefs.StartPages, settings.StartPage)
	startPage.SetAttribute("TIP", "What the window shows at start when no tab of the last run is reopened")
	tabTitle := iup.Text().SetAttributes("VISIBLECOLUMNS=20").SetAttribute("VALUE", settings.TabTitle)
	tabTitle.SetAttribute("TIP", "What a tab shows unless the connection or its group says otherwise. <WINDOW> is the title the remote program reports (the name until then), "+
		"<NAME> the name of the connection; also <USER>, <HOST>, <PORT>.")
	confirmClose := toggle(settings.ConfirmClose)
	trayIcon := toggle(settings.Tray)
	closeToTray := toggle(settings.CloseToTray)
	notifySessions := toggle(settings.Notify)
	notifySessions.SetAttribute("TIP", "A lost or ended connection, a finished transfer and the per-tab alerts are announced when the tab or the window is not in view")
	atLogin := toggle(autostartEnabled())
	startHidden := toggle(settings.StartHidden)
	startHidden.SetAttribute("TIP", "Started at login, veza shows only its icon in the notification area")
	restoreTabs := toggle(settings.RestoreTabs)
	restoreTabs.SetAttribute("TIP", "The saved connections that were open when veza was closed are opened again at start")
	confirmTab := toggle(settings.ConfirmTabClose)
	rememberWindow := toggle(settings.RememberWindow)
	rememberWindow.SetAttribute("TIP", "The size and place of the window and the width of the connection list are kept between runs")
	menuKeys := toggle(settings.MenuKeys)
	menuKeys.SetAttribute("TIP", "Alt+C, Alt+E, Alt+V, Alt+S and Alt+H then open the menus instead of reaching the terminal")
	quickProtocol := labeled([]string{"SSH", "Telnet", "RDP", "VNC"}, prefs.QuickProtocols, settings.QuickProtocol)
	quickProtocol.SetAttribute("TIP", "What user@host in the quick connect field opens; rdp://, vnc://, telnet:// or ssh:// in front choose another")

	shell := iup.List().SetAttributes("DROPDOWN=YES, EDITBOX=YES, VISIBLEITEMS=8, VISIBLECOLUMNS=24")
	for i, path := range installedShells() {
		iup.SetAttributeId(shell, "", i+1, path)
	}

	shell.SetAttribute("CUEBANNER", systemShell())
	shell.SetAttribute("VALUE", settings.Shell)

	bell := labeled([]string{"Nothing", "A short sound", "A mark on the tab", "A desktop notification"}, prefs.Bells, settings.Bell)
	bell.SetAttribute("TIP", "The mark and the notification are only given for a tab that is not in view")
	hardwareVideo := toggle(settings.HardwareVideo)
	hardwareVideo.SetAttribute("TIP", "H.264 video of RDP sessions is decoded by the graphics card when the system offers it; turn it off if the picture is wrong")
	grabKeyboard := toggle(settings.GrabKeyboard)
	grabKeyboard.SetAttribute("TIP", "While a remote desktop has the focus, Alt+Tab, the Windows or Super key and similar shortcuts go to it instead of this computer; Ctrl+Alt+Home gives them back")
	logTimes := toggle(settings.LogTimes)

	font := iup.Text().SetAttributes("VISIBLECOLUMNS=20").SetAttribute("VALUE", settings.Font).SetAttribute("CUEBANNER", prefs.Default().Font)
	scrollback := number(settings.Scrollback, 0, 1000000)
	cursor := dropdown(prefs.Cursors, settings.Cursor)
	blink := toggle(settings.CursorBlink)
	autocopy := toggle(settings.CopyOnSelect)

	ownSchemes := slices.Clone(settings.Schemes)
	colors := iup.List().SetAttributes("DROPDOWN=YES, VISIBLEITEMS=10")
	listSchemes := func(chosen string) {
		colors.SetAttribute("REMOVEITEM", "ALL")
		colors.SetAttribute("VALUE", 1)

		for i, name := range namesOf(allSchemes(ownSchemes)) {
			iup.SetAttributeId(colors, "", i+1, name)

			if name == chosen {
				colors.SetAttribute("VALUE", i+1)
			}
		}
	}

	listSchemes(settings.Scheme)

	editColors := button("Edit...", func() {
		chosen := picked(colors, namesOf(allSchemes(ownSchemes)))
		if edited, name, ok := editSchemes(iup.GetDialog(colors), ownSchemes, chosen, cmp.Or(strings.TrimSpace(iup.GetAttribute(font, "VALUE")), prefs.Default().Font)); ok {
			ownSchemes = edited
			listSchemes(name)
		}
	})

	backspace := iup.List().SetAttributes(`DROPDOWN=YES, 1="Delete (the usual)", 2="Control+H (old systems)"`)
	backspace.SetAttribute("VALUE", 1)

	if settings.Backspace == "bs" {
		backspace.SetAttribute("VALUE", 2)
	}

	scrollOutput := toggle(settings.ScrollOnOutput)
	scrollKey := toggle(settings.ScrollOnKey)
	links := toggle(settings.Links)
	images := toggle(settings.Images)

	keepalive := number(settings.Keepalive, 0, 3600)
	logs := iup.Text().SetAttributes("VISIBLECOLUMNS=28").SetAttribute("VALUE", settings.LogDir).
		SetAttribute("CUEBANNER", filepath.Join(iup.GetGlobal("DATADIR"), appName, "logs"))

	browser := func(text iup.Ihandle, title string) iup.Ihandle {
		b := iup.Button("...").SetAttributes("PADDING=6x2")
		b.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
			home, _ := os.UserHomeDir()

			if file := chooseFile(title, home); file != "" {
				text.SetAttribute("VALUE", file)
			}

			return iup.DEFAULT
		}))

		return iup.Hbox(text, b).SetAttributes("NGAP=4, ALIGNMENT=ACENTER")
	}

	keepassFile := iup.Text().SetAttributes("VISIBLECOLUMNS=28").SetAttribute("VALUE", settings.KeePassFile)
	keepassKey := iup.Text().SetAttributes("VISIBLECOLUMNS=28").SetAttribute("VALUE", settings.KeePassKey).
		SetAttribute("CUEBANNER", "none")

	names := make([]string, 0, len(settings.Variables))
	for k := range settings.Variables {
		names = append(names, k)
	}

	sort.Strings(names)

	var defined strings.Builder
	for _, k := range names {
		defined.WriteString(k + " = " + settings.Variables[k] + "\n")
	}

	commonRules := iup.Text().SetAttributes("MULTILINE=YES, VISIBLECOLUMNS=36, VISIBLELINES=5, EXPAND=YES, FONTFACE=Monospace")
	commonRules.SetAttribute("VALUE", settings.Expect)

	commonMacros := iup.Text().SetAttributes("MULTILINE=YES, VISIBLECOLUMNS=36, VISIBLELINES=5, EXPAND=YES, FONTFACE=Monospace")
	commonMacros.SetAttribute("VALUE", settings.Macros)

	openScripts := button("Open", func() {
		if err := os.MkdirAll(scriptsDir, 0o700); err != nil {
			iup.MessageError(iup.GetHandle("dlg"), err.Error())

			return
		}

		iup.Help(scriptsDir)
	}).SetAttribute("TIP", "Show the folder in the file manager; init.lua in it is run at start for hooks and menu actions")

	unsafeScripts := toggle(settings.ScriptsUnsafe)
	unsafeScripts.SetAttribute("TIP", "Off, a script can only talk to its session. On, it also gets Lua's io and os libraries: only for scripts you trust.")

	globals := iup.Text().SetAttributes("MULTILINE=YES, VISIBLECOLUMNS=36, VISIBLELINES=8, EXPAND=YES, FONTFACE=Monospace")
	globals.SetAttribute("VALUE", defined.String())

	for field, text := range map[iup.Ihandle]string{
		appearance:   "System follows the light or dark setting of the desktop.",
		confirmClose: "Asks before the window is closed while more than one session is open.",
		closeToTray:  "Closing the window hides it and the sessions stay connected; Quit in the icon's menu ends them.",
		font:         "The font of every terminal, with its size; ... opens the font dialog. A monospaced font keeps the columns straight.",
		scrollback:   "How many lines a terminal keeps above the screen.",
		autocopy:     "Selecting text in a terminal copies it to the clipboard at once.",
		colors:       "The text, background and 16 base colors of every terminal.",
		backspace:    "Most systems expect Delete (0x7F). Some old devices want Control+H (0x08); Ctrl+Backspace sends the other one.",
		scrollOutput: "While you read the history, new text brings the view back to the last line.",
		links:        "Addresses in the text are underlined; Ctrl and a click opens them.",
		images:       "Pictures sent by programs such as chafa, timg or image previews in file managers (Kitty graphics and sixel).",
		keepalive:    "Seconds between the small messages that keep an idle SSH connection open; 0 sends none.",
		shell:        "The program Local shell runs, with its arguments. Empty runs the system's shell.",
		logs:         "Where session logs are written when a connection has its session log on.",
		keepassKey:   "Only when the database is opened with a key file, alone or together with the password.",
	} {
		field.SetAttribute("TIP", text)
	}

	pages := []page{
		{"General", "How the application starts and looks.", iup.Vbox(
			frame("Window", windowRows(appearance, rememberWindow, menuKeys, tabTitle)...),
			frame("Notification area", "Show an icon", trayIcon, "Keep running when the window is closed", closeToTray, "Desktop notifications", notifySessions),
		).SetAttributes("GAP=10")},
		{"Sessions", "Opening and closing tabs.", iup.Vbox(
			frame("At start", "Start at login", atLogin, "Start hidden in the tray", startHidden,
				"Show", startPage, "Reopen the tabs of the last run", restoreTabs),
			frame("Closing", "Ask before closing sessions", confirmClose, "Ask before closing a connected tab", confirmTab),
			frame("Quick connect", "Protocol", quickProtocol),
			frame("Local shell", "Program", shell),
		).SetAttributes("GAP=10")},
		{"Terminal", "Font, history and cursor of every terminal.", iup.Vbox(
			frame("Text", "Font", fontPicker(font, prefs.Default().Font), "Colors", iup.Hbox(colors, editColors).SetAttributes("NGAP=4, ALIGNMENT=ACENTER"), "Cursor", cursor, "Cursor blinks", blink, "Show images", images),
			frame("History", "Lines kept", scrollback, "Jump to the end on new text", scrollOutput, "Jump to the end on a key", scrollKey),
			frame("Keys and mouse", "Backspace sends", backspace, "Copy when selecting", autocopy, "Clickable links", links, "When the bell rings", bell),
		).SetAttributes("GAP=10")},
		{"SSH", "Defaults for SSH sessions.", iup.Vbox(
			frame("Connection", "Keepalive seconds", keepalive),
			frame("Session logs", "Folder", logs, "Time on every line", logTimes),
		).SetAttributes("GAP=10")},
		{"Remote desktop", "Defaults for RDP and VNC sessions.", iup.Vbox(
			frame("Video", "Decode with the GPU", hardwareVideo),
			frame("Keyboard", "Send system shortcuts to the remote desktop", grabKeyboard),
		).SetAttributes("GAP=10")},
		{"KeePass", "A database to read passwords from.", iup.Vbox(
			frame("Database", "File", browser(keepassFile, "KeePass database"), "Key file", browser(keepassKey, "Key file")),
			hint("A connection whose password is \"Read from KeePass\" takes it from an entry of this file.\n"+
				"The master password is asked for once and the file is only read."),
		).SetAttributes("GAP=8")},
		{"Automation", "Rules and macros every connection gets.", iup.Vbox(
			iup.Hbox(iup.Label("Common Expect rules"), helpButton(helpExpect), iup.Fill(), templateButton(commonRules)).SetAttributes("ALIGNMENT=ACENTER"),
			commonRules,
			hint("Used by a connection when neither it nor its groups set rules. One per line: pattern => text to type."),
			iup.Hbox(iup.Label("Common macros"), helpButton(helpMacros)).SetAttributes("ALIGNMENT=ACENTER"),
			commonMacros,
			hint("Offered in the menu of every session tab. One per line: name => text to type."),
			frame("Lua scripts", "Folder", iup.Hbox(iup.Label(scriptsDir), openScripts, helpButton(helpLua)).SetAttributes("NGAP=8, ALIGNMENT=ACENTER"),
				"May run commands and use files", unsafeScripts),
		).SetAttributes("GAP=8")},
		{"Variables", "Values shared by every connection.", iup.Vbox(
			iup.Hbox(iup.Label("Variables"), helpButton(helpVariables)).SetAttributes("ALIGNMENT=ACENTER"),
			globals,
			hint("One per line: name = value. Use it as <GV:name> in Expect rules and commands.\n"+
				"The file is not encrypted: passwords belong in the keyring, as <PASS>."),
		).SetAttributes("GAP=8")},
	}

	save := iup.Button("Save").SetAttributes("PADDING=14x4")
	cancel := iup.Button("Cancel").SetAttributes("PADDING=14x4")

	normalizer := iup.Normalizer(frameLabels...).SetAttribute("NORMALIZE", "HORIZONTAL")

	dlg := iup.Dialog(iup.Vbox(
		normalizer,
		pagedBody(pages, &settingsPage),
		iup.Hbox(iup.Fill(), cancel, save).SetAttributes("GAP=8"),
	).SetAttributes("NMARGIN=10x10, GAP=10"))
	dlg.SetAttributes("TITLE=Preferences, MINBOX=NO, MAXBOX=NO")
	iup.SetAttributeHandle(dlg, "PARENTDIALOG", iup.GetHandle("dlg"))
	iup.SetAttributeHandle(dlg, "DEFAULTESC", cancel)

	saved := false

	cancel.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int { return iup.CLOSE }))
	save.SetCallback("ACTION", iup.ActionFunc(func(iup.Ihandle) int {
		next := settings
		next.Appearance = picked(appearance, prefs.Appearances)
		next.StartPage = picked(startPage, prefs.StartPages)
		next.TabTitle = iup.GetAttribute(tabTitle, "VALUE")
		next.ConfirmClose = isOn(confirmClose)
		next.Tray = isOn(trayIcon)
		next.CloseToTray = isOn(closeToTray)
		next.Notify = isOn(notifySessions)
		next.RestoreTabs = isOn(restoreTabs)
		next.StartHidden = isOn(startHidden)
		next.ConfirmTabClose = isOn(confirmTab)
		next.RememberWindow = isOn(rememberWindow)
		next.MenuKeys = isOn(menuKeys)
		next.QuickProtocol = picked(quickProtocol, prefs.QuickProtocols)
		next.Shell = strings.TrimSpace(iup.GetAttribute(shell, "VALUE"))
		next.Bell = picked(bell, prefs.Bells)
		next.HardwareVideo = isOn(hardwareVideo)
		next.GrabKeyboard = isOn(grabKeyboard)
		next.LogTimes = isOn(logTimes)
		next.Font = strings.TrimSpace(iup.GetAttribute(font, "VALUE"))
		next.Scrollback, _ = strconv.Atoi(iup.GetAttribute(scrollback, "VALUE"))
		next.Cursor = picked(cursor, prefs.Cursors)
		next.CursorBlink = isOn(blink)
		next.CopyOnSelect = isOn(autocopy)
		next.Schemes = ownSchemes
		next.Scheme = picked(colors, namesOf(allSchemes(ownSchemes)))
		next.Backspace = picked(backspace, prefs.Backspaces)
		next.ScrollOnOutput = isOn(scrollOutput)
		next.ScrollOnKey = isOn(scrollKey)
		next.Links = isOn(links)
		next.Images = isOn(images)
		next.Keepalive, _ = strconv.Atoi(iup.GetAttribute(keepalive, "VALUE"))
		next.LogDir = strings.TrimSpace(iup.GetAttribute(logs, "VALUE"))
		next.KeePassFile = strings.TrimSpace(iup.GetAttribute(keepassFile, "VALUE"))
		next.KeePassKey = strings.TrimSpace(iup.GetAttribute(keepassKey, "VALUE"))
		next.Expect = strings.TrimSpace(iup.GetAttribute(commonRules, "VALUE"))
		next.Macros = strings.TrimSpace(iup.GetAttribute(commonMacros, "VALUE"))

		if _, err := store.ParseExpect(next.Expect); err != nil {
			iup.MessageError(iup.GetDialog(commonRules), "An Expect rule is written as: pattern => text to type. "+err.Error())
			iup.SetFocus(commonRules)

			return iup.DEFAULT
		}

		if _, err := store.ParseMacros(next.Macros); err != nil {
			iup.MessageError(iup.GetDialog(commonMacros), "A macro is written as: name => text to type, each name once.")
			iup.SetFocus(commonMacros)

			return iup.DEFAULT
		}

		next.ScriptsUnsafe = isOn(unsafeScripts)
		next.Variables = map[string]string{}

		for line := range strings.SplitSeq(iup.GetAttribute(globals, "VALUE"), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}

			k, v, found := strings.Cut(line, "=")
			if k = strings.TrimSpace(k); !found || k == "" || strings.ContainsAny(k, "<>: ") {
				iup.MessageError(iup.GetDialog(globals), "A variable is written as: name = value. The name has no spaces.")
				iup.SetFocus(globals)

				return iup.DEFAULT
			}

			next.Variables[k] = strings.TrimSpace(v)
		}

		next.Normalize()

		if on := isOn(atLogin); on != autostartEnabled() {
			if err := setAutostart(on); err != nil {
				iup.MessageError(iup.GetDialog(atLogin), "Start at login was not changed: "+err.Error())
			}
		}

		settings = next
		saved = true

		return iup.CLOSE
	}))

	iup.Popup(dlg, iup.CENTERPARENT, iup.CENTERPARENT)
	iup.Destroy(dlg)

	if !saved {
		return
	}

	if err := settings.Save(settingsPath()); err != nil {
		iup.MessageError(iup.GetHandle("dlg"), "The preferences were not saved: "+err.Error())
	}

	iup.SetGlobal("APPEARANCE", strings.ToUpper(settings.Appearance))

	for _, s := range sessions {
		if iup.GetClassName(s.focus) == "canvas" {
			s.focus.SetAttribute("KEYBOARDGRAB", yesNo(settings.GrabKeyboard))
		}
	}

	if settings.Tray {
		addTray()
	} else {
		removeTray()
	}

	loadEngine()
	menuTitles()

	for _, s := range sessions {
		if s.name != "" && !s.page {
			s.compose()
			retitle(s)
		}

		if iup.GetClassName(s.focus) == "terminal" {
			styleTerminal(s.focus, s.node)
		}
	}
}
