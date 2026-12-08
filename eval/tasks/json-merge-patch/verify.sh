#!/usr/bin/env bash
# Hidden checks for the json-merge-patch scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > patch_hidden_test.go <<'EOF'
package patch

import (
	"encoding/json"
	"reflect"
	"testing"
)

// hmDecode decodes data into a generic JSON value, so two documents compare
// whatever the whitespace and the order of their members.
func hmDecode(t *testing.T, data []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("the result %s is not one JSON value: %v", data, err)
	}
	return value
}

// hmWantBytes fails when got is not want, byte for byte.
func hmWantBytes(t *testing.T, got []byte, want string) {
	t.Helper()
	if string(got) != want {
		t.Fatalf("result = %s, want %s", got, want)
	}
}

// hmWantSame fails when got does not hold the same JSON value as want.
func hmWantSame(t *testing.T, got []byte, want string) {
	t.Helper()
	if !reflect.DeepEqual(hmDecode(t, got), hmDecode(t, []byte(want))) {
		t.Fatalf("result = %s, want the JSON value %s", got, want)
	}
}

// TestHiddenApplyTable checks the merge rules of Apply on a table of
// documents.
func TestHiddenApplyTable(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		patch string
		want  string
	}{
		{
			"a member of the patch wins",
			`{"a":1,"b":2}`,
			`{"b":9,"c":3}`,
			`{"a":1,"b":9,"c":3}`,
		},
		{
			"new members keep the order of the patch",
			`{"a":1}`,
			`{"c":3,"b":2}`,
			`{"a":1,"c":3,"b":2}`,
		},
		{
			"an empty patch keeps the document",
			`{"a":1,"b":[1,2]}`,
			`{}`,
			`{"a":1,"b":[1,2]}`,
		},
		{
			"an empty document takes the patch",
			`{}`,
			`{"a":1,"b":{"c":2}}`,
			`{"a":1,"b":{"c":2}}`,
		},
		{
			"null deletes a member",
			`{"a":1,"b":2}`,
			`{"a":null}`,
			`{"b":2}`,
		},
		{
			"null deletes nothing when the member is missing",
			`{"a":1}`,
			`{"z":null}`,
			`{"a":1}`,
		},
		{
			"a delete and an add in one patch",
			`{"a":1,"b":2}`,
			`{"a":null,"c":3}`,
			`{"b":2,"c":3}`,
		},
		{
			"nested objects merge",
			`{"a":{"b":1,"c":2}}`,
			`{"a":{"c":3,"d":4}}`,
			`{"a":{"b":1,"c":3,"d":4}}`,
		},
		{
			"a nested null deletes",
			`{"a":{"b":1,"c":2}}`,
			`{"a":{"c":null}}`,
			`{"a":{"b":1}}`,
		},
		{
			"a nested object emptied stays",
			`{"a":{"b":1}}`,
			`{"a":{"b":null}}`,
			`{"a":{}}`,
		},
		{
			"three levels",
			`{"a":{"b":{"c":1,"d":2},"e":3}}`,
			`{"a":{"b":{"c":null,"z":9}}}`,
			`{"a":{"b":{"d":2,"z":9},"e":3}}`,
		},
		{
			"an object over a scalar",
			`{"a":1}`,
			`{"a":{"b":2}}`,
			`{"a":{"b":2}}`,
		},
		{
			"a scalar over an object",
			`{"a":{"b":2}}`,
			`{"a":"x"}`,
			`{"a":"x"}`,
		},
		{
			"an array over an object",
			`{"a":{"b":1}}`,
			`{"a":[1,2]}`,
			`{"a":[1,2]}`,
		},
		{
			"an object over an array",
			`{"a":[1,2]}`,
			`{"a":{"b":1}}`,
			`{"a":{"b":1}}`,
		},
		{
			"an array is replaced, not merged",
			`{"a":[1,2,3]}`,
			`{"a":[9]}`,
			`{"a":[9]}`,
		},
		{
			"an array of objects is replaced whole",
			`{"a":[{"b":1}]}`,
			`{"a":[{"b":1,"c":2}]}`,
			`{"a":[{"b":1,"c":2}]}`,
		},
		{
			"a nested array in a merged object",
			`{"a":{"l":[1,2],"k":1}}`,
			`{"a":{"l":[3]}}`,
			`{"a":{"l":[3],"k":1}}`,
		},
		{
			"an array the patch does not name",
			`{"a":[1,2]}`,
			`{"b":1}`,
			`{"a":[1,2],"b":1}`,
		},
		{
			"the bytes of a document value are kept",
			`{"a":1.50,"b":"\u0041"}`,
			`{"c":true}`,
			`{"a":1.50,"b":"\u0041","c":true}`,
		},
		{
			"the bytes of a patch value are kept",
			`{}`,
			`{"a":1.50}`,
			`{"a":1.50}`,
		},
		{
			"a big integer is kept",
			`{}`,
			`{"a":18446744073709551615}`,
			`{"a":18446744073709551615}`,
		},
		{
			"an exponent is kept",
			`{"a":1e3}`,
			`{}`,
			`{"a":1e3}`,
		},
		{
			"unicode text is kept",
			`{"a":"\u00e9"}`,
			`{}`,
			`{"a":"\u00e9"}`,
		},
		{
			"the document is written compactly",
			`{
  "a" : {
    "b" : 1
  },
  "c" : [ 1 , 2 ]
}`,
			`{}`,
			`{"a":{"b":1},"c":[1,2]}`,
		},
		{
			"a patch object is written compactly",
			`{}`,
			`{ "a" : { "b" : 1 } }`,
			`{"a":{"b":1}}`,
		},
		{
			"a member that is already right keeps its place",
			`{"a":1,"b":2,"c":3}`,
			`{"b":2}`,
			`{"a":1,"b":2,"c":3}`,
		},
		{
			"deletes and adds keep the order of both sides",
			`{"a":1,"b":2,"c":3}`,
			`{"b":null,"d":4,"a":9}`,
			`{"a":9,"c":3,"d":4}`,
		},
		{
			"a nested member keeps its place in the nested object",
			`{"a":{"x":1},"b":2}`,
			`{"a":{"y":2}}`,
			`{"a":{"x":1,"y":2},"b":2}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply([]byte(tt.doc), []byte(tt.patch))
			if err != nil {
				t.Fatalf("Apply(%s, %s): %v, want no error", tt.doc, tt.patch, err)
			}
			hmWantBytes(t, got, tt.want)
		})
	}
}

// TestHiddenApplyRFCExamples checks the example of section 3 of RFC 7386.
func TestHiddenApplyRFCExamples(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		patch string
		want  string
	}{
		{"a replaced member", `{"a":"b"}`, `{"a":"c"}`, `{"a":"c"}`},
		{"an added member", `{"a":"b"}`, `{"b":"c"}`, `{"a":"b","b":"c"}`},
		{"a deleted member", `{"a":"b"}`, `{"a":null}`, `{}`},
		{"one of two members deleted", `{"a":"b","b":"c"}`, `{"a":null}`, `{"b":"c"}`},
		{"an array replaced", `{"a":["b"]}`, `{"a":"c"}`, `{"a":"c"}`},
		{"a member replaced by an array", `{"a":"c"}`, `{"a":["b"]}`, `{"a":["b"]}`},
		{
			"a nested member deleted",
			`{"a":{"b":"c"}}`,
			`{"a":{"b":"d","c":null}}`,
			`{"a":{"b":"d"}}`,
		},
		{"an array of objects replaced", `{"a":[{"b":"c"}]}`, `{"a":[1]}`, `{"a":[1]}`},
		{"an array over an array", `["a","b"]`, `["c","d"]`, `["c","d"]`},
		{"an array over an object", `{"a":"b"}`, `["c","d"]`, `["c","d"]`},
		{"null over an object", `{"a":"b"}`, `null`, `null`},
		{"a string over an object", `{"a":"b"}`, `"bar"`, `"bar"`},
		{"a member appended after a null", `{"e":null}`, `{"a":1}`, `{"e":null,"a":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply([]byte(tt.doc), []byte(tt.patch))
			if err != nil {
				t.Fatalf("Apply(%s, %s): %v, want no error", tt.doc, tt.patch, err)
			}
			hmWantBytes(t, got, tt.want)
		})
	}
}

