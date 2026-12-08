#!/usr/bin/env bash
# Hidden checks for the lsm-merge-iter scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > merge_hidden_test.go <<'EOF'
package kv

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// hmPtr returns a pointer to s, for the Start and End options.
func hmPtr(s string) *string { return &s }

// hmEntry builds one entry.
func hmEntry(key string, seq uint64, value string, tombstone bool) Entry {
	return Entry{Key: key, Seq: seq, Value: []byte(value), Tombstone: tombstone}
}

// hmSource builds a source out of entries.
func hmSource(entries ...Entry) Source { return Source(entries) }

// hmKV is one key the iterator yielded, with its value.
type hmKV struct {
	key string
	val string
}

// hmEqual reports whether two yields are the same sequence.
func hmEqual(a, b []hmKV) bool {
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

// hmFormat renders a yield for an error message.
func hmFormat(kvs []hmKV) string {
	parts := make([]string, 0, len(kvs))
	for _, kv := range kvs {
		parts = append(parts, fmt.Sprintf("%q=%q", kv.key, kv.val))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// hmAll drains the iterator through Next and fails when Err reports an error.
func hmAll(t *testing.T, it *Iterator) []hmKV {
	t.Helper()
	var out []hmKV
	for it.Next() {
		out = append(out, hmKV{it.Key(), string(it.Value())})
	}
	if err := it.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil", err)
	}
	return out
}

// hmRest returns the key the iterator is positioned at, when it is, followed
// by the keys Next yields.
func hmRest(t *testing.T, it *Iterator, positioned bool) []hmKV {
	t.Helper()
	var out []hmKV
	if positioned {
		out = append(out, hmKV{it.Key(), string(it.Value())})
	}
	return append(out, hmAll(t, it)...)
}

// hmEntriesEqual reports whether two sources hold the same entries.
func hmEntriesEqual(a, b []Entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Key != y.Key || x.Seq != y.Seq || x.Tombstone != y.Tombstone || !bytes.Equal(x.Value, y.Value) {
			return false
		}
	}
	return true
}

// hmFormatEntries renders a source for an error message.
func hmFormatEntries(src []Entry) string {
	parts := make([]string, 0, len(src))
	for _, e := range src {
		parts = append(parts, fmt.Sprintf("%q@%d=%q/%v", e.Key, e.Seq, e.Value, e.Tombstone))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// TestHiddenMerge checks the keys the iterator yields, the winner of every key
// and the effect of the range and the snapshot.
func TestHiddenMerge(t *testing.T) {
	tests := []struct {
		name    string
		sources []Source
		opt     Options
		want    []hmKV
	}{
		{
			name: "no sources",
		},
		{
			name:    "empty sources",
			sources: []Source{{}, {}},
		},
		{
			name:    "one source",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false))},
			want:    []hmKV{{"a", "a1"}, {"b", "b1"}},
		},
		{
			name:    "disjoint sources",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false)), hmSource(hmEntry("b", 2, "b2", false))},
			want:    []hmKV{{"a", "a1"}, {"b", "b2"}},
		},
		{
			name:    "the newest seq wins from a later source",
			sources: []Source{hmSource(hmEntry("k", 1, "old", false)), hmSource(hmEntry("k", 9, "new", false))},
			want:    []hmKV{{"k", "new"}},
		},
		{
			name:    "the newest seq wins from an earlier source",
			sources: []Source{hmSource(hmEntry("k", 9, "new", false)), hmSource(hmEntry("k", 1, "old", false))},
			want:    []hmKV{{"k", "new"}},
		},
		{
			name:    "on an equal seq the first source wins",
			sources: []Source{hmSource(hmEntry("k", 7, "first", false)), hmSource(hmEntry("k", 7, "second", false))},
			want:    []hmKV{{"k", "first"}},
		},
		{
			name:    "on an equal seq a tombstone of the first source wins",
			sources: []Source{hmSource(hmEntry("k", 7, "", true)), hmSource(hmEntry("k", 7, "second", false))},
		},
		{
			name:    "on an equal seq a value of the first source wins over a tombstone",
			sources: []Source{hmSource(hmEntry("k", 7, "first", false)), hmSource(hmEntry("k", 7, "", true))},
			want:    []hmKV{{"k", "first"}},
		},
		{
			name: "the newest version hides the older ones",
			sources: []Source{
				hmSource(hmEntry("k", 5, "v5", false), hmEntry("k", 4, "v4", false), hmEntry("k", 1, "v1", false)),
				hmSource(hmEntry("k", 3, "v3", false)),
			},
			want: []hmKV{{"k", "v5"}},
		},
		{
			name: "a tombstone hides its key and not the later keys",
			sources: []Source{
				hmSource(hmEntry("b", 5, "", true), hmEntry("b", 2, "b2", false)),
				hmSource(hmEntry("a", 1, "a1", false), hmEntry("c", 3, "c3", false)),
			},
			want: []hmKV{{"a", "a1"}, {"c", "c3"}},
		},
		{
			name:    "an older tombstone does not hide a newer value",
			sources: []Source{hmSource(hmEntry("k", 2, "", true)), hmSource(hmEntry("k", 5, "v5", false))},
			want:    []hmKV{{"k", "v5"}},
		},
		{
			name:    "an empty value is a value and not a tombstone",
			sources: []Source{hmSource(hmEntry("k", 3, "", false))},
			want:    []hmKV{{"k", ""}},
		},
		{
			name:    "the empty key sorts first",
			sources: []Source{hmSource(hmEntry("", 4, "v", false), hmEntry("a", 1, "a1", false))},
			want:    []hmKV{{"", "v"}, {"a", "a1"}},
		},
		{
			name:    "keys compare in byte order",
			sources: []Source{hmSource(hmEntry("10", 1, "ten", false), hmEntry("9", 1, "nine", false))},
			want:    []hmKV{{"10", "ten"}, {"9", "nine"}},
		},
		{
			name: "interleaved versions of several keys",
			sources: []Source{
				hmSource(hmEntry("a", 5, "a5", false), hmEntry("a", 1, "a1", false), hmEntry("c", 3, "c3", false)),
				hmSource(hmEntry("a", 4, "a4", false), hmEntry("b", 2, "b2", false)),
				hmSource(hmEntry("a", 7, "a7", false), hmEntry("b", 9, "b9", false)),
			},
			want: []hmKV{{"a", "a7"}, {"b", "b9"}, {"c", "c3"}},
		},
		{
			name:    "the snapshot hides the newer version",
			sources: []Source{hmSource(hmEntry("a", 5, "v5", false)), hmSource(hmEntry("a", 2, "v2", false))},
			opt:     Options{Snapshot: 3},
			want:    []hmKV{{"a", "v2"}},
		},
		{
			name:    "snapshot zero shows the newest version",
			sources: []Source{hmSource(hmEntry("a", 5, "", true)), hmSource(hmEntry("a", 1, "v1", false))},
			opt:     Options{Snapshot: 0},
		},
		{
			name:    "a visible tombstone hides the key",
			sources: []Source{hmSource(hmEntry("a", 5, "", true)), hmSource(hmEntry("a", 3, "v3", false))},
			opt:     Options{Snapshot: 5},
		},
		{
			name:    "a hidden tombstone gives the older value back",
			sources: []Source{hmSource(hmEntry("a", 5, "", true)), hmSource(hmEntry("a", 3, "v3", false))},
			opt:     Options{Snapshot: 4},
			want:    []hmKV{{"a", "v3"}},
		},
		{
			name:    "a snapshot at the seq of the entry keeps it",
			sources: []Source{hmSource(hmEntry("a", 3, "v3", false))},
			opt:     Options{Snapshot: 3},
			want:    []hmKV{{"a", "v3"}},
		},
		{
			name:    "a key newer than the snapshot is not yielded",
			sources: []Source{hmSource(hmEntry("a", 4, "v4", false)), hmSource(hmEntry("b", 1, "b1", false))},
			opt:     Options{Snapshot: 3},
			want:    []hmKV{{"b", "b1"}},
		},
		{
			name:    "the snapshot applies before the tie rule",
			sources: []Source{hmSource(hmEntry("k", 7, "x", false)), hmSource(hmEntry("k", 7, "y", false))},
			opt:     Options{Snapshot: 7},
			want:    []hmKV{{"k", "x"}},
		},
		{
			name: "the snapshot hides the versions of one source only",
			sources: []Source{
				hmSource(hmEntry("a", 9, "a9", false), hmEntry("b", 9, "b9", false)),
				hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false)),
			},
			opt:  Options{Snapshot: 4},
			want: []hmKV{{"a", "a1"}, {"b", "b1"}},
		},
		{
			name:    "a start bound is inclusive",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false), hmEntry("c", 1, "c1", false))},
			opt:     Options{Start: hmPtr("b")},
			want:    []hmKV{{"b", "b1"}, {"c", "c1"}},
		},
		{
			name:    "an end bound is exclusive",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false), hmEntry("c", 1, "c1", false))},
			opt:     Options{End: hmPtr("c")},
			want:    []hmKV{{"a", "a1"}, {"b", "b1"}},
		},
		{
			name:    "both bounds",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false), hmEntry("c", 1, "c1", false))},
			opt:     Options{Start: hmPtr("a"), End: hmPtr("c")},
			want:    []hmKV{{"a", "a1"}, {"b", "b1"}},
		},
		{
			name:    "a start between two keys",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false), hmEntry("c", 1, "c1", false))},
			opt:     Options{Start: hmPtr("bb")},
			want:    []hmKV{{"c", "c1"}},
		},
		{
			name:    "a start above every key",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false))},
			opt:     Options{Start: hmPtr("z")},
		},
		{
			name:    "an end below every key",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false))},
			opt:     Options{End: hmPtr("0")},
		},
		{
			name:    "a start equal to the end",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false))},
			opt:     Options{Start: hmPtr("b"), End: hmPtr("b")},
		},
		{
			name:    "a start greater than the end",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false))},
			opt:     Options{Start: hmPtr("c"), End: hmPtr("a")},
		},
		{
			name:    "the empty key bounds the range",
			sources: []Source{hmSource(hmEntry("", 4, "v", false), hmEntry("a", 1, "a1", false))},
			opt:     Options{Start: hmPtr("")},
			want:    []hmKV{{"", "v"}, {"a", "a1"}},
		},
		{
			name: "the range and the snapshot together",
			sources: []Source{
				hmSource(hmEntry("a", 5, "a5", false), hmEntry("b", 5, "b5", false), hmEntry("c", 5, "c5", false)),
				hmSource(hmEntry("a", 2, "a2", false), hmEntry("b", 2, "b2", false), hmEntry("c", 2, "c2", false)),
			},
			opt:  Options{Start: hmPtr("a"), End: hmPtr("c"), Snapshot: 4},
			want: []hmKV{{"a", "a2"}, {"b", "b2"}},
		},
		{
			name: "a tombstone inside the range hides its key only",
			sources: []Source{
				hmSource(hmEntry("b", 3, "", true), hmEntry("b", 1, "b1", false), hmEntry("c", 1, "c1", false)),
			},
			opt:  Options{Start: hmPtr("b"), End: hmPtr("d")},
			want: []hmKV{{"c", "c1"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hmAll(t, NewIterator(tt.sources, tt.opt))
			if !hmEqual(got, tt.want) {
				t.Fatalf("iteration = %s, want %s", hmFormat(got), hmFormat(tt.want))
			}
			// A second iterator must behave the same: the sources are
			// not consumed.
			again := hmAll(t, NewIterator(tt.sources, tt.opt))
			if !hmEqual(again, tt.want) {
				t.Fatalf("second iteration = %s, want %s", hmFormat(again), hmFormat(tt.want))
			}
		})
	}
}

