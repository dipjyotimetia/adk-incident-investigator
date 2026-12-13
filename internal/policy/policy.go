// Package policy is the deterministic allow-list in front of human approval.
// Model-supplied risk tiers are ignored. The catalogue tier wins.
package policy

import (
	"fmt"
	"strings"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/token"
)

// Decision is what the policy_check node routes on.
type Decision struct {
	Route   string // needs_approval or no_action
	Action  string
	Tier    int
	Reason  string
	Args    map[string]any
	ArgHash string
}

// Decide validates an action id and its arguments.
func Decide(action string, args map[string]any) Decision {
	if args == nil {
		args = map[string]any{}
	}
	spec, ok := domain.ActionByID(action)
	if !ok || spec.Tier == 0 {
		reason := "action is not an allow-listed state change"
		if action == "none" || action == "" {
			reason = "no state-changing action proposed"
		}
		return Decision{Route: "no_action", Action: action, Reason: reason, Args: args, ArgHash: token.ArgsHash(args)}
	}
	if err := validateArgs(action, args); err != nil {
		return Decision{Route: "no_action", Action: action, Tier: spec.Tier, Reason: err.Error(), Args: args, ArgHash: token.ArgsHash(args)}
	}
	return Decision{
		Route:   "needs_approval",
		Action:  action,
		Tier:    spec.Tier,
		Reason:  spec.Summary,
		Args:    args,
		ArgHash: token.ArgsHash(args),
	}
}

func validateArgs(action string, args map[string]any) error {
	switch action {
	case "toggle-flag":
		name, _ := args["name"].(string)
		if !domain.FlagNames()[name] {
			return fmt.Errorf("toggle-flag name %q is not allow-listed", name)
		}
		if _, ok := args["enabled"].(bool); !ok {
			return fmt.Errorf("toggle-flag requires boolean enabled")
		}
	case "restart-service", "pause-consumer", "resume-consumer":
		svc, _ := args["service"].(string)
		if !domain.Services[svc] {
			return fmt.Errorf("%s service %q is not allow-listed", action, svc)
		}
	case "scale-consumer":
		svc, _ := args["service"].(string)
		if svc == "" {
			svc = "settlement"
		}
		if !domain.Services[svc] {
			return fmt.Errorf("scale-consumer service %q is not allow-listed", svc)
		}
		n, ok := asInt(args["replicas"])
		if !ok || n < 1 || n > 8 {
			return fmt.Errorf("scale-consumer replicas must be from 1 to 8")
		}
	case "replay-dlq":
		topic, _ := args["topic"].(string)
		if topic == "" {
			topic = "payments.dlq"
		}
		if topic != "payments.dlq" {
			return fmt.Errorf("replay-dlq topic %q is not allow-listed", topic)
		}
		if flag, _ := args["disable_flag"].(string); flag != "" && !domain.FlagNames()[flag] {
			return fmt.Errorf("replay-dlq disable_flag %q is not allow-listed", flag)
		}
	case "run-saga-compensation":
		if reason, _ := args["reason"].(string); reason == "" {
			return fmt.Errorf("run-saga-compensation requires a reason")
		}
	case "rollback-config":
		return nil
	case "activate-rule-shadow":
		name, _ := args["name"].(string)
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("activate-rule-shadow requires a rule name")
		}
		mode, _ := args["mode"].(string)
		if mode == "" {
			mode = "shadow"
		}
		if mode != "shadow" {
			return fmt.Errorf("rules can only be activated in shadow mode, got %q", mode)
		}
		when, _ := args["when"].([]any)
		if len(when) == 0 {
			return fmt.Errorf("activate-rule-shadow requires when clauses")
		}
	case "provisional-credit", "refund", "chargeback", "deny-dispute":
		id, _ := args["dispute_id"].(string)
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("%s requires dispute_id", action)
		}
		if action == "deny-dispute" {
			return nil
		}
		n, ok := asInt(args["amount_cents"])
		if !ok || n <= 0 || n > 1_000_000_00 {
			return fmt.Errorf("%s amount_cents must be a positive amount", action)
		}
	default:
		return fmt.Errorf("unhandled action %q", action)
	}
	return nil
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), n == float64(int(n))
	default:
		return 0, false
	}
}
