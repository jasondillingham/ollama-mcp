package mcp

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jasondillingham/ollama-mcp/internal/ollama"
)

// modelCacheTTL is how long a per-host list_models snapshot stays fresh before
// the cache refetches. 30s comfortably covers a chain of tool calls in a
// single conversation while still picking up new pulls quickly.
const modelCacheTTL = 30 * time.Second

// modelCache stores per-host model name sets so generate/vision/embed can
// pre-check that a requested model exists before sending the actual payload.
// This turns the "model not found" failure mode from a wasted round-trip into
// an instant local error with a pull_model hint.
type modelCache struct {
	mu      sync.RWMutex
	entries map[string]*modelCacheEntry // key: host URL
}

type modelCacheEntry struct {
	models       map[string]struct{}
	visionModels map[string]struct{} // subset that's vision-capable (clip family)
	fetchedAt    time.Time
}

// isVisionFamily reports whether the model's family list includes a known
// vision-marker family. clip is the standard marker for multimodal Ollama
// models (llava, llama3.2-vision, gemma4 with vision, qwen2-vl, etc).
// mllama is llama3.2-vision specifically. We accept either.
func isVisionFamily(families []string) bool {
	for _, f := range families {
		switch f {
		case "clip", "mllama":
			return true
		}
	}
	return false
}

func newModelCache() *modelCache {
	return &modelCache{entries: make(map[string]*modelCacheEntry)}
}

// hasModel returns nil if `model` is installed on the host at `hostURL`,
// or a pull_model hint error if not. A list_models error is wrapped and
// returned (the cache stays whatever it was — better stale than empty).
func (c *modelCache) hasModel(ctx context.Context, hostURL, model string) error {
	c.mu.RLock()
	entry, ok := c.entries[hostURL]
	stale := !ok || time.Since(entry.fetchedAt) > modelCacheTTL
	c.mu.RUnlock()

	if stale {
		client := ollama.MustNewClient(hostURL)
		models, err := client.ListModels(ctx)
		if err != nil {
			// If we have a stale entry, fall back to it rather than failing
			// the caller's tool call on a transient list_models hiccup.
			if entry != nil {
				goto check
			}
			return fmt.Errorf("model availability check failed (list_models on %s): %w", hostURL, err)
		}
		fresh := make(map[string]struct{}, len(models))
		freshVision := make(map[string]struct{})
		for _, m := range models {
			fresh[m.Name] = struct{}{}
			if isVisionFamily(m.Details.Families) {
				freshVision[m.Name] = struct{}{}
			}
		}
		c.mu.Lock()
		c.entries[hostURL] = &modelCacheEntry{
			models:       fresh,
			visionModels: freshVision,
			fetchedAt:    time.Now(),
		}
		entry = c.entries[hostURL]
		c.mu.Unlock()
	}

check:
	if _, ok := entry.models[model]; ok {
		return nil
	}
	return fmt.Errorf("model %q not installed on %s. Run `pull_model model=%s` to install it, or pass a different `model` arg.",
		model, hostURL, model)
}

// isVisionModel reports whether the named model is vision-capable based on
// the families list returned by /api/tags. Returns (false, error) if the
// cache can't be populated AND the requested model isn't already cached
// — i.e. we'd have to lie either way. Returns (true, nil) confidently when
// the model is in the visionModels set.
//
// If the model isn't even installed, returns the same kind of "model not
// found" error hasModel produces, so the caller can surface a single error
// to the user instead of stacking two.
func (c *modelCache) isVisionModel(ctx context.Context, hostURL, model string) (bool, error) {
	if err := c.hasModel(ctx, hostURL, model); err != nil {
		return false, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[hostURL]
	if !ok {
		// hasModel just populated the cache — should be impossible.
		return false, fmt.Errorf("model availability cache miss after populate (host=%s)", hostURL)
	}
	_, isVision := entry.visionModels[model]
	return isVision, nil
}

// invalidate drops the cached entry for a host — call after pull_model or
// delete_model so the next check sees the new state.
func (c *modelCache) invalidate(hostURL string) {
	c.mu.Lock()
	delete(c.entries, hostURL)
	c.mu.Unlock()
}
