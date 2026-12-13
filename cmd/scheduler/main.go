// Command scheduler scans persisted dispute deadlines and reopens each due
// session once. It is the local stand-in for Cloud Scheduler or Cloud Tasks.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/scheduler"
	"github.com/google/uuid"
)

func main() {
	dsn := env("SCHEDULER_DSN", env("SESSION_DSN", "file:deadlines.db?_pragma=busy_timeout(5000)"))
	store, err := scheduler.Open(dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	interval := 15 * time.Second
	lease := 2 * time.Minute
	owner := "scheduler-" + uuid.NewString()
	log.Printf("deadline scheduler scanning %s every %s", dsn, interval)
	if err := scheduler.Loop(context.Background(), store, owner, interval, lease, httpWaker{base: env("DISPUTE_URL", "http://127.0.0.1:8082")}); err != nil {
		log.Fatal(err)
	}
}

type httpWaker struct{ base string }

func (h httpWaker) Wake(ctx context.Context, job scheduler.Job) error {
	body, _ := json.Marshal(scheduler.WakePayload(job))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.base+"/api/cases?wait=1", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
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
