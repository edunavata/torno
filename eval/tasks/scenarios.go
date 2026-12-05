// Package tasks holds the starter scenarios of the evaluation harness. Every
// scenario is a directory with repo/ (the starting code), prompt.md (the task
// given to the model), verify.sh (the hidden check) and solved/ (a reference
// solution with the same layout as repo/).
package tasks

// Names lists the scenarios in this directory. Each one has the four entries
// described in the package comment.
var Names = []string{
	"dedupe-slice",
	"fix-off-by-one",
	"flag-parser",
	"implement-clamp",
	"wrap-errors",
}
