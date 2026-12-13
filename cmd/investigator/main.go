// Command investigator runs the ADK graph and the approval HTTP API.
package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/runhttp"
	"github.com/dipjyoti-metia/incident-investigator/internal/server"
	"github.com/dipjyoti-metia/incident-investigator/internal/sessionstore"
	"github.com/dipjyoti-metia/incident-investigator/internal/tools"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/mcptoolset"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := env("ADDR", ":8080")
	secret := []byte(env("APPROVAL_HMAC_SECRET", "dev-only-change-me"))
	if os.Getenv("ENV") == "production" && string(secret) == "dev-only-change-me" {
		slog.Error("ENV=production requires APPROVAL_HMAC_SECRET to be a real secret, not the example placeholder")
		os.Exit(1)
	}
	dsn := env("SESSION_DSN", "file:sessions.db?_pragma=busy_timeout(5000)")
	svc, err := sessionstore.Open(ctx, dsn)
	if err != nil {
		slog.Error("session store", "err", err)
		os.Exit(1)
	}
	models, err := buildModels(ctx)
	if err != nil {
		slog.Error("build models", "err", err)
		os.Exit(1)
	}
	byNode, sets, closers := toolSources()
	defer func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}()
	nodes, err := graph.ModelNodes(models, byNode, sets)
	if err != nil {
		slog.Error("model nodes", "err", err)
		os.Exit(1)
	}
	client := remediate.HTTPClient{BaseURL: os.Getenv("REMEDIATION_URL")}
	var sink remediate.Client = client
	if client.BaseURL == "" {
		slog.Info("REMEDIATION_URL is empty; execute_action will record the decision without calling the API")
		sink = nil
	}
	root, err := graph.Build(nodes, graph.Options{Client: sink, Secret: secret})
	if err != nil {
		slog.Error("build graph", "err", err)
		os.Exit(1)
	}
	srv, err := server.New(server.Config{Service: svc, Agent: root})
	if err != nil {
		slog.Error("create server", "err", err)
		os.Exit(1)
	}
	slog.Info("investigator listening", "addr", addr, "session_dsn", dsn)
	if err := runhttp.ListenAndServe(ctx, addr, srv.Handler()); err != nil {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
}

func buildModels(ctx context.Context) (graph.Models, error) {
	mode := os.Getenv("INVESTIGATOR_MODEL")
	if mode == "" && os.Getenv("ANTHROPIC_API_KEY") == "" {
		mode = "mock"
	}
	if mode == "mock" {
		m := mockmodel.New()
		slog.Info("using the mock model; set ANTHROPIC_API_KEY and INVESTIGATOR_MODEL=claude for a live run")
		return graph.Models{Haiku: m, Sonnet: m, Opus: m}, nil
	}
	haiku, err := claude(ctx, env("MODEL_HAIKU", "claude-haiku-5-5"))
	if err != nil {
		return graph.Models{}, err
	}
	sonnet, err := claude(ctx, env("MODEL_SONNET", "claude-sonnet-5-5"))
	if err != nil {
		return graph.Models{}, err
	}
	opus, err := claude(ctx, env("MODEL_OPUS", "claude-opus-5-5"))
	if err != nil {
		return graph.Models{}, err
	}
	slog.Info("using Claude", "haiku", haiku.Name(), "sonnet", sonnet.Name(), "opus", opus.Name())
	return graph.Models{Haiku: haiku, Sonnet: sonnet, Opus: opus}, nil
}

func claude(ctx context.Context, id string) (model.LLM, error) {
	return anthropicmodel.NewModel(ctx, id, anthropicmodel.ClientConfig{Backend: anthropicmodel.BackendAnthropic})
}

func toolSources() (map[string][]tool.Tool, map[string][]tool.Toolset, []io.Closer) {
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
		return nil, sets, closers
	}
	var stubs map[string][]tool.Tool
	var err error
	if payments := os.Getenv("PAYMENTS_URL"); payments != "" {
		slog.Info("evidence nodes without an MCP URL will read payments directly", "payments_url", payments)
		stubs, err = tools.Live(payments, os.Getenv("JAEGER_URL"), os.Getenv("PROMETHEUS_URL"))
	} else {
		fault := os.Getenv("STUB_FAULT")
		slog.Info("evidence nodes without an MCP URL are using stub tools", "stub_fault", fault)
		stubs, err = tools.Stubs(fault)
	}
	if err != nil {
		slog.Error("evidence tools", "err", err)
		os.Exit(1)
	}
	byNode := map[string][]tool.Tool{}
	for node, ts := range stubs {
		if len(sets[node]) == 0 {
			byNode[node] = ts
			slog.Info("evidence node is not using MCP", "node", node, "env", envName(node))
		}
	}
	return byNode, sets, closers
}

func envName(node string) string {
	return "MCP_" + strings.ToUpper(strings.TrimSuffix(node, "_evidence")) + "_URL"
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
