package veza

import _ "embed"

// Scripts is SCRIPTS.md, the reference of the Lua scripts.
//
//go:embed SCRIPTS.md
var Scripts string

// Automation is AUTOMATION.md, the reference of Expect rules, macros, local commands and variables.
//
//go:embed AUTOMATION.md
var Automation string
