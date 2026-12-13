// Package adkapp wires the three agents into one ADK loader for the web UI.
package adkapp

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/dipjyoti-metia/incident-investigator/internal/disputegraph"
	"github.com/dipjyoti-metia/incident-investigator/internal/fraudgraph"
	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/sessionstore"
	"github.com/dipjyoti-metia/incident-investigator/internal/tools"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/mcptoolset"
)

// App is the three agents and the session store the web UI serves.
type App struct {
	Loader   agent.Loader
	Sessions session.Service
	// Writes records remediation calls when REMEDIATION_URL is unset.
	Writes  *remediate.Memory
	Closers []io.Closer
	Mode    string
}

// Close releases MCP clients.
func (a *App) Close() {
	if a == nil {
		return
	}
	for _, c := range a.Closers {
		_ = c.Close()
	}
}

// Open builds the investigator, the fraud proposer, and the dispute resolver.
// Claude is used when ANTHROPIC_API_KEY is set and INVESTIGATOR_MODEL is not mock.
func Open(ctx context.Context) (*App, error) {
	secret := []byte(env("APPROVAL_HMAC_SECRET", "dev-only-change-me"))
	if os.Getenv("ENV") == "production" && string(secret) == "dev-only-change-me" {
		return nil, fmt.Errorf("ENV=production requires APPROVAL_HMAC_SECRET to be a real secret, not the example placeholder")
	}
	dsn := env("SESSION_DSN", "file:adkweb-sessions.db?_pragma=busy_timeout(5000)")
	svc, err := sessionstore.Open(ctx, dsn)
	if err != nil {
		return nil, err
	}
	mode, models, err := models(ctx)
	if err != nil {
		return nil, err
	}
	slog.Info("ADK web model mode", "mode", mode)
	byNode, sets, closers, err := evidence()
	if err != nil {
		return nil, err
	}
	var client remediate.Client
	mem := &remediate.Memory{}
	if base := os.Getenv("REMEDIATION_URL"); base != "" {
		client = remediate.HTTPClient{BaseURL: base}
		mem = nil
		slog.Info("remediation API", "url", base)
	} else {
		client = mem
		slog.Info("REMEDIATION_URL is empty; signed calls are recorded in memory")
	}
	nodes, err := graph.ModelNodes(models, byNode, sets)
	if err != nil {
		return nil, err
	}
	investigator, err := graph.Build(nodes, graph.Options{Client: client, Secret: secret})
	if err != nil {
		return nil, err
	}
	fraud, err := fraudgraph.Build(fraudgraph.Options{Client: client, Secret: secret, Model: models.Sonnet})
	if err != nil {
		return nil, err
	}
	dispute, err := disputegraph.Build(disputegraph.Options{Client: client, Secret: secret, Model: models.Sonnet})
	if err != nil {
		return nil, err
	}
	loader, err := agent.NewMultiLoader(investigator, fraud, dispute)
	if err != nil {
		return nil, err
	}
	slog.Info("ADK web agents", "agents", strings.Join(loader.ListAgents(), ", "))
	slog.Info("ADK web sessions", "dsn", dsn)
	return &App{Loader: loader, Sessions: svc, Writes: mem, Closers: closers, Mode: mode}, nil
}

