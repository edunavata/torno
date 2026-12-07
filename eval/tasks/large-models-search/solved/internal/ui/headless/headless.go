// Package headless runs the agent without a terminal UI. This copy holds only
// the exit codes cmd/torno/models.go returns.
package headless

// Exit codes of the process.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 64
)