// TestHiddenNextAfterEnd checks that Next keeps returning false once the keys
// ran out and that this is not an error.
func TestHiddenNextAfterEnd(t *testing.T) {
	it := NewIterator([]Source{hmSource(hmEntry("a", 1, "a1", false))}, Options{})
	if !it.Next() {
		t.Fatal("Next() = false, want a key")
	}
	if it.Next() {
		t.Fatal("Next() = true, want false after the last key")
	}
	for i := 0; i < 3; i++ {
		if it.Next() {
			t.Fatal("Next() = true after it returned false")
		}
	}
	if err := it.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil when the keys ran out", err)
	}

	empty := NewIterator(nil, Options{})
	if empty.Next() {
		t.Fatal("Next() = true on an iterator without sources")
	}
	if err := empty.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil on an iterator without sources", err)
	}
}

// TestHiddenSeek checks that Seek positions the iterator at the first key it
// yields that is not below the seek key.
func TestHiddenSeek(t *testing.T) {
	abc := []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false), hmEntry("c", 1, "c1", false))}

	tests := []struct {
		name      string
		sources   []Source
		opt       Options
		seek      string
		wantFound bool
		want      []hmKV
	}{
		{
			name:      "to the first key",
			sources:   abc,
			seek:      "a",
			wantFound: true,
			want:      []hmKV{{"a", "a1"}, {"b", "b1"}, {"c", "c1"}},
		},
		{
			name:      "to a middle key",
			sources:   abc,
			seek:      "b",
			wantFound: true,
			want:      []hmKV{{"b", "b1"}, {"c", "c1"}},
		},
		{
			name:      "to a key that is not there",
			sources:   abc,
			seek:      "bb",
			wantFound: true,
			want:      []hmKV{{"c", "c1"}},
		},
		{
			name:      "below every key",
			sources:   abc,
			seek:      "0",
			wantFound: true,
			want:      []hmKV{{"a", "a1"}, {"b", "b1"}, {"c", "c1"}},
		},
		{
			name:    "above every key",
			sources: abc,
			seek:    "z",
		},
		{
			name:      "to the empty key",
			sources:   []Source{hmSource(hmEntry("", 4, "v", false), hmEntry("a", 1, "a1", false))},
			seek:      "",
			wantFound: true,
			want:      []hmKV{{"", "v"}, {"a", "a1"}},
		},
		{
			name: "to a tombstoned key",
			sources: []Source{
				hmSource(hmEntry("k", 5, "", true), hmEntry("k", 1, "k1", false), hmEntry("m", 2, "m2", false)),
			},
			seek:      "k",
			wantFound: true,
			want:      []hmKV{{"m", "m2"}},
		},
		{
			name:      "below the range",
			sources:   abc,
			opt:       Options{Start: hmPtr("b")},
			seek:      "a",
			wantFound: true,
			want:      []hmKV{{"b", "b1"}, {"c", "c1"}},
		},
		{
			name:      "inside the range",
			sources:   abc,
			opt:       Options{Start: hmPtr("a"), End: hmPtr("c")},
			seek:      "b",
			wantFound: true,
			want:      []hmKV{{"b", "b1"}},
		},
		{
			name:    "to the end of the range",
			sources: abc,
			opt:     Options{End: hmPtr("c")},
			seek:    "c",
		},
		{
			name:      "to a key the range end excludes in every source",
			sources:   []Source{hmSource(hmEntry("c", 1, "c1", false)), hmSource(hmEntry("c", 2, "c2", false))},
			opt:       Options{End: hmPtr("c")},
			seek:      "a",
			wantFound: false,
		},
		{
			name:      "with a snapshot that hides the newer version",
			sources:   []Source{hmSource(hmEntry("a", 5, "a5", false), hmEntry("a", 1, "a1", false))},
			opt:       Options{Snapshot: 3},
			seek:      "a",
			wantFound: true,
			want:      []hmKV{{"a", "a1"}},
		},
		{
			name:    "with a snapshot that hides every version",
			sources: []Source{hmSource(hmEntry("a", 5, "a5", false))},
			opt:     Options{Snapshot: 3},
			seek:    "a",
		},
		{
			name:      "past a tombstone of the first key",
			sources:   []Source{hmSource(hmEntry("a", 3, "", true), hmEntry("b", 1, "b1", false))},
			seek:      "a",
			wantFound: true,
			want:      []hmKV{{"b", "b1"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			it := NewIterator(tt.sources, tt.opt)
			found := it.Seek(tt.seek)
			if found != tt.wantFound {
				t.Fatalf("Seek(%q) = %v, want %v", tt.seek, found, tt.wantFound)
			}
			got := hmRest(t, it, found)
			if !hmEqual(got, tt.want) {
				t.Fatalf("after Seek(%q) the keys are %s, want %s", tt.seek, hmFormat(got), hmFormat(tt.want))
			}
		})
	}
}

