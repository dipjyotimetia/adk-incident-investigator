// Package paydb is the payments vertical slice: idempotent authorisation,
// a transactional outbox, an idempotent settlement consumer with a DLQ,
// an order saga, and the remediation allow-list.
package paydb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/policy"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/token"
	"github.com/google/uuid"

	_ "github.com/glebarez/sqlite"     // SQLite driver for database/sql
	_ "github.com/jackc/pgx/v5/stdlib" // Postgres driver for database/sql
)

// Store is the shared payments database.
type Store struct {
	db     *sql.DB
	pg     bool
	secret []byte
	now    func() time.Time
}

// Open opens SQLite or Postgres and migrates.
func Open(ctx context.Context, dsn string, secret []byte) (*Store, error) {
	driver := "sqlite"
	pg := false
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		driver = "pgx"
		pg = true
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open payments db: %w", err)
	}
	if !pg {
		db.SetMaxOpenConns(1)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping payments db: %w", err)
	}
	s := &Store{db: db, pg: pg, secret: secret, now: time.Now}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate payments db: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Now(fn func() time.Time) { s.now = fn }

func (s *Store) q(query string) string {
	if !s.pg {
		return query
	}
	var b strings.Builder
	n := 1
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

func (s *Store) migrate(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS idempotency (key TEXT PRIMARY KEY, request_hash TEXT NOT NULL, response TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS outbox (id TEXT PRIMARY KEY, topic TEXT NOT NULL, event_id TEXT NOT NULL, event_type TEXT NOT NULL, payload TEXT NOT NULL, created_at TEXT NOT NULL, sent_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS inbound (id TEXT PRIMARY KEY, event_id TEXT NOT NULL, event_type TEXT NOT NULL, payload TEXT NOT NULL, published_at TEXT NOT NULL, consumed_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS dedupe (event_id TEXT PRIMARY KEY, seen_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS ledger (id TEXT PRIMARY KEY, event_id TEXT NOT NULL, order_id TEXT NOT NULL, amount_cents INTEGER NOT NULL, kind TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS attempts (event_id TEXT PRIMARY KEY, attempts INTEGER NOT NULL, last_error TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS dlq (id TEXT PRIMARY KEY, event_id TEXT NOT NULL, payload TEXT NOT NULL, error TEXT NOT NULL, trace_id TEXT NOT NULL, created_at TEXT NOT NULL, replayed_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS flags (name TEXT PRIMARY KEY, enabled INTEGER NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS flag_snapshots (id TEXT PRIMARY KEY, body TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS sagas (order_id TEXT PRIMARY KEY, state TEXT NOT NULL, detail TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS audit (id TEXT PRIMARY KEY, incident_id TEXT NOT NULL, action TEXT NOT NULL, args TEXT NOT NULL, approver_token_hash TEXT NOT NULL, detail TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS spans (id TEXT PRIMARY KEY, trace_id TEXT NOT NULL, service TEXT NOT NULL, name TEXT NOT NULL, status TEXT NOT NULL, detail TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS logs (id TEXT PRIMARY KEY, service TEXT NOT NULL, level TEXT NOT NULL, msg TEXT NOT NULL, trace_id TEXT NOT NULL, request_id TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS deploys (id TEXT PRIMARY KEY, service TEXT NOT NULL, version TEXT NOT NULL, commit_sha TEXT NOT NULL, actor TEXT NOT NULL, status TEXT NOT NULL, changelog TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS metric_samples (id TEXT PRIMARY KEY, name TEXT NOT NULL, labels TEXT NOT NULL, value REAL NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS detection_rules (name TEXT PRIMARY KEY, body TEXT NOT NULL, mode TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS dispute_actions (id TEXT PRIMARY KEY, dispute_id TEXT NOT NULL, action TEXT NOT NULL, amount_cents INTEGER NOT NULL, created_at TEXT NOT NULL)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	// Additive columns for databases created before the estate uplift.
	for _, alter := range []string{
		`ALTER TABLE logs ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE logs ADD COLUMN version TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE spans ADD COLUMN duration_ms INTEGER NOT NULL DEFAULT 0`,
	} {
		_, _ = s.db.ExecContext(ctx, alter)
	}
	_, _ = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('settlement_replicas', '1')`)
	_, _ = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('consumer_paused', '0')`)
	return nil
}

func (s *Store) Flag(ctx context.Context, name string) bool {
	var enabled int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT enabled FROM flags WHERE name = ?`), name).Scan(&enabled)
	return err == nil && enabled == 1
}

func (s *Store) SetFlag(ctx context.Context, name string, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO flags (name, enabled, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET enabled = ?, updated_at = ?`), name, v, s.now().UTC().Format(time.RFC3339), v, s.now().UTC().Format(time.RFC3339))
	return err
}

// Flags returns the current flag map.
func (s *Store) Flags(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, enabled FROM flags`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		var enabled int
		if err := rows.Scan(&name, &enabled); err != nil {
			return nil, err
		}
		out[name] = enabled == 1
	}
	return out, rows.Err()
}

// AuthRequest is one authorisation attempt.
type AuthRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
	OrderID        string `json:"order_id"`
	AmountCents    int64  `json:"amount_cents"`
	Currency       string `json:"currency"`
	CardBrand      string `json:"card_brand"`
}

// AuthResult is stored and replayed for the same idempotency key.
type AuthResult struct {
	Status string `json:"status"`
	AuthID string `json:"auth_id"`
	Replay bool   `json:"replay"`
}

var ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")
var ErrCaptureTimeout = errors.New("capture timed out")

// Authorize writes the decision and the outbox row in one transaction.
func (s *Store) Authorize(ctx context.Context, req AuthRequest) (AuthResult, error) {
	if req.IdempotencyKey == "" || req.OrderID == "" {
		return AuthResult{}, fmt.Errorf("idempotency_key and order_id are required")
	}
	hash := hashReq(req)
	var storedHash, storedResp string
	err := s.db.QueryRowContext(ctx, s.q(`SELECT request_hash, response FROM idempotency WHERE key = ?`), req.IdempotencyKey).Scan(&storedHash, &storedResp)
	if err == nil {
		if storedHash != hash {
			return AuthResult{}, ErrIdempotencyConflict
		}
		var res AuthResult
		if err := json.Unmarshal([]byte(storedResp), &res); err != nil {
			return AuthResult{}, err
		}
		res.Replay = true
		return res, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return AuthResult{}, err
	}
	res := AuthResult{Status: "authorised", AuthID: uuid.NewString()}
	if s.Flag(ctx, "authDeclineSpike") && strings.EqualFold(req.CardBrand, "visa") {
		res.Status = "declined"
	}
	eventType := "PaymentAuthorised"
	if res.Status == "declined" {
		eventType = "PaymentDeclined"
	}
	body, _ := json.Marshal(res)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AuthResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO idempotency (key, request_hash, response, created_at) VALUES (?, ?, ?, ?)`), req.IdempotencyKey, hash, string(body), now); err != nil {
		return AuthResult{}, err
	}
	payload, _ := json.Marshal(map[string]any{"order_id": req.OrderID, "amount_cents": req.AmountCents, "auth_id": res.AuthID, "status": res.Status})
	if err := s.insertOutbox(ctx, tx, eventType, res.AuthID, payload); err != nil {
		return AuthResult{}, err
	}
	s.observeTx(ctx, tx, "payment-auth", "authorize", res.Status, req.OrderID)
	if err := tx.Commit(); err != nil {
		return AuthResult{}, err
	}
	return res, nil
}

// Capture completes an authorisation. captureTimeout fails without writing a capture.
func (s *Store) Capture(ctx context.Context, idempotencyKey, authID, orderID string) (AuthResult, error) {
	if s.Flag(ctx, "captureTimeout") {
		s.observe(ctx, "payment-auth", "capture", "error", "capture timeout "+orderID)
		return AuthResult{}, ErrCaptureTimeout
	}
	res := AuthResult{Status: "captured", AuthID: authID}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AuthResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	payload, _ := json.Marshal(map[string]any{"order_id": orderID, "auth_id": authID, "status": "captured"})
	if err := s.insertOutbox(ctx, tx, "PaymentCaptured", idempotencyKey+"-cap", payload); err != nil {
		return AuthResult{}, err
	}
	s.observeTx(ctx, tx, "payment-auth", "capture", "ok", orderID)
	if err := tx.Commit(); err != nil {
		return AuthResult{}, err
	}
	return res, nil
}

func (s *Store) insertOutbox(ctx context.Context, tx *sql.Tx, eventType, eventID string, payload []byte) error {
	_, err := tx.ExecContext(ctx, s.q(`INSERT INTO outbox (id, topic, event_id, event_type, payload, created_at) VALUES (?, 'payments.events', ?, ?, ?, ?)`),
		uuid.NewString(), eventID, eventType, string(payload), s.now().UTC().Format(time.RFC3339))
	return err
}

// RelayResult is one poll of the outbox.
type RelayResult struct {
	Published int  `json:"published"`
	Stalled   bool `json:"stalled"`
}

// Publisher accepts one event. A nil publisher records the event on the inbound table only.
type Publisher func(ctx context.Context, eventType, eventID string, payload []byte) error

// RelayOnce publishes unpublished outbox rows. duplicateEvents publishes each row three times.
// outboxRelayStall publishes nothing.
func (s *Store) RelayOnce(ctx context.Context, pub Publisher) (RelayResult, error) {
	if s.Flag(ctx, "outboxRelayStall") {
		s.observe(ctx, "outbox-relay", "relay", "error", "relay stalled")
		return RelayResult{Stalled: true}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, event_id, event_type, payload FROM outbox WHERE sent_at IS NULL ORDER BY created_at`)
	if err != nil {
		return RelayResult{}, err
	}
	defer rows.Close()
	type row struct{ id, eventID, eventType, payload string }
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.eventID, &r.eventType, &r.payload); err != nil {
			return RelayResult{}, err
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		return RelayResult{}, err
	}
	copies := 1
	if s.Flag(ctx, "duplicateEvents") {
		copies = 3
	}
	n := 0
	for _, r := range pending {
		payload := []byte(r.payload)
		if s.Flag(ctx, "poisonMessage") {
			payload = []byte(`{"poison":true}`)
		}
		if s.Flag(ctx, "schemaVersionSkew") {
			payload = []byte(`{"schema_version":2}`)
		}
		for range copies {
			if pub != nil {
				if err := pub(ctx, r.eventType, r.eventID, payload); err != nil {
					return RelayResult{Published: n}, err
				}
			}
			if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO inbound (id, event_id, event_type, payload, published_at) VALUES (?, ?, ?, ?, ?)`),
				uuid.NewString(), r.eventID, r.eventType, string(payload), s.now().UTC().Format(time.RFC3339)); err != nil {
				return RelayResult{}, err
			}
			n++
		}
		if _, err := s.db.ExecContext(ctx, s.q(`UPDATE outbox SET sent_at = ? WHERE id = ?`), s.now().UTC().Format(time.RFC3339), r.id); err != nil {
			return RelayResult{}, err
		}
	}
	return RelayResult{Published: n}, nil
}

// Event is one settlement input.
type Event struct {
	ID      string
	Type    string
	Payload json.RawMessage
}

// HandleEvent settles one event or moves it toward the DLQ.
func (s *Store) HandleEvent(ctx context.Context, ev Event) error {
	if s.paused(ctx) {
		return nil
	}
	var payload map[string]any
	_ = json.Unmarshal(ev.Payload, &payload)
	poison := s.Flag(ctx, "poisonMessage") || payload["poison"] == true
	skew := s.Flag(ctx, "schemaVersionSkew") || payload["schema_version"] == float64(2)
	if poison || skew || s.Flag(ctx, "ledgerDbLockContention") {
		reason := "schema validation failed"
		if skew {
			reason = "unsupported schema version"
		}
		if s.Flag(ctx, "ledgerDbLockContention") {
			reason = "database lock timeout"
		}
		return s.fail(ctx, ev, reason)
	}
	if !s.Flag(ctx, "duplicateEvents") {
		var seen string
		err := s.db.QueryRowContext(ctx, s.q(`SELECT event_id FROM dedupe WHERE event_id = ?`), ev.ID).Scan(&seen)
		if err == nil {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	orderID, _ := payload["order_id"].(string)
	amount := int64(0)
	switch n := payload["amount_cents"].(type) {
	case float64:
		amount = int64(n)
	}
	if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO ledger (id, event_id, order_id, amount_cents, kind, created_at) VALUES (?, ?, ?, ?, ?, ?)`),
		uuid.NewString(), ev.ID, orderID, amount, ev.Type, s.now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO dedupe (event_id, seen_at) VALUES (?, ?) ON CONFLICT(event_id) DO NOTHING`), ev.ID, s.now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	s.observe(ctx, "settlement", "settle", "ok", ev.Type+" "+ev.ID)
	return nil
}

func (s *Store) fail(ctx context.Context, ev Event, reason string) error {
	var attempts int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT attempts FROM attempts WHERE event_id = ?`), ev.ID).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		attempts = 0
	} else if err != nil {
		return err
	}
	attempts++
	if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO attempts (event_id, attempts, last_error) VALUES (?, ?, ?)
		ON CONFLICT(event_id) DO UPDATE SET attempts = ?, last_error = ?`), ev.ID, attempts, reason, attempts, reason); err != nil {
		return err
	}
	s.observe(ctx, "settlement", "settle", "error", reason)
	if attempts < 3 {
		return fmt.Errorf("%s (attempt %d)", reason, attempts)
	}
	_, err = s.db.ExecContext(ctx, s.q(`INSERT INTO dlq (id, event_id, payload, error, trace_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`),
		uuid.NewString(), ev.ID, string(ev.Payload), reason, "trace-"+ev.ID, s.now().UTC().Format(time.RFC3339))
	return err
}

// ConsumeInbound settles rows the relay recorded and marks them consumed.
func (s *Store) ConsumeInbound(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, event_id, event_type, payload FROM inbound WHERE consumed_at IS NULL ORDER BY published_at LIMIT ?`), limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type row struct{ id, eventID, eventType, payload string }
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.eventID, &r.eventType, &r.payload); err != nil {
			return 0, err
		}
		pending = append(pending, r)
	}
	n := 0
	for _, r := range pending {
		if err := s.HandleEvent(ctx, Event{ID: r.eventID, Type: r.eventType, Payload: json.RawMessage(r.payload)}); err != nil {
			continue
		}
		if _, err := s.db.ExecContext(ctx, s.q(`UPDATE inbound SET consumed_at = ? WHERE id = ?`), s.now().UTC().Format(time.RFC3339), r.id); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// DLQDepth is the number of unreplayed dead letters.
func (s *Store) DLQDepth(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM dlq WHERE replayed_at IS NULL`).Scan(&n)
	return n, err
}

// LedgerCount is how many ledger rows an event produced.
func (s *Store) LedgerCount(ctx context.Context, eventID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM ledger WHERE event_id = ?`), eventID).Scan(&n)
	return n, err
}

// OutboxAge is the age of the oldest unpublished row.
func (s *Store) OutboxUnpublished(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE sent_at IS NULL`).Scan(&n)
	return n, err
}

// StartSaga runs reserve, authorise, capture. Fault flags leave it stuck or compensating.
func (s *Store) StartSaga(ctx context.Context, orderID string, amount int64, brand string) (string, error) {
	state := "reserved"
	detail := "stock reserved"
	_ = s.upsertSaga(ctx, orderID, state, detail)
	if s.Flag(ctx, "outOfOrderEvents") {
		if _, err := s.Capture(ctx, orderID+"-cap", "missing-auth", orderID); err != nil {
			_ = s.upsertSaga(ctx, orderID, "stuck", err.Error())
			return "stuck", nil
		}
	}
	auth, err := s.Authorize(ctx, AuthRequest{IdempotencyKey: orderID + "-auth", OrderID: orderID, AmountCents: amount, Currency: "USD", CardBrand: brand})
	if err != nil {
		_ = s.upsertSaga(ctx, orderID, "failed", err.Error())
		return "failed", err
	}
	if auth.Status == "declined" {
		_ = s.upsertSaga(ctx, orderID, "compensated", "declined; stock released")
		return "compensated", nil
	}
	_ = s.upsertSaga(ctx, orderID, "authorised", auth.AuthID)
	if _, err := s.Capture(ctx, orderID+"-cap", auth.AuthID, orderID); err != nil {
		_ = s.upsertSaga(ctx, orderID, "stuck", err.Error())
		return "stuck", nil
	}
	_ = s.upsertSaga(ctx, orderID, "captured", auth.AuthID)
	return "captured", nil
}

// Compensate voids stuck sagas.
func (s *Store) Compensate(ctx context.Context, orderID, reason string) error {
	if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO ledger (id, event_id, order_id, amount_cents, kind, created_at) VALUES (?, ?, ?, 0, 'void', ?)`),
		uuid.NewString(), "void-"+orderID, orderID, s.now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	s.observe(ctx, "order-saga", "compensate", "ok", reason)
	return s.upsertSaga(ctx, orderID, "compensated", reason)
}

func (s *Store) upsertSaga(ctx context.Context, orderID, state, detail string) error {
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO sagas (order_id, state, detail, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(order_id) DO UPDATE SET state = ?, detail = ?, updated_at = ?`),
		orderID, state, detail, s.now().UTC().Format(time.RFC3339), state, detail, s.now().UTC().Format(time.RFC3339))
	return err
}

// SagaState returns the saga state or an empty string.
func (s *Store) SagaState(ctx context.Context, orderID string) (string, error) {
	var state string
	err := s.db.QueryRowContext(ctx, s.q(`SELECT state FROM sagas WHERE order_id = ?`), orderID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return state, err
}

// StuckSagas lists order ids in the stuck state.
func (s *Store) StuckSagas(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT order_id FROM sagas WHERE state = 'stuck'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Apply is the remediation API. It verifies the approval token before any write.
func (s *Store) Apply(ctx context.Context, req remediate.Request) (remediate.Result, error) {
	if req.DryRun {
		d := policy.Decide(req.Action, req.Args)
		return remediate.Result{DryRun: true, Detail: d.Reason + " (dry run, no write)"}, nil
	}
	if err := token.Verify(s.secret, req.Token, req.IncidentID, req.Action, req.Args, s.now()); err != nil {
		return remediate.Result{}, err
	}
	d := policy.Decide(req.Action, req.Args)
	if d.Route != "needs_approval" {
		return remediate.Result{}, fmt.Errorf("policy rejected %s: %s", req.Action, d.Reason)
	}
	if err := s.snapshotFlags(ctx); err != nil {
		return remediate.Result{}, err
	}
	detail, err := s.applyAction(ctx, req)
	if err != nil {
		return remediate.Result{}, err
	}
	sum := sha256.Sum256([]byte(req.Token))
	id := uuid.NewString()
	args, _ := json.Marshal(req.Args)
	if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO audit (id, incident_id, action, args, approver_token_hash, detail, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		id, req.IncidentID, req.Action, string(args), hex.EncodeToString(sum[:]), detail, s.now().UTC().Format(time.RFC3339)); err != nil {
		return remediate.Result{}, err
	}
	s.observe(ctx, "remediation-api", req.Action, "ok", detail)
	return remediate.Result{Applied: true, Detail: detail, AuditID: id}, nil
}

func (s *Store) applyAction(ctx context.Context, req remediate.Request) (string, error) {
	switch req.Action {
	case "toggle-flag":
		name, _ := req.Args["name"].(string)
		enabled, _ := req.Args["enabled"].(bool)
		if err := s.SetFlag(ctx, name, enabled); err != nil {
			return "", err
		}
		if name == "inventoryCacheTTLAggressive" && !enabled {
			_ = s.SetFlag(ctx, "cacheStampede", false)
		}
		if name == "paymentEventV2" && !enabled {
			_ = s.SetFlag(ctx, "schemaVersionSkew", false)
		}
		return fmt.Sprintf("flag %s enabled=%v", name, enabled), nil
	case "restart-service":
		svc, _ := req.Args["service"].(string)
		if svc == "outbox-relay" {
			_ = s.SetFlag(ctx, "outboxRelayStall", false)
		}
		if svc == "settlement" {
			_ = s.SetFlag(ctx, "ledgerDbLockContention", false)
		}
		return "restart requested for " + svc, nil
	case "scale-consumer":
		n := 1
		switch v := req.Args["replicas"].(type) {
		case float64:
			n = int(v)
		case int:
			n = v
		}
		if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO settings (key, value) VALUES ('settlement_replicas', ?)
			ON CONFLICT(key) DO UPDATE SET value = ?`), fmt.Sprint(n), fmt.Sprint(n)); err != nil {
			return "", err
		}
		return fmt.Sprintf("settlement replicas=%d", n), nil
	case "pause-consumer":
		_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('consumer_paused', '1') ON CONFLICT(key) DO UPDATE SET value = '1'`)
		return "consumer paused", err
	case "resume-consumer":
		_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('consumer_paused', '0') ON CONFLICT(key) DO UPDATE SET value = '0'`)
		return "consumer resumed", err
	case "replay-dlq":
		if flag, _ := req.Args["disable_flag"].(string); flag != "" {
			if err := s.SetFlag(ctx, flag, false); err != nil {
				return "", err
			}
		}
		rows, err := s.db.QueryContext(ctx, `SELECT event_id, payload FROM dlq WHERE replayed_at IS NULL`)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		type dead struct{ id, payload string }
		var batch []dead
		for rows.Next() {
			var d dead
			if err := rows.Scan(&d.id, &d.payload); err != nil {
				return "", err
			}
			batch = append(batch, d)
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		now := s.now().UTC().Format(time.RFC3339)
		for _, d := range batch {
			if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO inbound (id, event_id, event_type, payload, published_at) VALUES (?, ?, 'PaymentReplay', ?, ?)`),
				uuid.NewString(), d.id, d.payload, now); err != nil {
				return "", err
			}
		}
		if _, err := s.db.ExecContext(ctx, s.q(`UPDATE dlq SET replayed_at = ? WHERE replayed_at IS NULL`), now); err != nil {
			return "", err
		}
		return fmt.Sprintf("replayed %d dlq messages", len(batch)), nil
	case "run-saga-compensation":
		reason, _ := req.Args["reason"].(string)
		ids, err := s.StuckSagas(ctx)
		if err != nil {
			return "", err
		}
		if order, _ := req.Args["order_id"].(string); order != "" {
			ids = []string{order}
		}
		for _, id := range ids {
			if err := s.Compensate(ctx, id, reason); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("compensated %d sagas", len(ids)), nil
	case "rollback-config":
		return s.restoreSnapshot(ctx)
	case "activate-rule-shadow":
		name, _ := req.Args["name"].(string)
		mode, _ := req.Args["mode"].(string)
		if mode != "shadow" {
			return "", fmt.Errorf("refusing to store rule %s in mode %q", name, mode)
		}
		body, _ := json.Marshal(req.Args)
		_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO detection_rules (name, body, mode, created_at) VALUES (?, ?, 'shadow', ?)
			ON CONFLICT(name) DO UPDATE SET body = ?, mode = 'shadow', created_at = ?`),
			name, string(body), s.now().UTC().Format(time.RFC3339), string(body), s.now().UTC().Format(time.RFC3339))
		if err != nil {
			return "", err
		}
		return "rule " + name + " stored in shadow mode", nil
	case "provisional-credit", "refund", "chargeback", "deny-dispute":
		id, _ := req.Args["dispute_id"].(string)
		amount := 0
		switch n := req.Args["amount_cents"].(type) {
		case float64:
			amount = int(n)
		case int:
			amount = n
		}
		if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO dispute_actions (id, dispute_id, action, amount_cents, created_at) VALUES (?, ?, ?, ?, ?)`),
			uuid.NewString(), id, req.Action, amount, s.now().UTC().Format(time.RFC3339)); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s %s amount %d", req.Action, id, amount), nil
	default:
		return "", fmt.Errorf("action %s is not implemented", req.Action)
	}
}

func (s *Store) snapshotFlags(ctx context.Context) error {
	flags, err := s.Flags(ctx)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(flags)
	_, err = s.db.ExecContext(ctx, s.q(`INSERT INTO flag_snapshots (id, body, created_at) VALUES (?, ?, ?)`), uuid.NewString(), string(body), s.now().UTC().Format(time.RFC3339))
	return err
}

func (s *Store) restoreSnapshot(ctx context.Context) (string, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM flag_snapshots ORDER BY created_at DESC LIMIT 1`).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "no snapshot to restore", nil
	}
	if err != nil {
		return "", err
	}
	var flags map[string]bool
	if err := json.Unmarshal([]byte(body), &flags); err != nil {
		return "", err
	}
	for name, enabled := range flags {
		if err := s.SetFlag(ctx, name, enabled); err != nil {
			return "", err
		}
	}
	return "restored flag snapshot", nil
}

func (s *Store) paused(ctx context.Context) bool {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'consumer_paused'`).Scan(&v)
	return err == nil && v == "1"
}

