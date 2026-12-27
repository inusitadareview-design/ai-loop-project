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

	"github.com/go-chi/chi/v5"

	"github.com/SEU_USUARIO/ai-loop-project/internal/engine"
	"github.com/SEU_USUARIO/ai-loop-project/internal/memory"
	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"github.com/SEU_USUARIO/ai-loop-project/internal/router"
	"github.com/SEU_USUARIO/ai-loop-project/internal/scheduler"
	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

// newTestServer builds a REAL Server with every dependency wired, rooted in a
// temp dir. Handler-level tests call the handler function directly and therefore
// pass even when the route was never registered — this fixture exists so the
// chi router itself can be asserted (R2).
func newTestServer(t *testing.T) *Server {
	t.Helper()

	root := t.TempDir()
	cfg := &config.Config{
		App: config.App{Name: "test", Version: "0.0.0", Environment: "development"},
		Logging: config.Logging{
			Level: "error", File: filepath.Join(root, "logs", "test.log"),
			MaxSizeMB: 1, MaxBackups: 1, JSON: true,
		},
		Paths: config.Paths{
			MemoryDir:    filepath.Join(root, "memory"),
			OutputsDir:   filepath.Join(root, "outputs"),
			LogsDir:      filepath.Join(root, "logs"),
			CacheDir:     filepath.Join(root, "cache"),
			PipelinesDir: filepath.Join(root, "pipelines"),
		},
		Budget:    config.Budget{DailyLimitUSD: 0, MaxRequestsPerMinute: 20, BackoffBaseSeconds: 2},
		Scheduler: config.Scheduler{Enabled: false, Timezone: "UTC", MaxConcurrentPipelines: 1, LockStaleSeconds: 3600},
		Pipeline:  config.Pipeline{RequireReview: true, MaxIterations: 1, DeadLoopFailures: 3},
		Server:    config.Server{Host: "127.0.0.1", Port: 0},
	}

	for _, d := range []string{
		cfg.Paths.MemoryDir, cfg.Paths.OutputsDir,
		cfg.Paths.LogsDir, cfg.Paths.CacheDir, cfg.Paths.PipelinesDir,
	} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	logger, err := observability.New(cfg)
	if err != nil {
		t.Fatalf("observability.New: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := logger.Close(); closeErr != nil {
			t.Logf("logger close: %v", closeErr)
		}
	})

	tracer := observability.NewTracer(logger)
	client := router.NewClient(tracer)
	resolver := router.NewResolver(cfg, logger)

	eng := engine.NewEngineWithDeps(client, resolver)
	eng.SetConfig(cfg)

	mem, err := memory.NewStore(cfg.Paths.MemoryDir)
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}

	sched, err := scheduler.New(eng, cfg, logger)
	if err != nil {
		t.Fatalf("scheduler.New: %v", err)
	}

	srv, err := NewServer(cfg, logger, sched, mem, eng, "test")
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

// TestRouter_RegistersConsoleReadSurface walks the real chi tree. A handler
// that exists but is not routed fails here — which is exactly the gap that
// let a stale binary serve 404 while every unit test was green.
func TestRouter_RegistersConsoleReadSurface(t *testing.T) {
	srv := newTestServer(t)

	registered := make(map[string]bool)
	walkErr := chi.Walk(srv.Router(),
		func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			registered[method+" "+route] = true
			return nil
		})
	if walkErr != nil {
		t.Fatalf("chi.Walk: %v", walkErr)
	}

	want := []string{
		"GET /health",
		"GET /version",
		"GET /api/v1/pipelines",
		"GET /api/v1/pipelines/{name}",
		"GET /api/v1/pipelines/{name}/memory",
		"GET /api/v1/pipelines/{name}/runs",
		"GET /api/v1/pipelines/{name}/runs/{runID}",
		"GET /api/v1/logs",
		"GET /api/v1/budget",
		"GET /api/v1/drafts",
		"GET /api/v1/schedule/status",
		"GET /api/v1/templates",
		"GET /api/v1/ws",
	}
	for _, w := range want {
		if !registered[w] {
			t.Errorf("route not registered: %s", w)
		}
	}
}

// --- G2.4/D8: the security gate must reject cross-origin writes and WS upgrades ---
// These drive the REAL router. Before the middleware is registered they FAIL:
// cors.Handler only sets headers, it never rejects a cross-origin simple POST.

