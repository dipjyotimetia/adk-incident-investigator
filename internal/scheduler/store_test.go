package scheduler

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "deadlines.db") + "?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestRestartThenWakeOnce(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dsn := filepath.Join(dir, "deadlines.db") + "?_pragma=busy_timeout(5000)"
	s, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	job := Job{ID: "dsp-expired", AppName: "dispute", UserID: "analyst", SessionID: "dsp-expired", Due: due}
	if err := s.Schedule(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := s.Schedule(ctx, job); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimDue(ctx, "worker-a", due.Add(time.Minute), time.Minute)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim %+v %v", claimed, err)
	}
	_ = s.Close() // crash before complete

	s2, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	woke := 0
	n, err := RunOnce(ctx, s2, "worker-b", due.Add(3*time.Minute), time.Minute, wakerFunc(func(Job) error {
		woke++
		return nil
	}))
	if err != nil || n != 1 || woke != 1 {
		t.Fatalf("retry n=%d woke=%d err=%v", n, woke, err)
	}
	n, err = RunOnce(ctx, s2, "worker-c", due.Add(5*time.Minute), time.Minute, wakerFunc(func(Job) error {
		woke++
		return nil
	}))
	if err != nil || n != 0 || woke != 1 {
		t.Fatalf("second scan n=%d woke=%d err=%v", n, woke, err)
	}
}

func TestTwoWorkersOneWake(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dsn := filepath.Join(dir, "deadlines.db") + "?_pragma=busy_timeout(5000)"
	a, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	due := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	if err := a.Schedule(ctx, Job{ID: "case-1", AppName: "dispute", UserID: "analyst", SessionID: "case-1", Due: due}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	woke := 0
	w := wakerFunc(func(Job) error {
		mu.Lock()
		woke++
		mu.Unlock()
		return nil
	})
	var n1, n2 int
	var err1, err2 error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n1, err1 = RunOnce(ctx, a, "worker-a", due.Add(time.Second), time.Minute, w)
	}()
	go func() {
		defer wg.Done()
		n2, err2 = RunOnce(ctx, b, "worker-b", due.Add(time.Second), time.Minute, w)
	}()
	wg.Wait()
	if err1 != nil || err2 != nil {
		t.Fatalf("%v %v", err1, err2)
	}
	if n1+n2 != 1 || woke != 1 {
		t.Fatalf("completions %d+%d wakes %d", n1, n2, woke)
	}
}

func TestWakePayloadCarriesStoredDeadline(t *testing.T) {
	due := time.Date(2026, 3, 10, 15, 4, 5, 0, time.UTC)
	body := WakePayload(Job{SessionID: "dsp-1", Due: due})
	if body["id"] != "dsp-1" || body["wake"] != "deadline" || body["deadline"] != "2026-03-10T15:04:05Z" {
		t.Fatalf("%v", body)
	}
}

type wakerFunc func(Job) error

func (f wakerFunc) Wake(_ context.Context, job Job) error { return f(job) }
