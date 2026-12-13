package payhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dipjyoti-metia/incident-investigator/internal/paydb"
)

func TestScenarioEndpoints(t *testing.T) {
	ctx := t.Context()
	s, err := paydb.Open(ctx, filepath.Join(t.TempDir(), "p.db"), []byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	h := Server{Store: s, DemoInject: true}.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/scenarios", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/scenarios/cache-stampede", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("run %d %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["fault"] != "cacheStampede" {
		t.Fatalf("%v", body)
	}
	if !s.Flag(ctx, "cacheStampede") || !s.Flag(ctx, "inventoryCacheTTLAggressive") {
		t.Fatal("flags not set")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/services", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("services %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/deploys", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("deploys %d", rec.Code)
	}
	var dep map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &dep); err != nil {
		t.Fatal(err)
	}
	if dep["active_scenario"] != "cache-stampede" {
		t.Fatalf("%v", dep)
	}
}

func TestScenarioRequiresDemoInject(t *testing.T) {
	ctx := t.Context()
	s, err := paydb.Open(ctx, filepath.Join(t.TempDir(), "p.db"), []byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	h := Server{Store: s, DemoInject: false}.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/scenarios/pool-exhaustion", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d", rec.Code)
	}
}
