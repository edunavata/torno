package main

import (
	"slices"
	"strings"
	"testing"
)

func TestSubsetFilesKeepsTheWholeSmallModule(t *testing.T) {
	root := "testdata/tinymod"
	all, size, err := moduleFileList(root, nil)
	if err != nil {
		t.Fatalf("moduleFileList: %v", err)
	}
	files, err := subsetFiles(root, ".", all, size, maxScenarioBytes)
	if err != nil {
		t.Fatalf("subsetFiles: %v", err)
	}
	want := []string{"go.mod", "tiny.go", "tiny_test.go"}
	if !slices.Equal(files, want) {
		t.Fatalf("subset = %v, want %v", files, want)
	}
}

func TestSubsetFilesKeepsThePackageAndItsImports(t *testing.T) {
	root := "testdata/imports"
	all, size, err := moduleFileList(root, nil)
	if err != nil {
		t.Fatalf("moduleFileList: %v", err)
	}
	// A limit of zero forces the subset branch even for a tiny module.
	files, err := subsetFiles(root, "a", all, size, 0)
	if err != nil {
		t.Fatalf("subsetFiles: %v", err)
	}
	want := []string{"a/a.go", "a/a_test.go", "b/b.go", "go.mod"}
	if !slices.Equal(files, want) {
		t.Fatalf("subset = %v, want %v", files, want)
	}
}

func TestModuleFileListSkipsUnwantedPaths(t *testing.T) {
	all, _, err := moduleFileList(".", []string{"testdata"})
	if err != nil {
		t.Fatalf("moduleFileList: %v", err)
	}
	for _, f := range all {
		if strings.HasPrefix(f, "testdata/") {
			t.Fatalf("moduleFileList kept %s", f)
		}
	}
	if !slices.Contains(all, "main.go") {
		t.Fatalf("moduleFileList = %v, want it to hold main.go", all)
	}
}

func TestModulePath(t *testing.T) {
	got, err := modulePath("testdata/tinymod")
	if err != nil {
		t.Fatalf("modulePath: %v", err)
	}
	if got != "example.com/tiny" {
		t.Fatalf("modulePath = %q, want %q", got, "example.com/tiny")
	}
}
