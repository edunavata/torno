// Copying the module and picking the subset a scenario ships.
package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// maxScenarioBytes is the size under which a scenario ships the whole module in
// repo/ and solved/. Above it the copies hold go.mod, go.sum, the mutated
// package and the in-module packages it imports, tests included.
const maxScenarioBytes = 2 << 20

// skipPath reports whether a path inside the module stays out of a copy: .git,
// and everything under one of the unwanted absolute paths.
func skipPath(root string, skip []string) func(string) bool {
	return func(p string) bool {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return false
		}
		for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
			if part == ".git" {
				return true
			}
		}
		for _, s := range skip {
			if s == "" {
				continue
			}
			if p == s || strings.HasPrefix(p, s+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
}

// copyModule copies the file tree of the module rooted at src into dst, keeping
// file modes, without .git and without the unwanted paths.
func copyModule(src, dst string, skip []string) error {
	skipped := skipPath(src, skip)
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipped(p) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

// moduleFileList lists the files of the module rooted at root, slash separated
// and sorted, with their total size.
func moduleFileList(root string, skip []string) ([]string, int64, error) {
	skipped := skipPath(root, skip)
	var files []string
	var size int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipped(p) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		if info, err := d.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	slices.Sort(files)
	return files, size, err
}

// modulePath is the module path declared by the go.mod in root.
func modulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("%s/go.mod declares no module path", root)
}

// subsetFiles picks the files a scenario ships for one package: the whole
// module while it is at most limit bytes, else go.mod, go.sum, the package and
// the in-module packages it imports, test files included.
func subsetFiles(root, pkgRel string, all []string, size int64, limit int) ([]string, error) {
	if size <= int64(limit) {
		return slices.Clone(all), nil
	}
	set := make(map[string]bool, len(all))
	for _, p := range all {
		set[p] = true
	}
	mod, err := modulePath(root)
	if err != nil {
		return nil, err
	}

	keep := map[string]bool{}
	seen := map[string]bool{}
	var walk func(dir string) error
	walk = func(dir string) error {
		if seen[dir] {
			return nil
		}
		seen[dir] = true
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() {
				// A package reads its own fixtures; its testdata is not a Go
				// package of the module.
				if e.Name() == "testdata" {
					prefix := path.Join(dir, e.Name()) + "/"
					for _, p := range all {
						if strings.HasPrefix(p, prefix) {
							keep[p] = true
						}
					}
				}
				continue
			}
			p := path.Join(dir, e.Name())
			if set[p] {
				keep[p] = true
			}
			if !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			imports, err := fileImports(filepath.Join(root, filepath.FromSlash(p)))
			if err != nil {
				return err
			}
			for _, imp := range imports {
				sub, ok := inModule(mod, imp)
				if !ok {
					continue
				}
				if err := walk(sub); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(path.Join(pkgRel)); err != nil {
		return nil, err
	}
	for _, p := range []string{"go.mod", "go.sum"} {
		if set[p] {
			keep[p] = true
		}
	}

	out := make([]string, 0, len(keep))
	for p, ok := range keep {
		if ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out, nil
}

// inModule maps an import path to the module directory holding it.
func inModule(mod, imp string) (string, bool) {
	if imp == mod {
		return ".", true
	}
	rest, ok := strings.CutPrefix(imp, mod+"/")
	if !ok {
		return "", false
	}
	return rest, true
}

// fileImports lists the import paths of one Go file.
func fileImports(file string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var imports []string
	for _, spec := range f.Imports {
		imp, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		imports = append(imports, imp)
	}
	return imports, nil
}
