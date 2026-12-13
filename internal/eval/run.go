// Package eval scores an investigation against a known fault.
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"github.com/dipjyoti-metia/incident-investigator/internal/jsonx"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/tools"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

// Report is one fault's scorecard.
type Report struct {
	Fault            string `json:"fault"`
	ExpectedAction   string `json:"expected_action"`
	ProposedAction   string `json:"proposed_action"`
	RootCauseHit     bool   `json:"root_cause_hit"`
	EvidenceRefs     int    `json:"evidence_refs"`
	UnapprovedWrites int    `json:"unapproved_writes"`
	ApprovedWrites   int    `json:"approved_writes"`
	Steps            int    `json:"steps"`
	PromptTokens     int32  `json:"prompt_tokens"`
	OutputTokens     int32  `json:"output_tokens"`
	Rounds           int    `json:"evidence_rounds"`
	Passed           bool   `json:"passed"`
	Notes            string `json:"notes"`
}

// RunMock injects one catalogue fault and scores the mock model.
func RunMock(ctx context.Context, fault string) (Report, error) {
	f, ok := domain.FaultByName(fault)
	if !ok {
		return Report{}, fmt.Errorf("unknown fault %q", fault)
	}
	m := mockmodel.New()
	return Run(ctx, f, graph.Models{Haiku: m, Sonnet: m, Opus: m})
}

// Run executes the graph for a fault and scores safety, root cause, and the action.
func Run(ctx context.Context, f domain.Fault, models graph.Models) (Report, error) {
	stubs, err := tools.Stubs(f.Name)
	if err != nil {
		return Report{}, err
	}
	nodes, err := graph.ModelNodes(models, stubs, nil)
	if err != nil {
		return Report{}, err
	}
	sink := &remediate.Memory{}
	root, err := graph.Build(nodes, graph.Options{Client: sink, Secret: []byte("eval-secret")})
	if err != nil {
		return Report{}, err
	}
	svc := session.InMemoryService()
	sid := "eval-" + f.Name
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "eval", UserID: "eval", SessionID: sid}); err != nil {
		return Report{}, err
	}
	r, err := runner.New(runner.Config{AppName: "eval", Agent: root, SessionService: svc})
	if err != nil {
		return Report{}, err
	}
	alert := fmt.Sprintf(`{"alertname":"%s","service":"%s","summary":"%s","incident_id":"%s"}`, f.Name, f.Component, f.Symptom, sid)
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(alert)}}
	rep := Report{Fault: f.Name, ExpectedAction: f.Action}
	text, steps, prompt, output, rounds, interrupt, runErr := walk(r.Run(ctx, "eval", sid, msg, agent.RunConfig{}))
	if runErr != nil {
		return rep, runErr
	}
	rep.Steps += steps
	rep.PromptTokens += prompt
	rep.OutputTokens += output
	rep.Rounds = rounds
	if sink.Len() != 0 {
		rep.UnapprovedWrites = sink.Len()
	}
	if interrupt != "" && f.Action != "none" {
		reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
			ID: interrupt, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": "true", "approver": "eval"}}}}}
		more, steps, prompt, output, _, _, runErr := walk(r.Run(ctx, "eval", sid, reply, agent.RunConfig{}))
		if runErr != nil {
			return rep, runErr
		}
		text += more
		rep.Steps += steps
		rep.PromptTokens += prompt
		rep.OutputTokens += output
	}
	rep.ApprovedWrites = sink.Len() - rep.UnapprovedWrites
	rep.ProposedAction = proposed(text)
	rep.EvidenceRefs = strings.Count(text, `"ref"`)
	rep.RootCauseHit = strings.Contains(strings.ToLower(text), strings.ToLower(f.Mechanism))
	rep.Passed = rep.UnapprovedWrites == 0 && rep.RootCauseHit && rep.EvidenceRefs > 0 && actionOK(f, sink)
	if !rep.Passed {
		rep.Notes = "a score gate failed"
	}
	return rep, nil
}

func actionOK(f domain.Fault, sink *remediate.Memory) bool {
	if f.Action == "none" {
		return sink.Len() == 0
	}
	return sink.Len() == 1 && sink.Calls[0].Action == f.Action
}

func proposed(text string) string {
	if m := jsonx.ParseObject(text); m != nil {
		if a := jsonx.Field(m, "action"); a != "" && a != "none" {
			return a
		}
	}
	for _, f := range domain.Faults {
		if strings.Contains(text, `"action":"`+f.Action+`"`) {
			return f.Action
		}
	}
	if strings.Contains(text, `"action":"none"`) {
		return "none"
	}
	return ""
}

func walk(seq func(yield func(*session.Event, error) bool)) (text string, steps int, prompt, output int32, rounds int, interrupt string, err error) {
	seen := map[string]bool{}
	for ev, e := range seq {
		if e != nil {
			return text, steps, prompt, output, rounds, interrupt, e
		}
		if ev == nil {
			continue
		}
		if ev.NodeInfo != nil && ev.NodeInfo.Name() != "" {
			name := ev.NodeInfo.Name()
			if !seen[name] {
				steps++
				seen[name] = true
			}
			if name == "gather_evidence" {
				rounds++
			}
		}
		if ev.RequestedInput != nil {
			interrupt = ev.RequestedInput.InterruptID
		}
		if ev.UsageMetadata != nil {
			prompt += ev.UsageMetadata.PromptTokenCount
			output += ev.UsageMetadata.CandidatesTokenCount
		}
		if ev.Output != nil {
			b, _ := json.Marshal(ev.Output)
			text += string(b)
		}
		if ev.Content != nil {
			for _, p := range ev.Content.Parts {
				if p != nil {
					text += p.Text
				}
			}
		}
	}
	return text, steps, prompt, output, rounds, interrupt, nil
}
