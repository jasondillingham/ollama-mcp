package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jasondillingham/ollama-mcp/internal/ollama"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerGenerate() {
	type Input struct {
		Host        string  `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model       string  `json:"model,omitempty" jsonschema:"Model to use — defaults to server's default_text_model config"`
		Prompt      string  `json:"prompt" jsonschema:"The prompt to send to the model (required)"`
		System      string  `json:"system,omitempty" jsonschema:"Optional system prompt to set persona/instructions"`
		Temperature float64 `json:"temperature,omitempty" jsonschema:"Sampling temperature, 0.0-2.0. Default model-dependent (typically 0.8)."`
		MaxTokens   int     `json:"max_tokens,omitempty" jsonschema:"Maximum tokens to generate. Default model-dependent."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "generate",
			Description: "Run a one-shot text completion against an Ollama model. Use this for quick prompts when you don't need a multi-turn conversation. " +
				"Returns the model's response as text. Blocks until complete (no streaming).",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Prompt == "" {
				return errResult("prompt is required"), nil, nil
			}
			model := in.Model
			if model == "" {
				model = s.config.DefaultTextModelFor(in.Host)
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}

			opts := map[string]interface{}{}
			if in.Temperature > 0 {
				opts["temperature"] = in.Temperature
			}
			if in.MaxTokens > 0 {
				opts["num_predict"] = in.MaxTokens
			}

			gr := &ollama.GenerateRequest{
				Model:  model,
				Prompt: in.Prompt,
				System: in.System,
			}
			if len(opts) > 0 {
				gr.Options = opts
			}

			if err := s.modelCache.hasModel(ctx, url, model); err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			resp, err := c.Generate(ctx, gr)
			if err != nil {
				if hint, ok := modelNotFoundHint(err, model); ok {
					return errResult(hint), nil, nil
				}
				return errResult(fmt.Sprintf("ollama generate failed: %v", err)), nil, nil
			}
			if resp.Response == "" {
				return errResult(emptyResponseHint(resp, in.MaxTokens, "max_tokens")), nil, nil
			}
			return textResult(resp.Response), nil, nil
		},
	)
}

func (s *Server) registerChat() {
	type Message struct {
		Role    string `json:"role" jsonschema:"Role of the speaker — 'system', 'user', or 'assistant' (required)"`
		Content string `json:"content" jsonschema:"Message content (required)"`
	}
	type Input struct {
		Host        string    `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model       string    `json:"model,omitempty" jsonschema:"Model to use — defaults to server's default_text_model config"`
		Messages    []Message `json:"messages" jsonschema:"Ordered conversation history. Caller manages state across turns. Last message is typically role=user. (required, non-empty)"`
		Temperature float64   `json:"temperature,omitempty" jsonschema:"Sampling temperature, 0.0-2.0. Default model-dependent (typically 0.8)."`
		MaxTokens   int       `json:"max_tokens,omitempty" jsonschema:"Maximum tokens to generate in the assistant reply. Default model-dependent."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "chat",
			Description: "Multi-turn chat against an Ollama model. Pass an array of role/content messages; " +
				"returns the assistant's next reply. Caller manages history (server is stateless). " +
				"Use this instead of `generate` when you have prior conversation turns or need explicit role separation.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if len(in.Messages) == 0 {
				return errResult("messages is required and must be non-empty"), nil, nil
			}
			model := in.Model
			if model == "" {
				model = s.config.DefaultTextModelFor(in.Host)
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			if err := s.modelCache.hasModel(ctx, url, model); err != nil {
				return errResult(err.Error()), nil, nil
			}

			msgs := make([]ollama.ChatMessage, 0, len(in.Messages))
			for i, m := range in.Messages {
				if m.Role != "system" && m.Role != "user" && m.Role != "assistant" {
					return errResult(fmt.Sprintf("messages[%d].role must be 'system', 'user', or 'assistant' (got %q)", i, m.Role)), nil, nil
				}
				if m.Content == "" {
					return errResult(fmt.Sprintf("messages[%d].content is empty", i)), nil, nil
				}
				msgs = append(msgs, ollama.ChatMessage{Role: m.Role, Content: m.Content})
			}

			opts := map[string]interface{}{}
			if in.Temperature > 0 {
				opts["temperature"] = in.Temperature
			}
			if in.MaxTokens > 0 {
				opts["num_predict"] = in.MaxTokens
			}

			creq := &ollama.ChatRequest{Model: model, Messages: msgs}
			if len(opts) > 0 {
				creq.Options = opts
			}

			c := ollama.MustNewClient(url)
			resp, err := c.Chat(ctx, creq)
			if err != nil {
				if hint, ok := modelNotFoundHint(err, model); ok {
					return errResult(hint), nil, nil
				}
				return errResult(fmt.Sprintf("ollama chat failed: %v", err)), nil, nil
			}
			if resp.Message.Content == "" {
				// Reuse the same hint shape as generate — a thinking model that
				// burnt its budget on reasoning gives the same symptom here.
				stub := &ollama.GenerateResponse{
					Model:      resp.Model,
					DoneReason: resp.DoneReason,
					EvalCount:  resp.EvalCount,
				}
				return errResult(emptyResponseHint(stub, in.MaxTokens, "max_tokens")), nil, nil
			}
			return textResult(resp.Message.Content), nil, nil
		},
	)
}

