package main

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func autostartPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, "Library", "LaunchAgents", appID+".plist"), nil
}

func autostartEnabled() bool {
	path, err := autostartPath()
	if err != nil {
		return false
	}

	_, err = os.Stat(path)

	return err == nil
}

func plistString(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))

	return "<string>" + b.String() + "</string>"
}

func setAutostart(on bool) error {
	path, err := autostartPath()
	if err != nil {
		return err
	}

	if !on {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}

		return nil
	}

	exe, err := executable()
	if err != nil {
		return err
	}

	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	` + plistString(appID) + `
	<key>ProgramArguments</key>
	<array>
		` + plistString(exe) + `
		` + plistString(autostartFlag) + `
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`

	return writeFile(path, []byte(plist))
}
