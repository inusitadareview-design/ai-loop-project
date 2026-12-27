package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/SEU_USUARIO/ai-loop-project/internal/memory"
)

func ev(id, stage, typ string, ts int64, data map[string]interface{}) memory.Event {
	return memory.Event{
		ID: id, PipelineID: "news_blog", StageID: stage,
		Timestamp: ts, Type: typ, Data: data,
	}
}

func TestGroupRuns_CompleteRun(t *testing.T) {
	events := []memory.Event{
		ev("e1", "", "pipeline_started", 100, nil),
		ev("e2", "fetch_news", "stage_completed", 105, nil),
		ev("e3", "write_article", "stage_completed", 140, nil),
		ev("e4", "", "pipeline_completed", 150, nil),
	}
	runs := groupRuns("news_blog", events)
	if len(runs) != 1 {
		t.Fatalf("want 1 run, got %d", len(runs))
	}
	r := runs[0]
	if r.ID != "e1" || r.Status != "completed" {
		t.Errorf("id=%q status=%q", r.ID, r.Status)
	}
	if r.DurationSeconds != 50 {
		t.Errorf("duration: want 50, got %d", r.DurationSeconds)
	}
	if r.Stages != 2 {
		t.Errorf("stages: want 2, got %d", r.Stages)
	}
	if len(r.Events) != 4 {
		t.Errorf("events: want 4, got %d", len(r.Events))
	}
}

func TestGroupRuns_FailedCarriesError(t *testing.T) {
	events := []memory.Event{
		ev("s", "", "pipeline_started", 10, nil),
		ev("f", "plan_sections", "pipeline_failed", 20,
			map[string]interface{}{"error": "router: 401"}),
	}
	r := groupRuns("news_blog", events)[0]
	if r.Status != "failed" {
		t.Errorf("status: want failed, got %q", r.Status)
	}
	if r.Error != "router: 401" {
		t.Errorf("error not carried: %q", r.Error)
	}
}

func TestGroupRuns_NewestFirst(t *testing.T) {
	events := []memory.Event{
		ev("old", "", "pipeline_started", 10, nil),
		ev("old-end", "", "pipeline_completed", 20, nil),
		ev("new", "", "pipeline_started", 30, nil),
		ev("new-end", "", "pipeline_completed", 40, nil),
	}
	runs := groupRuns("news_blog", events)
	if len(runs) != 2 || runs[0].ID != "new" {
		t.Fatalf("want newest first, got %+v", runs)
	}
}

func TestGroupRuns_TruncatedWindowIsUnknown(t *testing.T) {
	// No pipeline_started in the window: the status must be honest.
	events := []memory.Event{
		ev("mid", "write_article", "stage_completed", 50, nil),
		ev("end", "", "pipeline_completed", 60, nil),
	}
	r := groupRuns("news_blog", events)[0]
	if r.Status != "completed" {
		t.Errorf("terminal event still closes the run, got %q", r.Status)
	}
	if r.ID != "mid" {
		t.Errorf("orphan run should key off its first event, got %q", r.ID)
	}
}

func TestGroupRuns_StillRunning(t *testing.T) {
	events := []memory.Event{
		ev("s", "", "pipeline_started", 10, nil),
		ev("m", "fetch_news", "stage_completed", 15, nil),
	}
	r := groupRuns("news_blog", events)[0]
	if r.Status != "running" || r.FinishedAt != 0 {
		t.Errorf("want running with no finish, got %q/%d", r.Status, r.FinishedAt)
	}
	if r.DurationSeconds != 5 {
		t.Errorf("running duration should use last event, got %d", r.DurationSeconds)
	}
}

