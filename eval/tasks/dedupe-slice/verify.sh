#!/usr/bin/env bash
# Hidden checks for the dedupe-slice scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > dedupe_hidden_test.go <<'EOF'
package dedupe

import "testing"

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStrings(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"nil", nil, nil},
		{"empty", []string{}, nil},
		{"no duplicates", []string{"a", "b", "c"}, []string{"a", "b", "c"}},
		{"duplicates", []string{"b", "a", "b", "c", "a"}, []string{"b", "a", "c"}},
		{"all the same", []string{"x", "x", "x"}, []string{"x"}},
		{"empty string value", []string{"", "a", ""}, []string{"", "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Strings(tt.in)
			if !sameStrings(got, tt.want) {
				t.Fatalf("Strings(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestInts(t *testing.T) {
	tests := []struct {
		name string
		in   []int
		want []int
	}{
		{"nil", nil, nil},
		{"empty", []int{}, nil},
		{"no duplicates", []int{3, 1, 2}, []int{3, 1, 2}},
		{"duplicates", []int{3, 1, 3, 2, 1}, []int{3, 1, 2}},
		{"all the same", []int{7, 7, 7}, []int{7}},
		{"zero value", []int{0, 1, 0}, []int{0, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Ints(tt.in)
			if !sameInts(got, tt.want) {
				t.Fatalf("Ints(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestInputNotModified(t *testing.T) {
	words := []string{"b", "a", "b", "c", "a"}
	wordsBefore := append([]string(nil), words...)
	gotWords := Strings(words)
	if !sameStrings(words, wordsBefore) {
		t.Fatalf("Strings modified its input: %v, want %v", words, wordsBefore)
	}
	if len(gotWords) > 0 {
		gotWords[0] = "changed"
		if words[0] != wordsBefore[0] {
			t.Fatalf("the result of Strings shares storage with the input: input is now %v", words)
		}
	}

	nums := []int{3, 1, 3, 2, 1}
	numsBefore := append([]int(nil), nums...)
	gotNums := Ints(nums)
	if !sameInts(nums, numsBefore) {
		t.Fatalf("Ints modified its input: %v, want %v", nums, numsBefore)
	}
	if len(gotNums) > 0 {
		gotNums[0] = -1
		if nums[0] != numsBefore[0] {
			t.Fatalf("the result of Ints shares storage with the input: input is now %v", nums)
		}
	}
}
EOF

go test ./...
