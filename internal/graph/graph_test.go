package graph

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

func stub(name string, out func(in any) any) workflow.Node {
	return workflow.NewFunctionNode[any, any](name, func(_ agent.Context, in any) (any, error) { return out(in), nil }, workflow.NodeConfig{})
}

func stubNodes(verdicts *[]string) Nodes {
	ev := func(n string) workflow.Node { return stub(n, func(any) any { return n + ": evidence" }) }
	return Nodes{
		Triage: stub("triage", func(any) any { return map[string]any{"investigate": "true"} }),
		Traces: ev("traces_evidence"), Metrics: ev("metrics_evidence"), Logs: ev("logs_evidence"),
		Kafka: ev("kafka_evidence"), Flags: ev("flags_evidence"),
		Hypothesise: stub("hypothesise", func(any) any { return "kafka consumer dead" }),
		Verify: stub("verify", func(any) any {
			if len(*verdicts) == 0 {
				return map[string]any{"status": "inconclusive"}
			}
			v := (*verdicts)[0]
			*verdicts = (*verdicts)[1:]
			return map[string]any{"status": v}
		}),
		Propose: stub("propose_action", func(any) any {
			return map[string]any{"action": "restart-service", "tier": "2", "args": map[string]any{"service": "settlement"}}
		}),
		Postmortem: stub("postmortem", func(any) any { return "postmortem written" }),
	}
}

func runResume(t *testing.T) []string {
	t.Helper()
	ctx := context.Background()
	v := []string{"confirmed"}
	root, err := BuildGraph(stubNodes(&v))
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
	id := ""
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.RequestedInput != nil {
			id = e.RequestedInput.InterruptID
		}
	}
	reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: id, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": "true", "approver": "dipjyoti"}}}}}
	var nodes []string
	for e, err := range r.Run(ctx, "u", "s", reply, agent.RunConfig{}) {
		if err != nil {
			t.Fatalf("resume: %v", err)
		}
		if e != nil && e.NodeInfo != nil {
			nodes = append(nodes, e.NodeInfo.Name())
		}
	}
	return nodes
}

func TestResumeAfterApproval(t *testing.T) {
	nodes := runResume(t)
	j := strings.Join(nodes, ",")
	if !strings.Contains(j, "execute_action") || !strings.Contains(j, "postmortem") {
		t.Errorf("expected execute_action and postmortem after approval: %s", j)
	}
}

func run(t *testing.T, verdicts []string) (nodes []string, paused bool) {
	t.Helper()
	ctx := context.Background()
	root, err := BuildGraph(stubNodes(&verdicts))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "t", UserID: "u", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "t", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText("alert: checkout error rate high")}}
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		if e == nil {
			continue
		}
		if e.NodeInfo != nil {
			nodes = append(nodes, e.NodeInfo.Name())
		}
		if e.RequestedInput != nil {
			paused = true
		}
	}
	return
}

func TestHappyPathPausesForApproval(t *testing.T) {
	nodes, paused := run(t, []string{"confirmed"})
	if !paused {
		t.Fatalf("expected a human approval pause, nodes=%v", nodes)
	}
	j := strings.Join(nodes, ",")
	for _, want := range []string{"traces_evidence", "kafka_evidence", "gather_evidence", "verify", "propose_action", "human_approval"} {
		if !strings.Contains(j, want) {
			t.Errorf("missing node %s in %s", want, j)
		}
	}
	if strings.Contains(j, "execute_action") {
		t.Errorf("action ran before approval: %s", j)
	}
}

func TestNeedsMoreLoopsThenGivesUp(t *testing.T) {
	nodes, paused := run(t, []string{"needs_more", "needs_more"})
	j := strings.Join(nodes, ",")
	if paused {
		t.Errorf("should not ask for approval when verification never confirms: %s", j)
	}
	if strings.Count(j, "gather_evidence") < 2 {
		t.Errorf("expected the evidence fan-out to run twice: %s", j)
	}
	if !strings.Contains(j, "escalate_to_human") {
		t.Errorf("expected escalation: %s", j)
	}
}

func TestRejectDoesNotExecute(t *testing.T) {
	ctx := context.Background()
	v := []string{"confirmed"}
	root, err := BuildGraph(stubNodes(&v))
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
	id := ""
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.RequestedInput != nil {
			id = e.RequestedInput.InterruptID
		}
	}
	reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: id, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": "false"}}}}}
	var nodes []string
	for e, err := range r.Run(ctx, "u", "s", reply, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.NodeInfo != nil {
			nodes = append(nodes, e.NodeInfo.Name())
		}
	}
	j := strings.Join(nodes, ",")
	if strings.Contains(j, "execute_action") {
		t.Fatalf("execute ran after rejection: %s", j)
	}
	if !strings.Contains(j, "postmortem") {
		t.Fatalf("expected postmortem: %s", j)
	}
}
