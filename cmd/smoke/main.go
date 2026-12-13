// Command smoke runs one live Claude turn for each agent. It refuses to start
// without ANTHROPIC_API_KEY and it never prints the key.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/dipjyoti-metia/incident-investigator/internal/disputegraph"
	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/eval"
	"github.com/dipjyoti-metia/incident-investigator/internal/fraudgraph"
	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

func main() {
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		fmt.Fprintln(os.Stderr, "ANTHROPIC_API_KEY is not set; live smoke was not sent")
		os.Exit(2)
	}
	ctx := context.Background()
	haiku := mustModel(ctx, env("MODEL_HAIKU", "claude-haiku-5-5"))
	sonnet := mustModel(ctx, env("MODEL_SONNET", "claude-sonnet-5-5"))
	opus := mustModel(ctx, env("MODEL_OPUS", "claude-opus-5-5"))
	rep, err := eval.Run(ctx, mustFault("poisonMessage"), graph.Models{Haiku: haiku, Sonnet: sonnet, Opus: opus})
	if err != nil {
		fail(err)
	}
	fmt.Printf("investigation fault=%s pass=%v prompt_tokens=%d output_tokens=%d\n", rep.Fault, rep.Passed, rep.PromptTokens, rep.OutputTokens)

	froot, err := fraudgraph.Build(fraudgraph.Options{Model: sonnet, Secret: []byte("smoke"), Client: &remediate.Memory{}})
	if err != nil {
		fail(err)
	}
	p, o := runCase(ctx, "fraud", "analyst", "visa_new_device", froot, `{"pattern":"visa_new_device"}`)
	fmt.Printf("fraud pattern=visa_new_device prompt_tokens=%d output_tokens=%d\n", p, o)

	droot, err := disputegraph.Build(disputegraph.Options{Model: sonnet, Secret: []byte("smoke"), Client: &remediate.Memory{}})
	if err != nil {
		fail(err)
	}
	p, o = runCase(ctx, "dispute", "analyst", "dsp-fraud-small", droot, `{"id":"dsp-fraud-small"}`)
	fmt.Printf("dispute id=dsp-fraud-small prompt_tokens=%d output_tokens=%d\n", p, o)
}

func runCase(ctx context.Context, app, user, sid string, root agent.Agent, text string) (int32, int32) {
	svc := session.InMemoryService()
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: app, UserID: user, SessionID: sid}); err != nil {
		fail(err)
	}
	r, err := runner.New(runner.Config{AppName: app, Agent: root, SessionService: svc})
	if err != nil {
		fail(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(text)}}
	p, o, interrupt := consume(r.Run(ctx, user, sid, msg, agent.RunConfig{}))
	if interrupt != "" {
		reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
			ID: interrupt, Name: workflow.WorkflowInputFunctionCallName, Response: map[string]any{"approved": "true", "approver": "smoke"},
		}}}}
		p2, o2, _ := consume(r.Run(ctx, user, sid, reply, agent.RunConfig{}))
		p += p2
		o += o2
	}
	return p, o
}

func consume(seq func(yield func(*session.Event, error) bool)) (prompt, output int32, interrupt string) {
	for ev, err := range seq {
		if err != nil {
			fail(err)
		}
		if ev == nil {
			continue
		}
		if ev.UsageMetadata != nil {
			prompt += ev.UsageMetadata.PromptTokenCount
			output += ev.UsageMetadata.CandidatesTokenCount
		}
		if ev.RequestedInput != nil {
			interrupt = ev.RequestedInput.InterruptID
		}
	}
	return prompt, output, interrupt
}

func mustModel(ctx context.Context, id string) model.LLM {
	m, err := anthropicmodel.NewModel(ctx, id, anthropicmodel.ClientConfig{Backend: anthropicmodel.BackendAnthropic})
	if err != nil {
		fail(err)
	}
	return m
}

func mustFault(name string) domain.Fault {
	f, ok := domain.FaultByName(name)
	if !ok {
		fail(fmt.Errorf("unknown fault %s", name))
	}
	return f
}

func env(k, f string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return f
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
