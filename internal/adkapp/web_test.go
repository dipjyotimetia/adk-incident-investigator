package adkapp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

func TestWebAPIPausesThenApproves(t *testing.T) {
	t.Setenv("INVESTIGATOR_MODEL", "mock")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("STUB_FAULT", "poisonMessage")
	t.Setenv("REMEDIATION_URL", "")
	t.Setenv("SESSION_DSN", "file:"+filepath.Join(t.TempDir(), "sessions.db")+"?_pragma=busy_timeout(5000)")
	for _, key := range []string{"MCP_TRACES_URL", "MCP_METRICS_URL", "MCP_LOGS_URL", "MCP_KAFKA_URL", "MCP_FLAGS_URL", "PAYMENTS_URL"} {
		t.Setenv(key, "")
	}

	app, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	errc := make(chan error, 1)
	go func() {
		errc <- full.NewLauncher().Execute(ctx, &launcher.Config{
			SessionService: app.Sessions,
			AgentLoader:    app.Loader,
		}, WebArgs("127.0.0.1", port, "http://127.0.0.1:"+itoa(port)))
	}()

	base := "http://127.0.0.1:" + itoa(port)
	waitReady(t, base+"/health")

	var apps []string
	getJSON(t, base+"/api/list-apps", &apps)
	want := map[string]bool{"incident_investigator": false, "fraud_rule_proposer": false, "card_dispute_resolver": false}
	for _, name := range apps {
		if _, ok := want[name]; ok {
			want[name] = true
		}
	}
	for name, seen := range want {
		if !seen {
			t.Fatalf("list-apps %v missing %s", apps, name)
		}
	}

	var created struct {
		ID string `json:"id"`
	}
	postJSON(t, base+"/api/apps/incident_investigator/users/user/sessions", map[string]any{}, &created)
	if created.ID == "" {
		t.Fatal("session id is empty")
	}

	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(`{"alertname":"SettlementDLQDepth","service":"settlement","summary":"DLQ depth is above zero"}`)}}
	paused := run(t, base, created.ID, msg)
	interrupt := interruptID(paused)
	if interrupt == "" {
		t.Fatalf("run did not pause: %+v", paused)
	}
	if app.Writes.Len() != 0 {
		t.Fatalf("write before approval: %d", app.Writes.Len())
	}

	reply := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID:       interrupt,
		Name:     workflow.WorkflowInputFunctionCallName,
		Response: map[string]any{"approved": "true", "approver": "dipjyoti"},
	}}}}
	resumed := run(t, base, created.ID, reply)
	if !sawExecute(resumed) {
		t.Fatalf("resume did not execute: %+v", resumed)
	}
	if app.Writes.Len() != 1 {
		t.Fatalf("writes %d", app.Writes.Len())
	}
	call := app.Writes.Calls[0]
	if call.Action != "replay-dlq" || call.Token == "" {
		t.Fatalf("remediation %+v", call)
	}
	if app.Writes.Calls[0].IncidentID == "" {
		t.Fatal("audit call has no incident id")
	}
}

func itoa(n int) string {
	return strconvItoa(n)
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func waitReady(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("server did not become ready: %v", last)
}

func getJSON(t *testing.T, url string, out any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", url, resp.StatusCode, data)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("decode %s: %v body %s", url, err, data)
	}
}

func postJSON(t *testing.T, url string, body, out any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s: %d %s", url, resp.StatusCode, data)
	}
	if out == nil {
		return
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("decode %s: %v body %s", url, err, data)
	}
}

type restEvent struct {
	Author         string `json:"author"`
	Output         any    `json:"output"`
	RequestedInput *struct {
		InterruptID string `json:"interruptId"`
	} `json:"requestedInput"`
	LongRunningToolIDs []string `json:"longRunningToolIds"`
}

func run(t *testing.T, base, sid string, msg *genai.Content) []restEvent {
	t.Helper()
	var events []restEvent
	postJSON(t, base+"/api/run", map[string]any{
		"appName":    "incident_investigator",
		"userId":     "user",
		"sessionId":  sid,
		"newMessage": msg,
	}, &events)
	return events
}

func interruptID(events []restEvent) string {
	for _, ev := range events {
		if ev.RequestedInput != nil && ev.RequestedInput.InterruptID != "" {
			return ev.RequestedInput.InterruptID
		}
		if len(ev.LongRunningToolIDs) > 0 {
			return ev.LongRunningToolIDs[0]
		}
	}
	return ""
}

func sawExecute(events []restEvent) bool {
	for _, ev := range events {
		if ev.Author == "execute_action" {
			return true
		}
		b, _ := json.Marshal(ev.Output)
		if bytes.Contains(b, []byte(`"executed":true`)) || bytes.Contains(b, []byte(`"audit_id"`)) {
			return true
		}
	}
	return false
}
