package graph

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/tools"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestLiveScenarioPoolExhaustion(t *testing.T) {
	base := os.Getenv("PAYMENTS_URL")
	if base == "" {
		base = "http://127.0.0.1:18090"
	}
	ctx := context.Background()
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Skip("payments not running on " + base)
	}
	_ = resp.Body.Close()

	live, err := tools.Live(base, "", "")
	if err != nil {
		t.Fatal(err)
	}
	m := mockmodel.New()
	nodes, err := ModelNodes(Models{Haiku: m, Sonnet: m, Opus: m}, live, nil)
	if err != nil {
		t.Fatal(err)
	}
	sink := &remediate.Memory{}
	root, err := Build(nodes, Options{Client: sink, Secret: []byte("test-secret"), Now: func() time.Time {
		return time.Unix(1_700_000_000, 0)
	}})
	if err != nil {
		t.Fatal(err)
	}
	svc := session.InMemoryService()
	if _, err := svc.Create(ctx, &session.CreateRequest{AppName: "t", UserID: "u", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(runner.Config{AppName: "t", Agent: root, SessionService: svc})
	if err != nil {
		t.Fatal(err)
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(
		`{"alertname":"CheckoutErrorBudgetBurn","service":"checkout","summary":"burn","fingerprint":"live-pool"}`)}}
	var payload map[string]any
	for e, err := range r.Run(ctx, "u", "s", msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if e != nil && e.RequestedInput != nil {
			switch v := e.RequestedInput.Payload.(type) {
			case map[string]any:
				payload = v
			default:
				b, _ := json.Marshal(v)
				_ = json.Unmarshal(b, &payload)
			}
		}
	}
	if payload == nil {
		t.Fatal("expected approval pause")
	}
	fault, _ := payload["fault"].(string)
	action, _ := payload["action"].(string)
	if fault != "ledgerDbLockContention" || action != "restart-service" {
		t.Fatalf("proposal fault=%s action=%s payload=%v", fault, action, payload)
	}
}