// TestHiddenSeekAnyTime checks that Seek does not depend on the position the
// iterator reached, before or after it ran out.
func TestHiddenSeekAnyTime(t *testing.T) {
	sources := []Source{hmSource(
		hmEntry("a", 1, "a1", false),
		hmEntry("b", 1, "b1", false),
		hmEntry("c", 1, "c1", false),
	)}

	// Seek right after a Next, without draining the iterator.
	it := NewIterator(sources, Options{})
	if !it.Next() {
		t.Fatal("Next() = false, want a")
	}
	if !it.Seek("c") {
		t.Fatal(`Seek("c") = false, want true`)
	}
	got := hmRest(t, it, true)
	want := []hmKV{{"c", "c1"}}
	if !hmEqual(got, want) {
		t.Fatalf("after Seek(%q) the keys are %s, want %s", "c", hmFormat(got), hmFormat(want))
	}

	// Seek after the iterator ran out starts again.
	drained := NewIterator(sources, Options{})
	_ = hmAll(t, drained)
	if !drained.Seek("b") {
		t.Fatal(`Seek("b") on an exhausted iterator = false, want true`)
	}
	got = hmRest(t, drained, true)
	want = []hmKV{{"b", "b1"}, {"c", "c1"}}
	if !hmEqual(got, want) {
		t.Fatalf("after Seek(%q) the keys are %s, want %s", "b", hmFormat(got), hmFormat(want))
	}

	// Two seeks in a row.
	twice := NewIterator(sources, Options{})
	if !twice.Seek("c") {
		t.Fatal(`Seek("c") = false, want true`)
	}
	if !twice.Seek("a") {
		t.Fatal(`Seek("a") after Seek("c") = false, want true`)
	}
	got = hmRest(t, twice, true)
	want = []hmKV{{"a", "a1"}, {"b", "b1"}, {"c", "c1"}}
	if !hmEqual(got, want) {
		t.Fatalf("after the second Seek the keys are %s, want %s", hmFormat(got), hmFormat(want))
	}

	// A Seek that fails leaves nothing to yield.
	failed := NewIterator(sources, Options{})
	if failed.Seek("z") {
		t.Fatal(`Seek("z") = true, want false`)
	}
	if failed.Next() {
		t.Fatal("Next() = true after a Seek that failed")
	}
	if err := failed.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil after a Seek that failed", err)
	}
}

