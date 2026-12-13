// Package server is the investigator's HTTP surface: an Alertmanager webhook,
// a session list, and the human approval decision.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/alert"
	"github.com/dipjyoti-metia/incident-investigator/internal/scheduler"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/workflow"
	"google.golang.org/genai"
)

//go:embed ui/index.html
var uiFS embed.FS

// Server runs the graph and remembers paused approvals in the session service.
type Server struct {
	app       string
	user      string
	svc       session.Service
	runner    *runner.Runner
	deadlines *scheduler.Store
	mu        sync.Mutex
	running   map[string]struct{}
}

// Config wires the server. Agent is the investigator graph.
type Config struct {
	AppName   string
	UserID    string
	Service   session.Service
	Agent     agent.Agent
	Deadlines *scheduler.Store
}

// New builds the runner.
func New(cfg Config) (*Server, error) {
	if cfg.AppName == "" {
		cfg.AppName = "incident-investigator"
	}
	if cfg.UserID == "" {
		cfg.UserID = "oncall"
	}
	if cfg.Service == nil || cfg.Agent == nil {
		return nil, fmt.Errorf("session service and agent are required")
	}
	r, err := runner.New(runner.Config{AppName: cfg.AppName, Agent: cfg.Agent, SessionService: cfg.Service})
	if err != nil {
		return nil, fmt.Errorf("create runner: %w", err)
	}
	return &Server{app: cfg.AppName, user: cfg.UserID, svc: cfg.Service, runner: r, deadlines: cfg.Deadlines, running: map[string]struct{}{}}, nil
}

// Handler is the public HTTP API and the embedded approval page.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /webhook/alertmanager", s.webhook)
	mux.HandleFunc("POST /api/cases", s.startCase)
	mux.HandleFunc("GET /api/investigations", s.list)
	mux.HandleFunc("GET /api/investigations/{id}", s.get)
	mux.HandleFunc("POST /api/investigations/{id}/decision", s.decide)
	sub, err := fs.Sub(uiFS, "ui")
	if err != nil {
		// Embedded ui/ is required at build time; fail closed if the tree is missing.
		panic(fmt.Errorf("embed ui: %w", err))
	}
	mux.Handle("GET /ui/", http.StripPrefix("/ui/", http.FileServer(http.FS(sub))))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ui/", http.StatusFound)
	})
	return mux
}

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	in, err := alert.Parse(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	id := sanitize(in.IncidentID)
	ctx := r.Context()
	if _, err := s.svc.Get(ctx, &session.GetRequest{AppName: s.app, UserID: s.user, SessionID: id, ExcludeEvents: true}); errors.Is(err, session.ErrNotFound) {
		if _, err := s.svc.Create(ctx, &session.CreateRequest{AppName: s.app, UserID: s.user, SessionID: id, State: map[string]any{"incident_id": in.IncidentID}}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	raw, err := json.Marshal(in)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(string(raw))}}
	if r.URL.Query().Get("wait") == "1" {
		view, err := s.run(ctx, id, msg)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, view)
		return
	}
	go s.runAsync(r.Context(), id, msg, false)
	writeJSON(w, http.StatusAccepted, map[string]string{"session_id": id, "status": "started"})
}

