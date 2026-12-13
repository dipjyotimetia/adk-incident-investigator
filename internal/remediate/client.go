// Package remediate is the only write path. Graph code calls Client after
// a human approval; model nodes never receive an implementation.
package remediate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// Request is one allow-listed change.
type Request struct {
	IncidentID string         `json:"incident_id"`
	Action     string         `json:"action"`
	Args       map[string]any `json:"args"`
	Token      string         `json:"approval_token"`
	DryRun     bool           `json:"dry_run"`
	Rollback   bool           `json:"rollback"`
}

// Result is the API's acknowledgement. The token is never echoed.
type Result struct {
	Applied bool   `json:"applied"`
	DryRun  bool   `json:"dry_run"`
	Detail  string `json:"detail"`
	AuditID string `json:"audit_id"`
}

// Client applies an already-authorised request.
type Client interface {
	Apply(ctx context.Context, req Request) (Result, error)
}

// Memory records calls for tests.
type Memory struct {
	mu    sync.Mutex
	Calls []Request
	Err   error
}

func (m *Memory) Apply(_ context.Context, req Request) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, req)
	if m.Err != nil {
		return Result{}, m.Err
	}
	return Result{Applied: !req.DryRun, DryRun: req.DryRun, Detail: req.Action, AuditID: fmt.Sprintf("mem-%d", len(m.Calls))}, nil
}

func (m *Memory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Calls)
}

// HTTPClient calls the remediation API.
type HTTPClient struct {
	BaseURL string
	HTTP    *http.Client
}

func (h HTTPClient) Apply(ctx context.Context, req Request) (Result, error) {
	if h.BaseURL == "" {
		return Result{}, fmt.Errorf("REMEDIATION_URL is empty")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Result{}, fmt.Errorf("marshal remediation request: %w", err)
	}
	httpClient := h.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, h.BaseURL+"/v1/remediation/actions", bytes.NewReader(body))
	if err != nil {
		return Result{}, fmt.Errorf("build remediation request: %w", err)
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(r)
	if err != nil {
		return Result{}, fmt.Errorf("call remediation API: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, fmt.Errorf("read remediation response: %w", err)
	}
	if resp.StatusCode >= 300 {
		return Result{}, fmt.Errorf("remediation API %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	var out Result
	if err := json.Unmarshal(b, &out); err != nil {
		return Result{}, fmt.Errorf("decode remediation response: %w", err)
	}
	return out, nil
}