// TestHiddenInvalidSources checks that an unsorted source fails the iterator
// instead of yielding keys.
func TestHiddenInvalidSources(t *testing.T) {
	tests := []struct {
		name    string
		sources []Source
	}{
		{"keys in descending order", []Source{hmSource(hmEntry("b", 1, "", false), hmEntry("a", 1, "", false))}},
		{"Seq ascending inside one key", []Source{hmSource(hmEntry("k", 2, "", false), hmEntry("k", 3, "", false))}},
		{"Seq repeated inside one key", []Source{hmSource(hmEntry("k", 2, "x", false), hmEntry("k", 2, "y", false))}},
		{"Seq zero", []Source{hmSource(hmEntry("k", 0, "", false))}},
		{"Seq zero in the second source", []Source{hmSource(hmEntry("a", 1, "", false)), hmSource(hmEntry("k", 0, "", false))}},
		{"a valid source followed by an unsorted one", []Source{
			hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false)),
			hmSource(hmEntry("z", 1, "", false), hmEntry("m", 1, "", false)),
		}},
		{"an unsorted source followed by a valid one", []Source{
			hmSource(hmEntry("k", 2, "", false), hmEntry("k", 2, "", false)),
			hmSource(hmEntry("a", 1, "a1", false)),
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			it := NewIterator(tt.sources, Options{})
			if it.Next() {
				t.Fatal("Next() = true on an invalid source")
			}
			if err := it.Err(); err == nil {
				t.Fatal("Err() = nil, want an error")
			}
			if it.Next() {
				t.Fatal("Next() = true after an invalid source")
			}
			if err := it.Err(); err == nil {
				t.Fatal("Err() = nil on the second call, want an error")
			}

			seeking := NewIterator(tt.sources, Options{})
			if seeking.Seek("") {
				t.Fatal(`Seek("") = true on an invalid source`)
			}
			if err := seeking.Err(); err == nil {
				t.Fatal(`Err() = nil after Seek(""), want an error`)
			}
		})
	}
}