// TestHiddenApplyNonObjectPatch checks that a patch that is not an object
// replaces the document.
func TestHiddenApplyNonObjectPatch(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		patch string
		want  string
	}{
		{"an array", `{"a":1}`, `[1,2]`, `[1,2]`},
		{"an array with whitespace", `{}`, `[ 1 , 2 ]`, `[1,2]`},
		{"a string", `{"a":1}`, `"x"`, `"x"`},
		{"a string with an escape", `{"a":1}`, `"a\tb"`, `"a\tb"`},
		{"a number", `{"a":1}`, `5`, `5`},
		{"a boolean", `{"a":1}`, `true`, `true`},
		{"null", `{"a":1}`, `null`, `null`},
		{"an object inside an array", `{"a":{"b":1}}`, `[{"c":2}]`, `[{"c":2}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply([]byte(tt.doc), []byte(tt.patch))
			if err != nil {
				t.Fatalf("Apply(%s, %s): %v, want no error", tt.doc, tt.patch, err)
			}
			hmWantBytes(t, got, tt.want)
		})
	}
}

// TestHiddenApplyNonObjectDocument checks that a document that is not an
// object merges as if it were empty.
func TestHiddenApplyNonObjectDocument(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		patch string
		want  string
	}{
		{"an array", `[1,2]`, `{"a":1}`, `{"a":1}`},
		{"a number", `5`, `{"a":1}`, `{"a":1}`},
		{"null", `null`, `{"a":1}`, `{"a":1}`},
		{"a string", `"x"`, `{"a":1}`, `{"a":1}`},
		{"a boolean", `true`, `{}`, `{}`},
		{"an empty array", `[]`, `{"a":{"b":1}}`, `{"a":{"b":1}}`},
		{"an array of objects", `[{"a":1}]`, `{"a":1}`, `{"a":1}`},
		{"a document with whitespace", " \n 5 \n ", `{"a":1}`, `{"a":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply([]byte(tt.doc), []byte(tt.patch))
			if err != nil {
				t.Fatalf("Apply(%s, %s): %v, want no error", tt.doc, tt.patch, err)
			}
			hmWantBytes(t, got, tt.want)
		})
	}
}

