// Package fraudgraph proposes a detection rule, backtests it, and asks an
// analyst before storing it. Activation is shadow mode only.
package fraudgraph

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/jsonx"
	"github.com/dipjyoti-metia/incident-investigator/internal/platform"
	"github.com/dipjyoti-metia/incident-investigator/internal/policy"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/rules"
	"github.com/dipjyoti-metia/incident-investigator/internal/synth"
	"github.com/dipjyoti-metia/incident-investigator/internal/token"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/workflowagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/adk/v2/workflow"
)

// Options configures writes. The zero value never calls the remediation API.
type Options struct {
	Client remediate.Client
	Secret []byte
	Now    func() time.Time
	Tools  []tool.Tool
	Model  model.LLM
}

// Build wires the fraud-rule graph.
func Build(opt Options) (agent.Agent, error) {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Model == nil {
		return nil, fmt.Errorf("fraud graph requires a model")
	}
	tools := opt.Tools
	var err error
	if tools == nil {
		tools, err = DefaultTools()
		if err != nil {
			return nil, err
		}
	}
	observe, err := platform.LLM("pattern_evidence", "Read the training window", observeInstr, opt.Model, tools, nil)
	if err != nil {
		return nil, err
	}
	propose, err := platform.LLM("propose_rule", "Propose one detection rule", proposeInstr, opt.Model, nil, nil)
	if err != nil {
		return nil, err
	}
	intake := workflow.NewFunctionNode[any, any]("intake", intakeFn, workflow.NodeConfig{})
	parse := platform.Route("parse_rule", parseRule)
	backtest := platform.Route("backtest", runBacktest)
	policyNode := policyNode()
	approval := platform.Approval("human_approval", func(in any) string {
		m := jsonx.AsMap(in)
		return fmt.Sprintf("Approve shadow rule %s? Precision %s friction %s. This does not block customers.",
			jsonx.Field(m, "name"), jsonx.Field(jsonx.AsMap(m["metrics"]), "precision"), jsonx.Field(jsonx.AsMap(m["metrics"]), "customer_friction"))
	})
	gate := platform.Route("approval_gate", func(_ agent.Context, in any) (string, error) {
		if jsonx.Truthy(jsonx.AsMap(in)["approved"]) {
			return "approved", nil
		}
		return "rejected", nil
	})
	execute := workflow.NewFunctionNode[any, any]("execute_action", func(ctx agent.Context, in any) (any, error) {
		return execute(ctx, opt, in)
	}, workflow.NodeConfig{})
	report := platform.Pass("report")

	eb := workflow.NewEdgeBuilder()
	eb.Add(workflow.Start, intake).Add(intake, observe).Add(observe, propose).Add(propose, parse)
	eb.AddRoute(parse, backtest, workflow.StringRoute("valid"))
	eb.AddRoute(parse, report, workflow.StringRoute("invalid"))
	eb.AddRoute(backtest, policyNode, workflow.StringRoute("pass"))
	eb.AddRoute(backtest, report, workflow.StringRoute("fail"))
	eb.AddRoute(policyNode, approval, workflow.StringRoute("needs_approval"))
	eb.AddRoute(policyNode, report, workflow.StringRoute("no_action"))
	eb.Add(approval, gate)
	eb.AddRoute(gate, execute, workflow.StringRoute("approved"))
	eb.AddRoute(gate, report, workflow.StringRoute("rejected"))
	eb.Add(execute, report)
	return workflowagent.New(workflowagent.Config{
		Name:        "fraud_rule_proposer",
		Description: "Proposes a shadow-mode fraud rule after a code backtest and analyst approval",
		Edges:       eb.Build(),
	})
}

func intakeFn(ctx agent.Context, in any) (any, error) {
	m := jsonx.AsMap(in)
	pattern := jsonx.Field(m, "pattern")
	if pattern == "" {
		pattern = "visa_new_device"
	}
	_ = ctx.State().Set("pattern_id", pattern)
	_ = ctx.State().Set("incident_id", "rule-"+pattern)
	return map[string]any{"pattern": pattern, "incident_id": "rule-" + pattern}, nil
}

func parseRule(_ agent.Context, in any) (string, error) {
	if _, err := rules.Parse(jsonx.AsMap(in)); err != nil {
		return "invalid", nil
	}
	return "valid", nil
}

func runBacktest(ctx agent.Context, in any) (string, error) {
	rule, err := rules.Parse(jsonx.AsMap(in))
	if err != nil {
		return "fail", nil
	}
	pattern := platform.StateString(ctx, "pattern_id")
	_, hold := synth.Split(pattern)
	var rows []map[string]any
	for _, txn := range hold {
		rows = append(rows, txn.Map())
	}
	metrics := rules.Backtest(rule, rows, func(row map[string]any) bool { return jsonx.Truthy(row["fraud"]) })
	if !rules.PassesGate(metrics) {
		return "fail", nil
	}
	return "pass", nil
}