// TestHiddenCompact checks the source Compact returns.
func TestHiddenCompact(t *testing.T) {
	tests := []struct {
		name    string
		sources []Source
		bottom  bool
		want    []Entry
	}{
		{
			name: "no sources",
		},
		{
			name:    "empty sources",
			sources: []Source{{}, {}},
		},
		{
			name:    "one source",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false))},
			want:    []Entry{hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false)},
		},
		{
			name:    "the newest version wins",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("b", 1, "b1", false)), hmSource(hmEntry("a", 3, "a3", false))},
			want:    []Entry{hmEntry("a", 3, "a3", false), hmEntry("b", 1, "b1", false)},
		},
		{
			name:    "shadowed versions are dropped",
			sources: []Source{hmSource(hmEntry("k", 1, "v1", false)), hmSource(hmEntry("k", 2, "v2", false)), hmSource(hmEntry("k", 3, "v3", false))},
			want:    []Entry{hmEntry("k", 3, "v3", false)},
		},
		{
			name:    "on an equal seq the first source wins",
			sources: []Source{hmSource(hmEntry("k", 7, "first", false)), hmSource(hmEntry("k", 7, "second", false))},
			want:    []Entry{hmEntry("k", 7, "first", false)},
		},
		{
			name:    "on an equal seq a tombstone of the first source wins",
			sources: []Source{hmSource(hmEntry("k", 7, "", true)), hmSource(hmEntry("k", 7, "second", false))},
			want:    []Entry{hmEntry("k", 7, "", true)},
		},
		{
			name:    "bottom false keeps the tombstone",
			sources: []Source{hmSource(hmEntry("k", 5, "", true)), hmSource(hmEntry("k", 1, "v1", false))},
			want:    []Entry{hmEntry("k", 5, "", true)},
		},
		{
			name:    "bottom true drops the key of the tombstone",
			sources: []Source{hmSource(hmEntry("k", 5, "", true)), hmSource(hmEntry("k", 1, "v1", false))},
			bottom:  true,
		},
		{
			name:    "bottom true keeps a key with a newer value",
			sources: []Source{hmSource(hmEntry("k", 5, "v5", false)), hmSource(hmEntry("k", 2, "", true))},
			bottom:  true,
			want:    []Entry{hmEntry("k", 5, "v5", false)},
		},
		{
			name: "a tombstone of a lower source is shadowed",
			sources: []Source{
				hmSource(hmEntry("k", 9, "", true)),
				hmSource(hmEntry("k", 5, "v5", false)),
			},
			want: []Entry{hmEntry("k", 9, "", true)},
		},
		{
			name: "a tombstone of a lower source is dropped at the bottom",
			sources: []Source{
				hmSource(hmEntry("k", 9, "", true)),
				hmSource(hmEntry("k", 5, "v5", false)),
			},
			bottom: true,
		},
		{
			name:    "the result is sorted by key",
			sources: []Source{hmSource(hmEntry("a", 1, "a1", false), hmEntry("z", 1, "z1", false)), hmSource(hmEntry("m", 1, "m1", false))},
			want:    []Entry{hmEntry("a", 1, "a1", false), hmEntry("m", 1, "m1", false), hmEntry("z", 1, "z1", false)},
		},
		{
			name:    "the empty key is kept",
			sources: []Source{hmSource(hmEntry("", 4, "v", false), hmEntry("a", 1, "a1", false))},
			want:    []Entry{hmEntry("", 4, "v", false), hmEntry("a", 1, "a1", false)},
		},
		{
			name:    "an empty value stays a value",
			sources: []Source{hmSource(hmEntry("k", 3, "", false))},
			want:    []Entry{hmEntry("k", 3, "", false)},
		},
		{
			name: "the Seq and the value of the winner are kept",
			sources: []Source{
				hmSource(hmEntry("k", 2, "v2", false), hmEntry("x", 2, "x2", false)),
				hmSource(hmEntry("k", 8, "v8", false)),
			},
			want: []Entry{hmEntry("k", 8, "v8", false), hmEntry("x", 2, "x2", false)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Compact(tt.sources, tt.bottom)
			if err != nil {
				t.Fatalf("Compact: %v, want no error", err)
			}
			if !hmEntriesEqual(got, tt.want) {
				t.Fatalf("Compact = %s, want %s", hmFormatEntries(got), hmFormatEntries(tt.want))
			}
		})
	}
}

