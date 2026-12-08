package main

import "testing"

// mutateOne applies the source's single site of one kind.
func mutateOne(t *testing.T, src, kind string) string {
	t.Helper()
	var picked []site
	for _, s := range sitesOf(t, src) {
		if s.Kind == kind {
			picked = append(picked, s)
		}
	}
	if len(picked) != 1 {
		t.Fatalf("sites of kind %s = %v, want exactly one", kind, kindLines(picked))
	}
	got, err := apply(src, picked[0].Mut)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	return got
}

func TestOperators(t *testing.T) {
	tests := []struct {
		name string
		src  string
		kind string
		want string
	}{
		{
			"greater than becomes greater than or equal",
			"package p\n\nfunc f(a, b int) bool { return a > b }\n",
			kindCompare,
			"package p\n\nfunc f(a, b int) bool { return a >= b }\n",
		},
		{
			"less than or equal becomes less than",
			"package p\n\nfunc f(a, b int) bool { return a <= b }\n",
			kindCompare,
			"package p\n\nfunc f(a, b int) bool { return a < b }\n",
		},
		{
			"equal becomes not equal",
			"package p\n\nfunc f(a, b int) bool { return a == b }\n",
			kindCompare,
			"package p\n\nfunc f(a, b int) bool { return a != b }\n",
		},
		{
			"and becomes or",
			"package p\n\nfunc f(a, b bool) bool { return a && b }\n",
			kindBoolOp,
			"package p\n\nfunc f(a, b bool) bool { return a || b }\n",
		},
		{
			"or becomes and",
			"package p\n\nfunc f(a, b bool) bool { return a || b }\n",
			kindBoolOp,
			"package p\n\nfunc f(a, b bool) bool { return a && b }\n",
		},
		{
			"a simple condition is negated",
			"package p\n\nfunc f(ok bool) { if ok { } }\n",
			kindNegate,
			"package p\n\nfunc f(ok bool) { if !(ok) { } }\n",
		},
		{
			"a compound condition is parenthesized",
			"package p\n\nfunc f(a, b int) bool { if a == b {\n\t\treturn true\n\t}\n\treturn false\n}\n",
			kindNegate,
			"package p\n\nfunc f(a, b int) bool { if !(a == b) {\n\t\treturn true\n\t}\n\treturn false\n}\n",
		},
		{
			"the return that ends an if is dropped",
			"package p\n\nfunc f(ok bool) {\n\tif ok {\n\t\treturn\n\t}\n\tprintln(\"x\")\n}\n",
			kindDropReturn,
			"package p\n\nfunc f(ok bool) {\n\tif ok {\n\t\t\n\t}\n\tprintln(\"x\")\n}\n",
		},
		{
			"an integer constant grows",
			"package p\n\nfunc f() int { return 10 }\n",
			kindConstUp,
			"package p\n\nfunc f() int { return 11 }\n",
		},
		{
			"an integer constant shrinks",
			"package p\n\nfunc f() int { return 10 }\n",
			kindConstDown,
			"package p\n\nfunc f() int { return 9 }\n",
		},
		{
			"zero shrinks below zero",
			"package p\n\nfunc f() int { return 0 }\n",
			kindConstDown,
			"package p\n\nfunc f() int { return -1 }\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mutateOne(t, tt.src, tt.kind); got != tt.want {
				t.Fatalf("mutated source =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestApplyRejectsBadEdits(t *testing.T) {
	tests := []struct {
		name string
		mut  mutation
	}{
		{"start before the file", mutation{edits: []edit{{start: -1, end: 1}}}},
		{"end before start", mutation{edits: []edit{{start: 3, end: 2}}}},
		{"end past the file", mutation{edits: []edit{{start: 0, end: 99}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := apply("package p\n", tt.mut); err == nil {
				t.Fatal("apply accepted an edit outside the file")
			}
		})
	}
}

func TestApplyInsertAndReplace(t *testing.T) {
	src := "package p\n\nfunc f(ok bool) { x = ok }\n"
	got, err := apply(src, mutation{edits: []edit{
		{start: 0, end: 0, text: "// head\n"},
		{start: 29, end: 30, text: "y"},
	}})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	want := "// head\npackage p\n\nfunc f(ok bool) { y = ok }\n"
	if got != want {
		t.Fatalf("apply = %q, want %q", got, want)
	}
}
