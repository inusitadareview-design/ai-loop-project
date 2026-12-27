package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SEU_USUARIO/ai-loop-project/internal/engine"
	"github.com/SEU_USUARIO/ai-loop-project/internal/memory"
	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"github.com/SEU_USUARIO/ai-loop-project/internal/scheduler"
	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

// testEnv bundles everything needed to exercise handlers in tests.
type testEnv struct {
	cfg       *config.Config
	logger    *observability.Logger
	scheduler *scheduler.Scheduler
	memory    *memory.Store
	engine    *engine.Engine
	server    *Server
	dir       string
}

// newTestEnv builds a complete test environment in a fresh temp dir.
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()

	cfg := &config.Config{
		App: config.App{
			Name:        "ai-loop-test",
			Version:     "test",
			Environment: "test",
		},
		Paths: config.Paths{
			MemoryDir:    filepath.Join(dir, "memory"),
			PipelinesDir: filepath.Join(dir, "pipelines"),
		},
		Logging: config.Logging{
			Level:      "error",
			File:       filepath.Join(dir, "logs", "ai_loop.log"),
			MaxSizeMB:  1,
			MaxBackups: 1,
			JSON:       true,
		},
		Scheduler: config.Scheduler{
			Enabled:                true,
			Timezone:               "UTC",
			MaxConcurrentPipelines: 1,
			LockStaleSeconds:       3600,
		},
		Pipeline: config.Pipeline{
			RequireReview:    true,
			DeadLoopFailures: 3,
		},
		Server: config.Server{
			Host: "127.0.0.1",
			Port: 0,
		},
	}

	for _, p := range []string{
		cfg.Paths.MemoryDir,
		cfg.Paths.PipelinesDir,
		filepath.Dir(cfg.Logging.File),
		filepath.Join(filepath.Dir(cfg.Logging.File), "..", "locks"),
	} {
		if err := os.MkdirAll(p, 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
	}

	lg, err := observability.New(cfg)
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })

	eng := engine.NewEngine()

	sched, err := scheduler.New(eng, cfg, lg)
	if err != nil {
		t.Fatalf("scheduler: %v", err)
	}

	mem, err := memory.NewStore(cfg.Paths.MemoryDir)
	if err != nil {
		t.Fatalf("memory: %v", err)
	}

	srv, err := NewServer(cfg, lg, sched, mem, eng, "test-version")
	if err != nil {
		t.Fatalf("server: %v", err)
	}

	return &testEnv{
		cfg:       cfg,
		logger:    lg,
		scheduler: sched,
		memory:    mem,
		engine:    eng,
		server:    srv,
		dir:       dir,
	}
}

// withLoopbackOrigin stamps a state-changing request as a legitimate
// same-origin loopback client (G2.4/D8). httptest.NewRequest defaults
// Host to example.com and sends no Origin; without this the security
// middleware 403s before the handler runs.
func withLoopbackOrigin(req *http.Request) {
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "http://127.0.0.1:8080")
}

// --- Health & Version -------------------------------------------------

func TestHealth_Returns200(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("GET", "/health", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("status = %q, want ok", body["status"])
	}
}

