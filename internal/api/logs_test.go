package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeLog(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ai_loop.log")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o640); err != nil {
		t.Fatalf("write log: %v", err)
	}
	return path
}

func TestParseLogTailLines(t *testing.T) {
	cases := []struct {
		raw     string
		want    int
		wantErr bool
	}{
		{"", defaultLogTailLines, false},
		{"25", 25, false},
		{"99999", maxLogTailLines, false},
		{"0", 0, true},
		{"-1", 0, true},
		{"abc", 0, true},
	}
	for _, c := range cases {
		got, err := parseLogTailLines(c.raw)
		if (err != nil) != c.wantErr {
			t.Errorf("raw=%q err=%v wantErr=%v", c.raw, err, c.wantErr)
			continue
		}
		if !c.wantErr && got != c.want {
			t.Errorf("raw=%q got=%d want=%d", c.raw, got, c.want)
		}
	}
}

func TestTailLogFile_LastNLines(t *testing.T) {
	path := writeLog(t, `{"n":1}`, `{"n":2}`, `{"n":3}`, `{"n":4}`)
	lines, scanned, truncated, err := tailLogFile(path, 2)
	if err != nil {
		t.Fatalf("tail: %v", err)
	}
	if scanned != 4 || truncated {
		t.Errorf("scanned=%d truncated=%v", scanned, truncated)
	}
	if len(lines) != 2 || lines[0] != `{"n":3}` || lines[1] != `{"n":4}` {
		t.Errorf("want last two lines, got %v", lines)
	}
}

func TestTailLogFile_MissingFileIsNotAnError(t *testing.T) {
	_, _, _, err := tailLogFile(filepath.Join(t.TempDir(), "absent.log"), 10)
	if !os.IsNotExist(err) {
		t.Fatalf("want IsNotExist, got %v", err)
	}
}

func TestTailLogFile_BoundedWindow(t *testing.T) {
	// Build a file larger than the read window and prove the read stays bounded.
	fat := `{"pad":"` + strings.Repeat("x", 2048) + `"}`
	var lines []string
	for i := 0; i < 800; i++ { // ~1.6 MiB
		lines = append(lines, fat)
	}
	lines = append(lines, `{"marker":"last"}`)
	path := writeLog(t, lines...)

	got, scanned, truncated, err := tailLogFile(path, 5)
	if err != nil {
		t.Fatalf("tail: %v", err)
	}
	if !truncated {
		t.Error("window must be reported as truncated")
	}
	if scanned >= len(lines) {
		t.Errorf("read must be bounded: scanned=%d of %d", scanned, len(lines))
	}
	if got[len(got)-1] != `{"marker":"last"}` {
		t.Errorf("newest line must survive, got %q", got[len(got)-1])
	}
}

func TestParseLogLines_StripsHeavyFieldsByDefault(t *testing.T) {
	raw := []string{`{"event":"http_response","provider":"omniroute","response_body":"secret-ish","headers":{"Authorization":"***"}}`}
	out := parseLogLines(raw, logFilters{}, false)
	if len(out) != 1 {
		t.Fatalf("want 1 entry, got %d", len(out))
	}
	if _, ok := out[0]["response_body"]; ok {
		t.Error("response_body must be stripped by default")
	}
	if _, ok := out[0]["headers"]; ok {
		t.Error("headers must be stripped by default")
	}
	if out[0]["provider"] != "omniroute" {
		t.Error("metadata must survive")
	}
}

func TestParseLogLines_IncludeBodyKeepsThem(t *testing.T) {
	raw := []string{`{"response_body":"article text","headers":{"A":"b"}}`}
	out := parseLogLines(raw, logFilters{}, true)
	if out[0]["response_body"] != "article text" {
		t.Error("include_body must keep response_body")
	}
	if _, ok := out[0]["headers"]; !ok {
		t.Error("include_body must keep headers")
	}
}

func TestParseLogLines_FiltersAreCaseInsensitive(t *testing.T) {
	raw := []string{
		`{"pipeline_id":"news_blog","level":"error","event":"http_error","provider":"openrouter"}`,
		`{"pipeline_id":"other","level":"info","event":"http_request","provider":"omniroute"}`,
	}
	if got := parseLogLines(raw, logFilters{Pipeline: "NEWS_BLOG"}, false); len(got) != 1 {
		t.Errorf("pipeline filter: got %d", len(got))
	}
	if got := parseLogLines(raw, logFilters{Level: "ERROR"}, false); len(got) != 1 {
		t.Errorf("level filter: got %d", len(got))
	}
	if got := parseLogLines(raw, logFilters{Provider: "omniroute"}, false); len(got) != 1 {
		t.Errorf("provider filter: got %d", len(got))
	}
	if got := parseLogLines(raw, logFilters{Event: "http_error", Level: "info"}, false); len(got) != 0 {
		t.Errorf("filters must AND, got %d", len(got))
	}
}

func TestParseLogLines_NonJSONIsPreserved(t *testing.T) {
	out := parseLogLines([]string{"2026-11-19 ws: client connected, total=2"}, logFilters{}, false)
	if len(out) != 1 {
		t.Fatalf("non-JSON line must not be dropped, got %d", len(out))
	}
	if out[0]["raw"] != true {
		t.Error("raw marker missing")
	}
	if !strings.Contains(logString(out[0]["message"]), "client connected") {
		t.Error("original text lost")
	}
}
