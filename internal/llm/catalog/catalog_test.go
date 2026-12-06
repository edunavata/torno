package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/models.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestGet(t *testing.T) {
	raw := fixture(t)
	fetchOK := func(context.Context) ([]byte, error) { return raw, nil }
	fetchFail := func(context.Context) ([]byte, error) { return nil, errors.New("network down") }
	fetchGarbage := func(context.Context) ([]byte, error) { return []byte("<html>"), nil }

	tests := []struct {
		name      string
		cache     []byte        // initial cache content, nil for none
		age       time.Duration // cache age
		fetch     func(context.Context) ([]byte, error)
		id        string
		wantFetch bool
		wantErr   error
		wantErrS  string
		want      Model
	}{
		{"no cache fetches and caches", nil, 0, fetchOK, "z-ai/glm-5.3-flash", true, nil, "",
			Model{ContextWindow: 200000, MaxOutputTokens: 65536, PromptPrice: 3e-7, CompletionPrice: 1.2e-6,
				CacheReadPrice: 6e-8, SupportsTools: true, SupportsReasoning: true,
				ReasoningEfforts: []string{"max", "high", "low"}}},
		{"fresh cache skips fetch", raw, time.Hour, fetchFail, "z-ai/glm-5.3-flash", false, nil, "",
			Model{ContextWindow: 200000, MaxOutputTokens: 65536, PromptPrice: 3e-7, CompletionPrice: 1.2e-6,
				CacheReadPrice: 6e-8, SupportsTools: true, SupportsReasoning: true,
				ReasoningEfforts: []string{"max", "high", "low"}}},
		{"stale cache refetches", raw, 25 * time.Hour, fetchOK, "nvidia/no-tools", true, nil, "",
			Model{ContextWindow: 128000, Free: true}},
		{"stale cache and fetch fails uses cache", raw, 25 * time.Hour, fetchFail, "nvidia/no-tools", true, nil, "",
			Model{ContextWindow: 128000, Free: true}},
		{"stale cache and invalid fetch uses cache", raw, 25 * time.Hour, fetchGarbage, "nvidia/no-tools", true, nil, "",
			Model{ContextWindow: 128000, Free: true}},
		{"no cache and fetch fails errors", nil, 0, fetchFail, "x", true, nil, "network down", Model{}},
		{"no cache and invalid fetch errors", nil, 0, fetchGarbage, "x", true, nil, "invalid model list", Model{}},
		{"real free model, no cache price", raw, time.Hour, fetchFail, "google/gemma-4-31b-it:free", false, nil, "",
			Model{ContextWindow: 262144, MaxOutputTokens: 32768, SupportsTools: true, Free: true, SupportsReasoning: true}},
		{"unknown model", raw, time.Hour, fetchFail, "nope/nope", false, ErrNotFound, "", Model{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sub", "models.json")
			c := New(nil, path)
			if tt.cache != nil {
				if err := writeAtomic(path, tt.cache); err != nil {
					t.Fatal(err)
				}
				mt := time.Now().Add(-tt.age)
				if err := os.Chtimes(path, mt, mt); err != nil {
					t.Fatal(err)
				}
			}
			fetched := false
			c.fetch = func(ctx context.Context) ([]byte, error) {
				fetched = true
				return tt.fetch(ctx)
			}
			got, err := c.Get(context.Background(), tt.id)
			if fetched != tt.wantFetch {
				t.Errorf("fetched = %v, want %v", fetched, tt.wantFetch)
			}
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			case tt.wantErrS != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErrS) {
					t.Fatalf("err = %v, want %q", err, tt.wantErrS)
				}
			default:
				if err != nil || !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
				}
			}
		})
	}
}

func TestGetWritesCache(t *testing.T) {
	raw := fixture(t)
	path := filepath.Join(t.TempDir(), "models.json")
	c := New(func(context.Context) ([]byte, error) { return raw, nil }, path)
	if _, err := c.Get(context.Background(), "nvidia/no-tools"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string(raw) {
		t.Fatalf("cache not written: %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".models-*.tmp")); len(m) != 0 {
		t.Errorf("temp files left: %v", m)
	}
}

func TestListUsesCache(t *testing.T) {
	raw := fixture(t)
	path := filepath.Join(t.TempDir(), "models.json")
	if err := writeAtomic(path, raw); err != nil {
		t.Fatal(err)
	}
	c := New(func(context.Context) ([]byte, error) { return nil, errors.New("network down") }, path)
	got, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"google/gemma-4-31b-it:free", "nvidia/no-tools", "z-ai/glm-5.3-flash"}
	if len(got) != len(want) {
		t.Fatalf("List returned %d models, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Errorf("List[%d].ID = %q, want %q", i, got[i].ID, id)
		}
	}
	if m := got[2].Model; m.PromptPrice != 3e-7 || m.ContextWindow != 200000 {
		t.Errorf("glm metadata = %+v", m)
	}
}

func TestRefreshIgnoresAge(t *testing.T) {
	stale := []byte(`{"data":[{"id":"a/one","pricing":{"prompt":"0","completion":"0"}}]}`)
	fetched := []byte(`{"data":[{"id":"b/two","pricing":{"prompt":"0.000001","completion":"0.000002"}}]}`)
	path := filepath.Join(t.TempDir(), "models.json")
	if err := writeAtomic(path, stale); err != nil {
		t.Fatal(err)
	}
	c := New(func(context.Context) ([]byte, error) { return fetched, nil }, path)
	got, err := c.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "b/two" {
		t.Fatalf("Refresh returned %+v, want only b/two", got)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string(fetched) {
		t.Errorf("cache = %s, %v; want the fetched list", b, err)
	}
	// The refreshed cache is fresh: List reads it without fetching again.
	c.fetch = func(context.Context) ([]byte, error) { return nil, errors.New("fetched again") }
	if l, err := c.List(context.Background()); err != nil || len(l) != 1 || l[0].ID != "b/two" {
		t.Errorf("List after Refresh = %+v, %v", l, err)
	}
}

func TestRefreshFetchError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	if err := writeAtomic(path, fixture(t)); err != nil {
		t.Fatal(err)
	}
	c := New(func(context.Context) ([]byte, error) { return nil, errors.New("network down") }, path)
	if _, err := c.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "network down") {
		t.Fatalf("Refresh err = %v, want the fetch error", err)
	}
}