func TestVersion_ReturnsConfiguredVersion(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("GET", "/version", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["version"] != "test-version" {
		t.Errorf("version = %q, want test-version", body["version"])
	}
}

// --- List pipelines ---------------------------------------------------

const testPipelineYAML = `
name: news_blog
description: Test pipeline
schedule:
  enabled: true
  cron: "0 8 * * *"
model:
  preferred: test-model
  max_tokens: 100
  temperature: 0.5
stages:
  - id: plan
    action: generate
    output_key: plan
limits:
  require_review: true
  dead_loop_failures: 3
`

func TestListPipelines_Empty(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("GET", "/api/v1/pipelines", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body []pipelineSummary
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body) != 0 {
		t.Errorf("len = %d, want 0", len(body))
	}
}

func TestListPipelines_ReturnsAllYAMLs(t *testing.T) {
	e := newTestEnv(t)

	// Write two pipeline YAMLs.
	for _, name := range []string{"news_blog", "summarize"} {
		yaml := `name: ` + name + `
description: Test
schedule:
  enabled: true
  cron: "0 8 * * *"
model:
  preferred: test-model
  max_tokens: 100
  temperature: 0.5
stages:
  - id: plan
    action: generate
    output_key: plan
limits:
  require_review: true
  dead_loop_failures: 3
`
		path := filepath.Join(e.cfg.Paths.PipelinesDir, name+".yaml")
		if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	req := httptest.NewRequest("GET", "/api/v1/pipelines", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body []pipelineSummary
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body) != 2 {
		t.Fatalf("len = %d, want 2", len(body))
	}
}

// --- Get pipeline -----------------------------------------------------

func TestGetPipeline_Found(t *testing.T) {
	e := newTestEnv(t)
	path := filepath.Join(e.cfg.Paths.PipelinesDir, "news_blog.yaml")
	if err := os.WriteFile(path, []byte(testPipelineYAML), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	req := httptest.NewRequest("GET", "/api/v1/pipelines/news_blog", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestGetPipeline_NotFound(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("GET", "/api/v1/pipelines/nonexistent", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// --- CORS -------------------------------------------------------------

func TestCORS_HeadersPresent(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("OPTIONS", "/api/v1/pipelines", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", "GET")
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got == "" {
		t.Error("CORS Allow-Origin header missing")
	}
}

// --- NewServer --------------------------------------------------------

func TestNewServer_NilDependencies(t *testing.T) {
	_, err := NewServer(nil, nil, nil, nil, nil, "")
	if err == nil {
		t.Error("expected error for nil dependencies")
	}
}

func TestResetPipelineFailures_Success(t *testing.T) {
	e := newTestEnv(t)

	// Write a pipeline YAML.
	path := filepath.Join(e.cfg.Paths.PipelinesDir, "news_blog.yaml")
	if err := os.WriteFile(path, []byte(testPipelineYAML), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Directly write the failure file to simulate 3 consecutive failures.
	// This pauses the pipeline (G4.1).
	failPath := filepath.Join(e.cfg.Paths.MemoryDir, "news_blog.failures")
	if err := os.WriteFile(failPath, []byte("3"), 0o640); err != nil {
		t.Fatalf("write failure file: %v", err)
	}

	req := httptest.NewRequest("DELETE", "/api/v1/pipelines/news_blog/failures", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["resumed"] != true {
		t.Errorf("resumed = %v, want true", body["resumed"])
	}
}

func TestResetPipelineFailures_NotPaused(t *testing.T) {
	e := newTestEnv(t)

	// Write a pipeline YAML (no failures).
	path := filepath.Join(e.cfg.Paths.PipelinesDir, "news_blog.yaml")
	if err := os.WriteFile(path, []byte(testPipelineYAML), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	req := httptest.NewRequest("DELETE", "/api/v1/pipelines/news_blog/failures", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["resumed"] != false {
		t.Errorf("resumed = %v, want false", body["resumed"])
	}
}

func TestResetPipelineFailures_NotFound(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("DELETE", "/api/v1/pipelines/nonexistent/failures", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// --- Budget ----------------------------------------------------------

func TestGetBudget_ReturnsZeroWhenNoEvents(t *testing.T) {
	e := newTestEnv(t)
	e.cfg.Budget.DailyLimitUSD = 10.0

	req := httptest.NewRequest("GET", "/api/v1/budget", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body budgetResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body.DailyLimitUSD != 10.0 {
		t.Errorf("daily_limit_usd = %v, want 10.0", body.DailyLimitUSD)
	}
	if body.SpentUSD != 0.0 {
		t.Errorf("spent_usd = %v, want 0.0", body.SpentUSD)
	}
	if body.RemainingUSD != 10.0 {
		t.Errorf("remaining_usd = %v, want 10.0", body.RemainingUSD)
	}
}

func TestGetBudget_ReturnsSpentFromMemory(t *testing.T) {
	e := newTestEnv(t)
	e.cfg.Budget.DailyLimitUSD = 10.0

	// Pre-populate memory with cost events.
	now := time.Now().Unix()
	events := []memory.Event{
		{ID: "e1", PipelineID: "p1", Timestamp: now, Type: "http_call_cost", Data: map[string]interface{}{"cost_usd": 2.5}},
		{ID: "e2", PipelineID: "p1", Timestamp: now, Type: "http_call_cost", Data: map[string]interface{}{"cost_usd": 1.5}},
	}
	for _, ev := range events {
		if err := e.memory.Append(context.Background(), ev.PipelineID, ev); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	req := httptest.NewRequest("GET", "/api/v1/budget", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body budgetResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if body.DailyLimitUSD != 10.0 {
		t.Errorf("daily_limit_usd = %v, want 10.0", body.DailyLimitUSD)
	}
	if body.SpentUSD != 4.0 {
		t.Errorf("spent_usd = %v, want 4.0", body.SpentUSD)
	}
	if body.RemainingUSD != 6.0 {
		t.Errorf("remaining_usd = %v, want 6.0", body.RemainingUSD)
	}
}

// --- Name validation (G2.2) -------------------------------------------

// A dot-bearing name is routable by chi but fails pipelineNameRegex. A literal
// "../" is cleaned by the router before the handler, so it cannot exercise this
// gate (G5.5). Without the gate the name reaches LoadPipeline/Stat and yields 404.

func TestGetPipeline_RejectsInvalidName(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("GET", "/api/v1/pipelines/bad.name", nil)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid pipeline name") {
		t.Fatalf("body = %q, want it to name the invalid name", rec.Body.String())
	}
}

func TestRunPipeline_RejectsInvalidName(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("POST", "/api/v1/pipelines/bad.name/run", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid pipeline name") {
		t.Fatalf("body = %q, want it to name the invalid name", rec.Body.String())
	}
}

func TestResetPipelineFailures_RejectsInvalidName(t *testing.T) {
	e := newTestEnv(t)

	req := httptest.NewRequest("DELETE", "/api/v1/pipelines/bad.name/failures", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid pipeline name") {
		t.Fatalf("body = %q, want it to name the invalid name", rec.Body.String())
	}
}

// v1.138.2: a write must preserve what the caller sent. The editor passes the
// GET object wholesale (PipelineEditor.tsx:185 -> useAPI.ts:106, no filtering),
// so the loss is entirely in the handler rebuild. Every symbol here pre-exists,
// so this compiles against pre-change production and yields a GENUINE RED.
func TestPipelineWrite_PreservesStageConfig(t *testing.T) {
	const body = `{"name":"cfg_probe","stages":[{"id":"fetch","action":"web_fetch","output_key":"news",` +
		`"config":{"urls":["https://a.example/feed","https://b.example/feed"],"max_items":6}}],` +
		`"memory":{"enabled":true,"store_outputs":true,"compress_after_runs":7},` +
		`"cache":{"enabled":true,"ttl_minutes":60,"dir":"data/cache","max_entries":200,"max_bytes":52428800}}`
	const bare = `{"name":"cfg_probe","stages":[{"id":"fetch","action":"web_fetch","output_key":"news"}]}`
	cases := []struct {
		name       string
		method     string
		path       string
		payload    string
		wantCfg    bool
		seed       bool
		wantStatus int
	}{
		{"put_preserves_config", "PUT", "/api/v1/pipelines/cfg_probe", body, true, true, http.StatusOK},
		{"post_preserves_config", "POST", "/api/v1/pipelines", body, true, false, http.StatusCreated},
		{"absent_config_stays_absent", "PUT", "/api/v1/pipelines/cfg_probe", bare, false, true, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t)
			p := filepath.Join(e.cfg.Paths.PipelinesDir, "cfg_probe.yaml")
			if tc.seed {
				if err := os.WriteFile(p, []byte("name: cfg_probe\nstages:\n  - id: fetch\n    action: web_fetch\n    output_key: news\n"), 0o600); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.payload))
			req.Header.Set("Content-Type", "application/json")
			withLoopbackOrigin(req)
			rec := httptest.NewRecorder()
			e.server.Router().ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("write status = %d, want %d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			got, err := engine.LoadPipeline(context.Background(), p)
			if err != nil {
				t.Fatalf("re-read through the production loader: %v", err)
			}
			cfg := got.Stages[0].Config
			if !tc.wantCfg {
				if len(cfg) != 0 {
					t.Fatalf("config invented where the caller sent none: %v", cfg)
				}
				return
			}
			if cfg == nil {
				t.Fatal("stage config LOST: the caller sent urls and max_items, the file has none")
			}
			urls, ok := cfg["urls"].([]interface{})
			if !ok || len(urls) != 2 {
				t.Fatalf("urls = %v (%T), want 2 entries", cfg["urls"], cfg["urls"])
			}
			if cfg["max_items"] == nil {
				t.Fatal("max_items LOST from the stage config")
			}
			if got.Memory.CompressAfterRuns != 7 {
				t.Fatalf("memory.compress_after_runs = %d, want 7", got.Memory.CompressAfterRuns)
			}
			if got.Cache.MaxEntries != 200 || got.Cache.MaxBytes != 52428800 || got.Cache.Dir != "data/cache" {
				t.Fatalf("cache lost: entries=%d bytes=%d dir=%q", got.Cache.MaxEntries, got.Cache.MaxBytes, got.Cache.Dir)
			}
		})
	}
}

func TestPipelineWrites_AreOwnerOnly(t *testing.T) {
	e := newTestEnv(t)
	p := filepath.Join(e.cfg.Paths.PipelinesDir, "news_blog.yaml")
	payload := `{"name":"news_blog","stages":[{"id":"plan","action":"generate","output_key":"plan"}]}`
	send := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		withLoopbackOrigin(req)
		rec := httptest.NewRecorder()
		e.server.Router().ServeHTTP(rec, req)
		return rec
	}
	t.Run("create_new_file", func(t *testing.T) {
		rec := send("POST", "/api/v1/pipelines")
		if rec.Code != http.StatusCreated {
			t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if m := info.Mode().Perm(); m != 0o600 {
			t.Fatalf("created mode = %o, want 600", m)
		}
	})
	t.Run("update_existing_file", func(t *testing.T) {
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatalf("loosen: %v", err)
		}
		rec := send("PUT", "/api/v1/pipelines/news_blog")
		if rec.Code != http.StatusOK {
			t.Fatalf("update status = %d body=%s", rec.Code, rec.Body.String())
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if m := info.Mode().Perm(); m != 0o600 {
			t.Fatalf("existing-file mode = %o, want 600", m)
		}
	})
}
