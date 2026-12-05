package builtin

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

const (
	maxReadLines     = 2000
	maxLineChars     = 2000
	maxUnboundedRead = 10 << 20 // bytes; larger files need offset/limit
	readSchema       = `{"type":"object","properties":{"path":{"type":"string","description":"File path, absolute or relative to the working directory"},"offset":{"type":"integer","description":"First line to read, 1-based (default 1)"},"limit":{"type":"integer","description":"Max lines to read (default and max 2000)"}},"required":["path"]}`
)

// Read returns numbered lines of a text file.
type Read struct {
	root  string
	state *FileState
}

// NewRead returns a read tool resolving relative paths against root. Every file
// it reads is recorded in state (may be nil) so edit and write can detect changes.
func NewRead(root string, state *FileState) *Read { return &Read{root: root, state: state} }

type readInput struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (*Read) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "read", Description: "Read a text file with numbered lines. Use offset and limit for large files (max 2000 lines per call).", Schema: json.RawMessage(readSchema)}
}

func (*Read) ReadOnly() bool { return true }

// PermissionKey is the clean absolute path of the file.
func (r *Read) PermissionKey(input json.RawMessage) string {
	var in readInput
	_ = json.Unmarshal(input, &in)
	return resolve(r.root, in.Path)
}

func (r *Read) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var in readInput
	if err := parse(input, &in); err != nil {
		return errResult("%v", err)
	}
	if in.Path == "" {
		return errResult("path is required")
	}
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	file := resolve(r.root, in.Path)
	f, err := os.Open(file)
	if err != nil {
		return errResult("%v", err)
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxUnboundedRead && in.Offset <= 0 && in.Limit <= 0 {
		return errResult("%s is %d bytes; pass offset/limit to read part of it or use grep", file, info.Size())
	}
	if isBinary(file) {
		return errResult("%s is a binary file; read only handles text files", file)
	}
	offset := max(in.Offset, 1)
	limit := in.Limit
	if limit <= 0 || limit > maxReadLines {
		limit = maxReadLines
	}
	var b strings.Builder
	total, shown := 0, 0
	h := sha256.New()
	br := bufio.NewReader(io.TeeReader(f, h)) // the loop below reads to EOF
	for {
		line, rerr := br.ReadString('\n')
		if line != "" || rerr == nil {
			total++
			if total >= offset && shown < limit {
				line = strings.TrimSuffix(line, "\n")
				if len(line) > maxLineChars {
					line = line[:maxLineChars] + "…"
				}
				fmt.Fprintf(&b, "%6d\t%s\n", total, line)
				shown++
			}
			if total&0xfff == 0 {
				if err := ctx.Err(); err != nil {
					return tool.Result{}, err
				}
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				return errResult("%v", rerr)
			}
			break
		}
	}
	r.state.record(realFile(file), h.Sum(nil))
	if total == 0 {
		return tool.Result{Content: "(empty file)"}, nil
	}
	if offset > total {
		return errResult("offset %d is past the end of the file (%d lines)", offset, total)
	}
	out := strings.TrimSuffix(b.String(), "\n")
	if offset-1+shown < total {
		out += "\n" + tool.Marker(shown, total)
	}
	return tool.Result{Content: tool.Truncate(out, tool.MaxOutput)}, nil
}
