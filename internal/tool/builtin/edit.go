package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

const editSchema = `{"type":"object","properties":{"path":{"type":"string","description":"File path, absolute or relative to the working directory"},"old_string":{"type":"string","description":"Exact text to replace; must match once unless replace_all is set"},"new_string":{"type":"string","description":"Replacement text"},"replace_all":{"type":"boolean","description":"Replace every match instead of requiring exactly one (default false)"}},"required":["path","old_string","new_string"]}`

// Edit replaces exact text in a file that the session has already read.
type Edit struct {
	root  string
	state *FileState
}

// NewEdit returns an edit tool.
func NewEdit(root string, state *FileState) *Edit {
	return &Edit{root: root, state: state}
}

type editInput struct {
	Path       string `json:"path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
}

func (*Edit) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "edit", Description: "Replace exact text in a file. The file must have been read first in this session and not changed since. old_string must match exactly once (add context) unless replace_all is true. Line endings (CRLF/LF) are preserved.", Schema: json.RawMessage(editSchema)}
}

func (*Edit) ReadOnly() bool { return false }

// PermissionKey is the clean absolute path of the file.
func (e *Edit) PermissionKey(input json.RawMessage) string {
	var in editInput
	_ = json.Unmarshal(input, &in)
	return resolve(e.root, in.Path)
}

func (e *Edit) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in editInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	switch {
	case in.Path == "":
		return errResult("path is required")
	case in.OldString == "":
		return errResult("old_string must not be empty; use write to create or replace a whole file")
	case in.OldString == in.NewString:
		return errResult("old_string and new_string are identical; nothing to change")
	}
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	file := realFile(resolve(e.root, in.Path))
	info, err := os.Stat(file)
	if os.IsNotExist(err) {
		return errResult("%s does not exist; use write to create it", file)
	}
	if err != nil {
		return errResult("%v", err)
	}
	if info.IsDir() {
		return errResult("%s is a directory", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return errResult("%v", err)
	}
	if err := e.state.verify(file, data); err != nil {
		return errResult("%v", err)
	}

	content, crlf := string(data), isCRLF(data)
	old, repl := in.OldString, toStyle(in.NewString, crlf)
	n := strings.Count(content, old)
	if n == 0 { // the model usually sends \n; retry in the file's line-ending style
		old = toStyle(old, crlf)
		n = strings.Count(content, old)
	}
	if n == 0 {
		tolerant, err := findTolerant(ctx, content, in.OldString)
		if err != nil {
			return tool.Result{}, err
		}
		if tolerant.regions == 1 {
			updated := tolerant.apply(content, in.NewString, crlf)
			if err := commit(file, []byte(updated), info.Mode().Perm(), e.state); err != nil {
				return errResult("%v", err)
			}
			return tool.Result{Content: fmt.Sprintf("edited %s (%d replacement(s), whitespace-tolerant match)", file, 1)}, nil
		}
		msg, err := editNotFound(ctx, file, content, in.OldString, in.NewString, crlf, tolerant.regions)
		if err != nil {
			return tool.Result{}, err
		}
		return errResult("%s", tool.Truncate(msg, tool.MaxOutput))
	}
	if n > 1 && !in.ReplaceAll {
		return errResult("%d matches in %s; add more context or use replace_all", n, file)
	}
	limit := 1
	if in.ReplaceAll {
		limit = -1
	}
	updated := strings.Replace(content, old, repl, limit)
	if err := commit(file, []byte(updated), info.Mode().Perm(), e.state); err != nil {
		return errResult("%v", err)
	}
	return tool.Result{Content: fmt.Sprintf("edited %s (%d replacement(s))", file, n)}, nil
}
