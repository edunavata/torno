// Package tasks holds the scenarios of the evaluation harness. Every scenario
// is a directory with repo/ (the starting files), prompt.md (the task given to
// the model), verify.sh (the hidden check, copied in at verify time) and
// solved/ (a reference solution with the same layout as repo/).
package tasks

// Names lists the scenarios in this directory. Each one has the entries
// described in the package comment.
var Names = []string{
	"cli-subcommands",
	"context-length",
	"cron-next",
	"csv-dialect",
	"dedupe-slice",
	"exercism-book-store",
	"exercism-bowling",
	"exercism-dominoes",
	"exercism-pig-latin",
	"exercism-say",
	"exercism-sublist",
	"exercism-transpose",
	"exercism-two-bucket",
	"exercism-variable-length-quantity",
	"exercism-wordy",
	"exit-codes",
	"fix-off-by-one",
	"flag-parser",
	"glob-match",
	"heartbeat-race",
	"implement-clamp",
	"ini-config-merge",
	"json-merge-patch",
	"large-eval-shorten",
	"large-models-search",
	"large-verify-reason",
	"loop-detector",
	"lru-ttl-cache",
	"multi-file-rename",
	"provider-json",
	"rate-limiter",
	"retry-backoff",
	"semver-range",
	"session-lock",
	"stdin-prompt",
	"stream-idle-timeout",
	"unified-diff",
	"wrap-errors",
}
