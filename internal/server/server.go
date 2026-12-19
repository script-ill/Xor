package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/script-ill/xor/internal/engine"
	"github.com/script-ill/xor/internal/store"
	"github.com/script-ill/xor/internal/web"
)

func New(s *store.Store, g *engine.Guard, onRun func(ctx context.Context, taskID string)) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprintln(w, `{"status":"ok"}`)
	})

	mux.HandleFunc("GET /api/tasks", func(w http.ResponseWriter, r *http.Request) {
		tasks, err := s.ListTasks(r.Context())
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, tasks)
	})

	// create a task from the GUI
	mux.HandleFunc("POST /api/tasks", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name         string `json:"name"`
			Goal         string `json:"goal"`
			Company      string `json:"company"`
			BudgetTurns  int    `json:"budget_turns"`
			BudgetTokens int    `json:"budget_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Name == "" || body.Goal == "" {
			http.Error(w, "name and goal required", 400)
			return
		}
		if body.Company == "" {
			body.Company = "default"
		}
		cid, err := s.EnsureCompany(r.Context(), body.Company)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		t := &store.Task{CompanyID: cid, Name: body.Name, Goal: body.Goal,
			BudgetTokens: body.BudgetTokens, BudgetTurns: body.BudgetTurns}
		if err := s.CreateTask(r.Context(), t); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		_ = s.Emit(r.Context(), t.ID, "task_created", map[string]any{"name": t.Name})
		writeJSON(w, t)
	})

	mux.HandleFunc("POST /api/tasks/{id}/run", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, err := s.GetTask(r.Context(), id); err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		// detached from the request lifecycle on purpose: the run outlives it
		go onRun(context.Background(), id)
		writeJSON(w, map[string]string{"status": "started", "task": id})
	})

	// long-poll (CLI friendly)
	mux.HandleFunc("GET /api/tasks/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		ctx := r.Context()
		deadline := time.Now().Add(55 * time.Second)
		for {
			events, err := s.EventsAfter(ctx, id, after, 200)
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			if len(events) > 0 {
				writeJSON(w, events)
				return
			}
			if time.Now().After(deadline) {
				writeJSON(w, []store.Event{})
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
	})

	// live stream (GUI friendly)
	mux.HandleFunc("GET /api/tasks/{id}/events/sse", HandleSSE(s))

	// human-in-the-loop approvals
	mux.HandleFunc("GET /api/approvals", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, g.Pending(r.URL.Query().Get("task")))
	})
	mux.HandleFunc("POST /api/approvals/{id}/decide", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Approved bool `json:"approved"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		ok := g.Decide(r.PathValue("id"), engine.Decision{Approved: body.Approved, By: "human"})
		writeJSON(w, map[string]bool{"ok": ok})
	})

	// findings + evidence for the GUI
	mux.HandleFunc("GET /api/findings", func(w http.ResponseWriter, r *http.Request) {
		fs, err := s.ListFindings(r.Context(), r.URL.Query().Get("task"), r.URL.Query().Get("severity"))
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, fs)
	})
	mux.HandleFunc("GET /api/evidence", func(w http.ResponseWriter, r *http.Request) {
		task := r.URL.Query().Get("task")
		if task == "" {
			http.Error(w, "task required", 400)
			return
		}
		evs, err := s.ListEvidence(r.Context(), task)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, evs)
	})

	// embedded dashboard (GUI) — registered last so API routes win
	mux.Handle("GET /", web.Handler())

	return log(mux)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func log(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		fmt.Printf("[api] %s %s (%s)\n", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}
