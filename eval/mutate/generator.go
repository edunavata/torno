package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// options are the settings of one generator run.
type options struct {
	pkg  string // package directory inside the module
	out  string // directory for the generated scenarios
	max  int    // maximum number of sampled sites; 0 or less samples every site
	seed int64  // seed of the sample
}

// report counts what one generator run found and did.
type report struct {
	sites        int // mutation sites in the package
	sampled      int // sites the seeded sample picked
	killed       int // mutants that build and fail at least one test
	equivalent   int // mutants the tests do not notice
	nonCompiling int // mutants that do not build, tests included
	written      int // scenarios written to -out
}

// String is the summary line the command prints.
func (r report) String() string {
	return fmt.Sprintf("sites %d, sampled %d, killed %d, equivalent %d, non-compiling %d, written %d",
		r.sites, r.sampled, r.killed, r.equivalent, r.nonCompiling, r.written)
}

// run samples the mutation sites of one package, tries each candidate and
// writes one scenario per killed mutant.
func run(ctx context.Context, o options) (report, error) {
	var rep report
	pkgAbs, err := filepath.Abs(o.pkg)
	if err != nil {
		return rep, err
	}
	root, err := moduleRoot(pkgAbs)
	if err != nil {
		return rep, err
	}
	pkgRel, err := filepath.Rel(root, pkgAbs)
	if err != nil {
		return rep, err
	}
	pkgRel = filepath.ToSlash(pkgRel)

	sites, err := findPackageSites(root, pkgRel)
	if err != nil {
		return rep, err
	}
	rep.sites = len(sites)
	sampled := sample(sites, o.max, o.seed)
	rep.sampled = len(sampled)

	outAbs, err := filepath.Abs(o.out)
	if err != nil {
		return rep, err
	}
	if err := os.MkdirAll(outAbs, 0o755); err != nil {
		return rep, err
	}

	for _, s := range sampled {
		verdict, failures, err := tryMutant(ctx, root, pkgRel, s, outAbs)
		if err != nil {
			return rep, err
		}
		switch verdict {
		case killedMutant:
			rep.killed++
			dst := filepath.Join(outAbs, scenarioName(pkgSlug(pkgRel, pkgAbs), rep.killed))
			if err := writeScenario(root, pkgRel, s, failures, outAbs, dst); err != nil {
				return rep, err
			}
			rep.written++
		case equivalentMutant:
			rep.equivalent++
		case brokenMutant:
			rep.nonCompiling++
		}
	}
	return rep, nil
}

// moduleRoot walks up from dir to the directory that holds go.mod.
func moduleRoot(dir string) (string, error) {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", fmt.Errorf("no go.mod in %s or its parents", dir)
		}
		d = parent
	}
}