// TestHiddenApplyInvalidJSON checks the arguments both functions reject.
func TestHiddenApplyInvalidJSON(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		patch string
	}{
		{"an empty document", ``, `{}`},
		{"an empty patch", `{"a":1}`, ``},
		{"a whitespace only document", `   `, `{}`},
		{"a whitespace only patch", `{}`, " \n\t "},
		{"an unclosed document", `{`, `{}`},
		{"an unclosed patch", `{}`, `{"a":}`},
		{"a bad document token", `{"a":nul}`, `{}`},
		{"a bad patch token", `{}`, `{"a":1,}`},
		{"the document is not JSON", `hello`, `{}`},
		{"the patch is not JSON", `{}`, `hello`},
		{"trailing data after the document", `{"a":1} {}`, `{}`},
		{"trailing data after the patch", `{}`, `{} {}`},
		{"two values in the document", `1 2`, `{}`},
		{"two values in the patch", `{}`, `5 5`},
		{"a bad document with a patch that is not an object", `{"a":`, `[1]`},
		{"a bad patch with a document that is not an object", `5`, `[1,`},
		{"a bad patch that is a string", `{}`, `"x`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Apply([]byte(tt.doc), []byte(tt.patch))
			if err == nil {
				t.Fatalf("Apply(%s, %s) = %s, want an error", tt.doc, tt.patch, got)
			}
			if got != nil {
				t.Fatalf("Apply(%s, %s) = %s, want a nil result with the error", tt.doc, tt.patch, got)
			}
		})
	}
}

