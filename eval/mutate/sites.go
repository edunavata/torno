// Mutation sites and the operators that turn a site into a mutant.
package main

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"slices"
)

// The operators. Each one names itself in the tool's output.
const (
	kindCompare    = "compare"     // < for <=, > for >=, == for !=
	kindNegate     = "negate"      // the condition of an if is negated
	kindBoolOp     = "bool-op"     // && for ||, || for &&
	kindDropReturn = "drop-return" // a return that ends a block early is dropped
	kindConstUp    = "const+1"     // an integer constant grows by one
	kindConstDown  = "const-1"     // an integer constant shrinks by one
)

// edit replaces the bytes [start, end) of one file with text. start == end
// inserts text there.
type edit struct {
	start, end int
	text       string
}

// mutation is the set of edits that turn the original file into one mutant.
// Every edit is an offset into the original file.
type mutation struct {
	edits []edit
}

// site is one place where a mutation can be applied.
type site struct {
	// File is the path of the mutated file relative to the module root, slash
	// separated. Line and Kind describe the site for the tool's output.
	File string
	Line int
	Kind string
	Mut  mutation
}

// cmpSwap maps every relational operator to the one it becomes.
var cmpSwap = map[token.Token]token.Token{
	token.LSS: token.LEQ,
	token.LEQ: token.LSS,
	token.GTR: token.GEQ,
	token.GEQ: token.GTR,
	token.EQL: token.NEQ,
	token.NEQ: token.EQL,
}

// findSites returns the mutation sites of one parsed file, in source order.
// src is the content the offsets refer to and filename its name in the
// module.
func findSites(filename string, src []byte, fset *token.FileSet, f *ast.File) []site {
	var sites []site
	offset := func(p token.Pos) int { return fset.Position(p).Offset }
	add := func(kind string, pos token.Pos, edits ...edit) {
		sites = append(sites, site{
			File: filename,
			Line: fset.Position(pos).Line,
			Kind: kind,
			Mut:  mutation{edits: edits},
		})
	}

	// The body of a function is not "a block" for the drop-return operator:
	// dropping its last return does not end a block early and usually leaves
	// the function without a return at all.
	funcBodies := map[*ast.BlockStmt]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Body != nil {
				funcBodies[x.Body] = true
			}
		case *ast.FuncLit:
			if x.Body != nil {
				funcBodies[x.Body] = true
			}
		}
		return true
	})

	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			start := offset(x.OpPos)
			end := start + len(x.Op.String())
			if swap, ok := cmpSwap[x.Op]; ok {
				add(kindCompare, x.OpPos, edit{start, end, swap.String()})
			}
			if x.Op == token.LAND || x.Op == token.LOR {
				swap := token.LOR
				if x.Op == token.LOR {
					swap = token.LAND
				}
				add(kindBoolOp, x.OpPos, edit{start, end, swap.String()})
			}
		case *ast.IfStmt:
			if x.Cond != nil {
				// Parentheses keep the operands of a compound condition
				// together: !a == b compiles for bools and means the wrong
				// thing, !(a == b) is the negation.
				start := offset(x.Cond.Pos())
				end := offset(x.Cond.End())
				add(kindNegate, x.Cond.Pos(), edit{start, start, "!("}, edit{end, end, ")"})
			}
		case *ast.BasicLit:
			if x.Kind != token.INT {
				return true
			}
			v, ok := decimalInt(x.Value)
			if !ok {
				return true
			}
			start := offset(x.Pos())
			end := start + len(x.Value)
			if v < math.MaxInt64 {
				add(kindConstUp, x.Pos(), edit{start, end, strconv.FormatInt(v+1, 10)})
			}
			if v > math.MinInt64 {
				add(kindConstDown, x.Pos(), edit{start, end, strconv.FormatInt(v-1, 10)})
			}
		case *ast.BlockStmt:
			if !funcBodies[x] {
				addDropReturn(x.List, offset, add)
			}
		case *ast.CaseClause:
			addDropReturn(x.Body, offset, add)
		case *ast.CommClause:
			addDropReturn(x.Body, offset, add)
		}
		return true
	})

	slices.SortStableFunc(sites, func(a, b site) int { return a.Mut.edits[0].start - b.Mut.edits[0].start })
	return sites
}

// addDropReturn adds a site for the return statement that ends stmts, if there
// is one. The mutant still has to build: dropping the return of a function
// that needs it fails go build and counts as a non-compiling mutant.
func addDropReturn(stmts []ast.Stmt, offset func(token.Pos) int, add func(string, token.Pos, ...edit)) {
	if len(stmts) == 0 {
		return
	}
	ret, ok := stmts[len(stmts)-1].(*ast.ReturnStmt)
	if !ok {
		return
	}
	start := offset(ret.Pos())
	end := offset(ret.End())
	add(kindDropReturn, ret.Pos(), edit{start, end, ""})
}

// decimalInt parses a plain decimal integer literal. A literal with a base
// prefix, a separator or a leading zero is skipped: its text does not
// round-trip through its value, so replacing the text would be wrong.
func decimalInt(src string) (int64, bool) {
	if src == "" {
		return 0, false
	}
	if src == "0" {
		return 0, true
	}
	if src[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(src); i++ {
		if src[i] < '0' || src[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(src, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// findPackageSites collects the sites of the non-test .go files of one
// package, in a deterministic order: file, then position.
func findPackageSites(root, pkgRel string) ([]site, error) {
	dir := filepath.Join(root, filepath.FromSlash(pkgRel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)

	var sites []site
	for _, name := range names {
		rel := path.Join(pkgRel, name)
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		sites = append(sites, findSites(rel, src, fset, f)...)
	}
	slices.SortStableFunc(sites, func(a, b site) int {
		if c := cmp.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Mut.edits[0].start - b.Mut.edits[0].start
	})
	return sites, nil
}

// sample picks up to max sites: with more sites than max the draw is a
// permutation of the seed, so a seed and a package always give the same
// mutants. The result keeps the deterministic order of its sites.
func sample(sites []site, max int, seed int64) []site {
	if max <= 0 || len(sites) <= max {
		return slices.Clone(sites)
	}
	rng := rand.New(rand.NewPCG(uint64(seed), 0xda3e39cb94b95bdb))
	picked := make([]site, 0, max)
	for _, i := range rng.Perm(len(sites))[:max] {
		picked = append(picked, sites[i])
	}
	slices.SortStableFunc(picked, func(a, b site) int {
		if c := cmp.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Mut.edits[0].start - b.Mut.edits[0].start
	})
	return picked
}
