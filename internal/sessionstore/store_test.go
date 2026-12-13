package sessionstore

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

func TestApprovalSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "sessions.db")
	svc, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	m := mockmodel.New()
	nodes, err := graph.StubModelNodes(m, "poisonMessage")
	if err != nil {
		t.Fatal(err)
	}
	sink := &remediate.Memory{}
	root, err := graph.Build(nodes, graph.Options{Client: sink, Secret: []byte("test-secret")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "inv", UserID: "oncall", SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	r1, err := runner.New(runner.Config{AppName: "inv", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText("alert")}}
	var id string
	for e, err := range r1.Run(ctx, "oncall", "s1", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.RequestedInput != nil {
			id = e.RequestedInput.InterruptID
		}
	}
	if id == "" {
		t.Fatal("expected pause")
	}

	svc2, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	root2, err := graph.Build(nodes, graph.Options{Client: sink, Secret: []byte("test-secret")})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := runner.New(runner.Config{AppName: "inv", Agent: root2, SessionService: svc2})
	if err != nil {
		t.Fatal(err)
	}
	reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: id, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": "true", "approver": "dipjyoti"}}}}}
	for _, err := range r2.Run(ctx, "oncall", "s1", reply, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if sink.Len() != 1 {
		t.Fatalf("writes after reopen = %d", sink.Len())
	}
}