func (s *Server) registerVision() {
	type Input struct {
		Host        string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model       string `json:"model,omitempty" jsonschema:"Vision-capable model to use — defaults to server's default_vision_model config"`
		Prompt      string `json:"prompt" jsonschema:"Question or instruction about the image (required)"`
		ImagePath   string `json:"image_path,omitempty" jsonschema:"Absolute path to image file on the server's filesystem"`
		ImageBase64 string `json:"image_base64,omitempty" jsonschema:"Pre-encoded base64 image data (use this OR image_path, not both)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "vision",
			Description: "Run multimodal generation: pass an image and a prompt, get back a text response. Requires a vision-capable model " +
				"(e.g. gemma4:26b, llama3.2-vision, qwen2.5-vl). Provide either image_path (server reads + encodes) or image_base64.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Prompt == "" {
				return errResult("prompt is required"), nil, nil
			}
			if in.ImagePath == "" && in.ImageBase64 == "" {
				return errResult("either image_path or image_base64 is required"), nil, nil
			}
			if in.ImagePath != "" && in.ImageBase64 != "" {
				return errResult("specify either image_path or image_base64, not both — picking silently would mask which input the model actually sees"), nil, nil
			}
			model := in.Model
			if model == "" {
				model = s.config.DefaultVisionModelFor(in.Host)
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}

			// Check vision-capability BEFORE reading the file. If the model
			// isn't multimodal, there's no point reading + base64-encoding
			// up to 20 MB only to throw it away.
			isVision, err := s.modelCache.isVisionModel(ctx, url, model)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			if !isVision {
				return errResult(fmt.Sprintf("model %q is not vision-capable on %s. Vision-capable models advertise the 'clip' or 'mllama' family — try llava, llama3.2-vision, minicpm-v, moondream, or gemma4 (which includes vision). Pass `model=<vision-model>`, or check `list_models` for what's installed.",
					model, url)), nil, nil
			}

			imgB64 := in.ImageBase64
			if imgB64 == "" {
				info, err := os.Stat(in.ImagePath)
				if err != nil {
					return errResult(fmt.Sprintf("stat image: %v", err)), nil, nil
				}
				if info.Size() > maxVisionImageBytes {
					return errResult(fmt.Sprintf("image too large: %d bytes (max %d). Resize or downsample before passing.",
						info.Size(), maxVisionImageBytes)), nil, nil
				}
				data, err := os.ReadFile(in.ImagePath)
				if err != nil {
					return errResult(fmt.Sprintf("read image: %v", err)), nil, nil
				}
				// Magic-byte check BEFORE base64-encoding + shipping to the
				// Ollama host. Without this the tool would happily read any
				// file the MCP process can access (/etc/passwd, ~/.ssh/id_rsa,
				// /proc/self/environ) and ship it to a potentially-remote
				// Ollama instance — it'd land in Ollama's request logs even
				// though the model couldn't make sense of it as an image.
				if format, ok := detectImageFormat(data); !ok {
					return errResult(fmt.Sprintf("file at %q is not a recognized image format (PNG/JPEG/WebP/GIF). Refusing to send arbitrary file contents to the Ollama host.",
						in.ImagePath)), nil, nil
				} else {
					_ = format // detectImageFormat returns the format name for future use (e.g. logging)
				}
				imgB64 = base64.StdEncoding.EncodeToString(data)
			}
			imgB64 = strings.TrimSpace(imgB64)
			c := ollama.MustNewClient(url)
			resp, err := c.Generate(ctx, &ollama.GenerateRequest{
				Model:  model,
				Prompt: in.Prompt,
				Images: []string{imgB64},
			})
			if err != nil {
				if hint, ok := modelNotFoundHint(err, model); ok {
					return errResult(hint), nil, nil
				}
				return errResult(fmt.Sprintf("ollama vision failed: %v", err)), nil, nil
			}
			if resp.Response == "" {
				return errResult(emptyResponseHint(resp, 0, "")), nil, nil
			}
			return textResult(resp.Response), nil, nil
		},
	)
}

// maxVisionImageBytes caps the size of an image read from disk by `vision`.
// Without this, a malicious or accidental large path would balloon the MCP
// process's memory by ~1.33x the file size (base64 overhead). 20MB covers
// realistic UI screenshots and photos with comfortable headroom.
const maxVisionImageBytes = 20 * 1024 * 1024

// detectImageFormat returns the format name and true if `data` begins with
// a known image magic-byte signature. Returns ("", false) otherwise.
//
// Why the magic-byte gate exists: vision tool input is a filesystem path,
// and without a content-type check the tool would happily read any file
// the MCP process can access — SSH keys, /etc/shadow, browser profiles —
// and base64-encode it as "image data" to ship to whatever Ollama host is
// configured. The model would discard the bytes as un-decodable, but the
// file content still lands in the Ollama host's request path (logs, on-
// disk request cache, downstream proxies). Restricting to real image
// formats closes the exfiltration shape entirely.
//
// Formats covered: PNG, JPEG, WebP, GIF. These are the formats Ollama
// vision models actually accept; rare formats (BMP, TIFF) are rejected on
// purpose since the upstream model would also reject them.
func detectImageFormat(data []byte) (string, bool) {
	if len(data) < 12 {
		return "", false
	}
	// PNG: 89 50 4E 47 0D 0A 1A 0A
	if len(data) >= 8 && data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47 &&
		data[4] == 0x0D && data[5] == 0x0A && data[6] == 0x1A && data[7] == 0x0A {
		return "png", true
	}
	// JPEG: FF D8 FF
	if data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "jpeg", true
	}
	// GIF: "GIF87a" or "GIF89a"
	if data[0] == 'G' && data[1] == 'I' && data[2] == 'F' && data[3] == '8' &&
		(data[4] == '7' || data[4] == '9') && data[5] == 'a' {
		return "gif", true
	}
	// WebP: "RIFF" .... "WEBP"
	if data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F' &&
		data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P' {
		return "webp", true
	}
	return "", false
}

// modelNotFoundHint detects Ollama's "model not found" 404 and returns an
// actionable error pointing at pull_model. Returns ("", false) if the error
// doesn't match.
func modelNotFoundHint(err error, model string) (string, bool) {
	msg := err.Error()
	if strings.Contains(msg, "404") && strings.Contains(msg, "not found") {
		return fmt.Sprintf("model %q not found on the host. Run `pull_model model=%s` to install it, or pass a different `model` arg. (Original: %v)",
			model, model, err), true
	}
	return "", false
}

// emptyResponseHint formats an actionable error when Ollama returns an empty
// response. Most common cause: the model is a "thinking" model (gemma4:26b,
// some qwen variants) that consumes num_predict tokens on internal reasoning
// before producing visible output. When the user-set cap is hit mid-thought,
// `response` comes back empty with done_reason="length".
func emptyResponseHint(resp *ollama.GenerateResponse, cap int, capField string) string {
	base := fmt.Sprintf("ollama returned an empty response (model=%s, done_reason=%q, eval_count=%d)",
		resp.Model, resp.DoneReason, resp.EvalCount)
	if resp.DoneReason == "length" {
		if cap > 0 && capField != "" {
			return base + fmt.Sprintf(". The model exhausted its %d-token budget before producing visible output — likely a thinking/reasoning model. Try omitting %s, or raise it well above the model's typical reasoning length (e.g. 2000+).",
				cap, capField)
		}
		return base + ". The model hit its token budget before producing visible output — try a longer max-tokens value, or omit the cap to use the model default."
	}
	return base + ". The model returned no text — try a different prompt, model, or check the Ollama server logs."
}

func (s *Server) registerBenchmark() {
	type Input struct {
		Host      string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model     string `json:"model,omitempty" jsonschema:"Model to benchmark — defaults to server's default_text_model. Pass several models in successive calls to compare them on identical hardware."`
		Prompt    string `json:"prompt,omitempty" jsonschema:"Optional benchmark prompt. Defaults to a standard 'write a Fibonacci function' prompt that produces a stable ~150 tokens. Pass your own prompt to benchmark with realistic workloads (e.g. your actual production prompt)."`
		MaxTokens int    `json:"max_tokens,omitempty" jsonschema:"Token cap for the benchmark response. Default 200 — enough to get a stable tokens/sec reading without making each run too long."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "benchmark",
			Description: "Benchmark inference speed for a model on a host. Runs a single generate call and returns timing breakdown — total duration, prompt-eval duration, response-eval duration — plus tokens/sec for both prompt eval and response generation. Useful for comparing model speed across hosts (same model on a CPU vs GPU box) or hardware configurations (24GB GPU vs 12GB).",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			model := in.Model
			if model == "" {
				model = s.config.DefaultTextModelFor(in.Host)
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			if err := s.modelCache.hasModel(ctx, url, model); err != nil {
				return errResult(err.Error()), nil, nil
			}

			prompt := in.Prompt
			if strings.TrimSpace(prompt) == "" {
				prompt = "Write a Python function that computes the nth Fibonacci number iteratively. Include a brief docstring."
			}
			maxTokens := in.MaxTokens
			if maxTokens == 0 {
				maxTokens = 200
			}

			gr := &ollama.GenerateRequest{
				Model:   model,
				Prompt:  prompt,
				Options: map[string]interface{}{"num_predict": maxTokens},
			}

			c := ollama.MustNewClient(url)
			resp, err := c.Generate(ctx, gr)
			if err != nil {
				if hint, ok := modelNotFoundHint(err, model); ok {
					return errResult(hint), nil, nil
				}
				return errResult(fmt.Sprintf("ollama benchmark failed: %v", err)), nil, nil
			}

			// Convert nanosecond durations to milliseconds for human reading.
			totalMS := float64(resp.TotalDuration) / 1e6
			promptEvalMS := float64(resp.PromptEvalDuration) / 1e6
			evalMS := float64(resp.EvalDuration) / 1e6

			// Tokens per second. Guard against zero durations on tiny runs.
			var promptTPS, respTPS float64
			if resp.PromptEvalDuration > 0 {
				promptTPS = float64(resp.PromptEvalCount) / (float64(resp.PromptEvalDuration) / 1e9)
			}
			if resp.EvalDuration > 0 {
				respTPS = float64(resp.EvalCount) / (float64(resp.EvalDuration) / 1e9)
			}

			preview := resp.Response
			if len(preview) > 400 {
				preview = preview[:400] + "…"
			}

			out := map[string]any{
				"host":                     url,
				"model":                    model,
				"prompt_chars":             len(prompt),
				"prompt_tokens":            resp.PromptEvalCount,
				"response_tokens":          resp.EvalCount,
				"max_tokens_cap":           maxTokens,
				"total_duration_ms":        totalMS,
				"prompt_eval_duration_ms":  promptEvalMS,
				"response_eval_duration_ms": evalMS,
				"prompt_tokens_per_second":  promptTPS,
				"response_tokens_per_second": respTPS,
				"response_preview":         preview,
			}
			data, _ := json.MarshalIndent(out, "", "  ")
			return textResult(string(data)), nil, nil
		},
	)
}

