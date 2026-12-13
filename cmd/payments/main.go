// Command payments runs one role of the uplifted checkout path.
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/paydb"
	"github.com/dipjyoti-metia/incident-investigator/internal/payhttp"
	"github.com/dipjyoti-metia/incident-investigator/internal/queue"
)

func main() {
	role := flag.String("role", env("ROLE", "all"), "auth, relay, settlement, saga, remediation, or all")
	addr := flag.String("addr", env("ADDR", ":8090"), "listen address")
	flag.Parse()
	dsn := env("PAYMENTS_DSN", "file:payments.db?_pragma=busy_timeout(5000)")
	secret := []byte(env("APPROVAL_HMAC_SECRET", "dev-only-change-me"))
	store, err := paydb.Open(dsn, secret)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if *role == "relay" || *role == "all" {
		go relayLoop(ctx, store)
	}
	if *role == "settlement" || *role == "all" {
		go settleLoop(ctx, store)
	}
	srv := payhttp.Server{Store: store, DemoInject: os.Getenv("DEMO_INJECT") == "1"}
	log.Printf("payments role=%s listening on %s", *role, *addr)
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func relayLoop(ctx context.Context, store *paydb.Store) {
	var pub func(context.Context, string, string, []byte) error
	brokers := os.Getenv("KAFKA_BROKERS")
	if brokers != "" {
		p := queue.New(brokers, env("PAYMENTS_TOPIC", "payments.events"))
		defer p.Close()
		pub = p.Publish
		log.Printf("outbox relay publishing to kafka %s", brokers)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if _, err := store.RelayOnce(ctx, pub); err != nil {
				log.Printf("relay: %v", err)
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
				log.Printf("settle: %v", err)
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