func TestRouter_RejectsCrossOriginStateChange(t *testing.T) {
	srv := newTestServer(t)

	cases := []struct {
		name   string
		method string
		path   string
		origin string
	}{
		{"run cross-origin", http.MethodPost, "/api/v1/pipelines/news_blog/run", "http://evil.example"},
		{"run missing origin", http.MethodPost, "/api/v1/pipelines/news_blog/run", ""},
		{"schedule patch cross-origin", http.MethodPatch, "/api/v1/pipelines/news_blog/schedule", "https://evil.example"},
		{"failures delete cross-origin", http.MethodDelete, "/api/v1/pipelines/news_blog/failures", "http://localhost.evil.example"},
		{"draft approve null origin", http.MethodPost, "/api/v1/drafts/x/approve", "null"},
		{"pipeline put lookalike host", http.MethodPut, "/api/v1/pipelines/news_blog", "http://127.0.0.1.evil.example"},
		{"settings put cross-origin", http.MethodPut, "/api/v1/settings", "http://evil.example"},
		{"settings put missing origin", http.MethodPut, "/api/v1/settings", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, nil)
			req.Host = "127.0.0.1:8080"
			if c.origin != "" {
				req.Header.Set("Origin", c.origin)
			}
			rec := httptest.NewRecorder()
			srv.Router().ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s origin=%q: got %d, want 403 (G2.4 gate must reject before the handler)",
					c.method, c.path, c.origin, rec.Code)
			}
		})
	}
}

func TestRouter_WSUpgradeRequiresLoopbackOrigin(t *testing.T) {
	srv := newTestServer(t)

	for _, origin := range []string{"http://evil.example", ""} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ws", nil)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Connection", "Upgrade")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		srv.Router().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("WS upgrade origin=%q: got %d, want 403 (D8)", origin, rec.Code)
		}
	}

	// Legitimate dev origin passes the gate. The upgrade itself needs a real
	// hijackable connection; here we assert only that the gate did not reject.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ws", nil)
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Origin", "http://localhost:3000")
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden {
		t.Fatal("legitimate dev origin (localhost:3000) rejected on WS upgrade — D9 topology broken")
	}
}

// --- G2.4 defense-in-depth: the nhooyr lib itself must reject cross-origin ---
// HandleUpgrade is called DIRECTLY (no middleware): before the AcceptOptions
// tightening InsecureSkipVerify made this 501 (recorder is not hijackable);
// after, the lib answers 403 before the hijack (R9 red/green).
func TestWSHandleUpgrade_LibRejectsCrossOrigin(t *testing.T) {
	hub := NewWSHub()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go hub.Start(ctx)

	newUpgrade := func(origin string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/v1/ws", nil)
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Version", "13")
		req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		return req
	}

	rec := httptest.NewRecorder()
	hub.HandleUpgrade(rec, newUpgrade("http://evil.example"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("lib origin check: got %d, want 403 (InsecureSkipVerify must be gone)", rec.Code)
	}

	// D9 guard: the legitimate dev origin (different port) must pass the LIB
	// check; the upgrade then fails on the non-hijackable recorder — never 403.
	rec2 := httptest.NewRecorder()
	hub.HandleUpgrade(rec2, newUpgrade("http://localhost:3000"))
	if rec2.Code == http.StatusForbidden {
		t.Fatal("dev origin localhost:3000 rejected by lib patterns — D9 topology broken")
	}
}

func TestRouter_LoopbackWritesPassSecurityGate(t *testing.T) {
	srv := newTestServer(t)

	for _, origin := range []string{
		"http://localhost:3000", // Vite dev (D9)
		"http://127.0.0.1:8080", // same-origin
		"http://[::1]:5173",     // IPv6 loopback, any port
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pipelines/does-not-exist/run", nil)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		srv.Router().ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden {
			t.Fatalf("loopback origin %q rejected by the security gate (dev must keep working, D9)", origin)
		}
	}

	// Read-only GETs pass regardless of Origin — CORS isolates cross-origin reads.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/budget", nil)
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden {
		t.Fatal("read-only GET must not be rejected by the Origin gate (D8)")
	}
}

