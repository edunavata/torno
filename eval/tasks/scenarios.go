// Package tasks holds the scenarios of the evaluation harness. Every scenario
// is a directory with repo/ (the starting files), prompt.md (the task given to
// the model), verify.sh (the hidden check, copied in at verify time) and
// solved/ (a reference solution with the same layout as repo/).
package tasks

// Names lists the scenarios in this directory. Each one has the entries
// described in the package comment.
var Names = []string{
	"dedupe-slice",
	"exit-codes",
	"fix-off-by-one",
	"flag-parser",
	"heartbeat-race",
	"implement-clamp",
	"large-eval-shorten",
	"large-models-search",
	"large-verify-reason",
	"multi-file-rename",
	"provider-json",
	"stdin-prompt",
	"wrap-errors",
}
