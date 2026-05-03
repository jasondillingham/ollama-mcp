package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeConfig drops a YAML config in a temp dir and returns its path.
func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadDefaults(t *testing.T) {
	// Empty path with no file → returns the package defaults plus a single
	// localhost host.
	cfg, err := Load("/nonexistent/path/that/does/not/exist.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultTextModel != "llama3.1:8b" {
		t.Errorf("DefaultTextModel default = %q, want llama3.1:8b", cfg.DefaultTextModel)
	}
	if len(cfg.Hosts) != 1 {
		t.Errorf("expected single fallback localhost host, got %d", len(cfg.Hosts))
	}
}

func TestLoadParsesYAML(t *testing.T) {
	body := `hosts:
  thor:
    url: http://10.0.0.45:11434
    default: true
  mini:
    url: http://10.0.0.169:11434
default_text_model: gemma4:26b
default_vision_model: llama3.2-vision:11b
default_embed_model: mxbai-embed-large
`
	cfg, err := Load(writeConfig(t, body))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Hosts) != 2 {
		t.Errorf("got %d hosts, want 2", len(cfg.Hosts))
	}
	if cfg.Hosts["thor"].URL != "http://10.0.0.45:11434" {
		t.Errorf("thor URL = %q", cfg.Hosts["thor"].URL)
	}
	if !cfg.Hosts["thor"].Default {
		t.Error("thor should be marked default")
	}
	if cfg.DefaultTextModel != "gemma4:26b" {
		t.Errorf("DefaultTextModel = %q", cfg.DefaultTextModel)
	}
}

func TestLoadRejectsMultipleDefaults(t *testing.T) {
	body := `hosts:
  a:
    url: http://x:11434
    default: true
  b:
    url: http://y:11434
    default: true
`
	_, err := Load(writeConfig(t, body))
	if err == nil {
		t.Fatal("expected error for multiple default hosts")
	}
	if !strings.Contains(err.Error(), "multiple hosts marked default") {
		t.Errorf("error doesn't name the problem: %v", err)
	}
}

func TestResolveHostExplicitAlias(t *testing.T) {
	cfg := &Config{
		Hosts: map[string]Host{
			"a": {URL: "http://a:11434"},
			"b": {URL: "http://b:11434", Default: true},
		},
	}
	url, err := cfg.ResolveHost("a")
	if err != nil {
		t.Fatalf("ResolveHost(a): %v", err)
	}
	if url != "http://a:11434" {
		t.Errorf("got %q, want http://a:11434", url)
	}
}

func TestResolveHostEmptyAliasPicksDefault(t *testing.T) {
	cfg := &Config{
		Hosts: map[string]Host{
			"a": {URL: "http://a:11434"},
			"b": {URL: "http://b:11434", Default: true},
		},
	}
	url, err := cfg.ResolveHost("")
	if err != nil {
		t.Fatalf("ResolveHost(\"\"): %v", err)
	}
	if url != "http://b:11434" {
		t.Errorf("empty alias should pick default-flagged b, got %q", url)
	}
}

func TestResolveHostUnknownErrors(t *testing.T) {
	cfg := &Config{Hosts: map[string]Host{"a": {URL: "http://a:11434"}}}
	if _, err := cfg.ResolveHost("ghost"); err == nil {
		t.Error("expected error on unknown alias")
	}
}

func TestPerHostModelOverride(t *testing.T) {
	cfg := &Config{
		Hosts: map[string]Host{
			"big": {
				URL:              "http://big:11434",
				Default:          true,
				DefaultTextModel: "llama3.1:70b",
			},
			"small": {
				URL: "http://small:11434",
				// no override → falls back to global
			},
		},
		DefaultTextModel: "llama3.1:8b",
	}

	if got := cfg.DefaultTextModelFor("big"); got != "llama3.1:70b" {
		t.Errorf("per-host override should win: got %q, want llama3.1:70b", got)
	}
	if got := cfg.DefaultTextModelFor("small"); got != "llama3.1:8b" {
		t.Errorf("no override should fall back to global: got %q", got)
	}
	// Empty alias resolves to default-flagged host (big), so its override wins.
	if got := cfg.DefaultTextModelFor(""); got != "llama3.1:70b" {
		t.Errorf("empty alias should resolve to default host's override: got %q", got)
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("OLLAMA_MCP_DEFAULT_TEXT_MODEL", "custom-text:1b")
	t.Setenv("OLLAMA_MCP_DEFAULT_VISION_MODEL", "custom-vision:2b")
	t.Setenv("OLLAMA_MCP_DEFAULT_EMBED_MODEL", "custom-embed:3b")

	cfg, err := Load("/nonexistent.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DefaultTextModel != "custom-text:1b" {
		t.Errorf("env should override default: got %q", cfg.DefaultTextModel)
	}
	if cfg.DefaultVisionModel != "custom-vision:2b" {
		t.Errorf("env should override vision default: got %q", cfg.DefaultVisionModel)
	}
	if cfg.DefaultEmbedModel != "custom-embed:3b" {
		t.Errorf("env should override embed default: got %q", cfg.DefaultEmbedModel)
	}
}
