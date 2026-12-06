Automation
==========

Expect rules answer the prompts of a session, macros type prepared texts on request, and local commands run on
this computer around a session. All of them take the same variables. For anything that needs decisions or loops,
use a [Lua script](SCRIPTS.md).

* [Variables](#variables)
* [Expect rules](#expect-rules)
* [Patterns](#patterns)
* [Macros](#macros)
* [Local commands](#local-commands)
* [Groups and the common settings](#groups-and-the-common-settings)
* [Examples](#examples)

Variables
---------

A variable is written in angle brackets and replaced when the text is used. Text in angle brackets that is not a
variable, such as `<br>`, is left as it is.

| Variable        | Stands for                                                              |
|-----------------|-------------------------------------------------------------------------|
| `<IP>` `<HOST>` | the host of the connection                                              |
| `<PORT>`        | its port                                                                |
| `<USER>`        | the user name                                                           |
| `<PASS>`        | the password, from the keyring or KeePass; asked when neither has it    |
| `<NAME>`        | the name of the connection, also `<TITLE>`                              |
| `<UUID>`        | its identifier                                                          |
| `<DATE>`        | today, as 2026-12-31                                                    |
| `<TIME>`        | now, as 23:59:59                                                        |
| `<GV:name>`     | the global variable `name` from the Variables page of Preferences       |
| `<ENV:name>`    | the environment variable `name` of veza                                 |
| `<CMD:command>` | the output of a command run on this computer, without the last newline  |
| `<ASK:label>`   | an answer typed by the user, asked with `label`                         |

`<CMD:...>` may take 10 seconds. When it fails, or an `<ASK:...>` or `<PASS>` question is canceled, an Expect rule
or a macro types nothing, and a connection with such a local command is not opened.

Global variables are saved unencrypted with the preferences. Keep passwords in the keyring and use `<PASS>`.

The tab title takes `<WINDOW>`, the title the remote program sets, and the variables above except `<PASS>`,
`<CMD:...>` and `<ASK:...>`.

Expect rules
------------

Expect rules are on the Automation page of a connection or group, and of Preferences for the common ones. They
work in SSH, Telnet and serial sessions. One rule per line:

```
pattern => text to type
```

When the session connects, veza waits for the pattern of the first rule, types its text and presses Enter, then
waits for the pattern of the next rule, and so on. Each rule waits up to 30 seconds; when one runs out of time,
the session says so and the rules after it are skipped. The rules start again when the session reconnects.

End the text with `\c` to leave out Enter, or leave the text out to press only Enter:

```
Continue\? \[y/n\] => y\c
Press RETURN to get started =>
```

The text takes variables. `<PASS>` and `<ASK:...>` are asked for when the rule fires, not when connecting.

*Insert a template...* adds ready rules for common prompts: a password, a login and a password, sudo, a yes/no
question, and the first steps on Cisco, Arista, Juniper, Huawei, HPE Aruba and MikroTik devices.

Patterns
--------

A pattern is a regular expression in the [RE2 syntax](https://github.com/google/re2/wiki/Syntax) of Go. It is
matched against the output that has arrived since the previous rule fired, without colors and other escape
sequences.

| Pattern              | Matches                                                        |
|----------------------|----------------------------------------------------------------|
| `assword:`           | "Password:" and "password:" anywhere                           |
| `(?i)password:\s*$`  | a password prompt in any case, as the last text of the output  |
| `[$#] ?$`            | a shell prompt ending in `$` or `#`                            |
| `\(yes/no\)\?`       | "(yes/no)?"; `(`, `)`, `?`, `.`, `[`, `$` and `*` need a `\`   |

`$` is the end of the output so far, which is where a prompt is. Without it, the pattern also matches the same
words in earlier text, such as a banner. `(?i)` ignores case. RE2 has no lookbehind and no backreferences.

Macros
------

Macros are texts typed into the session from the *Send* menu of its tab. They are on the Macros page of a
connection or group, and of Preferences for the common ones. One per line, each name once:

```
name => text to type
```

They take variables and `\c` the same way as Expect rules.

Local commands
--------------

The Automation page of a connection or group has two commands run on this computer, by `/bin/sh` (`cmd` on
Windows):

* *Run before* runs before connecting. When it fails, the connection is not opened. *Seconds* is how long it may
  take, 0 for no limit.
* *Run after* runs when a session that was connected has ended.

Their output is shown in the tab. Their variables are filled in before connecting.

*Keep it running while connected* is for a tunnel or a VPN client: the command is started, veza waits *Seconds*
for it, connects, and stops the command and everything it started when the session ends.

Groups and the common settings
------------------------------

A connection takes from its groups what it does not set itself, the nearest group first.

* Expect rules: the first rules found, from the connection up through its groups, then the common rules of
  Preferences. They are not added together. *Use no rules here* turns them all off for a connection or group.
* Macros: those of the groups and the connection are all offered. A macro with the name of one further up
  replaces it, and the common macros come first.
* Local commands: the nearest *Run before* and *Run after*, each on its own.

Examples
--------

A host that asks for the password in its own login prompt:

```
(?i)password:\s*$ => <PASS>
```

Become root after logging in:

```
[$#>] ?$ => sudo -i
(?i)\[sudo\].*:\s*$ => <PASS>
```

A Cisco switch, with the enable password in a global variable:

```
>\s*$ => enable
(?i)password:\s*$ => <GV:enable>
#\s*$ => terminal length 0
```

A one-time code read from a password manager on this computer:

```
(?i)verification code:\s*$ => <CMD:pass otp vpn/work>
```

A serial console with a login prompt:

```
(?i)login:\s*$ => <USER>
(?i)password:\s*$ => <PASS>
```

Macros for a router:

```
Save => write memory
Interfaces => show ip interface brief
Exit config => end
```

An SSH tunnel kept open while connected (*Run before*, *Keep it running while connected*, *Seconds* 2):

```
ssh -N -L 13389:windows.lan:3389 gateway.example.com
```