func (s *Server) startCase(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	id := firstString(doc, "id", "dispute_id", "pattern", "incident_id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "case id is required"})
		return
	}
	id = sanitize(id)
	ctx := r.Context()
	if _, err := s.svc.Get(ctx, &session.GetRequest{AppName: s.app, UserID: s.user, SessionID: id, ExcludeEvents: true}); errors.Is(err, session.ErrNotFound) {
		if _, err := s.svc.Create(ctx, &session.CreateRequest{AppName: s.app, UserID: s.user, SessionID: id}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{genai.NewPartFromText(string(body))}}
	if r.URL.Query().Get("wait") == "1" {
		view, err := s.run(ctx, id, msg)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.noteDeadline(ctx, id, view)
		writeJSON(w, http.StatusOK, view)
		return
	}
	go s.runAsync(r.Context(), id, msg, true)
	writeJSON(w, http.StatusAccepted, map[string]string{"session_id": id, "status": "started"})
}

// runAsync starts an investigation detached from the request cancel signal.
func (s *Server) runAsync(parent context.Context, id string, msg *genai.Content, noteDeadline bool) {
	ctx := context.WithoutCancel(parent)
	view, err := s.run(ctx, id, msg)
	if err != nil {
		slog.Error("async investigation failed", "session_id", id, "err", err)
		return
	}
	if noteDeadline {
		s.noteDeadline(ctx, id, view)
	}
}

// noteDeadline records a future dispute deadline in the shared store.
// A past deadline was already handled by deadline_check on this run.
// Schedule is a no-op when the case id is already present.
func (s *Server) noteDeadline(ctx context.Context, id string, view View) {
	if s.deadlines == nil {
		return
	}
	due, ok := deadlineIn(view)
	if !ok || !due.After(time.Now()) {
		return
	}
	if err := s.deadlines.Schedule(ctx, scheduler.Job{
		ID: id, AppName: s.app, UserID: s.user, SessionID: id, Due: due,
	}); err != nil {
		slog.Error("schedule deadline", "session_id", id, "err", err)
	}
}

func deadlineIn(view View) (time.Time, bool) {
	var found time.Time
	ok := false
	for _, out := range view.Outputs {
		raw, err := json.Marshal(out)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		s, _ := m["deadline"].(string)
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			continue
		}
		found = t
		ok = true
	}
	return found, ok
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Approved bool   `json:"approved"`
		Approver string `json:"approver"`
		Comment  string `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.Approver == "" {
		body.Approver = "oncall"
	}
	view, err := s.view(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if view.InterruptID == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "investigation is not waiting for approval"})
		return
	}
	approved := "false"
	if body.Approved {
		approved = "true"
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID:       view.InterruptID,
		Name:     workflow.WorkflowInputFunctionCallName,
		Response: map[string]any{"approved": approved, "approver": body.Approver, "comment": body.Comment},
	}}}}
	out, err := s.run(r.Context(), id, msg)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	resp, err := s.svc.List(r.Context(), &session.ListRequest{AppName: s.app, UserID: s.user})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var items []View
	for _, sess := range resp.Sessions {
		v, err := s.view(r.Context(), sess.ID())
		if err != nil {
			continue
		}
		items = append(items, v)
	}
	if items == nil {
		items = []View{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"investigations": items})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	v, err := s.view(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) run(ctx context.Context, id string, msg *genai.Content) (View, error) {
	s.mu.Lock()
	if _, busy := s.running[id]; busy {
		s.mu.Unlock()
		return View{}, fmt.Errorf("session %s is already running", id)
	}
	s.running[id] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	var runErr error
	for _, err := range s.runner.Run(ctx, s.user, id, msg, agent.RunConfig{}) {
		if err != nil {
			runErr = err
			break
		}
	}
	viewCtx, viewCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer viewCancel()
	view, err := s.view(viewCtx, id)
	if err != nil {
		return View{}, fmt.Errorf("load session %s after run: %w", id, err)
	}
	if runErr != nil {
		view.Error = runErr.Error()
		return view, runErr
	}
	return view, nil
}

// View is what the approval UI renders.
type View struct {
	SessionID   string         `json:"session_id"`
	Status      string         `json:"status"`
	InterruptID string         `json:"interrupt_id,omitempty"`
	Message     string         `json:"message,omitempty"`
	Proposal    any            `json:"proposal,omitempty"`
	Nodes       []string       `json:"nodes"`
	Outputs     map[string]any `json:"outputs"`
	Error       string         `json:"error,omitempty"`
}

func (s *Server) view(ctx context.Context, id string) (View, error) {
	resp, err := s.svc.Get(ctx, &session.GetRequest{AppName: s.app, UserID: s.user, SessionID: id})
	if err != nil {
		return View{}, fmt.Errorf("get session %s: %w", id, err)
	}
	v := View{SessionID: id, Status: "running", Outputs: map[string]any{}, Nodes: []string{}}
	seen := map[string]bool{}
	i := 0
	interruptAt := -1
	finishedAt := -1
	for ev := range resp.Session.Events().All() {
		if ev == nil || ev.NodeInfo == nil {
			continue
		}
		name := ev.NodeInfo.Name()
		if name != "" && !seen[name] {
			seen[name] = true
			v.Nodes = append(v.Nodes, name)
		}
		if ev.Output != nil && name != "" {
			v.Outputs[name] = ev.Output
		}
		if ev.RequestedInput != nil {
			interruptAt = i
			v.InterruptID = ev.RequestedInput.InterruptID
			v.Message = ev.RequestedInput.Message
			v.Proposal = ev.RequestedInput.Payload
			v.Status = "awaiting_approval"
		}
		if name == "postmortem" || name == "execute_action" || name == "report" {
			finishedAt = i
		}
		i++
	}
	if finishedAt > interruptAt {
		v.InterruptID = ""
		v.Status = "complete"
		if seen["execute_action"] {
			v.Status = "executed"
		}
	}
	return v, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func sanitize(id string) string {
	id = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '-'
		}
	}, id)
	id = strings.Trim(id, "-")
	if id == "" {
		id = fmt.Sprintf("inc-%d", time.Now().Unix())
	}
	if len(id) > 80 {
		id = id[:80]
	}
	return id
}
