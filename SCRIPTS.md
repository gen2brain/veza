Scripts
=======

veza runs Lua 5.1 scripts ([gopher-lua](https://github.com/yuin/gopher-lua)). A script can wait for text in a
session and answer it, open connections, ask the user, use the clipboard and the global variables, and add hooks
and menu actions.

* [Where scripts live](#where-scripts-live)
* [Running a script](#running-a-script)
* [init.lua](#initlua)
* [Sessions](#sessions)
* [Connections](#connections)
* [The veza table](#the-veza-table)
* [Hooks](#hooks)
* [Globals](#globals)
* [Patterns](#patterns)
* [Safety](#safety)
* [Examples](#examples)

Where scripts live
------------------

Scripts are `.lua` files in the `scripts` folder of the configuration directory. The Automation page of Preferences
shows the folder and opens it. Every file there is offered in the menus, except `init.lua`, which is run at start.

Running a script
----------------

| From                | How                                                           | The script gets                           |
|---------------------|---------------------------------------------------------------|-------------------------------------------|
| A connection        | *Run when connected* on the Automation page of the connection | `session`, each time the session connects |
| A terminal tab      | *Run script* in the menu of the tab                           | `session`, the tab                        |
| The connection tree | *Run script* in the menu of a group or connection             | `veza.target`, the path it was started on |

A script started on the tree runs in a tab of its own, which shows what it prints and when it has finished.
Closing that tab stops the script.

init.lua
--------

`init.lua` is run once at start and again when Preferences are saved. It stays loaded, so the hooks, menu actions
and timers it adds keep working:

```lua
veza.on("connect", function(s) veza.log(s.name .. " is up") end)
veza.action("Uptime", function(s) s:send("uptime") end)

local open = 0
veza.every(60, function()
  if #veza.sessions() ~= open then
    open = #veza.sessions()
    veza.log(open .. " tabs open")
  end
end)
```

Errors in `init.lua` and in its hooks are shown in the status bar.

Sessions
--------

A session is a table. `session` is the one a script was started for; hooks, actions and `veza.sessions()` hand
out others.

| Field  | Meaning                                                                            |
|--------|------------------------------------------------------------------------------------|
| `name` | the title of the tab                                                               |
| `host` | the address                                                                        |
| `user` | the login                                                                          |
| `kind` | `"terminal"` for SSH, Telnet, serial and local shells, `"desktop"` for RDP and VNC |

| Method                               | Does                                                  |
|--------------------------------------|-------------------------------------------------------|
| `s:send(text)`                       | types `text` and Enter                                |
| `s:write(text)`                      | types `text` as it is                                 |
| `s:expect(patterns [, seconds])`     | waits for one of the patterns in the output           |
| `s:read_until(patterns [, seconds])` | the same, returns the text before the match           |
| `s:secret(text)`                     | `text` with its variables filled in, such as `<PASS>` |
| `s:focus()`                          | shows the tab of a session from `veza.sessions()`     |
| `s:reconnect()`                      | connects an ended session again                       |
| `s:close()`                          | ends the session                                      |

`patterns` is one pattern or a list of them. The wait is 30 seconds unless `seconds` is given. `expect` returns
the position of the pattern that matched (from 1), the matched text and the text before it; when nothing
matched it returns `nil` and `"timeout"`, or `nil` and `"ended"` when the session ended. The output is read
as plain text, without colors or other escape sequences, and everything up to the end of a match is used up, so
the next `expect` only sees what came after it.

In RDP and VNC sessions `send` and `write` type the text with the keyboard of the remote desktop. Only SSH,
Telnet and serial sessions have output to wait for; elsewhere `expect` and `read_until` raise an error.

Connections
-----------

`veza.connection(path)` returns a stored connection; `path` is its place in the tree, such as `"Office/router"`.

| Field or method                            | Meaning                                               |
|--------------------------------------------|-------------------------------------------------------|
| `name`, `path`, `host`, `user`, `protocol` | what the connection is, with the settings it inherits |
| `c:open([options])`                        | connects it and waits until it is connected           |

`open` returns the session, or `nil` and the reason it failed. `c:open({background = true})` connects without
showing a tab.

`veza.group(path)` returns a group with `path` and `connections()`, the list of every connection below it; an
empty path means the whole tree.

The veza table
--------------

| Function                               | Does                                                 |
|----------------------------------------|------------------------------------------------------|
| `veza.log(...)`                        | shows a line, see below; `print` does the same       |
| `veza.notify(text)`                    | a desktop notification                               |
| `veza.notify{title, body, actions}`    | the same with a title and buttons                    |
| `veza.ask(title [, label [, secret]])` | asks for a line of text                              |
| `veza.choose(title, items)`            | shows a list to choose from                          |
| `veza.clipboard()`                     | the text of the clipboard                            |
| `veza.clipboard(text)`                 | replaces it                                          |
| `veza.var(name)`                       | a global variable of Preferences, `<GV:name>`        |
| `veza.var(name, value)`                | changes it and saves it                              |
| `veza.sessions()`                      | the open sessions, in the order of their tabs        |
| `veza.connection(path)`                | a stored connection, see [Connections](#connections) |
| `veza.group([path])`                   | a group, see [Connections](#connections)             |
| `veza.save(text, name)`                | writes `text` to the file `name` in the saved folder |
| `veza.target`                          | the path a tree script was started on                |
| `veza.on(event, ...)`                  | adds a hook, see [Hooks](#hooks)                     |
| `veza.action(title, function(s) end)`  | adds `title` to the menu of every tab                |
| `veza.every(seconds, function() end)`  | calls the function every `seconds`                   |

What they return and where they work:

* `veza.log` writes in the script's tab; in a hook or a menu action, in the session it was called for; anywhere
  else, in the status bar.
* `veza.notify{title = "...", body = "...", actions = {"Open", "Ignore"}}` returns the position of the button
  pressed, or `nil`.
* `veza.ask` hides what is typed when `secret` is true, and returns the text, or `nil` when canceled.
* `veza.choose` returns the position and the item chosen, or `nil`.
* `veza.var` returns `nil` for a variable that does not exist; `veza.save` returns the full path of the file.
* `veza.every` needs at least 0.1 seconds and returns a timer; `timer.stop()` stops it.
* `veza.on`, `veza.action` and `veza.every` work only in `init.lua`.

Hooks
-----

| Event                           | Called with                      | When                                              |
|---------------------------------|----------------------------------|---------------------------------------------------|
| `veza.on("connect", f)`         | the session                      | a session has connected                           |
| `veza.on("disconnect", f)`      | the session                      | a session has ended                               |
| `veza.on("output", pattern, f)` | the session and the matched text | a terminal session prints text matching `pattern` |
| `veza.on("before_connect", f)`  | the connection                   | before a stored connection is opened              |

A `before_connect` hook decides about the connection:

* return nothing to let it go ahead;
* return `false, "reason"` to stop it, with the reason shown to the user;
* return a table with `host`, `port` or `user` to connect there instead, this time only.

A hook that raises an error stops the connection, with the error shown as the reason.

```lua
veza.on("before_connect", function(c)
  if c.path:find("^Office/") and veza.var("vpn") ~= "up" then
    return false, "connect the VPN first"
  end
  if c.host == "old.lan" then
    return {host = "new.lan"}
  end
end)
```

Hooks run one at a time, in the order they were added.

Globals
-------

| Global           | Does                                                                                   |
|------------------|----------------------------------------------------------------------------------------|
| `session`        | the session the script was started for, when there is one                              |
| `sleep(seconds)` | waits; fractions are allowed                                                           |
| `secret(text)`   | `text` with the variables of `session` filled in; unchanged when there is no `session` |

`secret` is the way to type a password without writing it in the script:

```lua
session:expect("[Pp]assword: ?$")
session:send(secret("<PASS>"))
```

The variables are those of Expect rules: `<IP>`, `<PORT>`, `<USER>`, `<PASS>`, `<NAME>`, `<GV:name>`,
`<ENV:name>`, `<CMD:command>` and `<ASK:label>`.

Patterns
--------

Patterns in `expect`, `read_until` and `veza.on("output", ...)` are Go regular expressions
([syntax](https://pkg.go.dev/regexp/syntax)), not Lua patterns: `\d+`, `(yes|no)`, `[Pp]assword:\s*$`. `$` is the
end of the output read so far, which is where a prompt is.

Safety
------

By default a script can only talk to its session and to veza: the Lua libraries are `base`, `table`, `string`
and `math`, and `require`, `dofile` and `loadfile` are not there. *May run commands and use files* on the
Automation page of Preferences adds `io`, `os` and `require`; turn it on only for scripts you trust.

Examples
--------

Log in to a switch and save its configuration:

```lua
session:expect("[Uu]sername: ?$")
session:send(session.user)
session:expect("[Pp]assword: ?$")
session:send(secret("<PASS>"))

if session:expect({"> ?$", "# ?$"}, 10) == 1 then
  session:send("enable")
  session:expect("[Pp]assword: ?$")
  session:send(secret("<GV:enable>"))
end

session:send("terminal length 0")
session:expect("# ?$")
session:send("show running-config")
local config = session:read_until("# ?$", 60)
veza.log("saved to " .. veza.save(config, session.name .. ".cfg"))
```

Run a command on every connection of a group, without tabs:

```lua
for _, c in ipairs(veza.group(veza.target):connections()) do
  local s, err = c:open({background = true})
  if s then
    s:expect("[$#] ?$")
    s:send("uptime")
    s:expect("uptime\r?\n")
    veza.log(c.name .. ":" .. s:read_until("\r?\n"))
    s:close()
  else
    veza.log(c.name .. ": " .. err)
  end
end
```

A menu action that opens one of the lab boxes:

```lua
veza.action("Open a lab box", function(s)
  local _, name = veza.choose("Lab", {"lab-1", "lab-2", "lab-3"})
  if name then veza.connection("Lab/" .. name):open() end
end)
```

Tell when a tunnel drops:

```lua
veza.on("output", "Connection refused", function(s, text)
  veza.notify{title = s.name, body = "lost its tunnel"}
end)
```
