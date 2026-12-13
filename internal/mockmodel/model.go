// Package mockmodel is a deterministic model.LLM for tests and the default
// demo mode. It never calls Anthropic. Live runs use anthropicmodel instead.
package mockmodel

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/synth"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// Model implements model.LLM.
type Model struct {
	name string

	mu        sync.Mutex
	verify    []string
	verifyIdx int
	propose   string // raw JSON override
	reqs      []*model.LLMRequest
	callSeq   atomic.Int64
	promptTok atomic.Int64
	outputTok atomic.Int64
}

// New returns a mock that confirms a hypothesis drawn from the evidence text.
func New() *Model {
	return &Model{name: "mock-claude"}
}

// SetVerify scripts successive verify-node statuses (confirmed, needs_more, inconclusive).
func (m *Model) SetVerify(statuses ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.verify = slices.Clone(statuses)
	m.verifyIdx = 0
}

// SetPropose overrides the propose_action JSON.
func (m *Model) SetPropose(raw string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.propose = raw
}

func (m *Model) Name() string { return m.name }

func (m *Model) Capabilities() model.Capabilities {
	return model.Capabilities{AcceptsOutputSchemaAndTools: true}
}

func (m *Model) Tokens() (prompt, output int64) {
	return m.promptTok.Load(), m.outputTok.Load()
}

// Requests returns the LLM requests the mock has seen. Tests use it to
// inspect what evidence reached hypothesise under live tools.
func (m *Model) Requests() []*model.LLMRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.reqs)
}

func (m *Model) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	m.mu.Unlock()
	resp := m.respond(req)
	return func(yield func(*model.LLMResponse, error) bool) {
		yield(resp, nil)
	}
}

func (m *Model) respond(req *model.LLMRequest) *model.LLMResponse {
	node := nodeOf(req)
	user := userText(req)
	m.promptTok.Add(100)
	if !hasFunctionResponse(req) {
		if name := firstTool(req); name != "" && isEvidence(node) {
			m.outputTok.Add(20)
			id := m.callSeq.Add(1)
			return &model.LLMResponse{
				Content: &genai.Content{Role: "model", Parts: []*genai.Part{{
					FunctionCall: &genai.FunctionCall{
						ID:   fmt.Sprintf("mock-call-%d", id),
						Name: name,
						Args: map[string]any{"query": "error", "lookback": "15m"},
					},
				}}},
				TurnComplete: true,
				FinishReason: genai.FinishReasonStop,
				UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
					PromptTokenCount:     100,
					CandidatesTokenCount: 20,
					TotalTokenCount:      120,
				},
			}
		}
	}
	text := m.finalJSON(node, user, req)
	m.outputTok.Add(40)
	return &model.LLMResponse{
		Content:      &genai.Content{Role: "model", Parts: []*genai.Part{{Text: text}}},
		TurnComplete: true,
		FinishReason: genai.FinishReasonStop,
		UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
			PromptTokenCount:     100,
			CandidatesTokenCount: 40,
			TotalTokenCount:      140,
		},
	}
}

