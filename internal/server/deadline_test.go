package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/disputegraph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/scheduler"
	"github.com/dipjyoti-metia/incident-investigator/internal/sessionstore"
	"google.golang.org/adk/v2/session"
)

func TestDeadlineWakeReopensOnce(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "cases.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	svc, err := sessionstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	deadlines, err := scheduler.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deadlines.Close() })

	now := time.Now().UTC().Truncate(time.Second)
	sink := &remediate.Memory{}
	root, err := disputegraph.Build(disputegraph.Options{
		Client: sink,
		Secret: []byte("test-secret"),
		Model:  mockmodel.New(),
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{
		AppName:   "card-dispute-resolver",
		UserID:    "analyst",
		Service:   svc,
		Agent:     root,
		Deadlines: deadlines,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/cases?wait=1", bytes.NewBufferString(`{"id":"dsp-fraud-small"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("open %d %s", rec.Code, rec.Body.String())
	}
	if sink.Len() != 1 {
		t.Fatalf("writes after open: %d", sink.Len())
	}

	// The stored deadline is about 87 days out. Move the graph clock past it
	// and scan the way a restarted worker would.
	now = now.Add(100 * 24 * time.Hour)
	woke := 0
	n, err := scheduler.RunOnce(ctx, deadlines, "worker-a", now, time.Minute, schedulerWaker(func(job scheduler.Job) error {
		woke++
		body := scheduler.WakePayload(job)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/cases?wait=1", bytes.NewBufferString(
			`{"id":"`+body["id"]+`","wake":"`+body["wake"]+`","deadline":"`+body["deadline"]+`"}`))
		wakeRec := httptest.NewRecorder()
		h.ServeHTTP(wakeRec, req)
		if wakeRec.Code != http.StatusOK {
			t.Errorf("wake %d %s", wakeRec.Code, wakeRec.Body.String())
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || woke != 1 {
		t.Fatalf("completions %d wakes %d", n, woke)
	}
	if sink.Len() != 1 {
		t.Fatalf("wake moved money again: writes %d", sink.Len())
	}
	again, err := scheduler.RunOnce(ctx, deadlines, "worker-b", now.Add(time.Hour), time.Minute, schedulerWaker(func(scheduler.Job) error {
		t.Error("second worker woke a completed deadline")
		return nil
	}))
	if err != nil || again != 0 {
		t.Fatalf("second scan n=%d err=%v", again, err)
	}

	got, err := svc.Get(ctx, &session.GetRequest{AppName: "card-dispute-resolver", UserID: "analyst", SessionID: "dsp-fraud-small"})
	if err != nil {
		t.Fatal(err)
	}
	checks := 0
	var route string
	for ev := range got.Session.Events().All() {
		if ev == nil || ev.NodeInfo == nil || ev.NodeInfo.Name() != "deadline_check" {
			continue
		}
		checks++
		if len(ev.Routes) > 0 {
			route = ev.Routes[0]
		}
	}
	if checks < 2 || route != "expired" {
		t.Fatalf("deadline_check runs %d last route %q", checks, route)
	}
}

type schedulerWaker func(scheduler.Job) error

func (f schedulerWaker) Wake(_ context.Context, job scheduler.Job) error { return f(job) }
