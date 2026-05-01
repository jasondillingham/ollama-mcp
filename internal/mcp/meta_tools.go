package mcp

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerHosts() {
	type Input struct{}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "hosts",
			Description: "List configured Ollama hosts. Use this when you need to know what host aliases are available before calling other tools.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			type entry struct {
				Alias   string `json:"alias"`
				URL     string `json:"url"`
				Default bool   `json:"default"`
			}
			out := struct {
				Hosts              []entry `json:"hosts"`
				DefaultTextModel   string  `json:"default_text_model"`
				DefaultVisionModel string  `json:"default_vision_model"`
				DefaultEmbedModel  string  `json:"default_embed_model"`
			}{
				DefaultTextModel:   s.config.DefaultTextModel,
				DefaultVisionModel: s.config.DefaultVisionModel,
				DefaultEmbedModel:  s.config.DefaultEmbedModel,
			}
			for alias, h := range s.config.Hosts {
				out.Hosts = append(out.Hosts, entry{Alias: alias, URL: h.URL, Default: h.Default})
			}
			data, _ := json.MarshalIndent(out, "", "  ")
			return textResult(string(data)), nil, nil
		},
	)
}