func (m *Model) finalJSON(node, user string, req *model.LLMRequest) string {
	// Live tools put the real telemetry in evidence-node function responses.
	// Hypothesise/verify/propose often see a short join summary as user text, so
	// fold prior evidence payloads into the fault match for demo reliability.
	evidence := user + "\n" + m.priorEvidenceText()
	switch node {
	case "triage":
		return `{"investigate":"true","severity":"page","domain":"payments","summary":"payments alert needs investigation"}`
	case "traces_evidence", "metrics_evidence", "logs_evidence", "kafka_evidence", "flags_evidence",
		"pattern_evidence", "txn_evidence", "settlement_evidence", "merchant_evidence", "history_evidence":
		return evidenceJSON(node, functionPayload(req))
	case "hypothesise":
		f := matchFault(evidence)
		return mustJSON(map[string]any{
			"hypotheses": []any{map[string]any{
				"cause": f.Summary, "mechanism": f.Mechanism, "failing_component": f.Component,
				"fault": f.Name, "confidence": 0.86,
			}},
		})
	case "verify":
		status := m.nextVerify()
		f := matchFault(evidence)
		if f.Name == "" && status == "confirmed" {
			status = "inconclusive"
		}
		return mustJSON(map[string]any{"status": status, "fault": f.Name, "mechanism": f.Mechanism, "hypothesis": f.Summary, "reason": "checked the cited evidence"})
	case "propose_action":
		if raw := m.proposeOverride(); raw != "" {
			return raw
		}
		f := matchFault(evidence)
		args := f.Args
		if args == nil {
			args = map[string]any{}
		}
		return mustJSON(map[string]any{"action": f.Action, "args": args, "tier": "2", "rationale": f.Summary, "fault": f.Name})
	case "postmortem":
		f := matchFault(evidence)
		return mustJSON(map[string]any{
			"title": f.Name, "summary": f.Summary, "root_cause": f.Mechanism,
			"failing_component": f.Component, "evidence_refs": []string{"tool"}, "actions": []string{f.Action},
		})
	case "propose_rule":
		if raw := m.proposeOverride(); raw != "" {
			return raw
		}
		return mustJSON(synth.ExpectedRule(patternHint(user)))
	case "classify_dispute":
		d := disputeIn(user)
		return mustJSON(map[string]any{"reason": d.Reason, "dispute_id": d.ID, "amount_cents": d.AmountCents, "narrative": d.Narrative})
	case "draft_decision":
		d := disputeIn(user)
		amount := d.AmountCents
		if d.Reason == "incorrect_amount" && d.CapturedCents > d.AuthorisedCents {
			amount = d.CapturedCents - d.AuthorisedCents
		}
		confidence := 0.9
		if strings.Contains(strings.ToLower(user), "unsure") || d.ID == "dsp-unsure" {
			confidence = 0.4
		}
		outcome := d.ExpectedOutcome
		if outcome == "" || outcome == "escalate" {
			outcome = "escalate"
		}
		return mustJSON(map[string]any{"outcome": outcome, "confidence": confidence, "amount_cents": amount, "dispute_id": d.ID, "citations": []string{"transaction", "settlement"}})
	default:
		return `{"ok":true}`
	}
}

func (m *Model) proposeOverride() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.propose
}

func (m *Model) nextVerify() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.verify) == 0 {
		return "confirmed"
	}
	if m.verifyIdx >= len(m.verify) {
		return m.verify[len(m.verify)-1]
	}
	s := m.verify[m.verifyIdx]
	m.verifyIdx++
	return s
}

func evidenceJSON(node, payload string) string {
	source := strings.TrimSuffix(node, "_evidence")
	return mustJSON(map[string]any{
		"source": source,
		"findings": []any{map[string]any{
			"claim": payload, "ref": source + ":cited", "component": "payments",
		}},
		"gaps": []any{},
	})
}

func patternHint(text string) string {
	for _, name := range synth.Patterns() {
		if strings.Contains(text, name) {
			return name
		}
	}
	return "visa_new_device"
}

func disputeIn(text string) synth.Dispute {
	for _, d := range synth.Disputes() {
		if strings.Contains(text, d.ID) {
			return d
		}
	}
	return synth.Dispute{}
}

func matchFault(text string) domain.Fault {
	// Live telemetry cites mechanisms and symptoms before flag names. Flag
	// documents list every catalogue name, so bare Contains on the name alone
	// mis-attributes (for example duplicateEvents while it is off).
	switch {
	case strings.Contains(text, "connection pool exhausted"), strings.Contains(text, "database lock timeout"):
		if f, ok := domain.FaultByName("ledgerDbLockContention"); ok {
			return f
		}
	case strings.Contains(text, "cache_miss_storm"), strings.Contains(text, "inventoryCacheTTLAggressive"):
		if f, ok := domain.FaultByName("cacheStampede"); ok {
			return f
		}
	case strings.Contains(text, "card-network"), strings.Contains(text, "retry_count="):
		if f, ok := domain.FaultByName("captureTimeout"); ok {
			return f
		}
	case strings.Contains(text, "unsupported schema version"), strings.Contains(text, "schema_version=2"):
		if f, ok := domain.FaultByName("schemaVersionSkew"); ok {
			return f
		}
	}
	for _, f := range domain.Faults {
		if f.Mechanism != "" && strings.Contains(text, f.Mechanism) {
			return f
		}
	}
	if mech := jsonStringField(text, "mechanism"); mech != "" {
		return faultFromMechanism(mech)
	}
	for _, f := range domain.Faults {
		if f.Name != "" && strings.Contains(text, f.Name) {
			return f
		}
	}
	return domain.Fault{Name: "", Mechanism: "unknown", Action: "none", Summary: "evidence did not name a known fault", Component: "unknown"}
}

