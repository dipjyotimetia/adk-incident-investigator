// Command dispute runs the card-dispute resolver.
package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/dipjyoti-metia/incident-investigator/internal/disputegraph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/scheduler"
	"github.com/dipjyoti-metia/incident-investigator/internal/server"
	"github.com/dipjyoti-metia/incident-investigator/internal/sessionstore"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/anthropicmodel"
)

func main() {
	ctx := context.Background()
	m := model.LLM(mockmodel.New())
	if os.Getenv("INVESTIGATOR_MODEL") == "claude" || (os.Getenv("ANTHROPIC_API_KEY") != "" && os.Getenv("INVESTIGATOR_MODEL") != "mock") {
		live, err := anthropicmodel.NewModel(ctx, env("MODEL_SONNET", "claude-sonnet-5-5"), anthropicmodel.ClientConfig{Backend: anthropicmodel.BackendAnthropic})
		if err != nil {
			log.Fatal(err)
		}
		m = live
	}
	var client remediate.Client
	if base := os.Getenv("REMEDIATION_URL"); base != "" {
		client = remediate.HTTPClient{BaseURL: base}
	}
	root, err := disputegraph.Build(disputegraph.Options{Model: m, Client: client, Secret: []byte(env("APPROVAL_HMAC_SECRET", "dev-only-change-me"))})
	if err != nil {
		log.Fatal(err)
	}
	dsn := env("SESSION_DSN", "file:dispute-sessions.db?_pragma=busy_timeout(5000)")
	svc, err := sessionstore.Open(dsn)
	if err != nil {
		log.Fatal(err)
	}
	// Same database as the session history. The scheduler process scans this table.
	deadlines, err := scheduler.Open(env("SCHEDULER_DSN", dsn))
	if err != nil {
		log.Fatal(err)
	}
	srv, err := server.New(server.Config{AppName: "card-dispute-resolver", UserID: "analyst", Service: svc, Agent: root, Deadlines: deadlines})
	if err != nil {
		log.Fatal(err)
	}
	addr := env("ADDR", ":8082")
	log.Printf("card dispute resolver on %s", addr)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
