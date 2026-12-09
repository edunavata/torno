package permission

import "testing"

func TestPathDenies(t *testing.T) {
	const root = "/w"
	d, err := NewPathDenies(root, root, []string{
		"Read(.env)", "read(secrets/**)", "Edit(generated/**)", "Write(*.lock)", "Edit(docs)", "Bash(rm *)", "Grep(.env)",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		got  bool
		want bool
	}{
		{"read exact", d.Read("/w/.env"), true},
		{"read exact is not a prefix", d.Read("/w/.env.example"), false},
		{"read under a wildcard", d.Read("/w/secrets/a/b"), true},
		{"read: the directory itself is not below", d.Read("/w/secrets"), false},
		{"a read rule is not a write rule", d.Write("/w/.env"), false},
		{"edit under a wildcard", d.Write("/w/generated/new.go"), true},
		{"write rule at any depth", d.Write("/w/a/b/x.lock"), true},
		{"edit exact", d.Write("/w/docs"), true},
		{"edit exact does not cover below", d.Write("/w/docs/a.md"), false},
		{"bash and grep rules are not path denies", d.Read("/w/other") || d.Write("/w/other"), false},
		{"whole: trailing wildcard", d.WriteWhole("/w/generated"), true},
		{"whole: a dir below it too", d.WriteWhole("/w/generated/sub"), true},
		{"whole: an exact name is not whole", d.WriteWhole("/w/docs"), false},
		{"whole: a suffix pattern is not whole", d.WriteWhole("/w/a"), false},
		{"read whole", d.ReadWhole("/w/secrets"), true},
		{"read below: the literal prefix leads in", d.ReadBelow("/w/secrets"), true},
		{"read below: nothing leads into src", d.ReadBelow("/w/src"), false},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, tt.got, tt.want)
		}
	}
}

func TestPathDeniesEverything(t *testing.T) {
	d, err := NewPathDenies("/w", "/w", []string{"Read", "Edit"})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Read("/w/x") || !d.Write("/w/x") || !d.WriteWhole("/w") || !d.ReadBelow("/w/a") {
		t.Error("a rule with no pattern must match everything")
	}
}

func TestPathDeniesSymlinkedRoot(t *testing.T) {
	d, err := NewPathDenies("/link", "/real", []string{"Edit(gen/**)"})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Write("/real/gen/x") || !d.Write("/link/gen/x") {
		t.Error("a relative pattern must match under the root as given and the resolved one")
	}
}

func TestPathDeniesMalformed(t *testing.T) {
	if _, err := NewPathDenies("/w", "/w", []string{"Read(.env"}); err == nil {
		t.Error("a malformed rule must be an error")
	}
	var none *PathDenies
	if none.Read("/w/x") || none.Write("/w/x") || none.HasRead() || none.ReadBelow("/w") {
		t.Error("a nil PathDenies denies nothing")
	}
}
