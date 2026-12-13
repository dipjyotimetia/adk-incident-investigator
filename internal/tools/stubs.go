package tools

import (
	"encoding/json"
	"fmt"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
)

// Query is the shared read-only tool input. Schemas stay free of numeric bounds
// so they survive Claude's structured-tool validation.
type Query struct {
	Query    string `json:"query" jsonschema:"the service, alert name, or trace id to look up"`
	Lookback string `json:"lookback" jsonschema:"window such as 15m"`
}

// Finding is a cited observation. It is not a root-cause conclusion.
type Finding struct {
	Ref       string `json:"ref"`
	Claim     string `json:"claim"`
	Component string `json:"component"`
	Signal    string `json:"signal"`
}

// Stubs returns read-only function tools keyed by evidence node name.
// fault is the injected scenario the tools will cite. Empty means a healthy system.
func Stubs(fault string) (map[string][]tool.Tool, error) {
	f, _ := domain.FaultByName(fault)
	specs := []struct {
		node, name, desc string
		build            func() Finding
	}{
		{"traces_evidence", "query_traces", "Read Jaeger-style traces. Read-only.", func() Finding {
			return Finding{Ref: "trace:" + fault, Claim: symptom(f, "span error"), Component: orUnknown(f.Component), Signal: fault}
		}},
		{"metrics_evidence", "query_metrics", "Query Prometheus SLIs. Read-only.", func() Finding {
			return Finding{Ref: "prom:settlement_dlq_depth", Claim: symptom(f, "metric"), Component: orUnknown(f.Component), Signal: fault}
		}},
		{"logs_evidence", "search_logs", "Search application logs. Read-only.", func() Finding {
			return Finding{Ref: "log:payments", Claim: symptom(f, "log line"), Component: orUnknown(f.Component), Signal: fault}
		}},
		{"kafka_evidence", "kafka_consumer_state", "Read consumer lag and DLQ depth. Read-only.", func() Finding {
			return Finding{Ref: "kafka:payments.dlq", Claim: symptom(f, "kafka"), Component: "settlement", Signal: fault}
		}},
		{"flags_evidence", "list_flags", "Read feature-flag state. Read-only.", func() Finding {
			if fault == "" {
				return Finding{Ref: "flags", Claim: "no fault flags enabled", Component: "flagd", Signal: ""}
			}
			return Finding{Ref: "flags:" + fault, Claim: fault + " is enabled", Component: "flagd", Signal: fault}
		}},
	}
	out := map[string][]tool.Tool{}
	for _, spec := range specs {
		finding := spec.build()
		t, err := functiontool.New(functiontool.Config{Name: spec.name, Description: spec.desc},
			func(_ agent.Context, _ Query) (Finding, error) { return finding, nil })
		if err != nil {
			return nil, fmt.Errorf("stub tool %s: %w", spec.name, err)
		}
		out[spec.node] = []tool.Tool{t}
	}
	return out, nil
}

func symptom(f domain.Fault, kind string) string {
	if f.Name == "" {
		return kind + ": no error signal in the last 15m"
	}
	b, _ := json.Marshal(map[string]string{"fault": f.Name, "mechanism": f.Mechanism, "symptom": f.Symptom, "kind": kind})
	return string(b)
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// Names of every read-only tool this process can expose.
func ReadOnlyNames() []string {
	return []string{"query_traces", "query_metrics", "search_logs", "kafka_consumer_state", "list_flags"}
}
