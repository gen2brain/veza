veza
====

veza is a connection manager. SSH, Telnet, serial lines, RDP and VNC are implemented in the program itself,
no external clients are started.

<a href="cmd/veza/images/veza.gif"><img src="cmd/veza/images/veza.gif" alt="veza on Linux, Windows and macOS" width="880"></a>

Features
--------

* SSH with keys, agent, passwords and keyboard-interactive logins, jump hosts, port forwards, agent and X11 forwarding
* SFTP file pane beside the terminal, over the same SSH connection
* RDP with Network Level Authentication, H.264 video decoded on the GPU, clipboard, resize to the tab, screenshots
* VNC with TLS, clipboard, resize to the tab, screenshots
* System shortcuts such as Alt+Tab sent to the remote desktop
* Telnet, serial lines and local shells
* Settings inherited from groups: login, jump host, terminal colors and font, tab title, automation
* Passwords in the keyring of the system or read from a KeePass database
* Expect rules, macros, variables, commands before and after a session, clusters that share typed input
* Lua scripts: on connect, from the menus, over a whole group, with hooks, timers and custom menu actions
* Reconnect, session logs, desktop notifications, favorites, search, keyboard shortcuts, a tray icon, start at login
* Imports from Ásbrú and PAC Manager, mRemoteNG, MobaXterm, RDCMan, Remote Desktop files, PuTTY, Remmina and OpenSSH config files

Download
--------

Binaries for Linux, Windows and macOS are on the [releases](https://github.com/gen2brain/veza/releases/latest) page:

* Linux: x86_64 and aarch64, with GTK3 or Qt 6
* Windows: x86_64, Win32 or WinUI 3 (WinUI needs the Windows App Runtime)
* macOS: Apple Silicon and Intel, signed and notarized

Install
-------

```
CGO_ENABLED=0 go install github.com/gen2brain/veza/cmd/veza@latest
```

This installs `veza` in `GOBIN`, you can point `GOBIN` to e.g. `/usr/local/bin` or `~/.local/bin`.
`CGO_ENABLED=0` needs no C compiler: the [IUP](https://github.com/gen2brain/iup-go) library is bundled and loaded at run time.
Add `-ldflags "-s -w"` to strip debug symbols. On Linux and BSD, `veza --install` adds it to the desktop menu.

Scripts
-------

Lua scripts answer prompts, open connections, ask the user and add hooks and menu actions:

```lua
session:expect("[Pp]assword: ?$")
session:send(secret("<PASS>"))
if session:expect({"> ?$", "# ?$"}, 10) == 1 then
  session:send("enable")
end
```

See [SCRIPTS.md](SCRIPTS.md) for the complete reference.
Expect rules, macros, local commands and variables are described in [AUTOMATION.md](AUTOMATION.md).

License
-------

veza is free/libre software released under the terms of the GNU GPL license,
see the `COPYING` file for details.