// TestRouter_LogsIsReachable drives a request through the router, not the
// handler, and checks the decoded contract.
func TestRouter_LogsIsReachable(t *testing.T) {
	srv := newTestServer(t)

	seed := `{"level":"info","event":"http_response","provider":"omniroute","response_status":200,"response_latency_ms":5241,"response_body":"article text"}` + "\n"
	if err := os.WriteFile(srv.cfg.Logging.File, []byte(seed), 0o640); err != nil {
		t.Fatalf("seed log: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/logs?lines=5", nil))

	if rec.Code == http.StatusNotFound {
		t.Fatal("404 — /api/v1/logs is not routed")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var body logsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Returned != 1 || len(body.Lines) != 1 {
		t.Fatalf("want 1 line, got returned=%d len=%d", body.Returned, len(body.Lines))
	}
	if body.Lines[0]["provider"] != "omniroute" {
		t.Errorf("provider metadata lost: %v", body.Lines[0]["provider"])
	}
	if _, present := body.Lines[0]["response_body"]; present {
		t.Error("response_body must be stripped without include_body=true")
	}
}

// TestRouter_RunsIsReachable seeds the real store and reads through the router.
func TestRouter_RunsIsReachable(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()

	for _, e := range []memory.Event{
		{ID: "s1", PipelineID: "news_blog", Timestamp: 100, Type: "pipeline_started"},
		{ID: "s2", PipelineID: "news_blog", StageID: "fetch_news", Timestamp: 110, Type: "stage_completed"},
		{ID: "s3", PipelineID: "news_blog", Timestamp: 130, Type: "pipeline_completed"},
	} {
		if err := srv.memory.Append(ctx, "news_blog", e); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v1/pipelines/news_blog/runs?limit=50", nil))

	if rec.Code == http.StatusNotFound {
		t.Fatal("404 — runs route is not registered")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Pipeline string       `json:"pipeline"`
		Runs     []RunSummary `json:"runs"`
		Window   int          `json:"event_window"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Runs) != 1 || body.Runs[0].Status != "completed" {
		t.Fatalf("unexpected runs: %+v", body.Runs)
	}
	if body.Runs[0].DurationSeconds != 30 {
		t.Errorf("duration: want 30, got %d", body.Runs[0].DurationSeconds)
	}
	if body.Window != 50 {
		t.Errorf("effective window must be echoed, got %d", body.Window)
	}
}

// --- secrets API: write-only, 0600 on disk (G2.1/G2.5/G2.8) ---
// Both drive the real router; before the routes exist they fail with 404.

func TestRouter_SecretsPutIsWriteOnlyAnd0600(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.Paths.SecretsFile = filepath.Join(t.TempDir(), "secrets.yaml")

	req := httptest.NewRequest(http.MethodPut, "/api/v1/secrets",
		strings.NewReader(`{"secrets":{"AILOOP_TEST_API_KEY":"sk-***"}}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/secrets = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sk-***") {
		t.Fatal("response echoed a secret value (G2.1/G2.8)")
	}
	info, err := os.Stat(srv.cfg.Paths.SecretsFile)
	if err != nil {
		t.Fatalf("secrets file not created: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secrets perm = %04o, want 0600 (G2.5)", info.Mode().Perm())
	}
}

func TestRouter_SecretsGetReturnsNamesOnly(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.Paths.SecretsFile = filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(srv.cfg.Paths.SecretsFile, []byte("AILOOP_TEST_API_KEY: sk-***\n"), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/secrets", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/secrets = %d, want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sk-***") {
		t.Fatal("GET echoed a secret value (G2.1)")
	}
	if !strings.Contains(rec.Body.String(), "AILOOP_TEST_API_KEY") {
		t.Fatalf("GET must list the name, got %s", rec.Body.String())
	}
}

// TestRouter_RunsRejectsInvalidPipelineName drives the real chi router: both runs
// routes take a pipeline NAME from the URL and hand it to memory.LastN, so the
// format gate must run before any read (G2.2). bad.name is routable by chi but
// fails pipelineNameRegex; a literal ../ is 404'd by the router itself and so
// cannot exercise this gate (G5.5, lesson from v1.126.8). The expected error is a
// LITERAL, matching the URL-param shape at pipelines.go:205 — not fmt.Sprintf
// with the production format string, which would be tautological (G5.6).
func TestRouter_RunsRejectsInvalidPipelineName(t *testing.T) {
	srv := newTestServer(t)
	long := strings.Repeat("a", 65)

	cases := []struct {
		label string
		path  string
		want  string
	}{
		{"dot_list", "/api/v1/pipelines/bad.name/runs", "api: invalid pipeline name \"bad.name\""},
		{"dot_detail", "/api/v1/pipelines/bad.name/runs/r1", "api: invalid pipeline name \"bad.name\""},
		{"upper_list", "/api/v1/pipelines/UPPER/runs", "api: invalid pipeline name \"UPPER\""},
		{"upper_detail", "/api/v1/pipelines/UPPER/runs/r1", "api: invalid pipeline name \"UPPER\""},
		{"toolong_list", "/api/v1/pipelines/" + long + "/runs", "api: invalid pipeline name \"" + long + "\""},
		{"toolong_detail", "/api/v1/pipelines/" + long + "/runs/r1", "api: invalid pipeline name \"" + long + "\""},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d: %s", rec.Code, rec.Body.String())
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v (body %q)", err, rec.Body.String())
			}
			if body["error"] != tc.want {
				t.Fatalf("error body:\n want %q\n  got %q", tc.want, body["error"])
			}
		})
	}
}

