// Command scheduler scans persisted dispute deadlines and reopens each due
// session once. It is the local stand-in for Cloud Scheduler or Cloud Tasks.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/scheduler"
	"github.com/google/uuid"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dsn := env("SCHEDULER_DSN", env("SESSION_DSN", "file:deadlines.db?_pragma=busy_timeout(5000)"))
	store, err := scheduler.Open(ctx, dsn)
	if err != nil {
		slog.Error("open scheduler store", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	interval := 15 * time.Second
	lease := 2 * time.Minute
	owner := "scheduler-" + uuid.NewString()
	slog.Info("deadline scheduler scanning", "dsn", dsn, "interval", interval.String())
	if err := scheduler.Loop(ctx, store, owner, interval, lease, httpWaker{base: env("DISPUTE_URL", "http://127.0.0.1:8082")}); err != nil {
		if ctx.Err() != nil {
			return
		}
		slog.Error("scheduler loop", "err", err)
		os.Exit(1)
	}
}

type httpWaker struct{ base string }

func (h httpWaker) Wake(ctx context.Context, job scheduler.Job) error {
	body, err := json.Marshal(scheduler.WakePayload(job))
	if err != nil {
		return fmt.Errorf("marshal wake payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.base+"/api/cases?wait=1", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build wake request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("wake request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return errStatus(resp.Status)
	}
	return nil
}

type errStatus string

func (e errStatus) Error() string { return string(e) }

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