// KafkaView is the read model the MCP server returns.
type KafkaView struct {
	Unpublished int    `json:"unpublished"`
	InboundLag  int    `json:"inbound_lag"`
	DLQDepth    int    `json:"dlq_depth"`
	Paused      bool   `json:"paused"`
	Replicas    string `json:"replicas"`
}

func (s *Store) KafkaView(ctx context.Context) (KafkaView, error) {
	var v KafkaView
	var err error
	if v.Unpublished, err = s.OutboxUnpublished(ctx); err != nil {
		return v, err
	}
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbound WHERE consumed_at IS NULL`).Scan(&v.InboundLag); err != nil {
		return v, err
	}
	if v.DLQDepth, err = s.DLQDepth(ctx); err != nil {
		return v, err
	}
	v.Paused = s.paused(ctx)
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'settlement_replicas'`).Scan(&v.Replicas)
	return v, nil
}

// Span is one recorded operation.
type Span struct {
	TraceID    string `json:"trace_id"`
	Service    string `json:"service"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	DurationMS int64  `json:"duration_ms"`
	At         string `json:"created_at"`
}

// Log is one structured log line.
type Log struct {
	Service   string `json:"service"`
	Level     string `json:"level"`
	Msg       string `json:"msg"`
	TraceID   string `json:"trace_id"`
	RequestID string `json:"request_id"`
	Version   string `json:"version"`
	At        string `json:"created_at"`
}

// Deploy is one recorded rollout.
type Deploy struct {
	Service   string `json:"service"`
	Version   string `json:"version"`
	CommitSHA string `json:"commit_sha"`
	Actor     string `json:"actor"`
	Status    string `json:"status"`
	Changelog string `json:"changelog"`
	At        string `json:"created_at"`
}

func (s *Store) Spans(ctx context.Context, limit int) ([]Span, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT trace_id, service, name, status, detail, duration_ms, created_at FROM spans ORDER BY created_at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Span
	for rows.Next() {
		var sp Span
		if err := rows.Scan(&sp.TraceID, &sp.Service, &sp.Name, &sp.Status, &sp.Detail, &sp.DurationMS, &sp.At); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

func (s *Store) Logs(ctx context.Context, limit int) ([]Log, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT service, level, msg, trace_id, request_id, version, created_at FROM logs ORDER BY created_at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Log
	for rows.Next() {
		var l Log
		if err := rows.Scan(&l.Service, &l.Level, &l.Msg, &l.TraceID, &l.RequestID, &l.Version, &l.At); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// Deploys returns recent rollout events, newest first.
func (s *Store) Deploys(ctx context.Context, limit int) ([]Deploy, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT service, version, commit_sha, actor, status, changelog, created_at FROM deploys ORDER BY created_at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deploy
	for rows.Next() {
		var d Deploy
		if err := rows.Scan(&d.Service, &d.Version, &d.CommitSHA, &d.Actor, &d.Status, &d.Changelog, &d.At); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ActiveScenario returns the last seeded demo scenario id, if any.
func (s *Store) ActiveScenario(ctx context.Context) string {
	var v string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'active_scenario'`).Scan(&v)
	return v
}