// TestRouter_RunsAcceptsValidPipelineName is the anti-hostile control: a gate that
// rejected EVERY name would satisfy the negative twin above. It reads a real run
// id from the list route and fetches that run through the detail route, so both
// gates are proven to admit a valid name at the real boundary. Green on both
// sides of the fix BY DESIGN — a regression guard, not a kill.
func TestRouter_RunsAcceptsValidPipelineName(t *testing.T) {
	srv := newTestServer(t)
	ctx := context.Background()

	for _, e := range []memory.Event{
		{ID: "s1", PipelineID: "news_blog", Timestamp: 100, Type: "pipeline_started"},
		{ID: "s2", PipelineID: "news_blog", StageID: "fetch_news", Timestamp: 110, Type: "stage_completed"},
		{ID: "s3", PipelineID: "news_blog", Timestamp: 130, Type: "pipeline_completed"},
	} {
		if err := srv.memory.Append(ctx, "news_blog", e); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v1/pipelines/news_blog/runs?limit=50", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Runs []struct {
			ID string `json:"id"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Runs) != 1 {
		t.Fatalf("want 1 run, got %d", len(list.Runs))
	}
	runID := list.Runs[0].ID
	if runID == "" {
		t.Fatal("list returned an empty run id")
	}

	rec2 := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec2,
		httptest.NewRequest(http.MethodGet, "/api/v1/pipelines/news_blog/runs/"+runID+"?limit=50", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("detail: want 200, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var detail struct {
		ID     string `json:"id"`
		Events []struct {
			ID string `json:"id"`
		} `json:"events"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.ID != runID {
		t.Fatalf("detail id: want %q, got %q", runID, detail.ID)
	}
	if len(detail.Events) == 0 {
		t.Fatal("detail returned no events")
	}
}

// --- settings API: JSON numbers must reach the schema (v1.133.0) ---
// encoding/json decodes every number in map[string]any as float64, so an
// integer field sent over HTTP arrives as float64. The draft asserts value.(int)
// and rejects it — this drives the REAL router to prove the boundary, not the
// function (a tested handler does not prove a registered route).
func TestRouter_SettingsPutAcceptsJSONNumbers(t *testing.T) {
	srv := newTestServer(t)
	root := filepath.Dir(srv.cfg.Paths.MemoryDir)
	target := filepath.Join(root, "settings.yaml")
	seed := "budget:\n  daily_limit_usd: 10.0\n  max_requests_per_minute: 20\n"
	if err := os.WriteFile(target, []byte(seed), 0o644); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	srv.cfg.Paths.SettingsPath = target

	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"settings":{"budget.max_requests_per_minute":30}}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("re-read settings from disk: %v", err)
	}
	if !strings.Contains(string(raw), "max_requests_per_minute: 30") {
		t.Fatalf("settings on disk = %q, want max_requests_per_minute: 30", raw)
	}
}

// settingsPathForTest points the server at a settings file inside its own data
// root (Dir(MemoryDir)), mirroring the SecretsFile precedent above.
func settingsPathForTest(t *testing.T, srv *Server) string {
	t.Helper()
	p := filepath.Join(filepath.Dir(srv.cfg.Paths.MemoryDir), "settings.yaml")
	srv.cfg.Paths.SettingsPath = p
	return p
}

func TestRouter_SettingsPutRejectsEmptySettingsWith400(t *testing.T) {
	srv := newTestServer(t)
	p := settingsPathForTest(t, srv)
	if err := os.WriteFile(p, []byte("budget:\n  daily_limit_usd: 10.0\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"settings":{}}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty settings = %d, want 400 (caller fault, not I/O): %s", rec.Code, rec.Body.String())
	}
}

