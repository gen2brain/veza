// Package prefs keeps the preferences of the application.
package prefs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Appearances the application can take.
var Appearances = []string{"system", "light", "dark"}

// Backspaces are the bytes the Backspace key can send.
var Backspaces = []string{"del", "bs"}

// Cursors a terminal can show.
var Cursors = []string{"block", "bar", "underline"}

var (
	// Bells, QuickProtocols and StartPages are the values of Bell, QuickProtocol and StartPage.
	Bells          = []string{"off", "sound", "mark", "notify"}
	QuickProtocols = []string{"ssh", "telnet", "rdp", "vnc"}
	StartPages     = []string{"welcome", "shell", "empty"}
)

// Prefs are the preferences.
type Prefs struct {
	// Appearance is system, light or dark.
	Appearance string `json:"appearance"`
	// StartPage is what the window shows at start when no tab is reopened: "welcome", "shell" or "empty".
	StartPage string `json:"start_page"`
	// ConfirmClose asks before closing the window while sessions are open.
	ConfirmClose bool `json:"confirm_close"`
	// Tray shows an icon in the notification area.
	Tray bool `json:"tray"`
	// CloseToTray keeps the application and its sessions running in the notification area when the window is closed.
	CloseToTray bool `json:"close_to_tray"`
	// StartHidden keeps the window hidden in the tray when the application is started at login.
	StartHidden bool `json:"start_hidden"`

	// TabTitle is the template of tab titles, with <NAME>, <WINDOW>, <USER>, <HOST> and <PORT>.
	TabTitle string `json:"tab_title"`
	// Notify shows desktop notifications about sessions that are not in view.
	Notify bool `json:"notify"`
	// MenuKeys lets Alt and a letter open the menus.
	MenuKeys bool `json:"menu_keys"`
	// RestoreTabs opens the connections that were open when the application was last closed.
	RestoreTabs bool `json:"restore_tabs"`
	// ConfirmTabClose asks before closing a tab whose session is connected.
	ConfirmTabClose bool `json:"confirm_tab_close"`
	// RememberWindow keeps the size and place of the window and the width of the connection list between runs.
	RememberWindow bool `json:"remember_window"`
	// QuickProtocol is the protocol of a quick connect address that names none: ssh, telnet, rdp or vnc.
	QuickProtocol string `json:"quick_protocol"`
	// Shell is the command of the local shell; empty runs the system's.
	Shell string `json:"shell,omitempty"`
	// Bell is what a bell in a terminal does: off, sound, mark or notify.
	Bell string `json:"bell"`
	// HardwareVideo decodes the video of remote desktops with the graphics hardware when it can.
	HardwareVideo bool `json:"hardware_video"`
	// GrabKeyboard sends system shortcuts such as Alt+Tab to a remote desktop that has the focus.
	GrabKeyboard bool `json:"grab_keyboard"`
	// LogTimes starts every line of a session log with the time.
	LogTimes bool `json:"log_times"`

	// Font is the terminal font as an IUP FONT value, such as "Monospace, 11".
	Font string `json:"font"`
	// Scrollback is the number of history lines of a terminal.
	Scrollback int `json:"scrollback"`
	// Cursor is block, bar or underline.
	Cursor string `json:"cursor"`
	// CursorBlink makes the terminal cursor blink.
	CursorBlink bool `json:"cursor_blink"`
	// CopyOnSelect copies selected terminal text to the clipboard.
	CopyOnSelect bool `json:"copy_on_select"`
	// Scheme names the colors of a terminal; empty takes the default ones.
	Scheme string `json:"scheme"`
	// Schemes are the color schemes made by the user, offered after the built-in ones.
	Schemes []Scheme `json:"schemes,omitempty"`
	// Backspace is the byte the Backspace key sends: del or bs.
	Backspace string `json:"backspace"`
	// ScrollOnOutput and ScrollOnKey bring a terminal back to its last line when text arrives or a key is pressed.
	ScrollOnOutput bool `json:"scroll_on_output"`
	ScrollOnKey    bool `json:"scroll_on_key"`
	// Links makes addresses in terminal text clickable.
	Links bool `json:"links"`
	// Images shows pictures that programs send with the Kitty graphics protocol or sixel.
	Images bool `json:"images"`

	// Keepalive is the number of seconds between SSH keepalive requests; 0 sends none.
	Keepalive int `json:"keepalive"`
	// LogDir is where session logs are written; empty takes the data directory of the application.
	LogDir string `json:"log_dir"`

	// KeePassFile is the KeePass database passwords are read from, KeePassKey its key file; both may be empty.
	KeePassFile string `json:"keepass_file"`
	KeePassKey  string `json:"keepass_key"`

	// Expect and Macros are the common rules and macros, in the text form of the editor.
	Expect string `json:"expect,omitempty"`
	Macros string `json:"macros,omitempty"`

	// ScriptsUnsafe lets scripts run local commands and read or write files.
	ScriptsUnsafe bool `json:"scripts_unsafe"`

	// Variables are the values <GV:name> stands for.
	Variables map[string]string `json:"variables,omitempty"`
}

