#!/usr/bin/env bash
# Hidden checks for the provider-json scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

mkdir -p testdata
printf '%s' '{"model":"openai/gpt-4o","messages":[{"role":"system","content":"hi"},{"role":"user","content":"yo"}]}' >testdata/openai_basic.json
printf '%s' '{"model":"openai/gpt-4o","messages":[]}' >testdata/openai_empty.json
printf '%s' '{"model":"anthropic/claude-3","messages":[{"role":"system","content":"hi","cache_control":{"type":"ephemeral"}},{"role":"user","content":"yo"}]}' >testdata/anthropic_basic.json
printf '%s' '{"model":"anthropic/claude-3","messages":[{"role":"user","content":"hello"}]}' >testdata/anthropic_user_only.json
printf '%s' '{"model":"anthropicx/foo","messages":[{"role":"system","content":"hi"},{"role":"user","content":"yo"}]}' >testdata/anthropicx.json

cat > request_hidden_test.go <<'EOF'
package request

import (
	"os"
	"testing"
)

func TestHiddenBuildGolden(t *testing.T) {
	basic := []Message{{Role: "system", Content: "hi"}, {Role: "user", Content: "yo"}}
	user := []Message{{Role: "user", Content: "hello"}}

	tests := []struct {
		name   string
		model  string
		msgs   []Message
		golden string
	}{
		{"openai plain", "openai/gpt-4o", basic, "testdata/openai_basic.json"},
		{"openai empty", "openai/gpt-4o", nil, "testdata/openai_empty.json"},
		{"anthropic caching", "anthropic/claude-3", basic, "testdata/anthropic_basic.json"},
		{"anthropic without system", "anthropic/claude-3", user, "testdata/anthropic_user_only.json"},
		{"other prefix", "anthropicx/foo", basic, "testdata/anthropicx.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Build(tt.model, tt.msgs)
			if err != nil {
				t.Fatalf("Build(%q) = %v", tt.model, err)
			}
			want, err := os.ReadFile(tt.golden)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Fatalf("Build(%q) =\n%s\nwant\n%s", tt.model, got, want)
			}
		})
	}
}
EOF

go test ./...
