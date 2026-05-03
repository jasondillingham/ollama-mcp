package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jasondillingham/ollama-mcp/internal/ollama"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerListModels() {
	type Input struct {
		Host string `json:"host,omitempty" jsonschema:"Configured host alias to query (defaults to the host marked default in config)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "list_models",
			Description: "List models installed on an Ollama host. Returns name, size, family, and quantization for each. Cheap call.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			models, err := c.ListModels(ctx)
			if err != nil {
				return errResult(fmt.Sprintf("ollama list_models failed: %v", err)), nil, nil
			}
			data, _ := json.MarshalIndent(map[string]any{
				"host":   url,
				"count":  len(models),
				"models": models,
			}, "", "  ")
			return textResult(string(data)), nil, nil
		},
	)
}

func (s *Server) registerRunningModels() {
	type Input struct {
		Host string `json:"host,omitempty" jsonschema:"Configured host alias to query (defaults to the host marked default in config)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "running_models",
			Description: "List models currently loaded in VRAM on an Ollama host. Returns each model's size_vram, context_length, expires_at — plus a vram_total_gb sum across all loaded models, and a friendly note when nothing's loaded.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			models, err := c.RunningModels(ctx)
			if err != nil {
				return errResult(fmt.Sprintf("ollama running_models failed: %v", err)), nil, nil
			}

			var totalVRAM int64
			for _, m := range models {
				totalVRAM += m.SizeVRAM
			}
			out := map[string]any{
				"host":          url,
				"count":         len(models),
				"models":        models,
				"vram_total_gb": float64(totalVRAM) / (1024 * 1024 * 1024),
			}
			if len(models) == 0 {
				out["note"] = "No models in VRAM. Call generate, chat, vision, or swap to load one. " +
					"Models stay resident under Ollama's default keep_alive (5m) after their last call."
			}
			data, _ := json.MarshalIndent(out, "", "  ")
			return textResult(string(data)), nil, nil
		},
	)
}

