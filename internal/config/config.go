package config

import (
	"fmt"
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
		if err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parsing config %s: %w", path, err)
			}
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

	// Validate default-host invariant: ResolveHost picks non-deterministically
	// (Go map iteration order) when multiple hosts are marked default=true,
	// so reject the config at load rather than letting tool calls land on
	// surprising hosts.
	var defaults []string
	for alias, h := range cfg.Hosts {
		if h.Default {
			defaults = append(defaults, alias)
		}
	}
	if len(defaults) > 1 {
		return nil, fmt.Errorf("multiple hosts marked default=true (%v); only one default is allowed", defaults)
	}

	return cfg, nil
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
