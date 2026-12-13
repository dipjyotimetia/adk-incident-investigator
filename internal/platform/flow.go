// Package platform is the shared ADK graph shell: routing, the human-approval
// pause, and the single-turn model node. Agents decide. These helpers do not
// call a write API.
package platform

import (
	"fmt"

	"github.com/dipjyoti-metia/incident-investigator/internal/jsonx"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/workflow"
)

// Route emits one route and forwards its input unchanged.
func Route(name string, pick func(ctx agent.Context, in any) (string, error)) workflow.Node {
	return workflow.NewEmittingFunctionNode[any, any](name,
		func(ctx agent.Context, in any, emit func(*session.Event) error) (any, error) {
			r, err := pick(ctx, in)
			if err != nil {
				return nil, err
			}
			ev := session.NewEvent(ctx, ctx.InvocationID())
			ev.Routes = []string{r}
			ev.Output = in
			return nil, emit(ev)
		}, workflow.NodeConfig{})
}

// Pass forwards its input.
func Pass(name string) workflow.Node {
	return workflow.NewFunctionNode[any, any](name, func(_ agent.Context, in any) (any, error) { return in, nil }, workflow.NodeConfig{})
}

// Approval pauses for a person. The interrupt id is stable across re-entry.
// The reply is returned with the original proposal attached. Claude never
// sees a write tool here; the next code node decides whether to execute.
func Approval(name string, message func(in any) string) workflow.Node {
	if message == nil {
		message = func(any) string { return "Approve this proposal?" }
	}
	rerun := true
	return workflow.NewEmittingFunctionNode[any, any](name,
		func(ctx agent.Context, in any, emit func(*session.Event) error) (any, error) {
			reply, err := workflow.ResumeOrRequestInput(ctx, emit, session.RequestInput{
				InterruptID: "approve-" + ctx.InvocationID(),
				Message:     message(in),
				Payload:     in,
			})
			if err != nil {
				return nil, err
			}
			approved, approver := replyFields(reply)
			return map[string]any{"approved": approved, "approver": approver, "proposal": in}, nil
		}, workflow.NodeConfig{RerunOnResume: &rerun})
}

func replyFields(reply any) (approved, approver string) {
	switch m := reply.(type) {
	case map[string]any:
		return text(m["approved"]), text(m["approver"])
	case string:
		if parsed := jsonx.ParseObject(m); parsed != nil {
			return text(parsed["approved"]), text(parsed["approver"])
		}
		return text(m), ""
	default:
		return text(reply), ""
	}
}

func text(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// LLM builds a single-turn agent node. Pass tools only to read-only nodes.
func LLM(name, description, instruction string, m model.LLM, tools []tool.Tool, sets []tool.Toolset) (workflow.Node, error) {
	a, err := llmagent.New(llmagent.Config{
		Name:        name,
		Description: description,
		Instruction: instruction,
		Model:       m,
		Tools:       tools,
		Toolsets:    sets,
	})
	if err != nil {
		return nil, err
	}
	retry := workflow.DefaultRetryConfig()
	retry.MaxAttempts = 3
	return workflow.NewAgentNode(a, workflow.NodeConfig{RetryConfig: retry})
}

// StateInt reads an integer session value. JSON session stores may return float64.
func StateInt(ctx agent.Context, key string) int {
	v, err := ctx.State().Get(key)
	if err != nil {
		return 0
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

// StateString reads a session value as text.
func StateString(ctx agent.Context, key string) string {
	v, err := ctx.State().Get(key)
	if err != nil || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