func jsonStringField(text, key string) string {
	_, after, ok := strings.Cut(text, key)
	if !ok {
		return ""
	}
	rest := strings.TrimLeft(after, `\": `)
	var b strings.Builder
	for _, r := range rest {
		if r == '"' || r == '\\' {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func faultFromMechanism(mech string) domain.Fault {
	f := domain.Fault{Name: "heldout", Mechanism: mech, Summary: mech}
	switch {
	case strings.Contains(mech, "outbox"):
		f.Action = "restart-service"
		f.Component = "outbox-relay"
		f.Args = map[string]any{"service": "outbox-relay"}
	case strings.Contains(mech, "capture"):
		f.Action = "run-saga-compensation"
		f.Component = "payment-auth"
		f.Args = map[string]any{"reason": "capture diverged"}
	default:
		f.Action = "none"
		f.Component = "unknown"
	}
	return f
}

func nodeOf(req *model.LLMRequest) string {
	text := systemText(req) + "\n" + userText(req)
	for _, n := range []string{
		"traces_evidence", "metrics_evidence", "logs_evidence", "kafka_evidence", "flags_evidence",
		"pattern_evidence", "txn_evidence", "settlement_evidence", "merchant_evidence", "history_evidence",
		"propose_action", "propose_rule", "classify_dispute", "draft_decision",
		"hypothesise", "postmortem", "triage", "verify",
	} {
		if strings.Contains(text, "NODE:"+n) {
			return n
		}
	}
	return ""
}

func isEvidence(node string) bool {
	return strings.HasSuffix(node, "_evidence")
}

func systemText(req *model.LLMRequest) string {
	if req == nil || req.Config == nil || req.Config.SystemInstruction == nil {
		return ""
	}
	return partsText(req.Config.SystemInstruction.Parts)
}

func userText(req *model.LLMRequest) string {
	if req == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range req.Contents {
		if c == nil {
			continue
		}
		b.WriteString(partsText(c.Parts))
		b.WriteByte('\n')
	}
	return b.String()
}

func (m *Model) priorEvidenceText() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Only the evidence gathered since the latest triage belongs to this
	// investigation. Catalogue evals reuse one mock across many faults.
	start := 0
	for i, req := range m.reqs {
		if nodeOf(req) == "triage" {
			start = i
		}
	}
	var b strings.Builder
	for _, req := range m.reqs[start:] {
		if !isEvidence(nodeOf(req)) {
			continue
		}
		if payload := functionPayload(req); payload != "" {
			b.WriteString(payload)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func partsText(parts []*genai.Part) string {
	var b strings.Builder
	for _, p := range parts {
		if p == nil {
			continue
		}
		b.WriteString(p.Text)
	}
	return b.String()
}

func hasFunctionResponse(req *model.LLMRequest) bool {
	if req == nil {
		return false
	}
	for _, c := range req.Contents {
		if c == nil {
			continue
		}
		for _, p := range c.Parts {
			if p != nil && p.FunctionResponse != nil {
				return true
			}
		}
	}
	return false
}

func functionPayload(req *model.LLMRequest) string {
	if req == nil {
		return ""
	}
	for _, c := range req.Contents {
		if c == nil {
			continue
		}
		for _, p := range c.Parts {
			if p != nil && p.FunctionResponse != nil {
				b, _ := json.Marshal(p.FunctionResponse.Response)
				return string(b)
			}
		}
	}
	return ""
}

func firstTool(req *model.LLMRequest) string {
	if req == nil || req.Config == nil {
		return ""
	}
	for _, t := range req.Config.Tools {
		if t == nil {
			continue
		}
		for _, fd := range t.FunctionDeclarations {
			if fd != nil && fd.Name != "" {
				return fd.Name
			}
		}
	}
	return ""
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"error":"marshal"}`
	}
	return string(b)
}
