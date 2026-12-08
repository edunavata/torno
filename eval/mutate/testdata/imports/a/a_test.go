package a

import (
	"testing"

	"example.com/imports/b"
)

func TestA(t *testing.T) {
	if got := A(); got != b.B() {
		t.Errorf("A() = %d, want %d", got, b.B())
	}
}