func (s *Server) registerCompareModels() {
	type Input struct {
		Host      string   `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Models    []string `json:"models" jsonschema:"List of model names to compare. 2-4 models is the sweet spot — too many and the response gets unwieldy. (required)"`
		Prompt    string   `json:"prompt" jsonschema:"The prompt to send to each model (required)"`
		MaxTokens int      `json:"max_tokens,omitempty" jsonschema:"Token cap per model. Default 400 — keeps each response readable while staying meaningful."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "compare_models",
			Description: "Run the same prompt against multiple models on the same host and return their responses " +
				"side-by-side. Useful for picking a model — see how llama3.1:8b vs gemma4:26b vs qwen2.5:14b answer " +
				"the same question. Each model is pre-checked against the availability cache; missing models surface " +
				"a pull_model hint without aborting the rest of the comparison. Models run sequentially since a " +
				"single GPU host can only have one loaded at a time.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if strings.TrimSpace(in.Prompt) == "" {
				return errResult("prompt is required and cannot be blank"), nil, nil
			}
			if len(in.Models) == 0 {
				return errResult("models is required and must list at least one model"), nil, nil
			}
			if len(in.Models) > 4 {
				return errResult(fmt.Sprintf("compare_models is capped at 4 models (got %d) to keep total runtime reasonable on a single GPU host", len(in.Models))), nil, nil
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			maxTokens := in.MaxTokens
			if maxTokens == 0 {
				maxTokens = 400
			}

			c := ollama.MustNewClient(url)
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("# Model Comparison on %s\n\n", url))
			sb.WriteString(fmt.Sprintf("**Prompt**: %s\n\n", in.Prompt))

			for _, model := range in.Models {
				sb.WriteString(fmt.Sprintf("---\n\n## %s\n\n", model))
				if err := s.modelCache.hasModel(ctx, url, model); err != nil {
					sb.WriteString(fmt.Sprintf("(skipped — %s)\n\n", err.Error()))
					continue
				}
				gr := &ollama.GenerateRequest{
					Model:   model,
					Prompt:  in.Prompt,
					Options: map[string]interface{}{"num_predict": maxTokens},
				}
				resp, err := c.Generate(ctx, gr)
				if err != nil {
					sb.WriteString(fmt.Sprintf("(error — %v)\n\n", err))
					continue
				}
				if resp.Response == "" {
					sb.WriteString(fmt.Sprintf("(empty response — %s)\n\n", emptyResponseHint(resp, maxTokens, "max_tokens")))
					continue
				}
				sb.WriteString(resp.Response)
				if !strings.HasSuffix(resp.Response, "\n") {
					sb.WriteString("\n")
				}
				sb.WriteString(fmt.Sprintf("\n_(%d tokens, %.1fs)_\n\n", resp.EvalCount, float64(resp.EvalDuration)/1e9))
			}

			return textResult(sb.String()), nil, nil
		},
	)
}

