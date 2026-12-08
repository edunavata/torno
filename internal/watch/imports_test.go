package watch

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestCoreDoesNotImportWatch is the import check behind the rule that the
// viewer is never a dependency of the core: no package but the viewer itself
// and its own command may import internal/watch. It parses the tree statically,
// with no subprocess.
func TestCoreDoesNotImportWatch(t *testing.T) {
	const target = "github.com/edunavata/torno/internal/watch"
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var offenders []string
	self := map[string]bool{
		filepath.Join("internal", "watch"):  true,
		filepath.Join("cmd", "torno-watch"): true,
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			rel, rerr := filepath.Rel(root, path)
			if rerr != nil || rel == "." {
				return nil
			}
			// Only the module's own packages are the core.
			top := strings.SplitN(rel, string(filepath.Separator), 2)[0]
			if top != "internal" && top != "cmd" {
				return filepath.SkipDir
			}
			if self[rel] {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		file, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			t.Fatalf("parse %s: %v", path, perr)
		}
		for _, imp := range file.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == target {
				offenders = append(offenders, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(offenders) > 0 {
		t.Errorf("these files import %s: %s", target, strings.Join(offenders, ", "))
	}
}
