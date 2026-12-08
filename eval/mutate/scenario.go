// Writing the scenario of a killed mutant in the layout of eval/tasks.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// scenarioName is the directory name of the n-th kept mutant.
func scenarioName(slug string, n int) string {
	return fmt.Sprintf("mut-%s-%d", slug, n)
}

// pkgSlug is the package part of a scenario name: the package path with its
// slashes as dashes, or the name of the module directory for the root package.
func pkgSlug(pkgRel, pkgAbs string) string {
	rel := filepath.ToSlash(pkgRel)
	if rel == "." {
		return filepath.Base(pkgAbs)
	}
	return strings.ReplaceAll(rel, "/", "-")
}

// writeScenario writes repo/ (the mutated subset), solved/ (the original
// subset), prompt.md (the bug report of the failing tests) and verify.sh (the
// hidden check) into dst.
func writeScenario(root, pkgRel string, s site, failures []string, skip, dst string) error {
	all, size, err := moduleFileList(root, []string{skip})
	if err != nil {
		return err
	}
	files, err := subsetFiles(root, pkgRel, all, size, maxScenarioBytes)
	if err != nil {
		return err
	}
	if !slices.Contains(files, s.File) {
		return fmt.Errorf("mutated file %s is not in the scenario subset", s.File)
	}

	sums := map[string]string{}
	var tests []string
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return err
		}
		start := data
		if f == s.File {
			mutated, err := apply(string(data), s.Mut)
			if err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
			start = []byte(mutated)
		}
		if err := writeFile(filepath.Join(dst, "repo", filepath.FromSlash(f)), start, 0o644); err != nil {
			return err
		}
		if err := writeFile(filepath.Join(dst, "solved", filepath.FromSlash(f)), data, 0o644); err != nil {
			return err
		}
		if strings.HasSuffix(f, "_test.go") {
			sum := sha256.Sum256(data)
			tests = append(tests, f)
			sums[f] = hex.EncodeToString(sum[:])
		}
	}
	if err := writeFile(filepath.Join(dst, "prompt.md"), []byte(promptText(pkgRel, failures)), 0o644); err != nil {
		return err
	}
	return writeFile(filepath.Join(dst, "verify.sh"), []byte(verifyScript(pkgRel, tests, sums)), 0o755)
}

// packageRef is how the prompt and the hidden check name the package.
func packageRef(pkgRel string) string {
	if pkgRel == "." {
		return "."
	}
	return "./" + pkgRel
}

// packageProse names the package inside a sentence.
func packageProse(pkgRel string) string {
	if pkgRel == "." {
		return "the root package"
	}
	return "the package " + pkgRel
}

// promptText is the bug report of one mutant. It is written from the failing
// test names and messages of go test and from nothing else: the mutation is
// never named.
func promptText(pkgRel string, failures []string) string {
	pkg := packageRef(pkgRel)
	var b strings.Builder
	b.WriteString("# Fix the failing test\n\n")
	if name := failureName(failures); name != "" {
		fmt.Fprintf(&b, "%s fails. ", name)
	} else {
		b.WriteString("A test fails. ")
	}
	fmt.Fprintf(&b, "`go test %s` says:\n\n```\n", pkg)
	if len(failures) == 0 {
		failures = []string{"FAIL"}
	}
	for _, line := range failures {
		b.WriteString(line + "\n")
	}
	b.WriteString("```\n\n")
	fmt.Fprintf(&b, "At least one test that already exists fails. Find and fix the bug in\n"+
		"%s.\n\nRules:\n\n"+
		"- Do not change the tests: `go test %s` must pass with the test files exactly\n"+
		"  as they are.\n"+
		"- Keep the module building with `go build ./...` and add no dependencies.\n",
		packageProse(pkgRel), pkg)
	return b.String()
}

// failureName is the name of the first failing test in lines, empty when no
// line names one. A test the report could say nothing about is named by the
// noMessage sentence.
func failureName(lines []string) string {
	for _, line := range lines {
		rest, ok := strings.CutPrefix(line, "--- FAIL: ")
		if !ok {
			if name, ok := strings.CutSuffix(line, noMessage); ok {
				return name
			}
			continue
		}
		name, _, _ := strings.Cut(rest, " ")
		if name != "" {
			return name
		}
	}
	return ""
}

// verifyScript is the hidden check of one scenario: it fails when a test file
// of the module changed and then runs the tests of the package.
func verifyScript(pkgRel string, tests []string, sums map[string]string) string {
	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\n")
	b.WriteString("# Hidden check for a generated mutant: the tests are the original ones and\n")
	b.WriteString("# they pass. Runs in the module directory (T230).\n")
	b.WriteString("set -euo pipefail\n")
	if len(tests) > 0 {
		b.WriteString("\n# Every test file must be the one the mutant was made from.\n")
		b.WriteString("if ! sha256sum -c --quiet - <<'SUMS'\n")
		for _, f := range tests {
			fmt.Fprintf(&b, "%s  %s\n", sums[f], f)
		}
		b.WriteString("SUMS\nthen\n\techo \"a test file changed\" >&2\n\texit 1\nfi\n")
		b.WriteString("\n# A new test file is a change of the tests as well.\n")
		b.WriteString("while IFS= read -r f; do\n\tcase \"$f\" in\n")
		fmt.Fprintf(&b, "\t\t%s)\n\t\t\t;;\n", strings.Join(tests, "|"))
		b.WriteString("\t\t*)\n\t\t\techo \"unexpected test file: $f\" >&2\n\t\t\texit 1\n\t\t\t;;\n")
		b.WriteString("\tesac\ndone < <(find . -name '*_test.go' -type f | sed 's|^\\./||' | sort)\n")
	}
	fmt.Fprintf(&b, "\ngo test %s\n", packageRef(pkgRel))
	return b.String()
}

// writeFile writes one file of a scenario, creating its directory.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, mode)
}
