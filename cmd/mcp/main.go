// Command mcp serves one read-only MCP tool server.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/dipjyoti-metia/incident-investigator/internal/runhttp"
	invmcp "github.com/dipjyoti-metia/incident-investigator/mcp"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	kind := env("MCP_KIND", "traces")
	if len(os.Args) > 1 {
		kind = os.Args[1]
	}
	addr := env("ADDR", ":8091")
	b := invmcp.Backend{
		JaegerURL:     os.Getenv("JAEGER_URL"),
		PrometheusURL: os.Getenv("PROMETHEUS_URL"),
		OpenSearchURL: os.Getenv("OPENSEARCH_URL"),
		PaymentsURL:   os.Getenv("PAYMENTS_URL"),
	}
	servers := invmcp.Servers(b)
	server, ok := servers[kind]
	if !ok {
		slog.Error("unknown MCP kind", "kind", kind, "want", "traces, metrics, logs, kafka, flags")
		os.Exit(1)
	}
	slog.Info("mcp listening", "kind", kind, "addr", addr+"/mcp")
	if err := runhttp.ListenAndServe(ctx, addr, invmcp.Handler(server)); err != nil {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
