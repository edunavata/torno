package checkpoint

import (
	"context"
	"testing"
)

func TestID(t *testing.T) {
	if got := ID(context.Background()); got != "" {
		t.Errorf("empty ctx: %q", got)
	}
	if got := ID(WithID(context.Background(), "u1")); got != "u1" {
		t.Errorf("got %q", got)
	}
}
