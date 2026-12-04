//go:build !windows && !darwin

package main

import (
	"errors"
	"os"
	"path/filepath"
)

func autostartPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(dir, "autostart", appID+".desktop"), nil
}

func autostartEnabled() bool {
	path, err := autostartPath()
	if err != nil {
		return false
	}

	_, err = os.Stat(path)

	return err == nil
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

	return writeFile(path, []byte(entryFor(execQuote(exe)+" "+autostartFlag)+"X-GNOME-Autostart-enabled=true\n"))
}