func TestRouter_SettingsPutOutsideDataVolumeIs409(t *testing.T) {
	srv := newTestServer(t)
	elsewhere := filepath.Join(t.TempDir(), "settings.yaml")
	if err := os.WriteFile(elsewhere, []byte("budget:\n  daily_limit_usd: 10.0\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv.cfg.Paths.SettingsPath = elsewhere
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"settings":{"logging.level":"debug"}}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("settings outside the data volume = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	raw, err := os.ReadFile(elsewhere)
	if err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if strings.Contains(string(raw), "debug") {
		t.Fatal("wrote outside the data volume (G2.2)")
	}
}

func TestRouter_SettingsPutMissingEnvelopeIs400(t *testing.T) {
	srv := newTestServer(t)
	settingsPathForTest(t, srv)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"budget.daily_limit_usd":15.0}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing settings envelope = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestRouter_SettingsPutReportsWrittenPath(t *testing.T) {
	srv := newTestServer(t)
	p := settingsPathForTest(t, srv)
	if err := os.WriteFile(p, []byte("budget:\n  daily_limit_usd: 10.0\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"settings":{"logging.level":"warn"}}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Status          string `json:"status"`
		Path            string `json:"path"`
		RestartRequired bool   `json:"restart_required"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Path != p {
		t.Fatalf("path = %q, want %q - the UI must say which file is live", body.Path, p)
	}
	if !body.RestartRequired {
		t.Fatal("restart_required must be true (config is immutable)")
	}
}

func TestRouter_SettingsPutRejectsNonWholeIntegral(t *testing.T) {
	srv := newTestServer(t)
	p := settingsPathForTest(t, srv)
	if err := os.WriteFile(p, []byte("budget:\n  max_requests_per_minute: 20\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"settings":{"budget.max_requests_per_minute":2.5}}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-whole integral = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "must be a whole number") {
		t.Fatalf("body = %s, want the whole-number rejection", rec.Body.String())
	}
	raw, readErr := os.ReadFile(p)
	if readErr != nil {
		t.Fatalf("re-read: %v", readErr)
	}
	if strings.Contains(string(raw), "2.5") {
		t.Fatal("a rejected value reached the disk")
	}
}

func TestRouter_SettingsPutIOFailureIs500(t *testing.T) {
	srv := newTestServer(t)
	root := filepath.Dir(srv.cfg.Paths.MemoryDir)
	target := filepath.Join(root, "settings.yaml")
	// A DIRECTORY at the settings path makes ReadFile fail with EISDIR: a real
	// I/O fault, root-safe, and src==dst so the 409 volume rule cannot mask it.
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	srv.cfg.Paths.SettingsPath = target
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"settings":{"logging.level":"warn"}}`))
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("I/O failure = %d, want 500 (not a caller fault): %s", rec.Code, rec.Body.String())
	}
	logBytes, readErr := os.ReadFile(srv.cfg.Logging.File)
	if readErr != nil {
		t.Fatalf("read log: %v", readErr)
	}
	if !strings.Contains(string(logBytes), "api: save settings I/O failure") {
		t.Fatal("the 500 path must emit the Error log (G5.1: never fail silently)")
	}
}

// v1.134.0: GET /settings returns the 8 allowlisted fields from the live config.
// The UI needs to read current values to populate the form; PUT /settings (v1.133.0)
// only writes. This test drives the real router and asserts the response shape.
func TestRouter_SettingsGetReturnsAllowlistedFields(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/settings = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Settings map[string]any `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Settings) != 8 {
		t.Fatalf("settings = %d fields, want 8: %v", len(body.Settings), body.Settings)
	}
	for _, key := range []string{
		"budget.daily_limit_usd",
		"budget.max_requests_per_minute",
		"budget.cost_per_1k_input_tokens",
		"budget.cost_per_1k_output_tokens",
		"budget.backoff_base_seconds",
		"scheduler.enabled",
		"pipeline.require_review",
		"logging.level",
	} {
		if _, ok := body.Settings[key]; !ok {
			t.Errorf("missing field %q", key)
		}
	}

	// Types are part of the contract: the form coerces on them. A bool delivered
	// as a string, or a number as a string, breaks the UI silently (G5.1).
	if _, ok := body.Settings["budget.daily_limit_usd"].(float64); !ok {
		t.Errorf("budget.daily_limit_usd type = %T, want a JSON number", body.Settings["budget.daily_limit_usd"])
	}
	if _, ok := body.Settings["budget.max_requests_per_minute"].(float64); !ok {
		t.Errorf("budget.max_requests_per_minute type = %T, want a JSON number", body.Settings["budget.max_requests_per_minute"])
	}
	if _, ok := body.Settings["scheduler.enabled"].(bool); !ok {
		t.Errorf("scheduler.enabled type = %T, want bool", body.Settings["scheduler.enabled"])
	}
	if _, ok := body.Settings["pipeline.require_review"].(bool); !ok {
		t.Errorf("pipeline.require_review type = %T, want bool", body.Settings["pipeline.require_review"])
	}
	if _, ok := body.Settings["logging.level"].(string); !ok {
		t.Errorf("logging.level type = %T, want string", body.Settings["logging.level"])
	}
}
