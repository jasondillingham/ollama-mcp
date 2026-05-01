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
