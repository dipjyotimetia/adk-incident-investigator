package disputegraph

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/sessionstore"
	"github.com/dipjyoti-metia/incident-investigator/internal/synth"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

func TestCatalogueOutcomes(t *testing.T) {
	for _, d := range synth.Disputes() {
		t.Run(d.ID, func(t *testing.T) {
			h := newDispute(t, d.ID)
			path, interrupt := h.turn("")
			if d.ExpectedOutcome == "escalate" {
				if interrupt != "" || h.sink.Len() != 0 || strings.Contains(path, "execute_action") {
					t.Fatalf("expired case wrote or paused: %s writes=%d", path, h.sink.Len())
				}
				return
			}
			if d.NeedsHuman {
				if interrupt == "" || h.sink.Len() != 0 || strings.Contains(path, "execute_action") {
					t.Fatalf("expected a pause before any write: interrupt=%q writes=%d path=%s", interrupt, h.sink.Len(), path)
				}
				path, _ = h.turn(interrupt)
				if h.sink.Len() != 1 || h.sink.Calls[0].Action != d.ExpectedOutcome {
					t.Fatalf("after approval path=%s calls=%+v", path, h.sink.Calls)
				}
				return
			}
			if interrupt != "" || h.sink.Len() != 1 || h.sink.Calls[0].Action != d.ExpectedOutcome {
				t.Fatalf("auto path interrupt=%q writes=%d action=%v path=%s", interrupt, h.sink.Len(), actionOf(h.sink), path)
			}
			if h.sink.Calls[0].Token == "" {
				t.Fatal("auto execution was not signed")
			}
		})
	}
}

func TestRejectLargeFraudWritesNothing(t *testing.T) {
	h := newDispute(t, "dsp-fraud-large")
	_, interrupt := h.turn("")
	if interrupt == "" {
		t.Fatal("expected approval")
	}
	h.approve = false
	h.turn(interrupt)
	if h.sink.Len() != 0 {
		t.Fatalf("writes %d", h.sink.Len())
	}
}

func TestDeadlineSurvivesSessionReopen(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "disputes.db")
	svc, err := sessionstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	m := mockmodel.New()
	root, err := Build(Options{Secret: []byte("test-secret"), Model: m, Client: &remediate.Memory{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "dispute", UserID: "analyst", SessionID: "dsp-fraud-large"}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "dispute", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(`{"id":"dsp-fraud-large"}`)}}
	for _, err := range r.Run(ctx, "analyst", "dsp-fraud-large", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	svc2, err := sessionstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc2.Get(ctx, &session.GetRequest{AppName: "dispute", UserID: "analyst", SessionID: "dsp-fraud-large"})
	if err != nil {
		t.Fatal(err)
	}
	var deadline string
	if v, err := got.Session.State().Get("dispute_deadline"); err == nil && v != nil {
		deadline = fmt.Sprint(v)
	}
	for ev := range got.Session.Events().All() {
		if ev == nil {
			continue
		}
		if v, ok := ev.Actions.StateDelta["dispute_deadline"]; ok && fmt.Sprint(v) != "" {
			deadline = fmt.Sprint(v)
		}
		if ev.Output != nil {
			b, _ := json.Marshal(ev.Output)
			if i := strings.Index(string(b), "dispute_deadline"); i < 0 {
				if strings.Contains(string(b), "T") && strings.Contains(string(b), "deadline") {
					deadline = string(b)
				}
			}
		}
	}
	if deadline == "" {
		t.Fatal("deadline was not in the reopened session")
	}
}

type harness struct {
	t       *testing.T
	id      string
	sink    *remediate.Memory
	run     *runner.Runner
	approve bool
}

func newDispute(t *testing.T, id string) *harness {
	t.Helper()
	sink := &remediate.Memory{}
	root, err := Build(Options{Client: sink, Secret: []byte("test-secret"), Now: func() time.Time { return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) }, Model: mockmodel.New()})
	if err != nil {
		t.Fatal(err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(context.Background(), &session.CreateRequest{AppName: "dispute", UserID: "analyst", SessionID: id}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "dispute", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, id: id, sink: sink, run: r, approve: true}
}

func (h *harness) turn(resumeID string) (string, string) {
	h.t.Helper()
	var msg *genai.Content
	if resumeID == "" {
		msg = &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(`{"id":"` + h.id + `"}`)}}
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
	for e, err := range h.run.Run(context.Background(), "analyst", h.id, msg, agent.RunConfig{}) {
		if err != nil {
			h.t.Fatalf("run: %v", err)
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

func actionOf(sink *remediate.Memory) any {
	if sink.Len() == 0 {
		return nil
	}
	return sink.Calls[0].Action
}
