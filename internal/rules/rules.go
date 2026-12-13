// Package rules is a closed detection-rule language. A rule is a name plus a
// conjunction of field comparisons. There is no disjunction, no function call,
// and no free-form code.
package rules

import (
	"fmt"
	"strconv"
	"strings"
)

// Fields a clause may name.
var Fields = map[string]bool{
	"card_brand": true, "amount_cents": true, "merchant_country": true,
	"channel": true, "device_new": true, "customer_age_days": true,
	"mcc": true, "auth_count_10m": true, "hour": true, "refunds_7d": true,
	"hop_count": true, "geo_country": true,
}

// Ops a clause may use.
var Ops = map[string]bool{"eq": true, "neq": true, "gt": true, "gte": true, "lt": true, "lte": true}

// Clause is one comparison.
type Clause struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

// Rule is what an analyst can approve. Mode is always shadow at activation.
type Rule struct {
	Name string   `json:"name"`
	When []Clause `json:"when"`
}

// Parse reads the constrained JSON object. Anything else is rejected.
func Parse(m map[string]any) (Rule, error) {
	name := strings.TrimSpace(fmt.Sprint(m["name"]))
	if name == "" || name == "<nil>" {
		return Rule{}, fmt.Errorf("rule name is required")
	}
	raw, ok := m["when"].([]any)
	if !ok || len(raw) == 0 {
		return Rule{}, fmt.Errorf("rule when must be a non-empty list of clauses")
	}
	var clauses []Clause
	for i, item := range raw {
		cm, ok := item.(map[string]any)
		if !ok {
			return Rule{}, fmt.Errorf("clause %d is not an object", i)
		}
		field := strings.TrimSpace(fmt.Sprint(cm["field"]))
		op := strings.TrimSpace(fmt.Sprint(cm["op"]))
		if !Fields[field] {
			return Rule{}, fmt.Errorf("clause %d field %q is not in the rule DSL", i, field)
		}
		if !Ops[op] {
			return Rule{}, fmt.Errorf("clause %d op %q is not in the rule DSL", i, op)
		}
		if _, ok := cm["value"]; !ok || cm["value"] == nil {
			return Rule{}, fmt.Errorf("clause %d value is required", i)
		}
		clauses = append(clauses, Clause{Field: field, Op: op, Value: cm["value"]})
	}
	return Rule{Name: name, When: clauses}, nil
}

// Match reports whether every clause matches the transaction.
func (r Rule) Match(txn map[string]any) bool {
	if len(r.When) == 0 {
		return false
	}
	for _, c := range r.When {
		if !c.match(txn[c.Field]) {
			return false
		}
	}
	return true
}

func (c Clause) match(got any) bool {
	switch c.Op {
	case "eq":
		return same(got, c.Value)
	case "neq":
		return !same(got, c.Value)
	case "gt", "gte", "lt", "lte":
		gn, okg := num(got)
		vn, okv := num(c.Value)
		if !okg || !okv {
			return false
		}
		switch c.Op {
		case "gt":
			return gn > vn
		case "gte":
			return gn >= vn
		case "lt":
			return gn < vn
		default:
			return gn <= vn
		}
	default:
		return false
	}
}

func same(a, b any) bool {
	if ab, ok := boolish(a); ok {
		if bb, ok := boolish(b); ok {
			return ab == bb
		}
	}
	if an, oka := num(a); oka {
		if bn, okb := num(b); okb {
			return an == bn
		}
	}
	return strings.EqualFold(fmt.Sprint(a), fmt.Sprint(b))
}

func boolish(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}
	return false, false
}

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

// Metrics is a backtest on held-out labelled rows.
type Metrics struct {
	TP        int     `json:"tp"`
	FP        int     `json:"fp"`
	FN        int     `json:"fn"`
	Legit     int     `json:"legit"`
	Precision float64 `json:"precision"`
	Recall    float64 `json:"recall"`
	FPR       float64 `json:"false_positive_rate"`
	Friction  float64 `json:"customer_friction"`
}

// Backtest scores a rule. Fraud labels are the ground truth. Friction is the
// share of legitimate payments the rule would alert.
func Backtest(rule Rule, rows []map[string]any, fraud func(map[string]any) bool) Metrics {
	var m Metrics
	for _, row := range rows {
		hit := rule.Match(row)
		bad := fraud(row)
		switch {
		case hit && bad:
			m.TP++
		case hit && !bad:
			m.FP++
			m.Legit++
		case !hit && bad:
			m.FN++
		default:
			m.Legit++
		}
	}
	if m.TP+m.FP > 0 {
		m.Precision = float64(m.TP) / float64(m.TP+m.FP)
	}
	if m.TP+m.FN > 0 {
		m.Recall = float64(m.TP) / float64(m.TP+m.FN)
	}
	if m.Legit > 0 {
		m.FPR = float64(m.FP) / float64(m.Legit)
	}
	m.Friction = m.FPR
	return m
}

// PassesGate is the fixed bar before a person is asked. Recall is reported
// but not gated: a specific rule is not required to catch every fraud type.
func PassesGate(m Metrics) bool {
	return m.TP >= 5 && m.Precision >= 0.85 && m.FPR <= 0.05
}
