// Command payments runs one role of the uplifted checkout path.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/paydb"
	"github.com/dipjyoti-metia/incident-investigator/internal/payhttp"
	"github.com/dipjyoti-metia/incident-investigator/internal/queue"
	"github.com/dipjyoti-metia/incident-investigator/internal/runhttp"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	role := flag.String("role", env("ROLE", "all"), "auth, relay, settlement, saga, remediation, or all")
	addr := flag.String("addr", env("ADDR", ":8090"), "listen address")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dsn := env("PAYMENTS_DSN", "file:payments.db?_pragma=busy_timeout(5000)")
	secret := []byte(env("APPROVAL_HMAC_SECRET", "dev-only-change-me"))
	store, err := paydb.Open(ctx, dsn, secret)
	if err != nil {
		slog.Error("open payments store", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	if *role == "relay" || *role == "all" {
		go relayLoop(ctx, store)
	}
	if *role == "settlement" || *role == "all" {
		go settleLoop(ctx, store)
	}
	srv := payhttp.Server{Store: store, DemoInject: os.Getenv("DEMO_INJECT") == "1"}
	slog.Info("payments listening", "role", *role, "addr", *addr)
	if err := runhttp.ListenAndServe(ctx, *addr, srv.Handler()); err != nil {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
}

func relayLoop(ctx context.Context, store *paydb.Store) {
	var pub func(context.Context, string, string, []byte) error
	brokers := os.Getenv("KAFKA_BROKERS")
	if brokers != "" {
		p := queue.New(brokers, env("PAYMENTS_TOPIC", "payments.events"))
		defer p.Close()
		pub = p.Publish
		slog.Info("outbox relay publishing to kafka", "brokers", brokers)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if _, err := store.RelayOnce(ctx, pub); err != nil {
				slog.Error("relay", "err", err)
			}
		}
	}
}

func settleLoop(ctx context.Context, store *paydb.Store) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if _, err := store.ConsumeInbound(ctx, 50); err != nil {
				slog.Error("settle", "err", err)
			}
		}
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