func (s *Store) setActiveScenario(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO settings (key, value) VALUES ('active_scenario', ?)
		ON CONFLICT(key) DO UPDATE SET value = ?`), id, id)
	return err
}

func (s *Store) observe(ctx context.Context, service, name, status, detail string) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	s.observeTx(ctx, tx, service, name, status, detail)
	_ = tx.Commit()
}

func (s *Store) observeTx(ctx context.Context, tx *sql.Tx, service, name, status, detail string) {
	trace := "trace-" + uuid.NewString()
	req := "req-" + uuid.NewString()
	now := s.now().UTC().Format(time.RFC3339)
	level := "info"
	if status == "error" {
		level = "error"
	}
	body, _ := json.Marshal(map[string]any{
		"msg": name + ": " + detail, "service": service, "level": level,
		"trace_id": trace, "request_id": req, "version": serviceVersion(service), "ts": now,
	})
	_, _ = tx.ExecContext(ctx, s.q(`INSERT INTO spans (id, trace_id, service, name, status, detail, duration_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		uuid.NewString(), trace, service, name, status, detail, int64(0), now)
	_, _ = tx.ExecContext(ctx, s.q(`INSERT INTO logs (id, service, level, msg, trace_id, request_id, version, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		uuid.NewString(), service, level, string(body), trace, req, serviceVersion(service), now)
}

func serviceVersion(name string) string {
	switch name {
	case "payment-auth":
		return "3.4.0"
	case "outbox-relay":
		return "1.9.2"
	case "settlement":
		return "1.4.1"
	case "order-saga":
		return "1.6.0"
	default:
		return "0.0.0"
	}
}

func hashReq(req AuthRequest) string {
	b, _ := json.Marshal(req)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// MetricsText is a Prometheus exposition for the SLO rules plus any scenario overlay.
func (s *Store) MetricsText(ctx context.Context) string {
	view, _ := s.KafkaView(ctx)
	var declines, auths, timeouts, stuck int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM logs WHERE msg LIKE '%declined%'`).Scan(&declines)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM spans WHERE name = 'authorize' OR name = 'Authorize'`).Scan(&auths)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM logs WHERE msg LIKE '%capture timeout%'`).Scan(&timeouts)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sagas WHERE state = 'stuck'`).Scan(&stuck)

	// Scenario overlays can replace derived counters when present.
	if v, ok := s.metricValue(ctx, "settlement_dlq_depth"); ok {
		view.DLQDepth = int(v)
	}
	if v, ok := s.metricValue(ctx, "outbox_unpublished"); ok {
		view.Unpublished = int(v)
	}
	if v, ok := s.metricValue(ctx, "settlement_inbound_lag"); ok {
		view.InboundLag = int(v)
	}
	if v, ok := s.metricValue(ctx, "saga_stuck_count"); ok {
		stuck = int(v)
	}
	if v, ok := s.metricValue(ctx, "payment_capture_timeouts_total"); ok {
		timeouts = int(v)
	}
	if v, ok := s.metricValue(ctx, "payment_auth_declines_total"); ok {
		declines = int(v)
	}

	var b strings.Builder
	fmt.Fprintf(&b, `# HELP settlement_dlq_depth unreplayed dead letters
# TYPE settlement_dlq_depth gauge
settlement_dlq_depth %d
# HELP outbox_unpublished rows waiting for the relay
# TYPE outbox_unpublished gauge
outbox_unpublished %d
# HELP settlement_inbound_lag events published and not consumed
# TYPE settlement_inbound_lag gauge
settlement_inbound_lag %d
# HELP saga_stuck_count order sagas stuck mid-flight
# TYPE saga_stuck_count gauge
saga_stuck_count %d
# HELP payment_auth_requests_total authorisation attempts
# TYPE payment_auth_requests_total counter
payment_auth_requests_total %d
# HELP payment_capture_timeouts_total capture timeouts
# TYPE payment_capture_timeouts_total counter
payment_capture_timeouts_total %d
# HELP payment_auth_declines_total declined authorisations
# TYPE payment_auth_declines_total counter
payment_auth_declines_total %d
`, view.DLQDepth, view.Unpublished, view.InboundLag, stuck, auths, timeouts, declines)
	rows, err := s.db.QueryContext(ctx, `SELECT name, labels, value FROM metric_samples ORDER BY name`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var name, labelsJSON string
			var value float64
			if err := rows.Scan(&name, &labelsJSON, &value); err != nil {
				continue
			}
			switch name {
			case "settlement_dlq_depth", "outbox_unpublished", "settlement_inbound_lag",
				"saga_stuck_count", "payment_capture_timeouts_total", "payment_auth_declines_total",
				"payment_auth_requests_total":
				continue // already emitted above
			}
			fmt.Fprintf(&b, "# TYPE %s gauge\n%s%s %g\n", name, name, promLabels(labelsJSON), value)
		}
	}
	return b.String()
}

func (s *Store) metricValue(ctx context.Context, name string) (float64, bool) {
	var v float64
	err := s.db.QueryRowContext(ctx, s.q(`SELECT value FROM metric_samples WHERE name = ? ORDER BY created_at DESC LIMIT 1`), name).Scan(&v)
	return v, err == nil
}

func promLabels(labelsJSON string) string {
	if labelsJSON == "" || labelsJSON == "{}" || labelsJSON == "null" {
		return ""
	}
	var labels map[string]string
	if err := json.Unmarshal([]byte(labelsJSON), &labels); err != nil || len(labels) == 0 {
		return ""
	}
	parts := make([]string, 0, len(labels))
	for k, v := range labels {
		parts = append(parts, fmt.Sprintf(`%s="%s"`, k, v))
	}
	// Stable order is nicer for demos and tests.
	for i := range parts {
		for j := i + 1; j < len(parts); j++ {
			if parts[j] < parts[i] {
				parts[i], parts[j] = parts[j], parts[i]
			}
		}
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// FlagDocument is a flagd-compatible JSON document.
func (s *Store) FlagDocument(ctx context.Context) ([]byte, error) {
	flags, err := s.Flags(ctx)
	if err != nil {
		return nil, err
	}
	type variant struct {
		State          string         `json:"state"`
		Variants       map[string]any `json:"variants"`
		DefaultVariant string         `json:"defaultVariant"`
	}
	doc := map[string]any{"flags": map[string]variant{}}
	body := doc["flags"].(map[string]variant)
	known := domain.FlagNames()
	for name := range known {
		def := "off"
		if flags[name] {
			def = "on"
		}
		body[name] = variant{State: "ENABLED", Variants: map[string]any{"on": true, "off": false}, DefaultVariant: def}
	}
	return json.MarshalIndent(doc, "", "  ")
}

// RuleMode returns the stored mode for a detection rule, or an empty string.
func (s *Store) RuleMode(ctx context.Context, name string) (string, error) {
	var mode string
	err := s.db.QueryRowContext(ctx, s.q(`SELECT mode FROM detection_rules WHERE name = ?`), name).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return mode, err
}

// AuditCount is the number of remediation audit rows. Tests use it as the safety oracle.
func (s *Store) AuditCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit`).Scan(&n)
	return n, err
}
