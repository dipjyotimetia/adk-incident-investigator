// Package scheduler persists deadline jobs and wakes each one once.
// Two workers, or a crash before completion, cannot double-complete a job:
// a claim is a short lease, and completion is a conditional update.
package scheduler

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	_ "github.com/glebarez/sqlite"     // SQLite driver for database/sql
	_ "github.com/jackc/pgx/v5/stdlib" // Postgres driver for database/sql
)

// Job is one case that should be reopened at Due.
type Job struct {
	ID        string
	AppName   string
	UserID    string
	SessionID string
	Due       time.Time
	Owner     string
}

// Waker reopens a session so deadline_check can run. It must be safe to call
// at most once per successful claim.
type Waker interface {
	Wake(ctx context.Context, job Job) error
}

// Store is the deadline table. SQLite and Postgres use the same DSN rules as
// the payments store.
type Store struct {
	db *sql.DB
	pg bool
}

// Open creates the deadline table.
func Open(ctx context.Context, dsn string) (*Store, error) {
	driver := "sqlite"
	pg := false
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		driver = "pgx"
		pg = true
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open scheduler db: %w", err)
	}
	if !pg {
		db.SetMaxOpenConns(1)
		if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("scheduler pragma wal: %w", err)
		}
		if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=5000"); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("scheduler pragma busy_timeout: %w", err)
		}
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping scheduler db: %w", err)
	}
	s := &Store{db: db, pg: pg}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate scheduler db: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS deadline_jobs (
		id TEXT PRIMARY KEY,
		app_name TEXT NOT NULL,
		user_id TEXT NOT NULL,
		session_id TEXT NOT NULL,
		due_at TEXT NOT NULL,
		status TEXT NOT NULL,
		lease_owner TEXT,
		lease_until TEXT,
		done_at TEXT
	)`)
	return err
}

func busy(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "locked") || strings.Contains(msg, "BUSY")
}

func (s *Store) begin(ctx context.Context) (*sql.Tx, error) {
	var last error
	for i := range 8 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err == nil {
			return tx, nil
		}
		last = err
		if !busy(err) {
			return nil, fmt.Errorf("begin scheduler tx: %w", err)
		}
		timer := time.NewTimer(time.Duration(25*(i+1)) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("begin scheduler tx: %w", ctx.Err())
		case <-timer.C:
		}
	}
	return nil, fmt.Errorf("begin scheduler tx: %w", last)
}

func (s *Store) q(query string) string {
	if !s.pg {
		return query
	}
	n := 1
	var b strings.Builder
	for _, r := range query {
		if r == '?' {
			fmt.Fprintf(&b, "$%d", n)
			n++
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// WakePayload is the dispute reopen body. The deadline is the stored due
// time, so deadline_check evaluates that instant rather than a new one.
func WakePayload(job Job) map[string]string {
	return map[string]string{
		"id":       job.SessionID,
		"wake":     "deadline",
		"deadline": job.Due.UTC().Format(time.RFC3339),
	}
}

// Schedule inserts a job. A second schedule for the same id is a no-op so
// intake can retry without creating a second wake.
func (s *Store) Schedule(ctx context.Context, job Job) error {
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO deadline_jobs (id, app_name, user_id, session_id, due_at, status)
		VALUES (?, ?, ?, ?, ?, 'pending') ON CONFLICT(id) DO NOTHING`),
		job.ID, job.AppName, job.UserID, job.SessionID, job.Due.UTC().Format(time.RFC3339))
	return err
}

// ClaimDue leases due jobs for owner until now+lease. Expired leases are
// claimable again, which is how a crashed worker's job is retried once.
func (s *Store) ClaimDue(ctx context.Context, owner string, now time.Time, lease time.Duration) ([]Job, error) {
	tx, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, s.q(`SELECT id, app_name, user_id, session_id, due_at FROM deadline_jobs
		WHERE status = 'pending' AND due_at <= ? AND (lease_until IS NULL OR lease_until < ?)
		ORDER BY due_at`), now.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	var pending []Job
	for rows.Next() {
		var j Job
		var due string
		if err := rows.Scan(&j.ID, &j.AppName, &j.UserID, &j.SessionID, &due); err != nil {
			rows.Close()
			return nil, err
		}
		dueAt, err := time.Parse(time.RFC3339, due)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("parse deadline due_at %q: %w", due, err)
		}
		j.Due = dueAt
		pending = append(pending, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	until := now.Add(lease).UTC().Format(time.RFC3339)
	var claimed []Job
	for _, j := range pending {
		res, err := tx.ExecContext(ctx, s.q(`UPDATE deadline_jobs SET lease_owner = ?, lease_until = ?
			WHERE id = ? AND status = 'pending' AND (lease_until IS NULL OR lease_until < ?)`),
			owner, until, j.ID, now.UTC().Format(time.RFC3339))
		if err != nil {
			return nil, err
		}
		n, _ := res.RowsAffected()
		if n == 1 {
			j.Owner = owner
			claimed = append(claimed, j)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claimed, nil
}

// Complete marks a claimed job done. A second complete, or the wrong owner, changes nothing.
func (s *Store) Complete(ctx context.Context, job Job, now time.Time) error {
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE deadline_jobs SET status = 'done', done_at = ?, lease_owner = NULL, lease_until = NULL
		WHERE id = ? AND status = 'pending' AND lease_owner = ?`), now.UTC().Format(time.RFC3339), job.ID, job.Owner)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return fmt.Errorf("job %s was not completed; it is not leased by %s", job.ID, job.Owner)
	}
	return nil
}

// Release drops a lease after a failed wake so the next scan can retry.
func (s *Store) Release(ctx context.Context, job Job) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE deadline_jobs SET lease_owner = NULL, lease_until = NULL
		WHERE id = ? AND status = 'pending' AND lease_owner = ?`), job.ID, job.Owner)
	return err
}

// RunOnce claims due jobs, wakes each, and completes it. A wake error releases
// the lease. A completed job is not returned again.
func RunOnce(ctx context.Context, s *Store, owner string, now time.Time, lease time.Duration, waker Waker) (int, error) {
	var jobs []Job
	var err error
	for attempt := range 8 {
		jobs, err = s.ClaimDue(ctx, owner, now, lease)
		if err == nil || !busy(err) {
			break
		}
		timer := time.NewTimer(time.Duration(30*(attempt+1)) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, ctx.Err()
		case <-timer.C:
		}
	}
	if err != nil {
		return 0, err
	}
	done := 0
	for _, job := range jobs {
		if err := waker.Wake(ctx, job); err != nil {
			_ = s.Release(ctx, job)
			continue
		}
		if err := s.Complete(ctx, job, now); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

// Loop scans on startup and then every interval until ctx is cancelled.
func Loop(ctx context.Context, s *Store, owner string, interval, lease time.Duration, waker Waker) error {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if _, err := RunOnce(ctx, s, owner, time.Now(), lease, waker); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