func (s *Server) registerModelInfo() {
	type Input struct {
		Host           string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model          string `json:"model" jsonschema:"Model name — e.g. gemma4:26b (required)"`
		IncludeLicense bool   `json:"include_license,omitempty" jsonschema:"Include the full license text. Default false — Ollama duplicates the license into both license and modelfile fields, often adding 20KB+ of noise."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "model_info",
			Description: "Show detailed metadata for a model on an Ollama host: parameters, template, system prompt, quantization, family. License text is omitted by default (set include_license=true to include).",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Model == "" {
				return errResult("model is required"), nil, nil
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			info, err := c.ShowModel(ctx, in.Model)
			if err != nil {
				if hint, ok := modelNotFoundHint(err, in.Model); ok {
					return errResult(hint), nil, nil
				}
				return errResult(fmt.Sprintf("ollama model_info failed: %v", err)), nil, nil
			}
			if !in.IncludeLicense {
				info.License = ""
				info.Modelfile = stripLicenseFromModelfile(info.Modelfile)
			}
			data, _ := json.MarshalIndent(info, "", "  ")
			return textResult(string(data)), nil, nil
		},
	)
}

// stripLicenseFromModelfile replaces a multi-line `LICENSE """..."""` block in
// an Ollama Modelfile with a one-line placeholder. Ollama duplicates the full
// license text inside the Modelfile string, which can be 20KB+ of noise on
// every model_info call.
func stripLicenseFromModelfile(mf string) string {
	const tag = `LICENSE """`
	start := strings.Index(mf, tag)
	if start < 0 {
		return mf
	}
	rest := mf[start+len(tag):]
	end := strings.Index(rest, `"""`)
	if end < 0 {
		return mf
	}
	after := mf[start+len(tag)+end+len(`"""`):]
	return mf[:start] + `LICENSE "[truncated — pass include_license=true for full text]"` + after
}

func (s *Server) registerModelDiskUsage() {
	type Input struct {
		Host string `json:"host,omitempty" jsonschema:"Configured host alias to query (defaults to the host marked default in config)"`
	}
	type familyEntry struct {
		Family   string  `json:"family"`
		Count    int     `json:"count"`
		BytesGB  float64 `json:"bytes_gb"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "model_disk_usage",
			Description: "Total bytes occupied by all installed models on a host, plus a per-family breakdown. " +
				"Useful for answering 'how much disk are my models using?' or 'do I have room to pull a 70B?' " +
				"Cheaper than running list_models and summing manually.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			models, err := c.ListModels(ctx)
			if err != nil {
				return errResult(fmt.Sprintf("ollama list_models failed: %v", err)), nil, nil
			}

			var totalBytes int64
			byFamily := map[string]*familyEntry{}
			for _, m := range models {
				totalBytes += m.Size
				fam := m.Details.Family
				if fam == "" {
					fam = "(unknown)"
				}
				if entry, ok := byFamily[fam]; ok {
					entry.Count++
					entry.BytesGB += float64(m.Size) / (1024 * 1024 * 1024)
				} else {
					byFamily[fam] = &familyEntry{
						Family:  fam,
						Count:   1,
						BytesGB: float64(m.Size) / (1024 * 1024 * 1024),
					}
				}
			}

			families := make([]familyEntry, 0, len(byFamily))
			for _, e := range byFamily {
				families = append(families, *e)
			}

			out := map[string]any{
				"host":              url,
				"model_count":       len(models),
				"total_bytes":       totalBytes,
				"total_gb":          float64(totalBytes) / (1024 * 1024 * 1024),
				"families":          families,
			}
			data, _ := json.MarshalIndent(out, "", "  ")
			return textResult(string(data)), nil, nil
		},
	)
}

func (s *Server) registerPullModel() {
	type Input struct {
		Host  string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model string `json:"model" jsonschema:"Model name to pull — e.g. llama3.1:8b (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "pull_model",
			Description: "Download a model onto an Ollama host. WARNING: long-running — large models can take 5-15 minutes. " +
				"This call blocks until the pull completes; some MCP clients may have request timeouts.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Model == "" {
				return errResult("model is required"), nil, nil
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			status, err := c.PullModel(ctx, in.Model)
			if err != nil {
				return errResult(fmt.Sprintf("ollama pull failed: %v", err)), nil, nil
			}
			s.modelCache.invalidate(url)
			return textResult(fmt.Sprintf("pulled %s on %s — status: %s", in.Model, url, status)), nil, nil
		},
	)
}

func (s *Server) registerUnloadModel() {
	type Input struct {
		Host  string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model string `json:"model" jsonschema:"Model name to evict from VRAM — e.g. gemma4:26b (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "unload_model",
			Description: "Evict a model from VRAM without deleting it from disk. Useful when you need to swap models on a single-GPU host. " +
				"Reports whether the model was actually loaded — calling unload on a cold model returns a 'was not loaded' message rather than false success. " +
				"Implementation: calls /api/generate with keep_alive=0.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Model == "" {
				return errResult("model is required"), nil, nil
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)

			// Check whether the model is actually in VRAM before evicting.
			// The keep_alive=0 trick succeeds even if the model wasn't loaded,
			// which used to give us a misleading "unloaded X" message. Now we
			// look first and report the truth.
			wasLoaded := false
			if running, err := c.RunningModels(ctx); err == nil {
				for _, m := range running {
					if m.Name == in.Model {
						wasLoaded = true
						break
					}
				}
			}

			if err := c.UnloadModel(ctx, in.Model); err != nil {
				return errResult(fmt.Sprintf("ollama unload failed: %v", err)), nil, nil
			}

			if wasLoaded {
				return textResult(fmt.Sprintf("unloaded %s from %s", in.Model, url)), nil, nil
			}
			return textResult(fmt.Sprintf("model %s was not loaded on %s — nothing to evict", in.Model, url)), nil, nil
		},
	)
}

func (s *Server) registerSwapModel() {
	type Input struct {
		Host string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		From string `json:"from" jsonschema:"Model to evict from VRAM (required)"`
		To   string `json:"to" jsonschema:"Model to load into VRAM in its place (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "swap",
			Description: "Convenience tool for single-GPU hosts: evict the `from` model from VRAM and warm-load the `to` model in one round-trip. " +
				"Equivalent to calling unload_model followed by a tiny generate, but as a single tool call so Claude doesn't have to remember the sequence. " +
				"Pre-checks that `to` is installed; surfaces a pull_model hint if not.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.From == "" {
				return errResult("from is required"), nil, nil
			}
			if in.To == "" {
				return errResult("to is required"), nil, nil
			}
			if in.From == in.To {
				return errResult("from and to are the same model — nothing to swap"), nil, nil
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			if err := s.modelCache.hasModel(ctx, url, in.To); err != nil {
				return errResult(err.Error()), nil, nil
			}

			c := ollama.MustNewClient(url)
			// Eviction failures are non-fatal: the from model may already be
			// cold, in which case there's nothing to evict and we still want
			// to load the new one.
			unloadErr := c.UnloadModel(ctx, in.From)

			// Warm-load: a 1-token generate is the lightest way to make Ollama
			// load the model into VRAM and keep it resident under the default
			// keep_alive. The actual response body is irrelevant.
			warmReq := &ollama.GenerateRequest{
				Model:   in.To,
				Prompt:  " ",
				Options: map[string]interface{}{"num_predict": 1},
			}
			if _, err := c.Generate(ctx, warmReq); err != nil {
				if hint, ok := modelNotFoundHint(err, in.To); ok {
					return errResult(hint), nil, nil
				}
				return errResult(fmt.Sprintf("warm-load of %s failed: %v", in.To, err)), nil, nil
			}

			msg := fmt.Sprintf("swapped %s → %s on %s", in.From, in.To, url)
			if unloadErr != nil {
				msg += fmt.Sprintf(" (note: %s was not loaded; warm-loaded %s anyway)", in.From, in.To)
			}
			return textResult(msg), nil, nil
		},
	)
}

func (s *Server) registerCopyModel() {
	type Input struct {
		Host        string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Source      string `json:"source" jsonschema:"Existing model to copy from — e.g. gemma4:26b (required)"`
		Destination string `json:"destination" jsonschema:"New model name to create — e.g. gemma4:26b-architect (required). Note: silently overwrites if it already exists."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "copy_model",
			Description: "Duplicate a model under a new name on the same host. Useful for spinning up prompt-tuned variants — copy the base model, then alter the copy's Modelfile (system prompt, parameters) without touching the original. " +
				"Ollama silently overwrites if the destination already exists; check list_models first if you don't want to clobber anything.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Source == "" {
				return errResult("source is required"), nil, nil
			}
			if in.Destination == "" {
				return errResult("destination is required"), nil, nil
			}
			if in.Source == in.Destination {
				return errResult("source and destination are the same — nothing to copy"), nil, nil
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			if err := s.modelCache.hasModel(ctx, url, in.Source); err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			if err := c.CopyModel(ctx, in.Source, in.Destination); err != nil {
				return errResult(fmt.Sprintf("ollama copy failed: %v", err)), nil, nil
			}
			s.modelCache.invalidate(url)
			return textResult(fmt.Sprintf("copied %s → %s on %s", in.Source, in.Destination, url)), nil, nil
		},
	)
}

func (s *Server) registerDeleteModel() {
	type Input struct {
		Host    string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model   string `json:"model" jsonschema:"Model name to permanently delete — e.g. llama2:7b (required)"`
		Confirm bool   `json:"confirm" jsonschema:"Must be true. Required because this is destructive."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "delete_model",
			Description: "Permanently delete a model from disk on an Ollama host. DESTRUCTIVE — frees disk space but you'll need to re-pull the model to use it again. Requires confirm=true to execute.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Model == "" {
				return errResult("model is required"), nil, nil
			}
			if !in.Confirm {
				return errResult("delete_model requires confirm=true — this is destructive"), nil, nil
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			if err := c.DeleteModel(ctx, in.Model); err != nil {
				return errResult(fmt.Sprintf("ollama delete failed: %v", err)), nil, nil
			}
			s.modelCache.invalidate(url)
			return textResult(fmt.Sprintf("deleted %s from %s", in.Model, url)), nil, nil
		},
	)
}