func (s *Server) registerEmbed() {
	type Input struct {
		Host  string `json:"host,omitempty" jsonschema:"Configured host alias (defaults to default host)"`
		Model string `json:"model,omitempty" jsonschema:"Embedding model — defaults to server's default_embed_model config"`
		Text  string `json:"text" jsonschema:"Text to embed (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "embed",
			Description: "Generate a vector embedding for a piece of text. Returns the dimension and the float vector. Useful for building local RAG systems.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Text == "" {
				return errResult("text is required"), nil, nil
			}
			model := in.Model
			if model == "" {
				model = s.config.DefaultEmbedModelFor(in.Host)
			}
			url, err := s.config.ResolveHost(in.Host)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			if err := s.modelCache.hasModel(ctx, url, model); err != nil {
				return errResult(err.Error()), nil, nil
			}
			c := ollama.MustNewClient(url)
			vec, err := c.Embeddings(ctx, model, in.Text)
			if err != nil {
				if hint, ok := modelNotFoundHint(err, model); ok {
					return errResult(hint), nil, nil
				}
				return errResult(fmt.Sprintf("ollama embed failed: %v", err)), nil, nil
			}
			// Return the full embedding as JSON so callers can actually use
			// it (e.g. feed into a vector store). The preview field is a
			// human-readable sample for log inspection; the embedding field
			// is the real payload.
			previewLen := 8
			if previewLen > len(vec) {
				previewLen = len(vec)
			}
			parts := make([]string, previewLen)
			for i := 0; i < previewLen; i++ {
				parts[i] = fmt.Sprintf("%+.4f", vec[i])
			}
			preview := "[" + strings.Join(parts, ", ") + "]"

			out := map[string]any{
				"model":     model,
				"host":      url,
				"dimension": len(vec),
				"preview":   preview,
				"embedding": vec,
			}
			data, _ := json.MarshalIndent(out, "", "  ")
			return textResult(string(data)), nil, nil
		},
	)
}
