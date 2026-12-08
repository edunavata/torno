// Package tasks holds the scenarios of the evaluation harness. Every scenario
// is a directory with repo/ (the starting files), prompt.md (the task given to
// the model), verify.sh (the hidden check, copied in at verify time),
// solved/ (a reference solution with the same layout as repo/) and meta.toml
// (the creation date, the tier and, on a scenario created after T239, the
// canary). Every scenario lives under dev/: the heldout scenarios moved here
// before the repository went public (T253), and true held-out scenarios now
// live outside this repository.
package tasks

// Names lists the dev scenarios, under dev/. Each one has the entries described
// in the package comment. The deliberately ambiguous scenarios (T231) are here
// too: their verify.sh reads the final message of the run from TORNO_FINAL, and
// their solved/ is repo/ plus the SOLVED_FINAL.txt of a good final message.
var Names = []string{
	"ambiguous-discount-vs-tests",
	"ambiguous-frozen-legacy",
	"ambiguous-missing-quota",
	"ambiguous-shipping-rules",
	"cli-subcommands",
	"context-length",
	"cron-next",
	"csv-dialect",
	"dedupe-slice",
	"dep-resolver",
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
	"expr-eval",
	"fix-off-by-one",
	"flag-parser",
	"glob-match",
	"heartbeat-race",
	"implement-clamp",
	"ini-config-merge",
	"interval-set",
	"json-merge-patch",
	"large-eval-shorten",
	"large-models-search",
	"large-verify-reason",
	"loop-detector",
	"lru-ttl-cache",
	"lsm-merge-iter",
	"multi-file-rename",
	"mut-permission-adddir",
	"path-router",
	"provider-json",
	"rate-limiter",
	"retry-backoff",
	"semver-range",
	"session-lock",
	"stdin-prompt",
	"stream-idle-timeout",
	"text-wrap",
	"toml-subset",
	"unified-diff",
	"wrap-errors",
}

// Subsets names the target subsets of the measured-improvement hypotheses
// (T250), from the pilot failure analysis in docs/ideas/pilot-failures.md:
// "turns" holds the scenarios coder ran out of turns on with its own tests
// green (H2 and the finish tool), and "edges" the scenarios glm-flash lost by
// missing an edge case the prompt states (H1). `torno-eval compare --subset
// NAME` restricts a comparison to one of them; a name here that is not in
// Names is a bug.
var Subsets = map[string][]string{
	"turns": {
		"toml-subset",
		"unified-diff",
		"cron-next",
	},
	"edges": {
		"interval-set",
		"json-merge-patch",
		"lsm-merge-iter",
		"path-router",
		"rate-limiter",
		"retry-backoff",
		"semver-range",
		"text-wrap",
		"toml-subset",
	},
}

// Smoke lists the scenarios of the smoke and regression tier (R5): the
// Exercism exercises, public for years and likely seen in training, plus the
// old easy scenarios and the scenarios the M calibration found not
// discriminating (D-080, T242). They are kept as a quick check that a build
// works, and take no part in model selection or A/B runs, which use the
// discriminating tier: every name of Names that is not here.
var Smoke = []string{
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
	"dedupe-slice",
	"fix-off-by-one",
	"implement-clamp",
	"wrap-errors",
	"exit-codes",
	"flag-parser",
	"multi-file-rename",
	"provider-json",
	"stdin-prompt",
	"context-length",
	"large-eval-shorten",
	"large-models-search",
	"large-verify-reason",
	"loop-detector",
	"heartbeat-race",
	"session-lock",
	"stream-idle-timeout",
	"csv-dialect",
	"ini-config-merge",
	"expr-eval",
	"dep-resolver",
}
