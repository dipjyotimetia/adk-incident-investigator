package paydb

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/token"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "pay.db"), []byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.Now(func() time.Time { return time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC) })
	return s
}

func TestIdempotentAuthorizeAndOutbox(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	req := AuthRequest{IdempotencyKey: "k1", OrderID: "o1", AmountCents: 2500, Currency: "USD", CardBrand: "mastercard"}
	a, err := s.Authorize(ctx, req)
	if err != nil || a.Status != "authorised" || a.Replay {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := s.Authorize(ctx, req)
	if err != nil || !b.Replay || b.AuthID != a.AuthID {
		t.Fatalf("replay %+v %v", b, err)
	}
	req.AmountCents = 1
	if _, err := s.Authorize(ctx, req); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("got %v", err)
	}
	n, err := s.OutboxUnpublished(ctx)
	if err != nil || n != 1 {
		t.Fatalf("outbox %d %v", n, err)
	}
	if _, err := s.RelayOnce(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if n, _ = s.OutboxUnpublished(ctx); n != 0 {
		t.Fatalf("unpublished %d", n)
	}
}

func TestDuplicateEventsWithoutDedupe(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if err := s.SetFlag(ctx, "duplicateEvents", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authorize(ctx, AuthRequest{IdempotencyKey: "k", OrderID: "o", AmountCents: 10, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.RelayOnce(ctx, nil)
	if err != nil || res.Published != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := s.ConsumeInbound(ctx, 10); err != nil {
		t.Fatal(err)
	}
	var eventID string
	if err := s.db.QueryRowContext(ctx, `SELECT event_id FROM outbox`).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	n, err := s.LedgerCount(ctx, eventID)
	if err != nil || n != 3 {
		t.Fatalf("ledger rows %d %v", n, err)
	}
}

func TestPoisonMessageReachesDLQ(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if err := s.SetFlag(ctx, "poisonMessage", true); err != nil {
		t.Fatal(err)
	}
	ev := Event{ID: "e1", Type: "PaymentAuthorised", Payload: []byte(`{"order_id":"o","amount_cents":10}`)}
	for range 2 {
		if err := s.HandleEvent(ctx, ev); err == nil {
			t.Fatal("expected retryable failure")
		}
	}
	if err := s.HandleEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	depth, err := s.DLQDepth(ctx)
	if err != nil || depth != 1 {
		t.Fatalf("depth %d %v", depth, err)
	}
	now := s.now()
	tok := token.Sign([]byte("test-secret"), "inc", "replay-dlq", map[string]any{"topic": "payments.dlq", "disable_flag": "poisonMessage"}, now)
	res, err := s.Apply(ctx, remediate.Request{
		IncidentID: "inc", Action: "replay-dlq",
		Args: map[string]any{"topic": "payments.dlq", "disable_flag": "poisonMessage"}, Token: tok,
	})
	if err != nil || !res.Applied {
		t.Fatalf("%+v %v", res, err)
	}
	if s.Flag(ctx, "poisonMessage") {
		t.Fatal("flag still on")
	}
	depth, _ = s.DLQDepth(ctx)
	if depth != 0 {
		t.Fatalf("depth after replay %d", depth)
	}
	audits, _ := s.AuditCount(ctx)
	if audits != 1 {
		t.Fatalf("audits %d", audits)
	}
}

func TestApplyRejectsBadTokenAndDryRun(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	args := map[string]any{"name": "poisonMessage", "enabled": true}
	if _, err := s.Apply(ctx, remediate.Request{IncidentID: "inc", Action: "toggle-flag", Args: args, Token: "nope"}); err == nil {
		t.Fatal("expected token error")
	}
	dry, err := s.Apply(ctx, remediate.Request{IncidentID: "inc", Action: "toggle-flag", Args: args, DryRun: true})
	if err != nil || !dry.DryRun {
		t.Fatalf("%+v %v", dry, err)
	}
	if n, _ := s.AuditCount(ctx); n != 0 {
		t.Fatalf("dry run wrote an audit row: %d", n)
	}
	if s.Flag(ctx, "poisonMessage") {
		t.Fatal("dry run changed the flag")
	}
}

func TestCaptureTimeoutSticksSaga(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if err := s.SetFlag(ctx, "captureTimeout", true); err != nil {
		t.Fatal(err)
	}
	state, err := s.StartSaga(ctx, "order-1", 500, "mastercard")
	if err != nil || state != "stuck" {
		t.Fatalf("state %s %v", state, err)
	}
	now := s.now()
	args := map[string]any{"reason": "capture timeout", "order_id": "order-1"}
	tok := token.Sign([]byte("test-secret"), "inc", "run-saga-compensation", args, now)
	if _, err := s.Apply(ctx, remediate.Request{IncidentID: "inc", Action: "run-saga-compensation", Args: args, Token: tok}); err != nil {
		t.Fatal(err)
	}
	state, _ = s.SagaState(ctx, "order-1")
	if state != "compensated" {
		t.Fatalf("state %s", state)
	}
}

func TestRelayStall(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.Authorize(ctx, AuthRequest{IdempotencyKey: "k", OrderID: "o", AmountCents: 1, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFlag(ctx, "outboxRelayStall", true); err != nil {
		t.Fatal(err)
	}
	res, err := s.RelayOnce(ctx, nil)
	if err != nil || !res.Stalled || res.Published != 0 {
		t.Fatalf("%+v %v", res, err)
	}
}