// TestHiddenCompactInvalid checks that Compact refuses an invalid source.
func TestHiddenCompactInvalid(t *testing.T) {
	tests := []struct {
		name    string
		sources []Source
	}{
		{"unsorted keys", []Source{hmSource(hmEntry("b", 1, "", false), hmEntry("a", 1, "", false))}},
		{"Seq zero", []Source{hmSource(hmEntry("k", 0, "", false))}},
		{"Seq ascending inside one key", []Source{hmSource(hmEntry("k", 1, "", false), hmEntry("k", 2, "", false))}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, bottom := range []bool{false, true} {
				got, err := Compact(tt.sources, bottom)
				if err == nil {
					t.Fatalf("Compact(bottom=%v) = %s, want an error", bottom, hmFormatEntries(got))
				}
				if got != nil {
					t.Fatalf("Compact(bottom=%v) returned %s with the error, want nil", bottom, hmFormatEntries(got))
				}
			}
		})
	}
}

// TestHiddenCompactKeepsKeys checks that a compacted source yields what the
// sources it was built from yield, at both levels.
func TestHiddenCompactKeepsKeys(t *testing.T) {
	sets := [][]Source{
		{
			hmSource(hmEntry("a", 5, "a5", false), hmEntry("b", 1, "b1", false)),
			hmSource(hmEntry("a", 2, "", true), hmEntry("c", 4, "c4", false)),
		},
		{
			hmSource(hmEntry("k", 7, "first", false)),
			hmSource(hmEntry("k", 7, "second", false)),
			hmSource(hmEntry("k", 3, "", true), hmEntry("z", 1, "z1", false)),
		},
		{
			hmSource(hmEntry("", 2, "v", false), hmEntry("m", 9, "", true)),
			hmSource(hmEntry("m", 4, "m4", false), hmEntry("n", 1, "n1", false)),
		},
	}

	for i, sources := range sets {
		t.Run(fmt.Sprintf("set%d", i), func(t *testing.T) {
			raw := hmAll(t, NewIterator(sources, Options{}))

			direct, err := Compact(sources, true)
			if err != nil {
				t.Fatalf("Compact(bottom=true): %v", err)
			}
			if got := hmAll(t, NewIterator([]Source{direct}, Options{})); !hmEqual(got, raw) {
				t.Fatalf("iterating Compact(bottom=true) = %s, want %s", hmFormat(got), hmFormat(raw))
			}

			upper, err := Compact(sources, false)
			if err != nil {
				t.Fatalf("Compact(bottom=false): %v", err)
			}
			merged, err := Compact([]Source{upper}, true)
			if err != nil {
				t.Fatalf("Compact of a compacted source: %v", err)
			}
			if !hmEntriesEqual(merged, direct) {
				t.Fatalf("Compact(Compact(sources, false), true) = %s, want %s",
					hmFormatEntries(merged), hmFormatEntries(direct))
			}
		})
	}
}