// WebArgs is the launcher invocation for `web webui api` on port.
// publicOrigin is the origin the browser uses, such as http://127.0.0.1:8088.
func WebArgs(host string, port int, publicOrigin string) []string {
	if host == "" {
		host = "127.0.0.1"
	}
	if publicOrigin == "" {
		publicOrigin = fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	api := strings.TrimRight(publicOrigin, "/") + "/api"
	return []string{
		"web",
		"-host", host,
		"-port", fmt.Sprint(port),
		"-write-timeout", "5m",
		"-read-timeout", "5m",
		"-allow_origins", publicOrigin,
		"-allow_origins", "http://127.0.0.1:" + fmt.Sprint(port),
		"-allow_origins", "http://localhost:" + fmt.Sprint(port),
		"webui",
		"-api_server_address", api,
		"api",
		"-webui_address", publicOrigin,
		"-include_debug_api",
	}
}

func models(ctx context.Context) (string, graph.Models, error) {
	mode := os.Getenv("INVESTIGATOR_MODEL")
	if mode == "" && os.Getenv("ANTHROPIC_API_KEY") == "" {
		mode = "mock"
	}
	if mode == "mock" || os.Getenv("ANTHROPIC_API_KEY") == "" {
		m := model.LLM(mockmodel.New())
		slog.Info("using the mock model; set ANTHROPIC_API_KEY and leave INVESTIGATOR_MODEL unset for Claude")
		return "mock", graph.Models{Haiku: m, Sonnet: m, Opus: m}, nil
	}
	haiku, err := claude(ctx, env("MODEL_HAIKU", "claude-haiku-5-5"))
	if err != nil {
		return "", graph.Models{}, err
	}
	sonnet, err := claude(ctx, env("MODEL_SONNET", "claude-sonnet-5-5"))
	if err != nil {
		return "", graph.Models{}, err
	}
	opus, err := claude(ctx, env("MODEL_OPUS", "claude-opus-5-5"))
	if err != nil {
		return "", graph.Models{}, err
	}
	slog.Info("using Claude", "haiku", haiku.Name(), "sonnet", sonnet.Name(), "opus", opus.Name())
	return "claude", graph.Models{Haiku: haiku, Sonnet: sonnet, Opus: opus}, nil
}

func claude(ctx context.Context, id string) (model.LLM, error) {
	return anthropicmodel.NewModel(ctx, id, anthropicmodel.ClientConfig{Backend: anthropicmodel.BackendAnthropic})
}

func evidence() (map[string][]tool.Tool, map[string][]tool.Toolset, []io.Closer, error) {
	urls := map[string]string{
		"traces_evidence":  os.Getenv("MCP_TRACES_URL"),
		"metrics_evidence": os.Getenv("MCP_METRICS_URL"),
		"logs_evidence":    os.Getenv("MCP_LOGS_URL"),
		"kafka_evidence":   os.Getenv("MCP_KAFKA_URL"),
		"flags_evidence":   os.Getenv("MCP_FLAGS_URL"),
	}
	sets := map[string][]tool.Toolset{}
	var closers []io.Closer
	missing := false
	for node, endpoint := range urls {
		if endpoint == "" {
			missing = true
			continue
		}
		ts, err := mcptoolset.New(mcptoolset.Config{Endpoint: endpoint})
		if err != nil {
			slog.Warn("mcp toolset", "node", node, "err", err)
			missing = true
			continue
		}
		sets[node] = []tool.Toolset{ts}
		if c, ok := ts.(io.Closer); ok {
			closers = append(closers, c)
		}
	}
	if !missing {
		return nil, sets, closers, nil
	}
	var stubs map[string][]tool.Tool
	var err error
	if payments := os.Getenv("PAYMENTS_URL"); payments != "" && os.Getenv("STUB_FAULT") == "" {
		slog.Info("evidence nodes without an MCP URL will read payments directly", "payments_url", payments)
		stubs, err = tools.Live(payments, os.Getenv("JAEGER_URL"), os.Getenv("PROMETHEUS_URL"))
	} else {
		fault := env("STUB_FAULT", "poisonMessage")
		slog.Info("evidence nodes without an MCP URL are using stub tools", "stub_fault", fault)
		stubs, err = tools.Stubs(fault)
	}
	if err != nil {
		return nil, nil, closers, err
	}
	byNode := map[string][]tool.Tool{}
	for node, ts := range stubs {
		if len(sets[node]) == 0 {
			byNode[node] = ts
		}
	}
	return byNode, sets, closers, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
