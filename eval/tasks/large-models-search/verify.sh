#!/usr/bin/env bash
# Hidden checks for the large-models-search scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > cmd/torno/models_search_hidden_test.go <<'EOF'
package main

import (
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm/catalog"
)

func TestHiddenModelsSearch(t *testing.T) {
	entries := []catalog.Entry{
		{ID: "z-ai/glm-4.7-flash", Model: catalog.Model{SupportsTools: true, PromptPrice: 1e-7}},
		{ID: "vendor/alpha", Model: catalog.Model{SupportsTools: true, PromptPrice: 2e-7}},
		{ID: "vendor/beta", Model: catalog.Model{SupportsTools: true, PromptPrice: 3e-7}},
		{ID: "vendor/quick-model", Model: catalog.Model{SupportsTools: true, PromptPrice: 4e-7}},
	}
	aliases := map[string]string{
		"vendor/alpha": "Coder",
		"vendor/beta":  "cheap-beta",
	}
	tests := []struct {
		name   string
		search string
		want   []string
	}{
		{"id only", "glm", []string{"z-ai/glm-4.7-flash"}},
		{"id only, no alias", "quick", []string{"vendor/quick-model"}},
		{"alias", "cheap", []string{"vendor/beta"}},
		{"alias ignores case", "CODER", []string{"vendor/alpha"}},
		{"id ignores case", "ALPHA", []string{"vendor/alpha"}},
		{"id and alias", "vendor", []string{"vendor/alpha", "vendor/beta", "vendor/quick-model"}},
		{"no match", "nothing", nil},
		{"empty search lists all", "", []string{"z-ai/glm-4.7-flash", "vendor/alpha", "vendor/beta", "vendor/quick-model"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := modelRows(entries, modelsOptions{search: tt.search}, aliases)
			var got []string
			for _, r := range rows {
				got = append(got, r.ID)
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("search %q listed %v, want %v", tt.search, got, tt.want)
			}
		})
	}
}

func TestHiddenModelsSearchKeepsFilters(t *testing.T) {
	entries := []catalog.Entry{
		{ID: "vendor/cheap", Model: catalog.Model{SupportsTools: true, PromptPrice: 1e-7}},
		{ID: "vendor/dear", Model: catalog.Model{SupportsTools: true, PromptPrice: 5e-6}},
		{ID: "vendor/no-tools", Model: catalog.Model{PromptPrice: 1e-7}},
	}
	aliases := map[string]string{
		"vendor/cheap":    "pick",
		"vendor/dear":     "pick-dear",
		"vendor/no-tools": "pick-none",
	}
	opt := modelsOptions{search: "pick", maxPrice: 1, maxPriceSet: true}
	rows := modelRows(entries, opt, aliases)
	if len(rows) != 1 || rows[0].ID != "vendor/cheap" {
		t.Fatalf("rows = %+v, want only vendor/cheap", rows)
	}
	if rows[0].Alias == nil || *rows[0].Alias != "pick" {
		t.Errorf("alias = %v, want pick", rows[0].Alias)
	}
}

func TestHiddenModelsSearchHelp(t *testing.T) {
	var searchLine string
	for _, line := range strings.Split(modelsUsage, "\n") {
		if strings.Contains(line, "--search S") {
			searchLine = line
		}
	}
	if !strings.Contains(searchLine, "alias") {
		t.Errorf("--search line of modelsUsage = %q, want it to mention the alias", searchLine)
	}
	var o modelsOptions
	f := newModelsFlagSet(&o).Lookup("search")
	if f == nil {
		t.Fatal("no search flag")
	}
	if !strings.Contains(f.Usage, "alias") {
		t.Errorf("search flag usage = %q, want it to mention the alias", f.Usage)
	}
}
EOF

go test ./...
