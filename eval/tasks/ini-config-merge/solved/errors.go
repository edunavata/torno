// Package config reads simple INI files into a sectioned key/value store.
package config

import "fmt"

// SyntaxError reports one malformed line of an INI file.
type SyntaxError struct {
	// File is the path of the file, as it was passed to Load.
	File string
	// Line is the 1-based number of the offending line.
	Line int
	// Msg describes what is wrong with the line.
	Msg string
}

// Error implements the error interface.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Msg)
}
