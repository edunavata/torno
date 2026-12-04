// Package tool defines what the model can call and the registry that holds it.
package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/edunavata/torno/internal/llm"
)

// Tool is anything the model can call.
type Tool interface {
	Spec() llm.ToolSpec
	ReadOnly() bool
	// PermissionKey is what permission rules match against (e.g. an absolute path).
	PermissionKey(input json.RawMessage) string
	Run(ctx context.Context, input json.RawMessage) (Result, error)
}

// Result is what a tool returns to the model.
type Result struct {
	Content string // already truncated
	IsError bool   // the model sees the error and can self-correct
	Display any    // extra UI data
}

// Registry holds tools by name.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }

// Register adds t; a duplicate name is an error.
func (r *Registry) Register(t Tool) error {
	name := t.Spec().Name
	if _, ok := r.tools[name]; ok {
		return fmt.Errorf("tool %q already registered", name)
	}
	r.tools[name] = t
	return nil
}

// Get returns the tool with the given name.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Specs returns all tool specs sorted by name.
func (r *Registry) Specs() []llm.ToolSpec {
	specs := make([]llm.ToolSpec, 0, len(r.tools))
	for _, t := range r.tools {
		specs = append(specs, t.Spec())
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	return specs
}
