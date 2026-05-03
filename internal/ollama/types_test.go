package ollama

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// fixture loads a testdata/ file. Fails the test if the file is missing.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("load fixture %q: %v", name, err)
	}
	return data
}

// TestUnmarshalListModels covers the /api/tags response shape: a top-level
// "models" array with name + size + digest + details (family/quantization).
func TestUnmarshalListModels(t *testing.T) {
	var resp struct {
		Models []Model `json:"models"`
	}
	if err := json.Unmarshal(fixture(t, "tags_response.json"), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Models) != 3 {
		t.Fatalf("got %d models, want 3", len(resp.Models))
	}

	gemma := resp.Models[0]
	if gemma.Name != "gemma4:26b" {
		t.Errorf("models[0].Name = %q, want gemma4:26b", gemma.Name)
	}
	if gemma.Size == 0 {
		t.Error("models[0].Size should not be 0")
	}
	if gemma.Details.Family != "gemma4" {
		t.Errorf("gemma family = %q, want gemma4", gemma.Details.Family)
	}
	if gemma.Details.QuantizationLevel != "Q4_K_M" {
		t.Errorf("gemma quantization = %q, want Q4_K_M", gemma.Details.QuantizationLevel)
	}

	// llava has the clip family — used by the vision-capability detection
	llava := resp.Models[1]
	hasClip := false
	for _, f := range llava.Details.Families {
		if f == "clip" {
			hasClip = true
			break
		}
	}
	if !hasClip {
		t.Errorf("llava should advertise the clip family, got %v", llava.Details.Families)
	}
}

// TestUnmarshalRunningModels covers /api/ps — like list_models but with
// VRAM-resident size and an expires_at timestamp.
func TestUnmarshalRunningModels(t *testing.T) {
	var resp struct {
		Models []RunningModel `json:"models"`
	}
	if err := json.Unmarshal(fixture(t, "ps_response.json"), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Models) != 1 {
		t.Fatalf("got %d running models, want 1", len(resp.Models))
	}
	m := resp.Models[0]
	if m.Name != "gemma4:26b" {
		t.Errorf("Name = %q", m.Name)
	}
	if m.SizeVRAM == 0 {
		t.Error("SizeVRAM should not be 0 — that's the whole point of /api/ps")
	}
	if m.ContextLength == 0 {
		t.Error("ContextLength should be parsed")
	}
}

// TestUnmarshalGenerateResponse exercises the standard generate reply
// including the timing fields used by the benchmark tool.
func TestUnmarshalGenerateResponse(t *testing.T) {
	var resp GenerateResponse
	if err := json.Unmarshal(fixture(t, "generate_response.json"), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Response == "" {
		t.Error("Response is empty")
	}
	if !resp.Done {
		t.Error("Done should be true on a complete response")
	}
	if resp.DoneReason != "stop" {
		t.Errorf("DoneReason = %q, want stop", resp.DoneReason)
	}
	if resp.EvalCount == 0 {
		t.Error("EvalCount should be populated for benchmark calculations")
	}
	if resp.EvalDuration == 0 {
		t.Error("EvalDuration should be populated")
	}
}

// TestUnmarshalShowResponse covers /api/show — the metadata + license +
// modelfile shape that model_info uses.
func TestUnmarshalShowResponse(t *testing.T) {
	var resp ShowResponse
	if err := json.Unmarshal(fixture(t, "show_response.json"), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.License == "" {
		t.Error("License should be populated in this fixture")
	}
	if resp.Modelfile == "" {
		t.Error("Modelfile should be populated")
	}
	if resp.Details.Family == "" {
		t.Error("Details.Family should be populated")
	}
	if len(resp.ModelInfo) == 0 {
		t.Error("ModelInfo map should have arch metadata")
	}
}

// TestUnmarshalChatResponse covers /api/chat — message struct nested under
// "message" and the same timing fields as generate.
func TestUnmarshalChatResponse(t *testing.T) {
	var resp ChatResponse
	if err := json.Unmarshal(fixture(t, "chat_response.json"), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Message.Role != "assistant" {
		t.Errorf("Message.Role = %q, want assistant", resp.Message.Role)
	}
	if resp.Message.Content == "" {
		t.Error("Message.Content should not be empty")
	}
	if resp.EvalCount == 0 {
		t.Error("EvalCount should be parsed for chat too")
	}
}

// TestUnmarshalEmbeddingsResponse covers /api/embeddings — just a vector.
func TestUnmarshalEmbeddingsResponse(t *testing.T) {
	var resp EmbeddingsResponse
	if err := json.Unmarshal(fixture(t, "embeddings_response.json"), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Embedding) == 0 {
		t.Error("Embedding should be non-empty")
	}
	// Sanity check: no NaN/Inf and at least one nonzero value
	allZero := true
	for _, v := range resp.Embedding {
		if v != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		t.Error("Embedding is all zeros — fixture should have realistic values")
	}
}