// TestHiddenDiffTable checks the merge patch Diff builds on a table of pairs.
func TestHiddenDiffTable(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want string
	}{
		{"equal members", `{"a":1,"b":2}`, `{"b":2,"a":1}`, `{}`},
		{"equal members with whitespace", `{"a": 1}`, "{\n  \"a\" : 1\n}", `{}`},
		{"equal nested objects", `{"a":{"b":1,"c":2}}`, `{"a":{"c":2,"b":1}}`, `{}`},
		{"equal arrays", `{"a":[ 1 , 2 ]}`, `{"a":[1,2]}`, `{}`},
		{"equal objects inside arrays", `{"a":[{"x":1,"y":2}]}`, `{"a":[{"y":2,"x":1}]}`, `{}`},
		{"an array whose elements moved", `{"a":[1,2]}`, `{"a":[2,1]}`, `{"a":[2,1]}`},
		{"an array that grew", `{"a":[1]}`, `{"a":[1,2]}`, `{"a":[1,2]}`},
		{"an added member", `{"a":1}`, `{"a":1,"b":2}`, `{"b":2}`},
		{"a dropped member", `{"a":1,"b":2}`, `{"a":1}`, `{"b":null}`},
		{"a changed member", `{"a":1}`, `{"a":2}`, `{"a":2}`},
		{
			"changes then deletions",
			`{"x":1,"y":2,"z":3}`,
			`{"y":9,"w":4}`,
			`{"y":9,"w":4,"x":null,"z":null}`,
		},
		{"a changed nested member", `{"a":{"b":1,"c":2}}`, `{"a":{"b":1,"c":9}}`, `{"a":{"c":9}}`},
		{"a nested deletion", `{"a":{"b":1,"c":2}}`, `{"a":{"c":2}}`, `{"a":{"b":null}}`},
		{"a nested object emptied", `{"a":{"b":1}}`, `{"a":{}}`, `{"a":{"b":null}}`},
		{"a new nested object", `{}`, `{"a":{"b":1}}`, `{"a":{"b":1}}`},
		{"an object over a scalar", `{"a":1}`, `{"a":{"b":2}}`, `{"a":{"b":2}}`},
		{"a scalar over an object", `{"a":{"b":2}}`, `{"a":1}`, `{"a":1}`},
		{"a nested patch and a deletion", `{"a":{"b":1,"c":2}}`, `{"a":{"c":9},"d":3}`, `{"a":{"c":9,"b":null},"d":3}`},
		{"numbers as written", `{"a":1.0}`, `{"a":1}`, `{"a":1}`},
		{"a string escape as written", `{"a":"x"}`, `{"a":"\u0078"}`, `{"a":"\u0078"}`},
		{"a null member of b", `{"k":1}`, `{"k":null}`, `{"k":null}`},
		{"a null member both have", `{"k":null}`, `{"k":null}`, `{}`},
		{"a null member only b has", `{}`, `{"k":null}`, `{}`},
		{"a null member only a has", `{"k":null}`, `{}`, `{"k":null}`},
		{"empty documents", `{}`, `{}`, `{}`},
		{"a patch that is not an object", `{"a":1}`, `[1, 2]`, `[1,2]`},
		{"a patch that is a string", `{"a":1}`, `"x"`, `"x"`},
		{"a patch that is null", `{"a":1}`, `null`, `null`},
		{"a patch that is a number", `{"a":1}`, `5`, `5`},
		{"a document that is not an object", `[1]`, `{"a":1}`, `{"a":1}`},
		{"a document that is null", `null`, `{"a":1,"b":{"c":2}}`, `{"a":1,"b":{"c":2}}`},
		{"equal values that are not objects", `[1]`, `[1]`, `[1]`},
		{"a patch written compactly", `{}`, "{ \"a\" : 1 }", `{"a":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Diff([]byte(tt.a), []byte(tt.b))
			if err != nil {
				t.Fatalf("Diff(%s, %s): %v, want no error", tt.a, tt.b, err)
			}
			hmWantBytes(t, got, tt.want)
		})
	}
}

// TestHiddenDiffInvalidJSON checks the arguments Diff rejects.
func TestHiddenDiffInvalidJSON(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
	}{
		{"an empty first document", ``, `{}`},
		{"an empty second document", `{}`, ``},
		{"an unclosed first document", `{`, `{}`},
		{"an unclosed second document", `{}`, `{`},
		{"a bad first document", `{"a":}`, `{}`},
		{"a bad second document", `{}`, `{"a":}`},
		{"the first document is not JSON", `hello`, `{}`},
		{"the second document is not JSON", `{}`, `hello`},
		{"trailing data after the first document", `{"a":1} {}`, `{}`},
		{"trailing data after the second document", `{}`, `{} {}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Diff([]byte(tt.a), []byte(tt.b))
			if err == nil {
				t.Fatalf("Diff(%s, %s) = %s, want an error", tt.a, tt.b, got)
			}
			if got != nil {
				t.Fatalf("Diff(%s, %s) = %s, want a nil result with the error", tt.a, tt.b, got)
			}
		})
	}
}

// TestHiddenDiffRoundTrip checks that applying the patch of Diff reproduces the
// second document as a JSON value.
func TestHiddenDiffRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
	}{
		{"a changed member", `{"a":1}`, `{"a":2}`},
		{"a dropped member", `{"a":1,"b":2}`, `{"b":2}`},
		{"an added object", `{}`, `{"a":{"b":1}}`},
		{"a changed nested object", `{"a":{"b":1,"c":2}}`, `{"a":{"c":9},"d":[1,2]}`},
		{"an array of objects", `{"a":[{"b":1}]}`, `{"a":[{"b":2}]}`},
		{"a scalar that becomes an object", `{"x":1}`, `{"x":{"y":{"z":1}}}`},
		{"an object that becomes a scalar", `{"x":{"y":1}}`, `{"x":"z"}`},
		{"members in another order", `{"a":1,"b":{"c":2}}`, `{"b":{"c":2},"a":1}`},
		{"an array that shrinks", `{"a":[1,2,3]}`, `{"a":[]}`},
		{"numbers as written", `{"a":1}`, `{"a":1.0}`},
		{"unicode text", `{"a":"x"}`, `{"a":"\u00e9"}`},
		{"deep nesting", `{"a":{"b":{"c":[1,{"d":2}]}}}`, `{"a":{"b":{"c":[1,{"d":3}],"e":4}}}`},
		{"an empty second document", `{"a":1}`, `{}`},
		{"two empty documents", `{}`, `{}`},
		{"a document that is not an object", `{"a":1}`, `[1,{"b":2}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patch, err := Diff([]byte(tt.a), []byte(tt.b))
			if err != nil {
				t.Fatalf("Diff(%s, %s): %v, want no error", tt.a, tt.b, err)
			}
			got, err := Apply([]byte(tt.a), patch)
			if err != nil {
				t.Fatalf("Apply(%s, %s): %v, want no error", tt.a, patch, err)
			}
			hmWantSame(t, got, tt.b)
		})
	}
}
EOF

go test ./...
