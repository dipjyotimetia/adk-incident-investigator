package paydb

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/scenario"
	"github.com/google/uuid"
)

// InsertLog stores one structured log line for the investigator to search.
func (s *Store) InsertLog(ctx context.Context, line scenario.LogLine) error {
	at := line.At
	if at.IsZero() {
		at = s.now()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO logs (id, service, level, msg, trace_id, request_id, version, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		uuid.NewString(), line.Service, line.Level, line.Msg, line.TraceID, line.RequestID, line.Version, at.UTC().Format(time.RFC3339))
	return err
}

// InsertSpan stores one span for the traces tool.
func (s *Store) InsertSpan(ctx context.Context, span scenario.SpanLine) error {
	at := span.At
	if at.IsZero() {
		at = s.now()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO spans (id, trace_id, service, name, status, detail, duration_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		uuid.NewString(), span.TraceID, span.Service, span.Name, span.Status, span.Detail, span.Duration, at.UTC().Format(time.RFC3339))
	return err
}

// InsertDeploy stores one rollout event.
func (s *Store) InsertDeploy(ctx context.Context, d scenario.DeployEvent) error {
	at := d.At
	if at.IsZero() {
		at = s.now()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO deploys (id, service, version, commit_sha, actor, status, changelog, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		uuid.NewString(), d.Service, d.Version, d.CommitSHA, d.Actor, d.Status, d.Changelog, at.UTC().Format(time.RFC3339))
	return err
}

// UpsertMetric stores a named sample the /metrics exposition will include.
func (s *Store) UpsertMetric(ctx context.Context, m scenario.MetricSample) error {
	labels, _ := json.Marshal(m.Labels)
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO metric_samples (id, name, labels, value, created_at) VALUES (?, ?, ?, ?, ?)`),
		uuid.NewString(), m.Name, string(labels), m.Value, s.now().UTC().Format(time.RFC3339))
	return err
}

// ApplyScenario seeds deterministic multi-service telemetry and enables the
// catalogue fault the scenario maps to. Requires DEMO_INJECT at the HTTP layer.
func (s *Store) ApplyScenario(ctx context.Context, id string) (scenario.Scenario, error) {
	sc, ok := scenario.ByID(id)
	if !ok {
		return scenario.Scenario{}, fmt.Errorf("unknown scenario %q", id)
	}
	now := s.now()
	if err := scenario.Apply(ctx, s, sc, now); err != nil {
		return scenario.Scenario{}, err
	}
	if err := s.setActiveScenario(ctx, sc.ID); err != nil {
		return scenario.Scenario{}, err
	}
	return sc, nil
}
