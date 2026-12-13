package payhttp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dipjyoti-metia/incident-investigator/internal/paydb"
)

func TestDemoInjectStaysOff(t *testing.T) {
	ctx := t.Context()
	s, err := paydb.Open(ctx, filepath.Join(t.TempDir(), "p.db"), []byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	h := Server{Store: s, DemoInject: false}.Handler()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/flags/poisonMessage", bytes.NewBufferString(`{"enabled":true}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d", rec.Code)
	}
	if s.Flag(ctx, "poisonMessage") {
		t.Fatal("flag changed without the demo switch")
	}
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/remediation/actions", bytes.NewBufferString(`{"incident_id":"i","action":"toggle-flag","args":{"name":"poisonMessage","enabled":true},"approval_token":"nope"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remediation %d %s", rec.Code, rec.Body.String())
	}
}
