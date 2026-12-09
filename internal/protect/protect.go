// Package protect holds the one list of protected paths: files and directories
// that the host later runs or loads (git hooks, CI workflows, editor tasks,
// agent instructions, MCP servers) or that configure torno itself, so a model
// must never be the one to change them. The permission layer matches the names
// at any depth, the bash sandbox keeps those at the root of the working
// directory read-only, and scripts/run-task.sh reads the same file.
package protect

import (
	_ "embed"
	"strings"
)

//go:embed paths.txt
var raw string

// Paths are the slash-separated protected names, relative to a root. Do not
// modify the slice.
var Paths = strings.Fields(raw)
