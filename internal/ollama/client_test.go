package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewClientValidatesURL(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"http ok", "http://localhost:11434", false},
		{"https ok", "https://ollama.example.com", false},
		{"trailing slash trimmed", "http://localhost:11434/", false},
		{"empty rejected", "", true},
		{"ftp rejected", "ftp://localhost:11434", true},
		{"file rejected", "file:///etc/passwd", true},
		{"no scheme rejected", "localhost:11434", true},
		{"scheme but no host rejected", "http://", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cl, err := NewClient(c.url)
			if (err != nil) != c.wantErr {
				t.Errorf("NewClient(%q) err=%v wantErr=%v", c.url, err, c.wantErr)
			}
			if !c.wantErr && strings.HasSuffix(c.url, "/") && cl.BaseURL == c.url {
				t.Errorf("trailing slash not trimmed: %q", cl.BaseURL)
			}
		})
	}
}

func TestMustNewClientPanicsOnBadURL(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on bad URL")
		}
	}()
	_ = MustNewClient("file:///etc/passwd")
}

// TestRedirectsAreNotFollowed — the Ollama URL is user-supplied via
// config; following a redirect could push us at internal services or a
// different Ollama instance. Verify the client surfaces the redirect
// rather than chasing it.
func TestRedirectsAreNotFollowed(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		t.Error("redirect was followed — should not happen")
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	_, err := c.ListModels(context.Background())
	if err == nil {
		t.Fatal("expected error since redirect should not be followed")
	}
	if hits != 1 {
		t.Errorf("expected exactly 1 hit (no redirect follow), got %d", hits)
	}
}

// TestEnsureDeadlineRespectsCallerCtx — when the caller's ctx already
// has a deadline, we must NOT extend it with our default. Otherwise
// caller-imposed timeouts get silently ignored.
func TestEnsureDeadlineRespectsCallerCtx(t *testing.T) {
	deadline := time.Now().Add(100 * time.Millisecond)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	got, gotCancel := ensureDeadline(ctx, 30*time.Second)
	defer gotCancel()

	gotDeadline, ok := got.Deadline()
	if !ok {
		t.Fatal("expected deadline to be preserved")
	}
	if !gotDeadline.Equal(deadline) {
		t.Errorf("deadline changed: got %v, want %v", gotDeadline, deadline)
	}
}

// TestEnsureDeadlineAppliesFallback — when ctx has no deadline, we apply
// the fallback. Without this, a caller passing context.Background() (or
// any open-ended ctx) would never time out.
func TestEnsureDeadlineAppliesFallback(t *testing.T) {
	ctx, cancel := ensureDeadline(context.Background(), 50*time.Millisecond)
	defer cancel()

	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("expected fallback deadline to be applied")
	}
	if time.Until(deadline) > 60*time.Millisecond {
		t.Errorf("deadline too far in future: %v", deadline)
	}
}

// TestReadCappedRejectsOverflow — a 50 MB+ response must error rather
// than OOM the MCP. Use a smaller cap in the test by reading from a
// reader that always produces bytes; we verify the error path fires.
func TestReadCappedRejectsOverflow(t *testing.T) {
	huge := strings.NewReader(strings.Repeat("a", maxResponseBytes+100))
	_, err := readCapped(huge)
	if err == nil {
		t.Fatal("expected overflow error")
	}
	if !strings.Contains(err.Error(), "exceeded") {
		t.Errorf("error should mention 'exceeded': %v", err)
	}
}

// TestReadCappedAcceptsExactFit — at exactly maxResponseBytes the read
// should succeed; the +1 LimitReader trick must not trigger.
func TestReadCappedAcceptsExactFit(t *testing.T) {
	exact := strings.NewReader(strings.Repeat("a", maxResponseBytes))
	got, err := readCapped(exact)
	if err != nil {
		t.Fatalf("unexpected error at exact-fit: %v", err)
	}
	if len(got) != maxResponseBytes {
		t.Errorf("read length = %d, want %d", len(got), maxResponseBytes)
	}
}

func TestTruncForErrorPreservesShortBodies(t *testing.T) {
	short := []byte("short error body")
	if got := truncForError(short); got != string(short) {
		t.Errorf("short body shouldn't be truncated: got %q", got)
	}
}

