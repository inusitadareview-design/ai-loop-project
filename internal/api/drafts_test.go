package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// helper: creates a test environment with a mock webhook server
func newTestEnvWithWebhook(t *testing.T, webhookHandler http.HandlerFunc) (*testEnv, *httptest.Server) {
	t.Helper()
	e := newTestEnv(t)
	srv := httptest.NewServer(webhookHandler)
	t.Cleanup(srv.Close)
	return e, srv
}

// helper: writes a draft file to outputs dir and returns its path
func writeDraftFile(t *testing.T, outputsDir string, draft Draft) string {
	t.Helper()
	if err := os.MkdirAll(outputsDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	data, err := json.Marshal(draft)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	filename := draft.Pipeline + ".123.draft.json"
	path := filepath.Join(outputsDir, filename)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

func TestApproveDraft_WithEndpointEnv_PublishesToWebhook(t *testing.T) {
	var receivedBody map[string]interface{}
	e, webhookSrv := newTestEnvWithWebhook(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&receivedBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	t.Setenv("TEST_BLOG_WEBHOOK", webhookSrv.URL)

	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	writeDraftFile(t, outputsDir, Draft{
		ID:          "news_blog.123",
		Pipeline:    "news_blog",
		StageID:     "publish",
		EndpointEnv: "TEST_BLOG_WEBHOOK",
		Inputs:      map[string]string{"content": "Published content"},
	})

	req := httptest.NewRequest("POST", "/api/v1/drafts/news_blog.123/approve", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// Verify webhook was called with correct payload
	payload, ok := receivedBody["payload"].(map[string]interface{})
	if !ok {
		t.Fatalf("webhook payload missing or wrong type: %v", receivedBody)
	}
	if payload["content"] != "Published content" {
		t.Errorf("webhook content = %v, want 'Published content'", payload["content"])
	}

	// Verify draft file was renamed to .published.json
	publishedPath := filepath.Join(outputsDir, "news_blog.123.published.json")
	if _, err := os.Stat(publishedPath); os.IsNotExist(err) {
		t.Error("expected .published.json file to exist")
	}
}

func TestApproveDraft_WithEndpointEnv_Webhook4xx_KeepsDraft(t *testing.T) {
	e, webhookSrv := newTestEnvWithWebhook(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad payload"}`))
	})

	t.Setenv("TEST_BLOG_WEBHOOK", webhookSrv.URL)

	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	draftPath := writeDraftFile(t, outputsDir, Draft{
		ID:          "news_blog.123",
		Pipeline:    "news_blog",
		StageID:     "publish",
		EndpointEnv: "TEST_BLOG_WEBHOOK",
		Inputs:      map[string]string{"x": "y"},
	})

	req := httptest.NewRequest("POST", "/api/v1/drafts/news_blog.123/approve", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	// G5.1: must return 502 Bad Gateway, NOT 200
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (Bad Gateway); body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "webhook publish failed") {
		t.Errorf("body = %q, want mention of 'webhook publish failed'", rec.Body.String())
	}

	// G3.2 + D6: draft must be preserved for manual retry
	if _, err := os.Stat(draftPath); os.IsNotExist(err) {
		t.Error("draft file was deleted on 4xx — must be preserved for retry")
	}
}

func TestApproveDraft_NoEndpointEnv_LegacyApproval(t *testing.T) {
	e := newTestEnv(t)

	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	writeDraftFile(t, outputsDir, Draft{
		ID:          "legacy_pipeline.123", // ← ponto em vez de hífen
		Pipeline:    "legacy_pipeline",
		StageID:     "publish",
		EndpointEnv: "", // empty → legacy path
		Inputs:      map[string]string{"x": "y"},
	})

	req := httptest.NewRequest("POST", "/api/v1/drafts/legacy_pipeline.123/approve", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&body)
	if body["status"] != "approved" {
		t.Errorf("status = %v, want 'approved'", body["status"])
	}

	// Verify renamed to .approved.json
	approvedPath := filepath.Join(outputsDir, "legacy_pipeline.123.approved.json")
	if _, err := os.Stat(approvedPath); os.IsNotExist(err) {
		t.Error("expected .approved.json file for legacy draft")
	}
}

// v1.142.0 (G3.2): findDraftByID matched by strings.Contains on the timestamp and
// returned the FIRST hit, so approve/reject could act on the WRONG draft at the
// human gate. engine.saveDraft writes ID "<pipeline>-<unixnano>" and filename
// "<pipeline>.<unixnano>.draft.json" from ONE timestamp (loop.go:1873/:1899).
// os.ReadDir sorts by name, so "1999" precedes "999": the substring match picks
// the wrong file TODAY. The shared writeDraftFile helper hardcodes ".123"
// (drafts_test.go:32) and cannot seed two distinct drafts, so this case writes
// both files itself rather than changing a helper seven other tests depend on.
func TestApproveDraft_SelectsExactlyTheNamedDraft(t *testing.T) {
	e := newTestEnv(t)
	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	if err := os.MkdirAll(outputsDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// The decoy sorts FIRST and CONTAINS the target timestamp.
	for _, d := range []struct{ ts, id string }{
		{"1999", "news_blog-1999"},
		{"999", "news_blog-999"},
	} {
		data, err := json.Marshal(Draft{
			ID: d.id, Pipeline: "news_blog", StageID: "publish",
			EndpointEnv: "", Inputs: map[string]string{"x": "y"},
		})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		name := "news_blog." + d.ts + ".draft.json"
		if err := os.WriteFile(filepath.Join(outputsDir, name), data, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	req := httptest.NewRequest("POST", "/api/v1/drafts/news_blog-999/approve", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "approved" {
		t.Fatalf("status = %v, want 'approved'", body["status"])
	}
	// The observable is WHICH file changed on disk, not a field the test set.
	if _, err := os.Stat(filepath.Join(outputsDir, "news_blog.999.approved.json")); err != nil {
		t.Errorf("the NAMED draft was not approved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outputsDir, "news_blog.1999.draft.json")); err != nil {
		t.Errorf("the WRONG draft was acted on: decoy no longer a draft: %v", err)
	}
}

// v1.142.0: the id format guards. A malformed id must be REFUSED with its cause,
// not silently turned into a filename that happens not to exist (404) - and not
// matched by substring against a real draft. The empty-prefix case is the sharper
// one: the pre-change split on "-" yielded parts ["", "999"] and matched ANY file
// containing 999, approving the wrong draft with a 200.
func TestApproveDraft_RejectsMalformedID(t *testing.T) {
	cases := []struct{ name, id, needle string }{
		{"no_separator", "news_blog999", "no separator found"},
		{"empty_prefix", "-999", "want <pipeline>-<timestamp>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t)
			outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
			if err := os.MkdirAll(outputsDir, 0o750); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			data, err := json.Marshal(Draft{
				ID: "news_blog-999", Pipeline: "news_blog", StageID: "publish",
				Inputs: map[string]string{"x": "y"},
			})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if err := os.WriteFile(filepath.Join(outputsDir, "news_blog.999.draft.json"), data, 0o644); err != nil {
				t.Fatalf("write: %v", err)
			}
			req := httptest.NewRequest("POST", "/api/v1/drafts/"+tc.id+"/approve", nil)
			withLoopbackOrigin(req)
			rec := httptest.NewRecorder()
			e.server.Router().ServeHTTP(rec, req)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
			}
			// G5.6: assert the DECODED body, not raw bytes. writeJSON uses
			// json.NewEncoder (handlers.go:325), which HTML-escapes the angle
			// brackets, so a raw-byte needle can never match. Decoding also
			// kills a mutant that emits malformed JSON.
			var errBody struct {
				Error string `json:"error"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&errBody); err != nil {
				t.Fatalf("decode error body: %v", err)
			}
			if !strings.Contains(errBody.Error, tc.needle) {
				t.Fatalf("error %q missing %q", errBody.Error, tc.needle)
			}
			// The real draft must be UNTOUCHED by a malformed id.
			if _, err := os.Stat(filepath.Join(outputsDir, "news_blog.999.draft.json")); err != nil {
				t.Errorf("a malformed id acted on a real draft: %v", err)
			}
		})
	}
}

func TestApproveDraft_MissingEnvVar_Returns502(t *testing.T) {
	e := newTestEnv(t)
	// Do NOT set the env var — simulate misconfiguration

	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	writeDraftFile(t, outputsDir, Draft{
		ID:          "news_blog.123",
		Pipeline:    "news_blog",
		StageID:     "publish",
		EndpointEnv: "NONEXISTENT_WEBHOOK", // env var not set
		Inputs:      map[string]string{"x": "y"},
	})

	req := httptest.NewRequest("POST", "/api/v1/drafts/news_blog.123/approve", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "NONEXISTENT_WEBHOOK") {
		t.Errorf("body = %q, want mention of env var name", rec.Body.String())
	}
}

// P0 first-run: GET /api/v1/drafts must always emit a JSON array.
// drafts.go:46 declared a nil slice, so an existing-but-empty outputs dir made
// writeJSON (handlers.go:301-307, json.Encoder) emit null; DraftList.tsx:46
// dereferences drafts.length before the .map at :61, and web/src has no boundary.

func TestListDrafts_EmptyOutputsDir_ReturnsEmptyArray(t *testing.T) {
	e := newTestEnv(t)

	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	if err := os.MkdirAll(outputsDir, 0o750); err != nil {
		t.Fatalf("mkdir outputs: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/drafts", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Fatalf("body = %q, want []", got)
	}
}

func TestListDrafts_MissingOutputsDir_ReturnsEmptyArray(t *testing.T) {
	e := newTestEnv(t)

	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	if err := os.RemoveAll(outputsDir); err != nil {
		t.Fatalf("remove outputs: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/drafts", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Fatalf("body = %q, want []", got)
	}
}

func TestListDrafts_WithOneDraft_ReturnsIt(t *testing.T) {
	e := newTestEnv(t)

	outputsDir := filepath.Join(filepath.Dir(e.cfg.Logging.File), "..", "outputs")
	writeDraftFile(t, outputsDir, Draft{
		ID:       "news_blog.123",
		Pipeline: "news_blog",
		StageID:  "publish",
		Inputs:   map[string]string{"content": "x"},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/drafts", nil)
	withLoopbackOrigin(req)
	rec := httptest.NewRecorder()
	e.server.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var got []Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v; body=%s", err, rec.Body.String())
	}
	if len(got) != 1 {
		t.Fatalf("len(drafts) = %d, want 1; body=%s", len(got), rec.Body.String())
	}
	if got[0].Pipeline != "news_blog" {
		t.Errorf("pipeline = %q, want news_blog", got[0].Pipeline)
	}
	if got[0].Filename != "news_blog.123.draft.json" {
		t.Errorf("filename = %q, want news_blog.123.draft.json", got[0].Filename)
	}
}
