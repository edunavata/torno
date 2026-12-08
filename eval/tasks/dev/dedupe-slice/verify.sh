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

// TestHiddenStrings checks the result of Strings: the first occurrence of each value
// is kept and the original order is preserved, never the sorted order.
func TestHiddenStrings(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"nil", nil, nil},
		{"empty", []string{}, nil},
		{"no duplicates", []string{"a", "b", "c"}, []string{"a", "b", "c"}},
		{"duplicates", []string{"b", "a", "b", "c", "a"}, []string{"b", "a", "c"}},
		{"first occurrence order", []string{"a", "b", "c", "b", "c"}, []string{"a", "b", "c"}},
		{"all the same", []string{"x", "x", "x"}, []string{"x"}},
		{"empty string value", []string{"", "a", ""}, []string{"", "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The call gets its own copy, so an implementation that mutates
			// its input cannot change the data the expectation is about.
			in := append([]string(nil), tt.in...)
			got := Strings(in)
			if !sameStrings(got, tt.want) {
				t.Fatalf("Strings(%v) = %v, want %v", tt.in, got, tt.want)
			}
			if !sameStrings(in, tt.in) {
				t.Fatalf("Strings modified its input: %v, want %v", in, tt.in)
			}
		})
	}
}

// TestHiddenInts is TestHiddenStrings for Ints.
func TestHiddenInts(t *testing.T) {
	tests := []struct {
		name string
		in   []int
		want []int
	}{
		{"nil", nil, nil},
		{"empty", []int{}, nil},
		{"no duplicates", []int{3, 1, 2}, []int{3, 1, 2}},
		{"duplicates", []int{3, 1, 3, 2, 1}, []int{3, 1, 2}},
		{"first occurrence order", []int{1, 2, 3, 2, 3}, []int{1, 2, 3}},
		{"all the same", []int{7, 7, 7}, []int{7}},
		{"zero value", []int{0, 1, 0}, []int{0, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := append([]int(nil), tt.in...)
			got := Ints(in)
			if !sameInts(got, tt.want) {
				t.Fatalf("Ints(%v) = %v, want %v", tt.in, got, tt.want)
			}
			if !sameInts(in, tt.in) {
				t.Fatalf("Ints modified its input: %v, want %v", in, tt.in)
			}
		})
	}
}

// TestHiddenInputNotModified calls both helpers on a slice that is compared with a
// fresh copy taken before the call, and checks that the result does not share
// storage with the input.
func TestHiddenInputNotModified(t *testing.T) {
	words := []string{"b", "a", "b", "c", "a"}
	wordsBefore := append([]string(nil), words...)
	gotWords := Strings(words)
	if !sameStrings(words, wordsBefore) {
		t.Fatalf("Strings modified its input: %v, want %v", words, wordsBefore)
	}
	if !sameStrings(gotWords, []string{"b", "a", "c"}) {
		t.Fatalf("Strings(%v) = %v, want %v", wordsBefore, gotWords, []string{"b", "a", "c"})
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
	if !sameInts(gotNums, []int{3, 1, 2}) {
		t.Fatalf("Ints(%v) = %v, want %v", numsBefore, gotNums, []int{3, 1, 2})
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
