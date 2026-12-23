package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

func TestDoctor_TracerLinesCarryPipelineID(t *testing.T) {
	prevLogger, prevLevel := log.Logger, zerolog.GlobalLevel()
	t.Cleanup(func() {
		log.Logger = prevLogger
		zerolog.SetGlobalLevel(prevLevel)
	})

	var cfg config.Config
	cfg.Logging.File = filepath.Join(t.TempDir(), "doctor.log")
	cfg.Logging.Level = "info"
	lg, err := observability.New(&cfg)
	if err != nil {
		t.Fatalf("new logger: %v", err)
	}
	t.Cleanup(func() {
		if err := lg.Close(); err != nil {
			t.Errorf("close logger: %v", err)
		}
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte(`{"data":[]}`)); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	client := NewOmniRouteClient(server.URL, "test-key", observability.NewTracer(lg))
	if _, err := client.ListCombos(context.Background()); err != nil {
		t.Fatalf("list combos: %v", err)
	}
	if _, err := client.TestModelHealth(context.Background(), "m"); err != nil {
		t.Fatalf("test model health: %v", err)
	}

	raw, err := os.ReadFile(cfg.Logging.File)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	seen := 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		event, ok := entry["event"].(string)
		if !ok {
			continue // manual doctor logs carry no "event" field
		}
		seen++
		if entry["pipeline_id"] != "doctor" {
			t.Errorf("%s %v: pipeline_id = %v, want doctor", event, entry["method"], entry["pipeline_id"])
		}
	}
	if seen != 4 {
		t.Errorf("tracer lines = %d, want 4 (request and response for each call)", seen)
	}
}