// The backtest route forwards the model JSON, which has no action yet.
// A following code node must attach the shadow action. Route only picks the
// edge, so the policy node reads the rule from the forwarded proposal and
// builds the action itself.
func policyNode() workflow.Node {
	return workflow.NewEmittingFunctionNode[any, any]("policy_check",
		func(ctx agent.Context, in any, emit func(*session.Event) error) (any, error) {
			rule, err := rules.Parse(jsonx.AsMap(in))
			out := jsonx.Clone(jsonx.AsMap(in))
			if err != nil {
				out["policy_reason"] = err.Error()
				ev := session.NewEvent(ctx, ctx.InvocationID())
				ev.Routes = []string{"no_action"}
				ev.Output = out
				return nil, emit(ev)
			}
			pattern := platform.StateString(ctx, "pattern_id")
			_, hold := synth.Split(pattern)
			var rows []map[string]any
			for _, txn := range hold {
				rows = append(rows, txn.Map())
			}
			metrics := rules.Backtest(rule, rows, func(row map[string]any) bool { return jsonx.Truthy(row["fraud"]) })
			raw, _ := json.Marshal(rule.When)
			var when []any
			_ = json.Unmarshal(raw, &when)
			args := map[string]any{"name": rule.Name, "mode": "shadow", "when": when}
			d := policy.Decide("activate-rule-shadow", args)
			out["action"] = "activate-rule-shadow"
			out["args"] = args
			out["name"] = rule.Name
			out["metrics"] = metrics
			out["risk_tier"] = d.Tier
			out["policy_reason"] = d.Reason
			out["args_hash"] = d.ArgHash
			ev := session.NewEvent(ctx, ctx.InvocationID())
			ev.Routes = []string{d.Route}
			ev.Output = out
			return nil, emit(ev)
		}, workflow.NodeConfig{})
}

func execute(ctx agent.Context, opt Options, in any) (any, error) {
	m := jsonx.AsMap(in)
	if !jsonx.Truthy(m["approved"]) {
		return nil, fmt.Errorf("execute_action refused: no approval")
	}
	proposal := jsonx.AsMap(m["proposal"])
	action := jsonx.Field(proposal, "action")
	args := jsonx.Args(proposal)
	if mode, _ := args["mode"].(string); action == "activate-rule-shadow" && mode != "shadow" {
		return nil, fmt.Errorf("refusing activation mode %q", mode)
	}
	d := policy.Decide(action, args)
	if d.Route != "needs_approval" {
		return nil, fmt.Errorf("refusing %s: %s", action, d.Reason)
	}
	incident := platform.StateString(ctx, "incident_id")
	tok := token.Sign(opt.Secret, incident, action, args, opt.Now())
	out := map[string]any{"action": action, "mode": "shadow", "args_hash": d.ArgHash, "token_redacted": true}
	if opt.Client == nil {
		out["executed"] = true
		return out, nil
	}
	res, err := opt.Client.Apply(ctx, remediate.Request{IncidentID: incident, Action: action, Args: args, Token: tok})
	if err != nil {
		return nil, fmt.Errorf("execute_rule: %w", err)
	}
	out["executed"] = res.Applied
	out["audit_id"] = res.AuditID
	out["detail"] = res.Detail
	return out, nil
}

// DefaultTools are read-only. They expose the training window, not held-out labels.
func DefaultTools() ([]tool.Tool, error) {
	t, err := functiontool.New(functiontool.Config{
		Name:        "query_transactions",
		Description: "Read the labelled training window for an emerging fraud pattern. Read-only. Held-out rows are not returned.",
	}, func(ctx agent.Context, _ struct {
		Query    string `json:"query"`
		Lookback string `json:"lookback"`
	}) (map[string]any, error) {
		pattern := platform.StateString(ctx, "pattern_id")
		return synth.WindowSummary(pattern), nil
	})
	if err != nil {
		return nil, err
	}
	return []tool.Tool{t}, nil
}

const observeInstr = `NODE:pattern_evidence
Call query_transactions once. Describe the emerging pattern with citations. Do not write a rule and do not activate anything.
Reply with one JSON object: {"source":"transactions","findings":[{"claim":"...","ref":"train-window","component":"payments"}],"gaps":[]}`

const proposeInstr = `NODE:propose_rule
Propose one detection rule using only the training-window evidence. You have no tools and you cannot activate the rule.
The rule is a conjunction. Fields: card_brand, amount_cents, merchant_country, channel, device_new, customer_age_days, mcc, auth_count_10m.
Ops: eq, neq, gt, gte, lt, lte. No code, no OR, no regex.
Reply with one JSON object: {"name":"short-name","when":[{"field":"card_brand","op":"eq","value":"visa"}]}`
