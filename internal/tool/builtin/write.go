package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

const writeSchema = `{"type":"object","properties":{"path":{"type":"string","description":"File path, absolute or relative to the working directory"},"content":{"type":"string","description":"Full new content of the file"}},"required":["path","content"]}`

// Write creates a file or replaces one the session has already read.
type Write struct {
	root  string
	state *FileState
	snap  Snapshotter
}

// NewWrite returns a write tool. snap may be nil.
func NewWrite(root string, state *FileState, snap Snapshotter) *Write {
	return &Write{root: root, state: state, snap: snap}
}

type writeInput struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (*Write) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "write", Description: "Create a file, or replace a whole existing file (which must have been read first in this session and not changed since). Parent directories are created. Prefer edit for small changes.", Schema: json.RawMessage(writeSchema)}
}

func (*Write) ReadOnly() bool { return false }

// PermissionKey is the clean absolute path of the file.
func (w *Write) PermissionKey(input json.RawMessage) string {
	var in writeInput
	_ = json.Unmarshal(input, &in)
	return resolve(w.root, in.Path)
}

func (w *Write) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in writeInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	if in.Path == "" {
		return errResult("path is required")
	}
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	file := realFile(resolve(w.root, in.Path))
	content, mode, existed := in.Content, os.FileMode(0o644), false
	switch info, err := os.Stat(file); {
	case err == nil && info.IsDir():
		return errResult("%s is a directory", file)
	case err == nil:
		data, err := os.ReadFile(file)
		if err != nil {
			return errResult("%v", err)
		}
		if err := w.state.verify(file, data); err != nil {
			return errResult("%v", err)
		}
		content, mode, existed = toStyle(in.Content, isCRLF(data)), info.Mode().Perm(), true
	case !os.IsNotExist(err):
		return errResult("%v", err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return errResult("%v", err)
	}
	// A new file under a symlinked directory is recorded under its real path, the one edit looks up.
	file = filepath.Join(realFile(filepath.Dir(file)), filepath.Base(file))
	if err := commit(ctx, file, []byte(content), mode, w.state, w.snap); err != nil {
		return errResult("%v", err)
	}
	verb := "created"
	if existed {
		verb = "overwrote"
	}
	return tool.Result{Content: fmt.Sprintf("%s %s (%d bytes)", verb, file, len(content))}, nil
}
