// Command lines prints how many lines a file has.
package main

import (
	"os"

	cli "example.com/lines"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
