package main

import (
	"context"
	"strings"
	"testing"
)

const resultSuccess = `{"type":"result","subtype":"success","is_error":false,"num_turns":1,` +
	`"total_cost_usd":0.5,"usage":{"input_tokens":1},"tool_calls":{}}`

func TestRun(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		stdin      string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"help", []string{"-h"}, "", 0, "usage:", ""},
		{"version", []string{"--version"}, "", 0, "torno-watch ", ""},
		{"version short", []string{"-V"}, "", 0, "torno-watch ", ""},
		{"stream ok", []string{"-"}, resultSuccess, 0, "result: subtype=success", ""},
		{"stream error result", []string{"-"},
			`{"type":"result","subtype":"error_during_execution","is_error":true,"error":"boom"}`, 1, "error: boom", ""},
		{"stream without result", []string{"-"}, `{"type":"system","model":"m"}`, 2, "model: m", ""},
		{"unknown flag", []string{"--bogus"}, "", 2, "", "unknown flag"},
		{"bad thinking", []string{"--thinking", "maybe"}, "", 2, "", "invalid --thinking"},
		{"too many arguments", []string{"a", "b"}, "", 2, "", "unexpected argument"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			code := run(context.Background(), c.args, strings.NewReader(c.stdin), &stdout, &stderr)
			if code != c.wantCode {
				t.Errorf("exit code: got %d, want %d", code, c.wantCode)
			}
			if !strings.Contains(stdout.String(), c.wantStdout) {
				t.Errorf("stdout %q does not contain %q", stdout.String(), c.wantStdout)
			}
			if !strings.Contains(stderr.String(), c.wantStderr) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), c.wantStderr)
			}
		})
	}
}
