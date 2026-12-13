// Package payhttp is the HTTP API for the payments vertical slice.
package payhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/dipjyoti-metia/incident-investigator/internal/estate"
	"github.com/dipjyoti-metia/incident-investigator/internal/paydb"
	"github.com/dipjyoti-metia/incident-investigator/internal/remediate"
	"github.com/dipjyoti-metia/incident-investigator/internal/scenario"
	"github.com/dipjyoti-metia/incident-investigator/internal/synth"
)

// Server exposes authorisation, the saga, observability reads, and remediation.
type Server struct {
	Store      *paydb.Store
	DemoInject bool
}

// Handler returns the route map.
func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte(s.Store.MetricsText(r.Context())))
	})
	mux.HandleFunc("POST /v1/authorize", s.authorize)
	mux.HandleFunc("POST /v1/capture", s.capture)
	mux.HandleFunc("POST /v1/orders", s.order)
	mux.HandleFunc("POST /v1/relay", s.relay)
	mux.HandleFunc("POST /v1/settle", s.settle)
	mux.HandleFunc("GET /v1/flags", s.flags)
	mux.HandleFunc("POST /v1/flags/{name}", s.injectFlag)
	mux.HandleFunc("GET /v1/spans", s.spans)
	mux.HandleFunc("GET /v1/logs", s.logs)
	mux.HandleFunc("GET /v1/kafka", s.kafka)
	mux.HandleFunc("GET /v1/sagas/{id}", s.saga)
	mux.HandleFunc("POST /v1/remediation/actions", s.remediate)
	mux.HandleFunc("GET /v1/fraud/window", s.fraudWindow)
	mux.HandleFunc("GET /v1/disputes/{id}", s.dispute)
	mux.HandleFunc("GET /v1/services", s.services)
	mux.HandleFunc("GET /v1/deploys", s.deploys)
	mux.HandleFunc("GET /v1/scenarios", s.listScenarios)
	mux.HandleFunc("POST /v1/scenarios/{id}", s.runScenario)
	return mux
}

func (s Server) authorize(w http.ResponseWriter, r *http.Request) {
	var req paydb.AuthRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res, err := s.Store.Authorize(r.Context(), req)
	if errors.Is(err, paydb.ErrIdempotencyConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s Server) capture(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IdempotencyKey string `json:"idempotency_key"`
		AuthID         string `json:"auth_id"`
		OrderID        string `json:"order_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res, err := s.Store.Capture(r.Context(), req.IdempotencyKey, req.AuthID, req.OrderID)
	if errors.Is(err, paydb.ErrCaptureTimeout) {
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s Server) order(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OrderID     string `json:"order_id"`
		AmountCents int64  `json:"amount_cents"`
		CardBrand   string `json:"card_brand"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	state, err := s.Store.StartSaga(r.Context(), req.OrderID, req.AmountCents, req.CardBrand)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"order_id": req.OrderID, "state": state})
}

func (s Server) relay(w http.ResponseWriter, r *http.Request) {
	res, err := s.Store.RelayOnce(r.Context(), nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s Server) settle(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.ConsumeInbound(r.Context(), 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"consumed": n})
}

func (s Server) flags(w http.ResponseWriter, r *http.Request) {
	body, err := s.Store.FlagDocument(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s Server) injectFlag(w http.ResponseWriter, r *http.Request) {
	if !s.DemoInject {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "DEMO_INJECT is off; change flags through the remediation API"})
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Store.SetFlag(r.Context(), r.PathValue("name"), body.Enabled); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": r.PathValue("name"), "enabled": body.Enabled})
}

func (s Server) spans(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n <= 0 {
		n = 50
	}
	rows, err := s.Store.Spans(r.Context(), n)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if rows == nil {
		rows = []paydb.Span{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s Server) logs(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n <= 0 {
		n = 50
	}
	rows, err := s.Store.Logs(r.Context(), n)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if rows == nil {
		rows = []paydb.Log{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s Server) kafka(w http.ResponseWriter, r *http.Request) {
	view, err := s.Store.KafkaView(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s Server) saga(w http.ResponseWriter, r *http.Request) {
	state, err := s.Store.SagaState(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"order_id": r.PathValue("id"), "state": state})
}

func (s Server) remediate(w http.ResponseWriter, r *http.Request) {
	var req remediate.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res, err := s.Store.Apply(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s Server) fraudWindow(w http.ResponseWriter, r *http.Request) {
	pattern := r.URL.Query().Get("pattern")
	if pattern == "" {
		pattern = "visa_new_device"
	}
	writeJSON(w, http.StatusOK, synth.WindowSummary(pattern))
}

func (s Server) dispute(w http.ResponseWriter, r *http.Request) {
	d, ok := synth.DisputeByID(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown dispute"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": d.ID, "reason": d.Reason, "narrative": d.Narrative, "amount_cents": d.AmountCents,
		"authorised_cents": d.AuthorisedCents, "captured_cents": d.CapturedCents,
		"delivered": d.Delivered, "device_new": d.DeviceNew, "merchant": d.Merchant,
		"outbox_event": d.OutboxEvent, "settlement_status": d.SettlementStatus,
		"customer_prior_disputes": d.CustomerPriorDisputes, "days_since_txn": d.DaysSinceTxn,
	})
}

func (s Server) services(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"services": estate.Services})
}

func (s Server) deploys(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n <= 0 {
		n = 20
	}
	rows, err := s.Store.Deploys(r.Context(), n)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if rows == nil {
		rows = []paydb.Deploy{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active_scenario": s.Store.ActiveScenario(r.Context()),
		"deploys":         rows,
	})
}

func (s Server) listScenarios(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"active":    s.Store.ActiveScenario(r.Context()),
		"scenarios": scenario.Catalogue,
	})
}

func (s Server) runScenario(w http.ResponseWriter, r *http.Request) {
	if !s.DemoInject {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "DEMO_INJECT is off; scenarios are demo-only"})
		return
	}
	sc, err := s.Store.ApplyScenario(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          sc.ID,
		"fault":       sc.Fault,
		"alert":       sc.Alert,
		"root_cause":  sc.RootCause,
		"remediation": sc.Remediation,
		"hint":        "Ground truth is for the demo operator. The agent must dig for it in telemetry.",
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
