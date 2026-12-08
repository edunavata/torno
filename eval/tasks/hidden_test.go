package tasks

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// hiddenTestSuffix is the suffix of the test files a scenario writes into the
// candidate module at verify time.
const hiddenTestSuffix = "_hidden_test.go"

// testFuncDecl matches a test function declaration at the start of a line.
var testFuncDecl = regexp.MustCompile(`(?m)^func (Test\w*)\(`)

// hiddenHeredoc matches the line that starts the body of a hidden test file
// inside a verify.sh, such as: cat > dedupe_hidden_test.go <<'EOF'
var hiddenHeredoc = regexp.MustCompile(`^cat >[[:space:]]+(\S+_hidden_test\.go)[[:space:]]+<<-?'?(\w+)'?[[:space:]]*$`)

// heredocBody is the content of one hidden test file written by a verify.sh.
type heredocBody struct {
	file string // file name as written by the heredoc
	body string
}

// TestHiddenTestNames checks that every test function a scenario declares in a
// hidden test file starts with TestHidden. A hidden file lands in the same
// package as the tests the model wrote, so a plain Test... name would collide
// with the model's test and make a valid solution fail to compile.
func TestHiddenTestNames(t *testing.T) {
	scripts, err := filepath.Glob(filepath.Join("dev", "*", "verify.sh"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(scripts)

	found := 0
	for _, script := range scripts {
		bodies, err := heredocBodies(script)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range bodies {
			found++
			checkHiddenNames(t, fmt.Sprintf("%s (%s)", script, b.file), b.body)
		}
	}

	// A checked-in hidden test file is scanned too.
	for _, path := range hiddenTestFiles(t) {
		found++
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		checkHiddenNames(t, path, string(data))
	}

	if found == 0 {
		t.Fatal("no hidden test file found in eval/tasks/dev")
	}
}

// checkHiddenNames reports every test function in body that does not start with
// TestHidden.
func checkHiddenNames(t *testing.T, where, body string) {
	t.Helper()
	for _, m := range testFuncDecl.FindAllStringSubmatch(body, -1) {
		if name := m[1]; !strings.HasPrefix(name, "TestHidden") {
			t.Errorf("%s declares %s, want a TestHidden... name", where, name)
		}
	}
}

// hiddenTestFiles returns the sorted _hidden_test.go files under the package
// directory.
func hiddenTestFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, hiddenTestSuffix) {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

// heredocBodies returns the body of every _hidden_test.go heredoc in the script.
func heredocBodies(path string) ([]heredocBody, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var bodies []heredocBody
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		m := hiddenHeredoc.FindStringSubmatch(strings.TrimSpace(scanner.Text()))
		if m == nil {
			continue
		}
		file, delim := m[1], m[2]
		var lines []string
		closed := false
		for scanner.Scan() {
			line := scanner.Text()
			if strings.TrimSpace(line) == delim {
				closed = true
				break
			}
			lines = append(lines, line)
		}
		if !closed {
			return nil, fmt.Errorf("%s: heredoc for %s is not terminated", path, file)
		}
		bodies = append(bodies, heredocBody{file: file, body: strings.Join(lines, "\n")})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return bodies, nil
}
