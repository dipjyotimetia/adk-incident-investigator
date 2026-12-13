package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReadOnlyToolsRoundTrip(t *testing.T) {
	payments := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/spans":
			_, _ = w.Write([]byte(`[{"trace_id":"t1","status":"error","detail":"poisonMessage schema validation failed"}]`))
		case "/metrics":
			_, _ = w.Write([]byte("settlement_dlq_depth 4\n"))
		case "/v1/logs":
			_, _ = w.Write([]byte(`[{"msg":"settle: schema validation failed","level":"error"}]`))
		case "/v1/kafka":
			_, _ = w.Write([]byte(`{"dlq_depth":4,"inbound_lag":1}`))
		case "/v1/flags":
			_, _ = w.Write([]byte(`{"flags":{"poisonMessage":{"defaultVariant":"on"}}}`))
		case "/v1/fraud/window":
			_, _ = w.Write([]byte(`{"pattern_hint":"visa_new_device"}`))
		default:
			if strings.HasPrefix(r.URL.Path, "/v1/disputes/") {
				_, _ = w.Write([]byte(`{"id":"dsp-fraud-small","settlement_status":"settled"}`))
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer payments.Close()
	b := Backend{PaymentsURL: payments.URL}
	for name, server := range Servers(b) {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewServer(Handler(server))
			defer ts.Close()
			client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "0"}, nil)
			session, err := client.Connect(context.Background(), &mcpsdk.StreamableClientTransport{Endpoint: ts.URL + "/mcp"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			listed, err := session.ListTools(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if name == "payments" && len(listed.Tools) != 4 || name != "payments" && len(listed.Tools) != 1 {
				t.Fatalf("tools %+v", listed.Tools)
			}
			toolName := listed.Tools[0].Name
			for _, bad := range []string{"write", "delete", "toggle", "restart", "replay", "apply"} {
				if strings.Contains(toolName, bad) {
					t.Fatalf("writable tool name %s", toolName)
				}
			}
			res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: toolName, Arguments: map[string]any{"query": "settlement", "lookback": "15m"}})
			if err != nil {
				t.Fatal(err)
			}
			if res.IsError {
				t.Fatalf("tool error %+v", res)
			}
			raw, _ := jsonText(res)
			if name == "payments" {
				if !strings.Contains(raw, "visa_new_device") && !strings.Contains(raw, "settled") {
					t.Fatalf("%s body %s", name, raw)
				}
			} else if !strings.Contains(raw, "poison") && !strings.Contains(raw, "dlq") && !strings.Contains(raw, "schema") && name != "metrics" {
				t.Fatalf("%s body %s", name, raw)
			}
		})
	}
}

func jsonText(res *mcpsdk.CallToolResult) (string, error) {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcpsdk.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String(), nil
}