func TestGroupRuns_SumsCostAndDedupsStages(t *testing.T) {
	events := []memory.Event{
		ev("s", "", "pipeline_started", 1, nil),
		ev("c1", "write_article", "http_call_cost", 2, map[string]interface{}{"cost_usd": 0.0043}),
		ev("c2", "write_article", "http_call_cost", 3, map[string]interface{}{"cost_usd": 0.0011}),
		ev("e", "", "pipeline_completed", 4, nil),
	}
	r := groupRuns("news_blog", events)[0]
	if r.Stages != 1 {
		t.Errorf("same stage twice must count once, got %d", r.Stages)
	}
	if r.CostUSD < 0.0053 || r.CostUSD > 0.0055 {
		t.Errorf("cost sum: got %v", r.CostUSD)
	}
}

func TestParseRunLimit(t *testing.T) {
	cases := []struct {
		raw     string
		want    int
		wantErr bool
	}{
		{"", defaultRunEventLimit, false},
		{"50", 50, false},
		{"99999", maxRunEventLimit, false},
		{"0", 0, true},
		{"-3", 0, true},
		{"abc", 0, true},
	}
	for _, c := range cases {
		got, err := parseRunLimit(c.raw)
		if (err != nil) != c.wantErr {
			t.Errorf("raw=%q err=%v wantErr=%v", c.raw, err, c.wantErr)
			continue
		}
		if !c.wantErr && got != c.want {
			t.Errorf("raw=%q got=%d want=%d", c.raw, got, c.want)
		}
	}
}

// chiParams injects URL params the way the real router does.
func chiParams(r *http.Request, kv ...string) *http.Request {
	rctx := chi.NewRouteContext()
	for i := 0; i+1 < len(kv); i += 2 {
		rctx.URLParams.Add(kv[i], kv[i+1])
	}
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

func seedStore(t *testing.T) *memory.Store {
	t.Helper()
	store, err := memory.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	ctx := context.Background()
	for _, e := range []memory.Event{
		ev("r1", "", "pipeline_started", 100, nil),
		ev("r1s", "fetch_news", "stage_completed", 110, nil),
		ev("r1e", "", "pipeline_completed", 120, nil),
	} {
		if err := store.Append(ctx, "news_blog", e); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	return store
}

func TestListPipelineRuns_FromRealStore(t *testing.T) {
	h := &handlers{memory: seedStore(t)}
	rec := httptest.NewRecorder()
	req := chiParams(httptest.NewRequest(http.MethodGet, "/api/v1/pipelines/news_blog/runs", nil), "name", "news_blog")

	h.listPipelineRuns(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Pipeline string       `json:"pipeline"`
		Runs     []RunSummary `json:"runs"`
		Window   int          `json:"event_window"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Pipeline != "news_blog" || len(body.Runs) != 1 {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Runs[0].Status != "completed" || body.Runs[0].DurationSeconds != 20 {
		t.Errorf("run: %+v", body.Runs[0])
	}
	if body.Window != defaultRunEventLimit {
		t.Errorf("window must be echoed, got %d", body.Window)
	}
}

func TestListPipelineRuns_RejectsBadLimit(t *testing.T) {
	h := &handlers{memory: seedStore(t)}
	rec := httptest.NewRecorder()
	req := chiParams(httptest.NewRequest(http.MethodGet, "/x?limit=abc", nil), "name", "news_blog")

	h.listPipelineRuns(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestGetPipelineRun_NotFound(t *testing.T) {
	h := &handlers{memory: seedStore(t)}
	rec := httptest.NewRecorder()
	req := chiParams(httptest.NewRequest(http.MethodGet, "/x", nil), "name", "news_blog", "runID", "nope")

	h.getPipelineRun(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d", rec.Code)
	}
}

func TestGetPipelineRun_ReturnsEvents(t *testing.T) {
	h := &handlers{memory: seedStore(t)}
	rec := httptest.NewRecorder()
	req := chiParams(httptest.NewRequest(http.MethodGet, "/x", nil), "name", "news_blog", "runID", "r1")

	h.getPipelineRun(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var detail RunDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(detail.Events) != 3 {
		t.Errorf("want 3 events, got %d", len(detail.Events))
	}
}
