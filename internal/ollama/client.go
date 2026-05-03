package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func NewClient(baseURL string) *Client {
	return &Client{
		BaseURL: baseURL,
		HTTP:    &http.Client{Timeout: 30 * time.Minute},
	}
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ollama %s: %d %s", path, resp.StatusCode, string(body))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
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
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ollama %s: %d %s", path, resp.StatusCode, string(respBody))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(respBody, out)
}

func (c *Client) delete(ctx context.Context, path string, in any) error {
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
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ollama %s: %d %s", path, resp.StatusCode, string(respBody))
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

// ShowModel — /api/show
func (c *Client) ShowModel(ctx context.Context, name string) (*ShowResponse, error) {
	in := map[string]string{"name": name}
	var out ShowResponse
	if err := c.post(ctx, "/api/show", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PullModel — /api/pull. Streams progress; we drain the stream and return the
// final status. Long-running for big models.
func (c *Client) PullModel(ctx context.Context, name string) (string, error) {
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
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("ollama pull: %d %s", resp.StatusCode, string(respBody))
	}
	var parsed struct {
		Status string `json:"status"`
		Error  string `json:"error,omitempty"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse pull response: %w (body: %s)", err, string(respBody))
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
	return c.delete(ctx, "/api/delete", map[string]string{"name": name})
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

// SafeURL strips trailing slashes and validates the URL parses.
func SafeURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid URL: %s", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}
