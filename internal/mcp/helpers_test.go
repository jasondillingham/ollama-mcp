package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/jasondillingham/ollama-mcp/internal/ollama"
)

func TestModelNotFoundHint(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		model     string
		wantHint  bool
		wantInMsg []string
	}{
		{
			name:      "404 with not found",
			err:       errors.New(`ollama /api/embeddings: 404 {"error":"model \"X\" not found, try pulling it first"}`),
			model:     "mxbai-embed-large",
			wantHint:  true,
			wantInMsg: []string{"mxbai-embed-large", "pull_model"},
		},
		{
			name:     "no 404",
			err:      errors.New("connection refused"),
			model:    "X",
			wantHint: false,
		},
		{
			name:     "404 without 'not found'",
			err:      errors.New("ollama /api/x: 404 {}"),
			model:    "X",
			wantHint: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hint, ok := modelNotFoundHint(c.err, c.model)
			if ok != c.wantHint {
				t.Fatalf("modelNotFoundHint ok=%v, want %v (hint=%q)", ok, c.wantHint, hint)
			}
			for _, want := range c.wantInMsg {
				if !strings.Contains(hint, want) {
					t.Errorf("hint missing %q: %s", want, hint)
				}
			}
		})
	}
}

func TestEmptyResponseHint(t *testing.T) {
	// done_reason="length" with a known cap should mention the budget
	resp := &ollama.GenerateResponse{
		Model:      "gemma4:26b",
		DoneReason: "length",
		EvalCount:  50,
	}
	hint := emptyResponseHint(resp, 50, "max_tokens")
	if !strings.Contains(hint, "50-token budget") {
		t.Errorf("hint missing budget reference: %s", hint)
	}
	if !strings.Contains(hint, "thinking/reasoning model") {
		t.Errorf("hint missing reasoning-model explanation: %s", hint)
	}
	if !strings.Contains(hint, "max_tokens") {
		t.Errorf("hint missing cap field name: %s", hint)
	}

	// done_reason="length" with no cap should give a generic length message
	hint2 := emptyResponseHint(resp, 0, "")
	if strings.Contains(hint2, "0-token") {
		t.Errorf("hint should not say 0-token when cap is 0: %s", hint2)
	}
	if !strings.Contains(hint2, "token budget") {
		t.Errorf("generic length hint missing budget mention: %s", hint2)
	}

	// Other done_reason should give a generic empty-output hint
	respOther := &ollama.GenerateResponse{Model: "X", DoneReason: "stop"}
	hint3 := emptyResponseHint(respOther, 0, "")
	if !strings.Contains(hint3, "no text") {
		t.Errorf("non-length hint missing 'no text' explanation: %s", hint3)
	}
}

func TestStripLicenseFromModelfile(t *testing.T) {
	// Realistic modelfile with embedded license block
	mf := `FROM /path/to/blobs
TEMPLATE {{ .Prompt }}
PARAMETER temperature 1
LICENSE """                                Apache License
                           Version 2.0, January 2004
[lots of license text here]
   END OF TERMS AND CONDITIONS
"""
`
	got := stripLicenseFromModelfile(mf)
	if strings.Contains(got, "Apache License") {
		t.Errorf("license body still present after strip: %s", got)
	}
	if !strings.Contains(got, "[truncated") {
		t.Errorf("expected truncation marker: %s", got)
	}
	// Other modelfile content must be preserved
	if !strings.Contains(got, "FROM /path/to/blobs") {
		t.Errorf("FROM line dropped: %s", got)
	}
	if !strings.Contains(got, "TEMPLATE {{ .Prompt }}") {
		t.Errorf("TEMPLATE line dropped: %s", got)
	}

	// Modelfile without LICENSE block should pass through unchanged
	mfNoLicense := "FROM x\nTEMPLATE {{.Prompt}}\n"
	if got := stripLicenseFromModelfile(mfNoLicense); got != mfNoLicense {
		t.Errorf("no-license modelfile mutated: in=%q out=%q", mfNoLicense, got)
	}

	// Modelfile with unterminated LICENSE block should pass through (don't crash)
	mfBroken := `FROM x
LICENSE """unterminated
no closing triple-quote`
	if got := stripLicenseFromModelfile(mfBroken); got != mfBroken {
		t.Errorf("broken license should pass through unchanged: in=%q out=%q", mfBroken, got)
	}
}
