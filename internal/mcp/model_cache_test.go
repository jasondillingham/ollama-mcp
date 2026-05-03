package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeOllama returns a minimal Ollama API stub that serves /api/tags responses
// from a configurable list of model names. Lets tests exercise modelCache
// without a real Ollama running.
func fakeOllama(models []string) *httptest.Server {
	return fakeOllamaWith(models, nil)
}

// fakeOllamaWith is fakeOllama plus per-model family lists so tests can
// exercise the vision-capability detection branch.
func fakeOllamaWith(models []string, visionFamilies map[string][]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		type details struct {
			Families []string `json:"families,omitempty"`
		}
		type modelEntry struct {
			Name    string  `json:"name"`
			Details details `json:"details,omitempty"`
		}
		entries := make([]modelEntry, len(models))
		for i, name := range models {
			entries[i] = modelEntry{Name: name}
			if fams, ok := visionFamilies[name]; ok {
				entries[i].Details = details{Families: fams}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"models": entries})
	}))
}

func TestModelCacheHasModel(t *testing.T) {
	srv := fakeOllama([]string{"gemma4:26b", "llama3.1:8b"})
	defer srv.Close()

	cache := newModelCache()
	ctx := context.Background()

	// Hit on installed model returns nil error
	if err := cache.hasModel(ctx, srv.URL, "gemma4:26b"); err != nil {
		t.Errorf("hasModel(gemma4:26b) err=%v, want nil", err)
	}

	// Miss on absent model returns the pull_model hint
	err := cache.hasModel(ctx, srv.URL, "mxbai-embed-large")
	if err == nil {
		t.Fatal("hasModel on absent model should error")
	}
	if msg := err.Error(); !contains(msg, "pull_model") || !contains(msg, "mxbai-embed-large") {
		t.Errorf("absent-model error missing expected hint: %s", msg)
	}
}

func TestModelCacheTTL(t *testing.T) {
	srv := fakeOllama([]string{"gemma4:26b"})
	defer srv.Close()

	cache := newModelCache()
	ctx := context.Background()

	// First call populates cache
	if err := cache.hasModel(ctx, srv.URL, "gemma4:26b"); err != nil {
		t.Fatalf("first call err=%v", err)
	}

	// Force a stale entry by backdating fetchedAt; next call should refetch.
	cache.mu.Lock()
	cache.entries[srv.URL].fetchedAt = time.Now().Add(-2 * modelCacheTTL)
	cache.mu.Unlock()

	if err := cache.hasModel(ctx, srv.URL, "gemma4:26b"); err != nil {
		t.Errorf("post-stale call err=%v", err)
	}
}

func TestModelCacheInvalidate(t *testing.T) {
	srv := fakeOllama([]string{"X"})
	defer srv.Close()

	cache := newModelCache()
	ctx := context.Background()

	// Populate
	_ = cache.hasModel(ctx, srv.URL, "X")
	if _, ok := cache.entries[srv.URL]; !ok {
		t.Fatal("cache entry not populated")
	}

	cache.invalidate(srv.URL)
	if _, ok := cache.entries[srv.URL]; ok {
		t.Error("cache entry not removed after invalidate")
	}
}

func TestModelCacheStaleFallbackOnFetchError(t *testing.T) {
	srv := fakeOllama([]string{"gemma4:26b"})
	cache := newModelCache()
	ctx := context.Background()

	// Populate cache with a known entry
	if err := cache.hasModel(ctx, srv.URL, "gemma4:26b"); err != nil {
		t.Fatalf("populate err=%v", err)
	}

	// Backdate so next call thinks it's stale
	cache.mu.Lock()
	cache.entries[srv.URL].fetchedAt = time.Now().Add(-2 * modelCacheTTL)
	cache.mu.Unlock()

	// Kill the server so refetch fails
	srv.Close()

	// Should fall back to the stale entry rather than blowing up
	if err := cache.hasModel(ctx, srv.URL, "gemma4:26b"); err != nil {
		t.Errorf("expected stale-fallback to succeed, got err=%v", err)
	}
}

func TestIsVisionModel(t *testing.T) {
	srv := fakeOllamaWith(
		[]string{"gemma4:26b", "llava:7b", "llama3.2-vision:11b", "llama3.1:8b"},
		map[string][]string{
			"llava:7b":             {"llama", "clip"},
			"llama3.2-vision:11b":  {"mllama"},
			"gemma4:26b":           {"gemma4"}, // gemma4 base is text-only here; vision variant would add clip
			"llama3.1:8b":          {"llama"},  // text-only
		},
	)
	defer srv.Close()

	cache := newModelCache()
	ctx := context.Background()

	cases := []struct {
		model     string
		wantVision bool
	}{
		{"llava:7b", true},
		{"llama3.2-vision:11b", true},
		{"gemma4:26b", false},
		{"llama3.1:8b", false},
	}
	for _, c := range cases {
		t.Run(c.model, func(t *testing.T) {
			isV, err := cache.isVisionModel(ctx, srv.URL, c.model)
			if err != nil {
				t.Fatalf("isVisionModel(%s): %v", c.model, err)
			}
			if isV != c.wantVision {
				t.Errorf("isVisionModel(%s) = %v, want %v", c.model, isV, c.wantVision)
			}
		})
	}

	// Unknown model returns the same "not installed" error hasModel does.
	if _, err := cache.isVisionModel(ctx, srv.URL, "ghost:1b"); err == nil {
		t.Error("isVisionModel on unknown model should error")
	}
}

// contains is a tiny strings.Contains shim that doesn't require importing
// strings into the cache test file's namespace.
func contains(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0)
}

func indexOf(s, substr string) int {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
