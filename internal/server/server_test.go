package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"google.golang.org/adk/v2/session"
)

func TestWebhookPausesUntilDecision(t *testing.T) {
	ctx := context.Background()
	m := mockmodel.New()
	nodes, err := graph.StubModelNodes(m, "poisonMessage")
	if err != nil {
		t.Fatal(err)
	}
	sink := &remediate.Memory{}
	agent, err := graph.Build(nodes, graph.Options{Client: sink, Secret: []byte("test-secret"), Now: func() time.Time { return time.Unix(1_700_000_000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{Service: session.InMemoryService(), Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	body := []byte(`{"receiver":"investigator","status":"firing","alerts":[{"status":"firing","labels":{"alertname":"SettlementDLQDepth","service":"settlement","severity":"page"},"annotations":{"summary":"DLQ is non-empty"},"fingerprint":"abc123"}]}`)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhook/alertmanager?wait=1", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("webhook %d %s", rec.Code, rec.Body.String())
	}
	var view View
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Status != "awaiting_approval" || sink.Len() != 0 {
		t.Fatalf("view %+v writes %d", view, sink.Len())
	}
	decision := []byte(`{"approved":true,"approver":"dipjyoti"}`)
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/investigations/"+view.SessionID+"/decision", bytes.NewReader(decision))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("decision %d %s", rec.Code, rec.Body.String())
	}
	if sink.Len() != 1 || sink.Calls[0].Action != "replay-dlq" {
		t.Fatalf("calls %+v", sink.Calls)
	}
	ui := httptest.NewRequestWithContext(ctx, http.MethodGet, "/ui/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, ui)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("Payments incident investigator")) {
		t.Fatalf("ui %d %s", rec.Code, rec.Body.String())
	}
}
