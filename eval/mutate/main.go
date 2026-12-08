// Command mutate builds eval scenarios out of deterministic mutations of one
// Go package (T230).
//
// It finds the mutation sites of the non-test .go files of the package:
// relational operators swapped (< <=, > >=, == !=), an if condition negated,
// && swapped for ||, a return that ends a block early dropped, and an integer
// constant changed by one. The sites come in a deterministic order (file, then
// position) and up to -max of them are sampled with -seed. For every candidate
// the whole module is copied to a temp dir, the mutation is applied and go
// build ./... and go test ./<pkg> run there. Only a mutant that builds and
// fails at least one existing test is kept:
//
//	go run ./eval/mutate -pkg internal/permission -out /tmp/mut -max 30 -seed 1
//
// A kept mutant becomes <out>/mut-<pkg>-<n>/ with the layout of eval/tasks:
// repo/ (the mutated module subset), prompt.md (a bug report written from the
// failing test names and messages only), verify.sh (the hidden check) and
// solved/ (the original subset). Nothing is written outside <out>, and nothing
// is registered in eval/tasks.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
)

func main() {
	pkg := flag.String("pkg", "", "package directory inside the module, e.g. internal/permission")
	out := flag.String("out", "", "directory for the generated scenarios")
	max := flag.Int("max", 30, "maximum number of mutation sites to sample (0 or less: every site)")
	seed := flag.Int64("seed", 1, "seed of the sample")
	flag.Usage = usage
	flag.Parse()
	if *pkg == "" || *out == "" {
		usage()
		os.Exit(2)
	}
	rep, err := run(context.Background(), options{pkg: *pkg, out: *out, max: *max, seed: *seed})
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		os.Exit(1)
	}
	fmt.Println(rep)
}

// usage prints the command line of the tool to stderr.
func usage() {
	fmt.Fprint(os.Stderr, `usage: mutate -pkg DIR -out DIR [-max N] [-seed N]

  -pkg DIR   package directory inside the module, e.g. internal/permission
  -out DIR   directory for the generated scenarios
  -max N     maximum number of mutation sites to sample (0 or less: every site)
  -seed N    seed of the sample
`)
}
