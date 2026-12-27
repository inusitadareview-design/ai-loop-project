package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// seedLog writes raw lines to the server's configured log file.
func seedLog(t *testing.T, srv *Server, lines []string) {
	t.Helper()
	if err := os.WriteFile(srv.cfg.Logging.File, []byte(strings.Join(lines, "\n")+"\n"), 0o640); err != nil {
		t.Fatalf("seed log: %v", err)
	}
}

func fetchLogs(t *testing.T, srv *Server, query string) logsResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/logs?"+query, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body logsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return body
}

func noise(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, `{"level":"info","message":"scheduler: disabled in config, not starting"}`)
	}
	return out
}

// THE regression guard: matches sit BEYOND the requested tail. A tail-then-filter
// implementation returns zero here, which is what made the Run Inspector terminal
// look empty even with hundreds of provider calls in the window.
func TestLogs_FilterReachesBeyondTheTail(t *testing.T) {
	srv := newTestServer(t)

	lines := noise(40)
	lines = append(lines,
		`{"level":"info","event":"http_response","provider":"omniroute","pipeline_id":"news_blog","response_status":200}`,
		`{"level":"info","event":"http_response","provider":"openrouter","pipeline_id":"news_blog","response_status":200}`,
	)
	lines = append(lines, noise(60)...) // boot noise AFTER the matches
	seedLog(t, srv, lines)

	body := fetchLogs(t, srv, "lines=3&event=http_response")
	if body.Returned != 2 {
		t.Fatalf("want 2 matches beyond the tail, got %d (scanned=%d)", body.Returned, body.ScannedLines)
	}
	if body.MatchedTotal != 2 {
		t.Errorf("matched_total = %d, want 2", body.MatchedTotal)
	}
	if body.ScannedLines != len(lines) {
		t.Errorf("scanned_lines = %d, want %d", body.ScannedLines, len(lines))
	}
}

func TestLogs_LinesCutsMatchesNotTheWindow(t *testing.T) {
	srv := newTestServer(t)

	var lines []string
	for i := 0; i < 10; i++ {
		lines = append(lines, noise(3)...)
		lines = append(lines, `{"level":"info","event":"http_response","provider":"omniroute"}`)
	}
	seedLog(t, srv, lines)

	body := fetchLogs(t, srv, "lines=4&event=http_response")
	if body.Returned != 4 {
		t.Errorf("returned = %d, want 4", body.Returned)
	}
	if body.MatchedTotal != 10 {
		t.Errorf("matched_total = %d, want 10 — the cut must not hide the real total", body.MatchedTotal)
	}
}

func TestLogs_PipelineFilterReachesBack(t *testing.T) {
	srv := newTestServer(t)

	lines := []string{
		`{"level":"info","event":"http_request","pipeline_id":"news_blog","provider":"omniroute"}`,
		`{"level":"info","event":"http_request","pipeline_id":"other","provider":"omniroute"}`,
	}
	lines = append(lines, noise(80)...)
	seedLog(t, srv, lines)

	body := fetchLogs(t, srv, "lines=10&pipeline=news_blog")
	if body.Returned != 1 || body.MatchedTotal != 1 {
		t.Fatalf("pipeline filter: returned=%d matched=%d", body.Returned, body.MatchedTotal)
	}
	if body.Lines[0]["pipeline_id"] != "news_blog" {
		t.Errorf("wrong pipeline: %v", body.Lines[0]["pipeline_id"])
	}
}

func TestLogs_NoFilterKeepsPlainTailSemantics(t *testing.T) {
	srv := newTestServer(t)
	seedLog(t, srv, []string{`{"n":1}`, `{"n":2}`, `{"n":3}`, `{"n":4}`})

	body := fetchLogs(t, srv, "lines=2")
	if body.Returned != 2 || body.MatchedTotal != 4 {
		t.Fatalf("returned=%d matched=%d, want 2/4", body.Returned, body.MatchedTotal)
	}
	if body.Lines[1]["n"] != float64(4) {
		t.Errorf("newest line must be last, got %v", body.Lines[1]["n"])
	}
}

func TestLogs_BodiesStayStrippedWhileFiltering(t *testing.T) {
	srv := newTestServer(t)
	lines := []string{
		`{"event":"http_response","provider":"omniroute","response_body":"article text","headers":{"A":"b"}}`,
	}
	lines = append(lines, noise(50)...)
	seedLog(t, srv, lines)

	body := fetchLogs(t, srv, "lines=5&event=http_response")
	if body.Returned != 1 {
		t.Fatalf("returned = %d", body.Returned)
	}
	if _, present := body.Lines[0]["response_body"]; present {
		t.Error("response_body must stay stripped without include_body=true")
	}
	if body.BodyIncluded {
		t.Error("body_included must be false")
	}
}
