// Command fraud runs the shadow-mode detection-rule proposer.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/dipjyoti-metia/incident-investigator/internal/fraudgraph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/runhttp"
	"github.com/dipjyoti-metia/incident-investigator/internal/server"
	"github.com/dipjyoti-metia/incident-investigator/internal/sessionstore"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	m := model.LLM(mockmodel.New())
	if os.Getenv("INVESTIGATOR_MODEL") == "claude" || (os.Getenv("ANTHROPIC_API_KEY") != "" && os.Getenv("INVESTIGATOR_MODEL") != "mock") {
		live, err := anthropicmodel.NewModel(ctx, env("MODEL_SONNET", "claude-sonnet-5-5"), anthropicmodel.ClientConfig{Backend: anthropicmodel.BackendAnthropic})
		if err != nil {
			slog.Error("create model", "err", err)
			os.Exit(1)
		}
		m = live
	}
	var client remediate.Client
	if base := os.Getenv("REMEDIATION_URL"); base != "" {
		client = remediate.HTTPClient{BaseURL: base}
	}
	root, err := fraudgraph.Build(fraudgraph.Options{Model: m, Client: client, Secret: []byte(env("APPROVAL_HMAC_SECRET", "dev-only-change-me"))})
	if err != nil {
		slog.Error("build graph", "err", err)
		os.Exit(1)
	}
	svc, err := sessionstore.Open(ctx, env("SESSION_DSN", "file:fraud-sessions.db?_pragma=busy_timeout(5000)"))
	if err != nil {
		slog.Error("session store", "err", err)
		os.Exit(1)
	}
	srv, err := server.New(server.Config{AppName: "fraud-rule-proposer", UserID: "analyst", Service: svc, Agent: root})
	if err != nil {
		slog.Error("create server", "err", err)
		os.Exit(1)
	}
	addr := env("ADDR", ":8081")
	slog.Info("fraud rule proposer listening", "addr", addr)
	if err := runhttp.ListenAndServe(ctx, addr, srv.Handler()); err != nil {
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
