// logs.go exposes a bounded, read-only tail of the structured log file
// (Sprint 21a part 2). It is the data source for the console's terminal-style
// run inspector: the tracer already writes provider, tokens, latency and status
// here, so no new instrumentation is needed to show live HTTP detail.
//
// Guardrails:
//   - G3.3 — read-only; the active log is never written or deleted.
//   - G3.4 — the read is bounded to the last 1 MiB and at most 1000 lines.
//   - G2.1 — response bodies and headers are OMITTED unless explicitly
//     requested, so the default payload carries metadata, not content.
//   - G5.1 — a non-JSON line is preserved as a raw entry, never silently dropped.
package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

const (
	defaultLogTailLines = 200
	maxLogTailLines     = 1000
	logTailWindowBytes  = 1 << 20 // 1 MiB
)

// logEntry is one parsed log record. Keys are whatever zerolog emitted.
type logEntry map[string]any

// logFilters are exact, case-insensitive matches applied to the tail window.
type logFilters struct {
	Pipeline string `json:"pipeline,omitempty"`
	Level    string `json:"level,omitempty"`
	Event    string `json:"event,omitempty"`
	Provider string `json:"provider,omitempty"`
}

func logString(v any) string {
	s, _ := v.(string)
	return s
}

func (f logFilters) matches(e logEntry) bool {
	if f.Pipeline != "" && !strings.EqualFold(logString(e["pipeline_id"]), f.Pipeline) {
		return false
	}
	if f.Level != "" && !strings.EqualFold(logString(e["level"]), f.Level) {
		return false
	}
	if f.Event != "" && !strings.EqualFold(logString(e["event"]), f.Event) {
		return false
	}
	if f.Provider != "" && !strings.EqualFold(logString(e["provider"]), f.Provider) {
		return false
	}
	return true
}

// logsResponse reports what was actually read, so the UI never has to guess
// whether a filter found nothing because nothing matched or because the
// window was too small.
type logsResponse struct {
	File         string     `json:"file"`
	Lines        []logEntry `json:"lines"`
	Returned     int        `json:"returned"`
	ScannedLines int        `json:"scanned_lines"`
	WindowBytes  int        `json:"window_bytes"`
	Truncated    bool       `json:"truncated"`
	BodyIncluded bool       `json:"body_included"`
	Filters      logFilters `json:"filters"`
	MatchedTotal int        `json:"matched_total"`
}

func parseLogTailLines(raw string) (int, error) {
	if raw == "" {
		return defaultLogTailLines, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("lines must be an integer, got %q", raw)
	}
	if n < 1 {
		return 0, fmt.Errorf("lines must be >= 1, got %d", n)
	}
	if n > maxLogTailLines {
		return maxLogTailLines, nil
	}
	return n, nil
}

// readLogWindow returns every non-empty line in the last logTailWindowBytes of
// the file, oldest first, plus whether the window cut into the file. When the
// window starts mid-file the first (possibly partial) line is dropped
// conservatively. The read is bounded by the window, never by line count (G3.4).
func readLogWindow(path string) ([]string, bool, error) {
	// #nosec G304 -- path is cfg.Logging.File, boot-resolved at startup, never request-supplied
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("stat log: %w", err)
	}
	if info.IsDir() {
		return nil, false, fmt.Errorf("log path %q is a directory", path)
	}

	size := info.Size()
	start := int64(0)
	truncated := false
	if size > logTailWindowBytes {
		start = size - logTailWindowBytes
		truncated = true
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, false, fmt.Errorf("seek log: %w", err)
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	lines := make([]string, 0, 256)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			lines = append(lines, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, false, fmt.Errorf("read log: %w", err)
	}

	if start > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	return lines, truncated, nil
}

// tailLogFile keeps the original contract for callers that want a plain tail:
// the last wantLines lines of the window, plus how many lines the window held.
func tailLogFile(path string, wantLines int) ([]string, int, bool, error) {
	all, truncated, err := readLogWindow(path)
	if err != nil {
		return nil, 0, false, err
	}
	scanned := len(all)
	if len(all) > wantLines {
		all = all[len(all)-wantLines:]
	}
	return all, scanned, truncated, nil
}

// parseLogLines decodes each line, applies filters, and strips heavy fields
// unless bodies were explicitly requested. Non-JSON lines survive as raw
// entries so the terminal view never hides output (G5.1).
func parseLogLines(raw []string, f logFilters, includeBody bool) []logEntry {
	out := make([]logEntry, 0, len(raw))
	for _, line := range raw {
		var entry logEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			entry = logEntry{"level": "info", "message": line, "raw": true}
		}
		if !f.matches(entry) {
			continue
		}
		if !includeBody {
			delete(entry, "response_body")
			delete(entry, "headers")
		}
		out = append(out, entry)
	}
	return out
}

// getLogs handles GET /api/v1/logs?lines=N&pipeline=&level=&event=&provider=&include_body=true
//
// Semantics: return the last N lines THAT MATCH the filters, searching the whole
// byte window. Filtering after a plain tail made the filters useless — the tail
// is usually boot noise with no `event` field, so a filtered query returned zero
// even with hundreds of matches slightly further back.
func (h *handlers) getLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	n, err := parseLogTailLines(q.Get("lines"))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("api: %w", err))
		return
	}

	path := h.cfg.Logging.File
	if path == "" {
		writeError(w, http.StatusServiceUnavailable,
			errors.New("api: logging.file is not configured"))
		return
	}

	filters := logFilters{
		Pipeline: q.Get("pipeline"),
		Level:    q.Get("level"),
		Event:    q.Get("event"),
		Provider: q.Get("provider"),
	}
	includeBody := strings.EqualFold(q.Get("include_body"), "true")

	window, truncated, err := readLogWindow(path)
	if err != nil {
		if os.IsNotExist(err) {
			// No log yet is a valid empty state, not a server error.
			writeJSON(w, http.StatusOK, logsResponse{
				File: path, Lines: []logEntry{}, WindowBytes: logTailWindowBytes,
				Filters: filters, BodyIncluded: includeBody,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Errorf("api: read log window: %w", err))
		return
	}

	matched := parseLogLines(window, filters, includeBody)
	matchedTotal := len(matched)
	if len(matched) > n {
		matched = matched[len(matched)-n:]
	}

	writeJSON(w, http.StatusOK, logsResponse{
		File:         path,
		Lines:        matched,
		Returned:     len(matched),
		MatchedTotal: matchedTotal,
		ScannedLines: len(window),
		WindowBytes:  logTailWindowBytes,
		Truncated:    truncated,
		BodyIncluded: includeBody,
		Filters:      filters,
	})
}
