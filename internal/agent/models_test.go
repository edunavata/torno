package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm/catalog"
)

func TestResolveModels(t *testing.T) {
	cat := map[string]catalog.Model{
		"ok1":    {SupportsTools: true, SupportsReasoning: true},
		"ok2":    {SupportsTools: true, SupportsReasoning: true, Free: true},
		"notool": {},
		"cheap":  {SupportsTools: true, SupportsReasoning: true, CompletionPrice: MaxFallbackCompletionPrice},
		"dear":   {SupportsTools: true, SupportsReasoning: true, CompletionPrice: MaxFallbackCompletionPrice * 2},
		"over":   {SupportsTools: true, SupportsReasoning: true, CompletionPrice: 0.51e-6},
	}
	get := func(_ context.Context, id string) (catalog.Model, error) {
		if m, ok := cat[id]; ok {
			return m, nil
		}
		return catalog.Model{}, catalog.ErrNotFound
	}
	tests := []struct {
		name    string
		ids     []string
		want    []string
		wantErr string
	}{
		{"all valid", []string{"ok1", "ok2"}, []string{"ok1", "ok2"}, ""},
		{"invalid ones skipped", []string{"gone", "ok1", "notool", "ok2"}, []string{"ok1", "ok2"}, ""},
		{"primary invalid, fallback used", []string{"notool", "ok2"}, []string{"ok2"}, ""},
		{"expensive fallback skipped", []string{"ok1", "dear", "cheap"}, []string{"ok1", "cheap"}, ""},
		{"fallback just over the ceiling skipped", []string{"ok1", "over", "cheap"}, []string{"ok1", "cheap"}, ""},
		{"expensive primary allowed", []string{"dear", "ok2"}, []string{"dear", "ok2"}, ""},
		{"none left", []string{"gone", "notool"}, nil, "no usable model"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			efforts := make([]string, len(tt.ids))
			for i, id := range tt.ids {
				efforts[i] = "e-" + id
			}
			got, err := ResolveModels(context.Background(), tt.ids, efforts, get)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, m := range got {
				ids = append(ids, m.ID)
				if m.Effort != "e-"+m.ID { // skipped ids must not shift the efforts
					t.Errorf("effort of %s = %q", m.ID, m.Effort)
				}
			}
			if strings.Join(ids, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("ids = %v, want %v", ids, tt.want)
			}
			if got[len(got)-1].ID == "ok2" && !got[len(got)-1].Info.Free {
				t.Error("catalog info must be carried")
			}
		})
	}
}

func TestResolveModelsCatalogDownIsFatal(t *testing.T) {
	get := func(context.Context, string) (catalog.Model, error) {
		return catalog.Model{}, errors.New("network down")
	}
	if _, err := ResolveModels(context.Background(), []string{"a", "b"}, []string{"", ""}, get); err == nil || !strings.Contains(err.Error(), "network down") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveModelsReasoningEffort(t *testing.T) {
	cat := map[string]catalog.Model{
		"listed":    {SupportsTools: true, SupportsReasoning: true, ReasoningEfforts: []string{"max", "high", "low"}},
		"unlisted":  {SupportsTools: true, SupportsReasoning: true},
		"noreason":  {SupportsTools: true},
		"plain":     {SupportsTools: true, Free: true},
		"expensive": {SupportsTools: true, SupportsReasoning: true, CompletionPrice: MaxFallbackCompletionPrice * 2},
	}
	get := func(_ context.Context, id string) (catalog.Model, error) {
		if m, ok := cat[id]; ok {
			return m, nil
		}
		return catalog.Model{}, catalog.ErrNotFound
	}
	tests := []struct {
		name       string
		ids        []string
		efforts    []string
		wantErr    string
		wantLast   string // last kept id, when there is no error
		wantEffort string // its effort
	}{
		{"effort in the list", []string{"listed"}, []string{"high"}, "", "listed", "high"},
		{"effort not in the list", []string{"listed"}, []string{"medium"}, "does not support reasoning_effort \"medium\" (supported: max, high, low)", "", ""},
		{"no list accepts any effort", []string{"unlisted"}, []string{"medium"}, "", "unlisted", "medium"},
		{"model without reasoning", []string{"noreason"}, []string{"high"}, "model noreason does not support reasoning; remove its reasoning_effort \"high\"", "", ""},
		{"no effort on a model without reasoning", []string{"noreason"}, []string{""}, "", "noreason", ""},
		{"bad effort on a fallback fails too", []string{"plain", "noreason"}, []string{"", "low"}, "model noreason does not support reasoning", "", ""},
		{"skipped fallback is not checked", []string{"plain", "expensive"}, []string{"", "bogus"}, "", "plain", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveModels(context.Background(), tt.ids, tt.efforts, get)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if last := got[len(got)-1]; last.ID != tt.wantLast || last.Effort != tt.wantEffort {
				t.Fatalf("last = %+v, want id %q effort %q", last, tt.wantLast, tt.wantEffort)
			}
		})
	}
}
