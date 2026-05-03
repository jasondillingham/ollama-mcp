package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxResponseBytes caps every Ollama response body. /api/embeddings can
// return a few KB to ~80 KB depending on the model; /api/generate is
// bounded by num_predict but uncapped runs can spit out megabytes.
// 50 MB is well past anything legitimate and stops a misconfigured /
// compromised endpoint from OOM'ing the MCP process.
const maxResponseBytes = 50 << 20

// errBodyMax caps how much of the upstream body we splice into error
// messages. A 50 MB unparseable body should produce a short useful
// diagnostic, not flood the audit log + MCP transcript.
const errBodyMax = 512

// defaultRequestTimeout applies when the caller's ctx has no deadline.
// 60s comfortably covers list/show/embed; inference calls (generate, chat,
// vision) usually finish faster, but 60s keeps things responsive when the
// model is queuing behind another request. Pull is the exception — see
// pullRequestTimeout.
const defaultRequestTimeout = 60 * time.Second

// pullRequestTimeout applies to PullModel when the caller's ctx has no
// deadline. Big models (70B Q4 ~= 40 GB) need this much room.
const pullRequestTimeout = 30 * time.Minute

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// NewClient validates baseURL is http(s) and constructs a Client with
// sane defaults. Returns an error if the URL is malformed or non-http.
func NewClient(baseURL string) (*Client, error) {
	if err := validateBaseURL(baseURL); err != nil {
		return nil, err
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP:    newHTTPClient(),
	}, nil
}

// MustNewClient is the panic-on-bad-URL flavor used when the URL has
// already been validated upstream (e.g. came from config.ResolveHost).
// Tests use NewClient with httptest URLs; tool handlers use this since
// the URL was vetted at config-load time.
func MustNewClient(baseURL string) *Client {
	c, err := NewClient(baseURL)
	if err != nil {
		// This should never fire because every caller in this codebase
		// either tests baseURL or got it from config which validates.
		panic(fmt.Sprintf("ollama.MustNewClient: %v", err))
	}
	return c
}

// validateBaseURL rejects empty, unparseable, and non-http(s) URLs at
// construction. Defense-in-depth — config validation rejects bad URLs at
// load, but tool handlers also pass user-supplied alias-resolution
// results, and a typo'd config entry shouldn't reach the http layer.
func validateBaseURL(baseURL string) error {
	if baseURL == "" {
		return fmt.Errorf("ollama base URL is empty")
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return fmt.Errorf("ollama base URL %q: %w", baseURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("ollama base URL %q must be http or https (got %q)", baseURL, u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("ollama base URL %q is missing a host", baseURL)
	}
	return nil
}

// newHTTPClient builds the Client used for every Ollama call. No
// client-level Timeout — that field applies to dial+write+read combined
// and would force every operation into the same budget. We use ctx
// deadlines instead, applied per-request via ensureDeadline().
//
// CheckRedirect refuses to follow redirects: Ollama's API doesn't
// redirect, but the URL is user-supplied (config.yaml). A redirect from
// a typo'd or compromised endpoint could push us at internal services
// (SSRF) or a different Ollama instance with surprising models.
func newHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ensureDeadline applies fallback when the caller's ctx has no deadline.
// fallback should match the longest legitimate runtime for the operation
// (60s for most calls, 30 min for pull).
func ensureDeadline(ctx context.Context, fallback time.Duration) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, fallback)
}

// readCapped is io.ReadAll with a hard byte limit. Reads one byte past
// the cap so we can detect overflow versus an exact-fit response.
func readCapped(r io.Reader) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeded %d-byte cap", maxResponseBytes)
	}
	return buf, nil
}

