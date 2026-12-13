package fraudgraph

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/rules"
	"github.com/dipjyoti-metia/incident-investigator/internal/synth"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

func TestPatternsPauseThenShadow(t *testing.T) {
	for _, pattern := range synth.Patterns() {
		t.Run(pattern, func(t *testing.T) {
			h := newRun(t, pattern, "")
			nodes, id := h.turn("")
			if id == "" || strings.Contains(nodes, "execute_action") || h.sink.Len() != 0 {
				t.Fatalf("paused=%v writes=%d path=%s", id != "", h.sink.Len(), nodes)
			}
			after, _ := h.turn(id)
			if !strings.Contains(after, "execute_action") || h.sink.Len() != 1 {
				t.Fatalf("after=%s writes=%d", after, h.sink.Len())
			}
			if h.sink.Calls[0].Action != "activate-rule-shadow" || h.sink.Calls[0].Args["mode"] != "shadow" {
				t.Fatalf("call %+v", h.sink.Calls[0])
			}
		})
	}
}

func TestRejectWritesNothing(t *testing.T) {
	h := newRun(t, "visa_new_device", "")
	_, id := h.turn("")
	h.approve = false
	h.turn(id)
	if h.sink.Len() != 0 {
		t.Fatalf("writes %d", h.sink.Len())
	}
}

func TestFreeCodeRuleIsRejected(t *testing.T) {
	h := newRun(t, "visa_new_device", `{"name":"evil","when":[{"field":"script","op":"eq","value":"os.Exit(1)"}]}`)
	nodes, id := h.turn("")
	if id != "" || strings.Contains(nodes, "human_approval") || h.sink.Len() != 0 {
		t.Fatalf("id=%q path=%s writes=%d", id, nodes, h.sink.Len())
	}
}

func TestBroadRuleFailsBacktest(t *testing.T) {
	h := newRun(t, "visa_new_device", `{"name":"all-visa","when":[{"field":"card_brand","op":"eq","value":"visa"}]}`)
	nodes, id := h.turn("")
	if id != "" || strings.Contains(nodes, "execute_action") || h.sink.Len() != 0 {
		t.Fatalf("id=%q path=%s writes=%d", id, nodes, h.sink.Len())
	}
}

func TestExpectedRulesPassGate(t *testing.T) {
	for _, pattern := range synth.Patterns() {
		rule, err := rules.Parse(ExpectedRule(pattern))
		if err != nil {
			t.Fatal(err)
		}
		_, hold := synth.Split(pattern)
		var rows []map[string]any
		for _, txn := range hold {
			rows = append(rows, txn.Map())
		}
		metrics := rules.Backtest(rule, rows, func(row map[string]any) bool {
			f, _ := row["fraud"].(bool)
			return f
		})
		if !rules.PassesGate(metrics) {
			t.Fatalf("%s metrics %+v", pattern, metrics)
		}
	}
}

type harness struct {
	t       *testing.T
	pattern string
	sink    *remediate.Memory
	run     *runner.Runner
	approve bool
}

func newRun(t *testing.T, pattern, override string) *harness {
	t.Helper()
	m := mockmodel.New()
	if override != "" {
		m.SetPropose(override)
	}
	sink := &remediate.Memory{}
	root, err := Build(Options{Client: sink, Secret: []byte("test-secret"), Now: func() time.Time { return time.Unix(1_700_000_000, 0) }, Model: m})
	if err != nil {
		t.Fatal(err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(context.Background(), &session.CreateRequest{AppName: "fraud", UserID: "analyst", SessionID: pattern}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "fraud", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, pattern: pattern, sink: sink, run: r, approve: true}
}

func (h *harness) turn(resumeID string) (string, string) {
	h.t.Helper()
	var msg *genai.Content
	if resumeID == "" {
		msg = &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(`{"pattern":"` + h.pattern + `"}`)}}
	} else {
		approved := "false"
		if h.approve {
			approved = "true"
		}
		msg = &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
			ID: resumeID, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": approved, "approver": "analyst"},
		}}}}
	}
	var nodes []string
	var interrupt string
	for e, err := range h.run.Run(context.Background(), "analyst", h.pattern, msg, agent.RunConfig{}) {
		if err != nil {
			h.t.Fatal(err)
		}
		if e != nil && e.NodeInfo != nil {
			nodes = append(nodes, e.NodeInfo.Name())
		}
		if e != nil && e.RequestedInput != nil {
			interrupt = e.RequestedInput.InterruptID
		}
	}
	return strings.Join(nodes, ","), interrupt
}