// Scheme is a named set of terminal colors written as "rrggbb"; empty ones are left to the terminal.
type Scheme struct {
	Name               string     `json:"name"`
	Text               string     `json:"text"`
	Background         string     `json:"background"`
	Cursor             string     `json:"cursor,omitempty"`
	SelectedText       string     `json:"selected_text,omitempty"`
	SelectedBackground string     `json:"selected_background,omitempty"`
	Colors             [16]string `json:"colors"`
}

func defaultFont(goos string) string {
	switch goos {
	case "darwin":
		return "Menlo, 13"
	case "windows":
		return "Consolas, 11"
	}

	return "Monospace, 11"
}

// Default returns the preferences of a new installation.
func Default() Prefs {
	return Prefs{
		StartPage:      "welcome",
		Appearance:     "system",
		ConfirmClose:   true,
		Tray:           true,
		CloseToTray:    true,
		Notify:         true,
		TabTitle:       "<WINDOW>",
		Font:           defaultFont(runtime.GOOS),
		Scrollback:     10000,
		Cursor:         "block",
		Backspace:      "del",
		ScrollOnOutput: true,
		ScrollOnKey:    true,
		Links:          true,
		Images:         true,
		Keepalive:      30,
		RememberWindow: true,
		QuickProtocol:  "ssh",
		Bell:           "off",
		HardwareVideo:  true,
		GrabKeyboard:   true,
	}
}

// Normalize replaces values that are out of range with the defaults.
func (p *Prefs) Normalize() {
	d := Default()

	if strings.TrimSpace(p.TabTitle) == "" {
		p.TabTitle = d.TabTitle
	}

	if !slices.Contains(Appearances, p.Appearance) {
		p.Appearance = d.Appearance
	}

	if !slices.Contains(StartPages, p.StartPage) {
		p.StartPage = d.StartPage
	}

	if !slices.Contains(Cursors, p.Cursor) {
		p.Cursor = d.Cursor
	}

	if !slices.Contains(Backspaces, p.Backspace) {
		p.Backspace = d.Backspace
	}

	if strings.TrimSpace(p.Font) == "" {
		p.Font = d.Font
	}

	if p.Scrollback < 0 || p.Scrollback > 1000000 {
		p.Scrollback = d.Scrollback
	}

	if p.Keepalive < 0 || p.Keepalive > 3600 {
		p.Keepalive = d.Keepalive
	}

	if !slices.Contains(Bells, p.Bell) {
		p.Bell = d.Bell
	}

	if !slices.Contains(QuickProtocols, p.QuickProtocol) {
		p.QuickProtocol = d.QuickProtocol
	}
}

// Load reads the preferences from path; a missing file gives the defaults.
func Load(path string) (Prefs, error) {
	p := Default()

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}

	if err != nil {
		return p, err
	}

	if err := json.Unmarshal(data, &p); err != nil {
		return Default(), fmt.Errorf("prefs: %s: %w", path, err)
	}

	p.Normalize()

	return p, nil
}

// Save writes the preferences to path.
func (p Prefs) Save(path string) error {
	p.Normalize()

	data, err := json.MarshalIndent(p, "", "\t")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}

	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()

		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), path)
}
