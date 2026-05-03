package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Host struct {
	URL     string `yaml:"url"`
	Default bool   `yaml:"default,omitempty"`
	// Per-host default-model overrides. When set, these win over the
	// global default_*_model entries for tool calls targeting this host
	// (or for tool calls with no explicit host that resolve to this one
	// via the default flag). Useful when one host has a 70B model and
	// another only has 7B — each host can have a sensible default that
	// fits its hardware.
	DefaultTextModel   string `yaml:"default_text_model,omitempty"`
	DefaultVisionModel string `yaml:"default_vision_model,omitempty"`
	DefaultEmbedModel  string `yaml:"default_embed_model,omitempty"`
}

type Config struct {
	Hosts              map[string]Host `yaml:"hosts"`
	DefaultTextModel   string          `yaml:"default_text_model,omitempty"`
	DefaultVisionModel string          `yaml:"default_vision_model,omitempty"`
	DefaultEmbedModel  string          `yaml:"default_embed_model,omitempty"`
}

func defaults() *Config {
	return &Config{
		// No default hosts — added below if YAML provides none.
		DefaultTextModel:   "llama3.1:8b",
		DefaultVisionModel: "llama3.2-vision:11b",
		DefaultEmbedModel:  "mxbai-embed-large",
	}
}

func Load(path string) (*Config, error) {
	cfg := defaults()

	if path == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			path = filepath.Join(home, ".config", "ollama-mcp", "config.yaml")
		}
	}

	if path != "" {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parsing config %s: %w", path, err)
			}
		case os.IsNotExist(err):
			// File missing is fine — fall through to defaults. This is the
			// default-install path: no config means a single localhost entry.
		default:
			// File exists but can't be read (permissions, EIO). Surface so
			// the user knows their config wasn't applied — the silent
			// "fall back to defaults" was a footgun.
			return nil, fmt.Errorf("reading config %s: %w", path, err)
		}
	}

	// Fall back to a single localhost entry if the user supplied no hosts.
	if len(cfg.Hosts) == 0 {
		cfg.Hosts = map[string]Host{
			"local": {URL: "http://localhost:11434", Default: true},
		}
	}

	if env := os.Getenv("OLLAMA_MCP_DEFAULT_TEXT_MODEL"); env != "" {
		cfg.DefaultTextModel = env
	}
	if env := os.Getenv("OLLAMA_MCP_DEFAULT_VISION_MODEL"); env != "" {
		cfg.DefaultVisionModel = env
	}
	if env := os.Getenv("OLLAMA_MCP_DEFAULT_EMBED_MODEL"); env != "" {
		cfg.DefaultEmbedModel = env
	}

	// Default-host invariants. ResolveHost falls back to Go's non-
	// deterministic map iteration when no host is marked default, so:
	//
	//   - Multiple defaults: rejected (which one wins?)
	//   - Zero defaults with multiple hosts: rejected (different host
	//     wins on different runs depending on map iteration)
	//   - Zero defaults with a single host: fine — the only candidate
	//     is unambiguous
	//
	// Validating at load is much friendlier than tool calls landing on
	// surprising hosts depending on Go's runtime map seed.
	var defaults []string
	for alias, h := range cfg.Hosts {
		if h.Default {
			defaults = append(defaults, alias)
		}
	}
	if len(defaults) > 1 {
		return nil, fmt.Errorf("multiple hosts marked default=true (%v); only one default is allowed", defaults)
	}
	if len(defaults) == 0 && len(cfg.Hosts) > 1 {
		return nil, fmt.Errorf("no host is marked default=true and %d hosts are configured — pick one with `default: true` so tool calls without an explicit host land deterministically", len(cfg.Hosts))
	}

	// Validate every host URL is well-formed http(s). Same shape check the
	// ollama client does at construction; doing it here too means typos
	// surface at config-load with a clear "fix your YAML" message instead
	// of at first tool call.
	for alias, h := range cfg.Hosts {
		if err := validateHostURL(h.URL); err != nil {
			return nil, fmt.Errorf("host %q: %w", alias, err)
		}
	}

	return cfg, nil
}

// validateHostURL checks the URL is non-empty, parseable, and http(s)
// with a host. Mirrors ollama.validateBaseURL — kept here as well since
// catching it at config load is friendlier than at first tool call.
func validateHostURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("url %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("url %q must be http or https (got %q)", raw, u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("url %q is missing a host", raw)
	}
	return nil
}

// ResolveHost returns the URL for a named host. Empty alias picks the default.
func (c *Config) ResolveHost(alias string) (string, error) {
	if alias == "" {
		for _, h := range c.Hosts {
			if h.Default {
				return h.URL, nil
			}
		}
		// No explicit default — pick first
		for _, h := range c.Hosts {
			return h.URL, nil
		}
		return "", fmt.Errorf("no hosts configured")
	}
	h, ok := c.Hosts[alias]
	if !ok {
		return "", fmt.Errorf("unknown host alias: %s (configured: %v)", alias, c.HostAliases())
	}
	return h.URL, nil
}

func (c *Config) HostAliases() []string {
	out := make([]string, 0, len(c.Hosts))
	for k := range c.Hosts {
		out = append(out, k)
	}
	return out
}

// findHost resolves an alias to a Host. Empty alias picks the default-flagged
// host; if no host has default=true, the first one wins. Mirrors ResolveHost's
// fallback semantics so the per-host default-model overrides apply consistently.
func (c *Config) findHost(alias string) (Host, bool) {
	if alias != "" {
		h, ok := c.Hosts[alias]
		return h, ok
	}
	for _, h := range c.Hosts {
		if h.Default {
			return h, true
		}
	}
	for _, h := range c.Hosts {
		return h, true
	}
	return Host{}, false
}

// DefaultTextModelFor returns the per-host text-model default if the named
// host has one set, otherwise the global DefaultTextModel.
func (c *Config) DefaultTextModelFor(alias string) string {
	if h, ok := c.findHost(alias); ok && h.DefaultTextModel != "" {
		return h.DefaultTextModel
	}
	return c.DefaultTextModel
}

// DefaultVisionModelFor returns the per-host vision-model default if set,
// otherwise the global DefaultVisionModel.
func (c *Config) DefaultVisionModelFor(alias string) string {
	if h, ok := c.findHost(alias); ok && h.DefaultVisionModel != "" {
		return h.DefaultVisionModel
	}
	return c.DefaultVisionModel
}

// DefaultEmbedModelFor returns the per-host embed-model default if set,
// otherwise the global DefaultEmbedModel.
func (c *Config) DefaultEmbedModelFor(alias string) string {
	if h, ok := c.findHost(alias); ok && h.DefaultEmbedModel != "" {
		return h.DefaultEmbedModel
	}
	return c.DefaultEmbedModel
}
