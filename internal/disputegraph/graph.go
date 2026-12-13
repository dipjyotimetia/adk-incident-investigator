// Package disputegraph drafts a card-dispute decision. Code owns the deadline
// and whether money can move. The model has no write tool.
package disputegraph

import (
	"fmt"
	"strconv"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/jsonx"
	"github.com/dipjyoti-metia/incident-investigator/internal/platform"
	"github.com/dipjyoti-metia/incident-investigator/internal/policy"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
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

const (
	defaultThreshold  = 50000
	defaultConfidence = 0.7
	defaultDeadline   = 90
)

// Options configures thresholds. Zero values use the defaults above.
type Options struct {
	Client          remediate.Client
	Secret          []byte
	Now             func() time.Time
	Model           model.LLM
	Tools           map[string][]tool.Tool
	AmountThreshold int
	MinConfidence   float64
	DeadlineDays    int
}

// Build wires the dispute graph.
func Build(opt Options) (agent.Agent, error) {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.AmountThreshold == 0 {
		opt.AmountThreshold = defaultThreshold
	}
	if opt.MinConfidence == 0 {
		opt.MinConfidence = defaultConfidence
	}
	if opt.DeadlineDays == 0 {
		opt.DeadlineDays = defaultDeadline
	}
	if opt.Model == nil {
		return nil, fmt.Errorf("dispute graph requires a model")
	}
	tools := opt.Tools
	var err error
	if tools == nil {
		tools, err = DefaultTools()
		if err != nil {
			return nil, err
		}
	}
	one := func(name, desc, instr string) (workflow.Node, error) {
		return platform.LLM(name, desc, instr, opt.Model, tools[name], nil)
	}
	txn, err := one("txn_evidence", "Cite the transaction", evidenceInstr("txn_evidence", "query_transactions"))
	if err != nil {
		return nil, err
	}
	settlement, err := one("settlement_evidence", "Cite settlement and the outbox", evidenceInstr("settlement_evidence", "query_settlement"))
	if err != nil {
		return nil, err
	}
	merchant, err := one("merchant_evidence", "Cite the merchant", evidenceInstr("merchant_evidence", "query_merchant"))
	if err != nil {
		return nil, err
	}
	history, err := one("history_evidence", "Cite customer history", evidenceInstr("history_evidence", "query_customer_history"))
	if err != nil {
		return nil, err
	}
	classify, err := one("classify_dispute", "Classify the reason code", classifyInstr)
	if err != nil {
		return nil, err
	}
	draft, err := one("draft_decision", "Draft the outcome with citations", draftInstr)
	if err != nil {
		return nil, err
	}
	intake := workflow.NewFunctionNode[any, any]("intake", func(ctx agent.Context, in any) (any, error) {
		return intakeFn(ctx, opt, in)
	}, workflow.NodeConfig{})
	fanout := platform.Pass("fanout")
	join := workflow.NewJoinNode("gather_evidence")
	deadline := platform.Route("deadline_check", func(ctx agent.Context, _ any) (string, error) {
		raw := platform.StateString(ctx, "dispute_deadline")
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil || !opt.Now().Before(t) {
			return "expired", nil
		}
		return "open", nil
	})
	policyNode := disputePolicy(opt)
	approval := platform.Approval("human_approval", func(in any) string {
		m := jsonx.AsMap(in)
		return fmt.Sprintf("Approve %s for dispute %s amount %s? This moves money only after approval. Deadline %s.",
			jsonx.Field(m, "action"), jsonx.Field(jsonx.Args(m), "dispute_id"), jsonx.Field(jsonx.Args(m), "amount_cents"), jsonx.Field(m, "deadline"))
	})
	gate := platform.Route("approval_gate", func(_ agent.Context, in any) (string, error) {
		if jsonx.Truthy(jsonx.AsMap(in)["approved"]) {
			return "approved", nil
		}
		return "rejected", nil
	})
	stamp := workflow.NewFunctionNode[any, any]("policy_stamp", func(_ agent.Context, in any) (any, error) {
		return map[string]any{"approved": "true", "approver": "policy", "proposal": in}, nil
	}, workflow.NodeConfig{})
	execute := workflow.NewFunctionNode[any, any]("execute_action", func(ctx agent.Context, in any) (any, error) {
		return execute(ctx, opt, in)
	}, workflow.NodeConfig{})
	report := platform.Pass("report")

	eb := workflow.NewEdgeBuilder()
	eb.Add(workflow.Start, intake).Add(intake, fanout)
	eb.AddFanOut(fanout, txn, settlement, merchant, history)
	eb.AddFanIn(join, txn, settlement, merchant, history)
	eb.Add(join, classify).Add(classify, draft).Add(draft, deadline)
	eb.AddRoute(deadline, report, workflow.StringRoute("expired"))
	eb.AddRoute(deadline, policyNode, workflow.StringRoute("open"))
	eb.AddRoute(policyNode, approval, workflow.StringRoute("needs_approval"))
	eb.AddRoute(policyNode, stamp, workflow.StringRoute("auto"))
	eb.AddRoute(policyNode, report, workflow.StringRoute("no_action"))
	eb.Add(approval, gate)
	eb.AddRoute(gate, execute, workflow.StringRoute("approved"))
	eb.AddRoute(gate, report, workflow.StringRoute("rejected"))
	eb.Add(stamp, execute).Add(execute, report)
	return workflowagent.New(workflowagent.Config{
		Name:        "card_dispute_resolver",
		Description: "Drafts a card-dispute outcome. Money moves only through the action API after policy and, when required, a person.",
		Edges:       eb.Build(),
	})
}

func intakeFn(ctx agent.Context, opt Options, in any) (any, error) {
	m := jsonx.AsMap(in)
	id := jsonx.Field(m, "id")
	if id == "" {
		id = jsonx.Field(m, "dispute_id")
	}
	days := 0
	if n, ok := asInt(m["days_since_txn"]); ok {
		days = n
	}
	if d, ok := synth.DisputeByID(id); ok && days == 0 {
		days = d.DaysSinceTxn
	}
	txnTime := opt.Now().Add(-time.Duration(days) * 24 * time.Hour)
	deadline := txnTime.Add(time.Duration(opt.DeadlineDays) * 24 * time.Hour).UTC().Format(time.RFC3339)
	// A scheduler wake reopens this session with the deadline that was stored
	// at intake. Recomputing from the current clock would push the due time
	// forward and deadline_check would not see the case as due.
	if jsonx.Field(m, "wake") == "deadline" {
		if raw := jsonx.Field(m, "deadline"); raw != "" {
			if _, err := time.Parse(time.RFC3339, raw); err == nil {
				deadline = raw
			}
		}
	}
	_ = ctx.State().Set("dispute_id", id)
	_ = ctx.State().Set("dispute_deadline", deadline)
	_ = ctx.State().Set("incident_id", id)
	out := jsonx.Clone(m)
	out["dispute_id"] = id
	out["deadline"] = deadline
	out["days_since_txn"] = days
	return out, nil
}

func disputePolicy(opt Options) workflow.Node {
	return workflow.NewEmittingFunctionNode[any, any]("dispute_policy",
		func(ctx agent.Context, in any, emit func(*session.Event) error) (any, error) {
			m := jsonx.AsMap(in)
			outcome := jsonx.Field(m, "outcome")
			if outcome == "" {
				outcome = jsonx.Field(m, "action")
			}
			confidence := 0.0
			if f, ok := m["confidence"].(float64); ok {
				confidence = f
			}
			amount, _ := asInt(m["amount_cents"])
			id := platform.StateString(ctx, "dispute_id")
			args := map[string]any{"dispute_id": id, "amount_cents": amount}
			action := outcome
			var route string
			switch {
			case outcome == "" || outcome == "escalate":
				route = "no_action"
				action = "none"
			case confidence < opt.MinConfidence || amount > opt.AmountThreshold || outcome == "chargeback":
				route = "needs_approval"
			default:
				route = "auto"
			}
			if route != "no_action" {
				d := policy.Decide(action, args)
				if d.Route != "needs_approval" {
					route = "no_action"
				}
			}
			out := jsonx.Clone(m)
			out["action"] = action
			out["args"] = args
			out["deadline"] = platform.StateString(ctx, "dispute_deadline")
			out["confidence"] = confidence
			ev := session.NewEvent(ctx, ctx.InvocationID())
			ev.Routes = []string{route}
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
	d := policy.Decide(action, args)
	if d.Route != "needs_approval" {
		return nil, fmt.Errorf("refusing %s: %s", action, d.Reason)
	}
	incident := platform.StateString(ctx, "incident_id")
	tok := token.Sign(opt.Secret, incident, action, args, opt.Now())
	out := map[string]any{
		"action": action, "args_hash": d.ArgHash, "token_redacted": true,
		"approver": jsonx.Field(m, "approver"), "dispute_id": jsonx.Field(args, "dispute_id"),
	}
	if opt.Client == nil {
		out["executed"] = true
		return out, nil
	}
	res, err := opt.Client.Apply(ctx, remediate.Request{IncidentID: incident, Action: action, Args: args, Token: tok})
	if err != nil {
		return nil, fmt.Errorf("execute_decision: %w", err)
	}
	out["executed"] = res.Applied
	out["audit_id"] = res.AuditID
	out["detail"] = res.Detail
	return out, nil
}

// DefaultTools read one dispute. They do not reveal the labelled outcome.
func DefaultTools() (map[string][]tool.Tool, error) {
	specs := []struct {
		node, name, ref string
		pick            func(synth.Dispute) map[string]any
	}{
		{"txn_evidence", "query_transactions", "transaction", func(d synth.Dispute) map[string]any {
			return map[string]any{"dispute_id": d.ID, "reason": d.Reason, "narrative": d.Narrative, "amount_cents": d.AmountCents, "authorised_cents": d.AuthorisedCents, "device_new": d.DeviceNew, "days_since_txn": d.DaysSinceTxn}
		}},
		{"settlement_evidence", "query_settlement", "settlement", func(d synth.Dispute) map[string]any {
			return map[string]any{"dispute_id": d.ID, "captured_cents": d.CapturedCents, "settlement_status": d.SettlementStatus, "outbox_event": d.OutboxEvent}
		}},
		{"merchant_evidence", "query_merchant", "merchant", func(d synth.Dispute) map[string]any {
			return map[string]any{"dispute_id": d.ID, "merchant": d.Merchant, "delivered": d.Delivered}
		}},
		{"history_evidence", "query_customer_history", "customer", func(d synth.Dispute) map[string]any {
			return map[string]any{"dispute_id": d.ID, "customer_prior_disputes": d.CustomerPriorDisputes}
		}},
	}
	out := map[string][]tool.Tool{}
	for _, spec := range specs {
		t, err := functiontool.New(functiontool.Config{Name: spec.name, Description: "Read dispute evidence. Read-only."},
			func(ctx agent.Context, _ struct {
				Query    string `json:"query"`
				Lookback string `json:"lookback"`
			}) (map[string]any, error) {
				d, ok := synth.DisputeByID(platform.StateString(ctx, "dispute_id"))
				if !ok {
					return map[string]any{"ref": "unavailable", "claim": "unknown dispute"}, nil
				}
				body := spec.pick(d)
				body["ref"] = spec.ref
				return body, nil
			})
		if err != nil {
			return nil, err
		}
		out[spec.node] = []tool.Tool{t}
	}
	return out, nil
}

func evidenceInstr(node, toolName string) string {
	return "NODE:" + node + "\nCall " + toolName + " once. Cite what you read. Do not decide the dispute and do not move money.\nReply with one JSON object: {\"source\":\"" + node + "\",\"findings\":[{\"claim\":\"...\",\"ref\":\"" + toolName + "\",\"component\":\"payments\"}],\"gaps\":[]}"
}

const classifyInstr = `NODE:classify_dispute
Classify the dispute from the evidence. You have no tools.
Reply with one JSON object: {"reason":"fraud, not_received, duplicate, or incorrect_amount","dispute_id":"...","amount_cents":0,"narrative":"..."}`

const draftInstr = `NODE:draft_decision
Draft one outcome: provisional-credit, refund, chargeback, deny-dispute, or escalate.
Cite the evidence. You have no tools and you cannot move money.
Reply with one JSON object: {"outcome":"...","confidence":0.0,"amount_cents":0,"dispute_id":"...","citations":[]}`

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return int(n), true
	case string:
		i, err := strconv.Atoi(n)
		return i, err == nil
	default:
		return 0, false
	}
}