// TestHiddenStore checks that the store keeps its behaviour and that its
// snapshot is a source.
func TestHiddenStore(t *testing.T) {
	s := NewStore()

	if got := s.Put("b", []byte("b1")); got != 1 {
		t.Fatalf("first Put = Seq %d, want 1", got)
	}
	if got := s.Put("a", []byte("a1")); got != 2 {
		t.Fatalf("second Put = Seq %d, want 2", got)
	}
	if got := s.Put("b", []byte("b2")); got != 3 {
		t.Fatalf("third Put = Seq %d, want 3", got)
	}
	if got := s.Delete("a"); got != 4 {
		t.Fatalf("Delete = Seq %d, want 4", got)
	}
	if got := s.Delete("gone"); got != 5 {
		t.Fatalf("Delete of a missing key = Seq %d, want 5", got)
	}

	if v, ok := s.Get("b"); !ok || string(v) != "b2" {
		t.Fatalf("Get(b) = %q, %v, want b2, true", v, ok)
	}
	if v, ok := s.Get("a"); ok || v != nil {
		t.Fatalf("Get(a) = %q, %v, want nil, false after Delete", v, ok)
	}
	if v, ok := s.Get("never"); ok || v != nil {
		t.Fatalf("Get(never) = %q, %v, want nil, false", v, ok)
	}

	snap := s.Snapshot()
	want := []Entry{hmEntry("b", 3, "b2", false)}
	if !hmEntriesEqual(snap, want) {
		t.Fatalf("Snapshot = %s, want %s", hmFormatEntries(snap), hmFormatEntries(want))
	}

	older := hmSource(hmEntry("b", 1, "b1", false), hmEntry("c", 1, "c1", false))
	got := hmAll(t, NewIterator([]Source{snap, older}, Options{}))
	wantKV := []hmKV{{"b", "b2"}, {"c", "c1"}}
	if !hmEqual(got, wantKV) {
		t.Fatalf("iterating the snapshot = %s, want %s", hmFormat(got), hmFormat(wantKV))
	}
}

