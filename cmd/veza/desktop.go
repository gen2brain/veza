package main

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed dist/linux/io.github.gen2brain.veza.desktop
var desktopEntry string

const autostartFlag = "--autostart"

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}

	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}

	return exe, nil
}

func execQuote(path string) string {
	if !strings.ContainsAny(path, " \t\n\"'\\`$<>~|&;*?#()") {
		return path
	}

	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)

	return `"` + r.Replace(path) + `"`
}

func entryFor(command string) string {
	return strings.Replace(desktopEntry, "\nExec=veza\n", "\nExec="+command+"\n", 1)
}

func dataDir() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".local", "share"), nil
}

func installPaths() (desktop, icon string, err error) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return "", "", errors.New("the desktop menu entry is for Linux and BSD desktops; on " + runtime.GOOS + " the installer adds veza to the system")
	}

	dir, err := dataDir()
	if err != nil {
		return "", "", err
	}

	return filepath.Join(dir, "applications", appID+".desktop"),
		filepath.Join(dir, "icons", "hicolor", "scalable", "apps", appID+".svg"), nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

func install() error {
	desktop, icon, err := installPaths()
	if err != nil {
		return err
	}

	exe, err := executable()
	if err != nil {
		return err
	}

	if err := writeFile(icon, svgLogo); err != nil {
		return err
	}

	themeChanged(icon)

	return writeFile(desktop, []byte(entryFor(execQuote(exe))))
}

func themeChanged(icon string) {
	theme := filepath.Dir(filepath.Dir(filepath.Dir(icon)))
	now := time.Now()
	os.Chtimes(theme, now, now)
}

func uninstall() error {
	desktop, icon, err := installPaths()
	if err != nil {
		return err
	}

	var errs []error

	for _, p := range []string{desktop, icon} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}

	themeChanged(icon)

	return errors.Join(errs...)
}
