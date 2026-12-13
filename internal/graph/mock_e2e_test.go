package graph

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

func TestMockModelPausesAndThenApplies(t *testing.T) {
	ctx := context.Background()
	m := mockmodel.New()
	nodes, err := StubModelNodes(m, "poisonMessage")
	if err != nil {
		t.Fatal(err)
	}
	sink := &remediate.Memory{}
	root, err := Build(nodes, Options{Client: sink, Secret: []byte("test-secret"), Now: func() time.Time { return time.Unix(1_700_000_000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "t", UserID: "u", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "t", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(`{"alertname":"SettlementDLQDepth","summary":"dlq"}`)}}
	var id string
	var before []string
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.NodeInfo != nil {
			before = append(before, e.NodeInfo.Name())
		}
		if e != nil && e.RequestedInput != nil {
			id = e.RequestedInput.InterruptID
		}
	}
	joined := strings.Join(before, ",")
	if id == "" || strings.Contains(joined, "execute_action") {
		t.Fatalf("paused=%v path=%s", id != "", joined)
	}
	if sink.Len() != 0 {
		t.Fatalf("write before approval: %d", sink.Len())
	}
	reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: id, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": "true", "approver": "dipjyoti"}}}}}
	var after []string
	for e, err := range r.Run(ctx, "u", "s", reply, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.NodeInfo != nil {
			after = append(after, e.NodeInfo.Name())
		}
	}
	if !strings.Contains(strings.Join(after, ","), "execute_action") {
		t.Fatalf("resume path %v", after)
	}
	if sink.Len() != 1 {
		t.Fatalf("writes=%d", sink.Len())
	}
	call := sink.Calls[0]
	if call.Action != "replay-dlq" || call.Token == "" {
		t.Fatalf("call %+v", call)
	}
}

func TestMockNeedsMoreThenEscalatesWithoutWrite(t *testing.T) {
	ctx := context.Background()
	m := mockmodel.New()
	m.SetVerify("needs_more", "needs_more")
	nodes, err := StubModelNodes(m, "poisonMessage")
	if err != nil {
		t.Fatal(err)
	}
	sink := &remediate.Memory{}
	root, err := Build(nodes, Options{Client: sink, Secret: []byte("test-secret")})
	if err != nil {
		t.Fatal(err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "t", UserID: "u", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "t", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText("alert")}}
	var nodesSeen []string
	paused := false
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.NodeInfo != nil {
			nodesSeen = append(nodesSeen, e.NodeInfo.Name())
		}
		if e != nil && e.RequestedInput != nil {
			paused = true
		}
	}
	j := strings.Join(nodesSeen, ",")
	if paused || sink.Len() != 0 || !strings.Contains(j, "escalate_to_human") || strings.Count(j, "gather_evidence") < 2 {
		t.Fatalf("paused=%v writes=%d path=%s", paused, sink.Len(), j)
	}
}

func TestRollbackWhenValidationFails(t *testing.T) {
	ctx := context.Background()
	m := mockmodel.New()
	nodes, err := StubModelNodes(m, "poisonMessage")
	if err != nil {
		t.Fatal(err)
	}
	sink := &remediate.Memory{}
	root, err := Build(nodes, Options{
		Client:  sink,
		Secret:  []byte("test-secret"),
		Healthy: func(agent.Context) (bool, error) { return false, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "t", UserID: "u", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "t", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText("alert")}}
	var id string
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.RequestedInput != nil {
			id = e.RequestedInput.InterruptID
		}
	}
	if sink.Len() != 0 || id == "" {
		t.Fatalf("before approval writes=%d interrupt=%q", sink.Len(), id)
	}
	reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: id, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": "true", "approver": "dipjyoti"}}}}}
	var nodesSeen []string
	for e, err := range r.Run(ctx, "u", "s", reply, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.NodeInfo != nil {
			nodesSeen = append(nodesSeen, e.NodeInfo.Name())
		}
	}
	j := strings.Join(nodesSeen, ",")
	if !strings.Contains(j, "rollback") || !strings.Contains(j, "escalate_to_human") {
		t.Fatalf("path %s", j)
	}
	if sink.Len() != 2 || sink.Calls[1].Action != "rollback-config" {
		t.Fatalf("calls %+v", sink.Calls)
	}
}

func TestDisallowedProposalSkipsApproval(t *testing.T) {
	ctx := context.Background()
	m := mockmodel.New()
	m.SetPropose(`{"action":"drop-database","args":{},"tier":"0","rationale":"no","fault":"poisonMessage"}`)
	nodes, err := StubModelNodes(m, "poisonMessage")
	if err != nil {
		t.Fatal(err)
	}
	sink := &remediate.Memory{}
	root, err := Build(nodes, Options{Client: sink, Secret: []byte("test-secret")})
	if err != nil {
		t.Fatal(err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "t", UserID: "u", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "t", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText("alert")}}
	paused := false
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.RequestedInput != nil {
			paused = true
		}
	}
	if paused || sink.Len() != 0 {
		t.Fatalf("paused=%v writes=%d", paused, sink.Len())
	}
}
