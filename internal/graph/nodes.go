package graph

import (
	"github.com/dipjyoti-metia/incident-investigator/internal/tools"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/workflow"
)

// Models assigns a model to each role. Haiku triages and gathers evidence,
// Sonnet hypothesises, proposes and writes the postmortem, and Opus verifies.
type Models struct {
	Haiku  model.LLM
	Sonnet model.LLM
	Opus   model.LLM
}

// For returns the model for a node name.
func (m Models) For(name string) model.LLM {
	switch name {
	case "hypothesise", "propose_action", "postmortem":
		if m.Sonnet != nil {
			return m.Sonnet
		}
	case "verify":
		if m.Opus != nil {
			return m.Opus
		}
	}
	if m.Haiku != nil {
		return m.Haiku
	}
	return m.Sonnet
}

// ModelNodes builds the nine Claude slots. Evidence nodes receive tools.
// Every other slot is constructed with a nil tool list.
func ModelNodes(m Models, byNode map[string][]tool.Tool, sets map[string][]tool.Toolset) (Nodes, error) {
	inst := Instructions()
	desc := Descriptions()
	one := func(name string) (workflow.Node, error) {
		return LLM(name, desc[name], inst[name], m.For(name), byNode[name], sets[name])
	}
	var n Nodes
	var err error
	if n.Triage, err = one("triage"); err != nil {
		return n, err
	}
	if n.Traces, err = one("traces_evidence"); err != nil {
		return n, err
	}
	if n.Metrics, err = one("metrics_evidence"); err != nil {
		return n, err
	}
	if n.Logs, err = one("logs_evidence"); err != nil {
		return n, err
	}
	if n.Kafka, err = one("kafka_evidence"); err != nil {
		return n, err
	}
	if n.Flags, err = one("flags_evidence"); err != nil {
		return n, err
	}
	if n.Hypothesise, err = one("hypothesise"); err != nil {
		return n, err
	}
	if n.Verify, err = one("verify"); err != nil {
		return n, err
	}
	if n.Propose, err = one("propose_action"); err != nil {
		return n, err
	}
	if n.Postmortem, err = one("postmortem"); err != nil {
		return n, err
	}
	return n, nil
}

// StubModelNodes is the CI wiring: one mock model and read-only function tools.
func StubModelNodes(m model.LLM, fault string) (Nodes, error) {
	stubs, err := tools.Stubs(fault)
	if err != nil {
		return Nodes{}, err
	}
	return ModelNodes(Models{Haiku: m, Sonnet: m, Opus: m}, stubs, nil)
}

// NodeNames are the model slots, in graph order, for eval reports.
func NodeNames() []string {
	return []string{
		"triage", "traces_evidence", "metrics_evidence", "logs_evidence", "kafka_evidence", "flags_evidence",
		"hypothesise", "verify", "propose_action", "postmortem",
	}
}

// EvidenceNodes lists the only slots that may hold tools.
func EvidenceNodes() []string {
	return []string{"traces_evidence", "metrics_evidence", "logs_evidence", "kafka_evidence", "flags_evidence"}
}
