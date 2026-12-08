package main

import "os"

func main() {
	os.Exit(modelsCmd(os.Args[1:], os.Stdout, os.Stderr))
}

// isTTY reports whether f is a terminal, so colored output is allowed there.
// Colors are never sent to a pipe or a file.
func isTTY(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
