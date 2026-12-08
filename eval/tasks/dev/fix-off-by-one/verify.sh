#!/usr/bin/env bash
# Hidden checks for the fix-off-by-one scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > paging_hidden_test.go <<'EOF'
package paging

import "testing"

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

// TestHiddenPage checks the pages of a fixed slice. Every case gets its own copy of
// the items, so an implementation that modifies them cannot change the data of
// the cases that follow.
func TestHiddenPage(t *testing.T) {
	items := []int{1, 2, 3, 4, 5, 6, 7}
	tests := []struct {
		name string
		page int
		size int
		want []int
	}{
		{"first page", 1, 3, []int{1, 2, 3}},
		{"second page", 2, 3, []int{4, 5, 6}},
		{"last partial page", 3, 3, []int{7}},
		{"exactly full page", 2, 7, []int{}},
		{"page zero", 0, 3, []int{}},
		{"negative page", -3, 3, []int{}},
		{"past the end", 4, 3, []int{}},
		{"far past the end", 100, 1, []int{}},
		{"size one", 5, 1, []int{5}},
		{"size zero", 1, 0, []int{}},
		{"negative size", 1, -2, []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := append([]int(nil), items...)
			got := Page(in, tt.page, tt.size)
			if len(got) != len(tt.want) {
				t.Fatalf("Page(items, %d, %d) = %v, want %v", tt.page, tt.size, got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("Page(items, %d, %d) = %v, want %v", tt.page, tt.size, got, tt.want)
				}
			}
			if !sameInts(in, items) {
				t.Fatalf("Page modified items: %v, want %v", in, items)
			}
		})
	}
}

func TestHiddenPageWithoutItems(t *testing.T) {
	if got := Page(nil, 1, 3); len(got) != 0 {
		t.Fatalf("Page(nil, 1, 3) = %v, want an empty page", got)
	}
	if got := Page([]int{}, 2, 3); len(got) != 0 {
		t.Fatalf("Page([], 2, 3) = %v, want an empty page", got)
	}
}

func TestHiddenPageKeepsItems(t *testing.T) {
	items := []int{1, 2, 3, 4, 5}
	want := []int{1, 2, 3, 4, 5}
	Page(items, 1, 2)
	Page(items, 3, 2)
	if !sameInts(items, want) {
		t.Fatalf("items changed: %v, want %v", items, want)
	}
}
EOF

go test ./...
