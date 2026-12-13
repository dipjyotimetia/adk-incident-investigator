package mockmodel

import (
	"strings"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

func TestPriorEvidenceDrivesFaultMatch(t *testing.T) {
	m := New()
	// Simulate triage then a logs evidence function response with pool exhaustion.
	m.reqs = []*model.LLMRequest{
		{Config: &genai.GenerateContentConfig{SystemInstruction: &genai.Content{Parts: []*genai.Part{{Text: "NODE:triage\n"}}}}},
		{Config: &genai.GenerateContentConfig{SystemInstruction: &genai.Content{Parts: []*genai.Part{{Text: "NODE:logs_evidence\n"}}}},
			Contents: []*genai.Content{{Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
				Response: map[string]any{"claim": `[{"msg":"connection pool exhausted","service":"settlement"}]`, "ref": "GET /v1/logs"},
			}}}}}},
		{Config: &genai.GenerateContentConfig{SystemInstruction: &genai.Content{Parts: []*genai.Part{{Text: "NODE:flags_evidence\n"}}}},
			Contents: []*genai.Content{{Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
				Response: map[string]any{"claim": `{"flags":{"duplicateEvents":{"defaultVariant":"off"},"ledgerDbLockContention":{"defaultVariant":"on"}}}`},
			}}}}}},
	}
	got := m.finalJSON("hypothesise", "join summary without details", nil)
	if !strings.Contains(got, "ledgerDbLockContention") {
		t.Fatalf("got %s evidence=%q", got, m.priorEvidenceText())
	}
	got = m.finalJSON("propose_action", "join summary", nil)
	if !strings.Contains(got, "restart-service") {
		t.Fatalf("propose %s", got)
	}
}