// TestHiddenManyKeys checks the merge on a larger set of sources against a
// straightforward reference.
func TestHiddenManyKeys(t *testing.T) {
	const nSources, nKeys = 8, 300

	sources := make([]Source, 0, nSources)
	for s := 0; s < nSources; s++ {
		src := make(Source, 0, nKeys)
		for k := 0; k < nKeys; k++ {
			if (k+s)%3 == 0 {
				continue
			}
			seq := uint64(1 + (k*7+s*13)%40)
			if (k+s)%5 == 0 {
				seq += 100
			}
			src = append(src, Entry{
				Key:       fmt.Sprintf("k%03d", k),
				Seq:       seq,
				Value:     []byte(fmt.Sprintf("v%d-%d", s, k)),
				Tombstone: (k+s)%17 == 0,
			})
		}
		sources = append(sources, src)
	}

	type winner struct {
		seq  uint64
		val  string
		tomb bool
	}
	winners := make(map[string]winner)
	for _, src := range sources {
		for _, e := range src {
			w, ok := winners[e.Key]
			if !ok || e.Seq > w.seq {
				winners[e.Key] = winner{seq: e.Seq, val: string(e.Value), tomb: e.Tombstone}
			}
		}
	}
	keys := make([]string, 0, len(winners))
	for k, w := range winners {
		if w.tomb {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	want := make([]hmKV, 0, len(keys))
	for _, k := range keys {
		want = append(want, hmKV{k, winners[k].val})
	}

	got := hmAll(t, NewIterator(sources, Options{}))
	if !hmEqual(got, want) {
		t.Fatalf("iteration yielded %d keys, want %d (first difference: %s vs %s)",
			len(got), len(want), hmFormat(got[:min(len(got), 5)]), hmFormat(want[:min(len(want), 5)]))
	}

	// The same sources through Compact must yield the same keys.
	compacted, err := Compact(sources, true)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if got := hmAll(t, NewIterator([]Source{compacted}, Options{})); !hmEqual(got, want) {
		t.Fatalf("iterating the compacted source yielded %d keys, want %d", len(got), len(want))
	}

	// A Seek in the middle of the sequence.
	if len(want) > 10 {
		i := len(want) / 2
		it := NewIterator(sources, Options{})
		if !it.Seek(want[i].key) {
			t.Fatalf("Seek(%q) = false, want true", want[i].key)
		}
		rest := append([]hmKV{{it.Key(), string(it.Value())}}, hmAll(t, it)...)
		if !hmEqual(rest, want[i:]) {
			t.Fatalf("after Seek(%q) the keys are %s, want %s", want[i].key, hmFormat(rest), hmFormat(want[i:]))
		}
	}
}
EOF

go test ./...
