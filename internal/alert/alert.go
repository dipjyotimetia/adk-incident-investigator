// Package alert parses an Alertmanager webhook into the investigator's intake text.
package alert

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Webhook is the subset of an Alertmanager notification this service reads.
type Webhook struct {
	Receiver string  `json:"receiver"`
	Status   string  `json:"status"`
	Alerts   []Alert `json:"alerts"`
}

// Alert is one firing or resolved alert.
type Alert struct {
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    time.Time         `json:"startsAt"`
	Fingerprint string            `json:"fingerprint"`
}

// Intake is the JSON the graph's intake node understands.
type Intake struct {
	Alertname  string `json:"alertname"`
	Service    string `json:"service"`
	Severity   string `json:"severity"`
	Summary    string `json:"summary"`
	StartsAt   string `json:"starts_at"`
	IncidentID string `json:"incident_id"`
	Status     string `json:"status"`
}

// Parse turns a webhook body into one intake document.
// A body that is already an intake object is returned as-is.
func Parse(body []byte) (Intake, error) {
	body = []byte(strings.TrimSpace(string(body)))
	if len(body) == 0 {
		return Intake{}, fmt.Errorf("empty alert body")
	}
	var hook Webhook
	if err := json.Unmarshal(body, &hook); err != nil {
		return Intake{}, fmt.Errorf("alert JSON: %w", err)
	}
	if len(hook.Alerts) == 0 {
		var in Intake
		if err := json.Unmarshal(body, &in); err != nil {
			return Intake{}, err
		}
		if in.Summary == "" && in.Alertname == "" {
			return Intake{}, fmt.Errorf("alert has no alerts and no summary")
		}
		if in.IncidentID == "" {
			in.IncidentID = in.Alertname + "|" + in.Service
		}
		return in, nil
	}
	a := hook.Alerts[0]
	in := Intake{
		Alertname: a.Labels["alertname"],
		Service:   a.Labels["service"],
		Severity:  a.Labels["severity"],
		Summary:   a.Annotations["summary"],
		Status:    a.Status,
	}
	if !a.StartsAt.IsZero() {
		in.StartsAt = a.StartsAt.UTC().Format(time.RFC3339)
	}
	if in.Summary == "" {
		in.Summary = in.Alertname
	}
	in.IncidentID = a.Fingerprint
	if in.IncidentID == "" {
		in.IncidentID = in.Alertname + "|" + in.Service + "|" + in.StartsAt
	}
	return in, nil
}