func TestTruncForErrorTruncatesLongBodies(t *testing.T) {
	long := strings.Repeat("x", errBodyMax*2)
	got := truncForError([]byte(long))
	if !strings.HasSuffix(got, "...[truncated]") {
		t.Errorf("expected truncation sentinel, got: %q", got[len(got)-30:])
	}
	// Header should be exactly errBodyMax bytes.
	if len(got) != errBodyMax+len("...[truncated]") {
		t.Errorf("unexpected length: %d", len(got))
	}
}

// TestErrorIncludesBodyExcerpt — when the API returns a 4xx/5xx, the
// error message must include a (truncated) excerpt of the response body
// so operators can see what Ollama actually said.
func TestErrorIncludesBodyExcerpt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("model loading failed: insufficient VRAM"))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	_, err := c.ListModels(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "insufficient VRAM") {
		t.Errorf("error missing body excerpt: %v", err)
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("error missing status code: %v", err)
	}
}

// TestErrorBodyTruncated — a giant error body must not flood the audit
// log. Truncated to errBodyMax with a sentinel.
func TestErrorBodyTruncated(t *testing.T) {
	huge := strings.Repeat("X", errBodyMax*5)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(huge))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	_, err := c.ListModels(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "...[truncated]") {
		t.Errorf("expected truncation sentinel in error: %v", err)
	}
	if len(err.Error()) > 1024 { // generous: error wrapper + body excerpt
		t.Errorf("error string too long (%d bytes) — truncation didn't work", len(err.Error()))
	}
}

// TestListModelsRoundTrip — sanity check the happy path: GET /api/tags
// hits the right URL, parses the JSON, returns Models.
func TestListModelsRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET, got %s", r.Method)
		}
		if r.URL.Path != "/api/tags" {
			t.Errorf("expected /api/tags, got %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"models": []map[string]any{
				{"name": "llama3.1:8b", "size": int64(4_700_000_000)},
				{"name": "gemma4:26b", "size": int64(15_000_000_000)},
			},
		})
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 {
		t.Errorf("expected 2 models, got %d", len(models))
	}
}

// TestShowModelSendsModelField — ShowModel must send the `model` JSON
// field, not the deprecated `name`. Older code sent `name` which still
// works on current Ollama but is officially deprecated.
func TestShowModelSendsModelField(t *testing.T) {
	var capturedBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"modelfile":"FROM llama"}`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	_, err := c.ShowModel(context.Background(), "llama3.1:8b")
	if err != nil {
		t.Fatalf("ShowModel: %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(capturedBody, &parsed); err != nil {
		t.Fatalf("body not valid JSON: %v (raw: %s)", err, capturedBody)
	}
	if parsed["model"] != "llama3.1:8b" {
		t.Errorf("expected model field = 'llama3.1:8b', got body: %s", capturedBody)
	}
	// The deprecated 'name' field should not be present.
	if _, hasName := parsed["name"]; hasName {
		t.Errorf("body still contains deprecated 'name' field: %s", capturedBody)
	}
}

// TestPostNetworkErrorPreservesContext — a transport-level error (server
// closes connection) should produce an error that the caller can still
// usefully surface — no nil panic, no swallowed cause.
func TestPostNetworkErrorPreservesContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Hijack and close to force a transport error mid-response.
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("ResponseWriter is not a Hijacker")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Fatalf("hijack: %v", err)
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	_, err := c.ShowModel(context.Background(), "llama")
	if err == nil {
		t.Fatal("expected transport error")
	}
}

// TestReadCappedSurfacedFromRealResponse — the body cap also applies via
// the real http path, not just the standalone helper. Spin up a server
// that returns just over the cap and check the error.
func TestReadCappedSurfacedFromRealResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Send maxResponseBytes+100 bytes. The cap should reject this.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		// Stream in chunks to keep this fast — total just past the cap.
		chunk := strings.Repeat("a", 1<<20)
		for written := 0; written < maxResponseBytes+1024; written += len(chunk) {
			if _, err := w.Write([]byte(chunk)); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL)
	_, err := c.ListModels(context.Background())
	if err == nil {
		t.Fatal("expected size-cap error")
	}
	if !strings.Contains(err.Error(), "exceeded") {
		t.Errorf("expected 'exceeded' in error, got: %v", err)
	}
}

// fmt is referenced by the test for Sprintf-style error messages; keep
// the import live.
var _ = fmt.Sprintf