// truncForError truncates body to errBodyMax with a sentinel for use in
// error messages. Keeps a 50 MB unparseable body from rendering as a
// 50 MB error string in audit logs / MCP transcripts.
func truncForError(b []byte) string {
	if len(b) <= errBodyMax {
		return string(b)
	}
	return string(b[:errBodyMax]) + "...[truncated]"
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	ctx, cancel := ensureDeadline(ctx, defaultRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := readCapped(resp.Body)
	if err != nil {
		return fmt.Errorf("read ollama %s: %w", path, err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ollama %s: %d %s", path, resp.StatusCode, truncForError(body))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	ctx, cancel := ensureDeadline(ctx, defaultRequestTimeout)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := readCapped(resp.Body)
	if err != nil {
		return fmt.Errorf("read ollama %s: %w", path, err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ollama %s: %d %s", path, resp.StatusCode, truncForError(respBody))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(respBody, out)
}

// delete sends DELETE with a JSON body. Ollama's /api/delete needs the
// model name in the body; not the path.
func (c *Client) deleteReq(ctx context.Context, path string, in any) error {
	ctx, cancel := ensureDeadline(ctx, defaultRequestTimeout)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "DELETE", c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := readCapped(resp.Body)
	if err != nil {
		return fmt.Errorf("read ollama %s: %w", path, err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ollama %s: %d %s", path, resp.StatusCode, truncForError(respBody))
	}
	return nil
}

// ListModels — /api/tags
func (c *Client) ListModels(ctx context.Context) ([]Model, error) {
	var resp struct {
		Models []Model `json:"models"`
	}
	if err := c.get(ctx, "/api/tags", &resp); err != nil {
		return nil, err
	}
	return resp.Models, nil
}

// RunningModels — /api/ps
func (c *Client) RunningModels(ctx context.Context) ([]RunningModel, error) {
	var resp struct {
		Models []RunningModel `json:"models"`
	}
	if err := c.get(ctx, "/api/ps", &resp); err != nil {
		return nil, err
	}
	return resp.Models, nil
}

// ShowModel — /api/show. Sends `model` (current Ollama API) instead of
// the deprecated `name` field.
func (c *Client) ShowModel(ctx context.Context, name string) (*ShowResponse, error) {
	in := map[string]string{"model": name}
	var out ShowResponse
	if err := c.post(ctx, "/api/show", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PullModel — /api/pull. Streams progress; we drain the stream and return the
// final status. Long-running for big models — applies pullRequestTimeout
// when the caller's ctx has no deadline.
func (c *Client) PullModel(ctx context.Context, name string) (string, error) {
	ctx, cancel := ensureDeadline(ctx, pullRequestTimeout)
	defer cancel()
	in := map[string]any{"name": name, "stream": false}
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, "POST", c.BaseURL+"/api/pull", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBody, err := readCapped(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read ollama pull: %w", err)
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("ollama pull: %d %s", resp.StatusCode, truncForError(respBody))
	}
	var parsed struct {
		Status string `json:"status"`
		Error  string `json:"error,omitempty"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse pull response: %w (body: %s)", err, truncForError(respBody))
	}
	if parsed.Error != "" {
		return "", fmt.Errorf("ollama pull error: %s", parsed.Error)
	}
	if parsed.Status == "" {
		return "completed", nil
	}
	return parsed.Status, nil
}

// DeleteModel — DELETE /api/delete
func (c *Client) DeleteModel(ctx context.Context, name string) error {
	return c.deleteReq(ctx, "/api/delete", map[string]string{"name": name})
}

// CopyModel — /api/copy. Duplicates source as destination on the same host.
// Useful for prompt-tuned variants: copy gemma4:26b → gemma4:26b-architect
// then alter the copy via Modelfile. Ollama silently overwrites if the
// destination already exists.
func (c *Client) CopyModel(ctx context.Context, source, destination string) error {
	in := map[string]string{"source": source, "destination": destination}
	return c.post(ctx, "/api/copy", in, nil)
}

// UnloadModel — Ollama trick: POST /api/generate with empty prompt + keep_alive=0.
func (c *Client) UnloadModel(ctx context.Context, name string) error {
	in := GenerateRequest{Model: name, KeepAlive: 0, Stream: false}
	return c.post(ctx, "/api/generate", in, nil)
}

// Generate — /api/generate
func (c *Client) Generate(ctx context.Context, req *GenerateRequest) (*GenerateResponse, error) {
	req.Stream = false
	var out GenerateResponse
	if err := c.post(ctx, "/api/generate", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Chat — /api/chat. Multi-turn conversation; messages array carries the
// full history (caller manages state). Non-streaming.
func (c *Client) Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error) {
	req.Stream = false
	var out ChatResponse
	if err := c.post(ctx, "/api/chat", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Embeddings — /api/embeddings
func (c *Client) Embeddings(ctx context.Context, model, prompt string) ([]float64, error) {
	in := EmbeddingsRequest{Model: model, Prompt: prompt}
	var out EmbeddingsResponse
	if err := c.post(ctx, "/api/embeddings", in, &out); err != nil {
		return nil, err
	}
	return out.Embedding, nil
}
