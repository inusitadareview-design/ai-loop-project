// runs.go exposes a read-only run history derived from the append-only memory
// log (Sprint 21a). No new storage: a "run" is a group of events delimited by a
// pipeline_started event and a terminal pipeline_* event.
//
// Guardrails: I5/G3.4 (bounded reads via Store.LastN, ceiling aligned with
// getPipelineMemory), G5.1 (errors wrapped and surfaced), I6 (console read
// surface), and the serialization standard (explicit json tags everywhere).
package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SEU_USUARIO/ai-loop-project/internal/memory"
)

// Bounded window over the event log (G3.4). The ceiling matches
// getPipelineMemory so two endpoints never read the same store with
// different budgets. A news_blog run emits ~10-15 events, so 500 events
// cover roughly 30-50 runs. Pagination is a future increment.
const (
	defaultRunEventLimit = 200
	maxRunEventLimit     = 500
)

// RunSummary is one execution of a pipeline. Timestamps are Unix SECONDS,
// matching memory.Event — not the RFC3339 strings used by WSEvent. Duration is
// therefore whole seconds; the field name must not imply millisecond precision.
type RunSummary struct {
	ID              string  `json:"id"`
	Pipeline        string  `json:"pipeline"`
	Status          string  `json:"status"` // running | completed | failed | paused | unknown
	StartedAt       int64   `json:"started_at"`
	FinishedAt      int64   `json:"finished_at,omitempty"`
	DurationSeconds int64   `json:"duration_seconds"`
	Stages          int     `json:"stages"`
	CostUSD         float64 `json:"cost_usd"`
	Error           string  `json:"error,omitempty"`
}

// RunEvent is one memory event inside a run, passed through uninterpreted.
type RunEvent struct {
	ID        string                 `json:"id"`
	StageID   string                 `json:"stage_id,omitempty"`
	Type      string                 `json:"type"`
	Timestamp int64                  `json:"timestamp"`
	Data      map[string]interface{} `json:"data,omitempty"`
}

// RunDetail embeds the summary so its fields marshal inline.
type RunDetail struct {
	RunSummary
	Events []RunEvent `json:"events"`
}

func isRunStart(eventType string) bool {
	return strings.HasPrefix(eventType, "pipeline_") && strings.Contains(eventType, "start")
}

// terminalStatus accepts both "pipeline_completed" and "pipeline_complete"
// because both spellings appear in the codebase (WS hub vs store doc comment).
func terminalStatus(eventType string) (string, bool) {
	if !strings.HasPrefix(eventType, "pipeline_") {
		return "", false
	}
	switch {
	case strings.Contains(eventType, "complete"):
		return "completed", true
	case strings.Contains(eventType, "fail"), strings.Contains(eventType, "error"):
		return "failed", true
	case strings.Contains(eventType, "paus"):
		return "paused", true
	}
	return "", false
}

func finaliseRun(run *RunDetail) {
	seen := make(map[string]struct{})
	for _, ev := range run.Events {
		if ev.StageID != "" {
			seen[ev.StageID] = struct{}{}
		}
	}
	run.Stages = len(seen)

	last := run.StartedAt
	if run.FinishedAt > 0 {
		last = run.FinishedAt
	} else if n := len(run.Events); n > 0 {
		last = run.Events[n-1].Timestamp
	}
	if last > run.StartedAt {
		run.DurationSeconds = last - run.StartedAt
	}
}

// groupRuns folds a chronological event slice into runs, newest first.
// Store.LastN returns oldest-to-newest, which is what this expects.
func groupRuns(pipeline string, events []memory.Event) []RunDetail {
	runs := make([]RunDetail, 0)
	var cur *RunDetail

	flush := func() {
		if cur != nil {
			finaliseRun(cur)
			runs = append(runs, *cur)
			cur = nil
		}
	}

	for _, ev := range events {
		if isRunStart(ev.Type) {
			flush()
			cur = &RunDetail{
				RunSummary: RunSummary{
					ID: ev.ID, Pipeline: pipeline, Status: "running", StartedAt: ev.Timestamp,
				},
				Events: make([]RunEvent, 0, 8),
			}
		}

		if cur == nil {
			// The bounded window cut this run's start event. Report an
			// explicitly "unknown" run rather than inventing a start time.
			cur = &RunDetail{
				RunSummary: RunSummary{
					ID: ev.ID, Pipeline: pipeline, Status: "unknown", StartedAt: ev.Timestamp,
				},
				Events: make([]RunEvent, 0, 8),
			}
		}

		cur.Events = append(cur.Events, RunEvent{
			ID: ev.ID, StageID: ev.StageID, Type: ev.Type,
			Timestamp: ev.Timestamp, Data: ev.Data,
		})

		if cost, ok := ev.Data["cost_usd"].(float64); ok {
			cur.CostUSD += cost
		}
		if msg, ok := ev.Data["error"].(string); ok && msg != "" {
			cur.Error = msg
		}

		if status, terminal := terminalStatus(ev.Type); terminal {
			cur.Status = status
			cur.FinishedAt = ev.Timestamp
			flush()
		}
	}
	flush()

	for i, j := 0, len(runs)-1; i < j; i, j = i+1, j-1 {
		runs[i], runs[j] = runs[j], runs[i]
	}
	return runs
}

// parseRunLimit validates ?limit=. Values above the ceiling are clamped, and
// the effective window is echoed back so the caller knows what was actually read.
func parseRunLimit(raw string) (int, error) {
	if raw == "" {
		return defaultRunEventLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("limit must be an integer, got %q", raw)
	}
	if n < 1 {
		return 0, fmt.Errorf("limit must be >= 1, got %d", n)
	}
	if n > maxRunEventLimit {
		return maxRunEventLimit, nil
	}
	return n, nil
}

// listPipelineRuns handles GET /api/v1/pipelines/{name}/runs?limit=N.
func (h *handlers) listPipelineRuns(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		writeError(w, http.StatusBadRequest, errors.New("api: pipeline name is required"))
		return
	}

	// G2.2: validate pipeline name format.
	if !pipelineNameRegex.MatchString(name) {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid pipeline name %q", name))
		return
	}

	limit, err := parseRunLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("api: %w", err))
		return
	}

	events, err := h.memory.LastN(r.Context(), name, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("api: read memory: %w", err))
		return
	}

	grouped := groupRuns(name, events)
	summaries := make([]RunSummary, 0, len(grouped))
	for _, run := range grouped {
		summaries = append(summaries, run.RunSummary)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"pipeline":     name,
		"runs":         summaries,
		"event_window": limit,
	})
}

// getPipelineRun handles GET /api/v1/pipelines/{name}/runs/{runID}.
func (h *handlers) getPipelineRun(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	runID := chi.URLParam(r, "runID")
	if name == "" || runID == "" {
		writeError(w, http.StatusBadRequest, errors.New("api: pipeline name and run id are required"))
		return
	}

	// G2.2: validate pipeline name format.
	if !pipelineNameRegex.MatchString(name) {
		writeError(w, http.StatusBadRequest,
			fmt.Errorf("api: invalid pipeline name %q", name))
		return
	}

	limit, err := parseRunLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("api: %w", err))
		return
	}

	events, err := h.memory.LastN(r.Context(), name, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("api: read memory: %w", err))
		return
	}

	for _, run := range groupRuns(name, events) {
		if run.ID == runID {
			writeJSON(w, http.StatusOK, run)
			return
		}
	}

	writeError(w, http.StatusNotFound,
		fmt.Errorf("api: run %q not found in the last %d events of %q", runID, limit, name))
}
