package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

func TestProviderFor(t *testing.T) {
	cases := []struct {
		name string
		req  CallRequest
		url  string
		want string
	}{
		{"mapped", CallRequest{Providers: map[string]string{"u": "omniroute"}}, "u", "omniroute"},
		{"unmapped url", CallRequest{Providers: map[string]string{"other": "x"}}, "u", unknownProvider},
		{"nil map", CallRequest{}, "u", unknownProvider},
		{"empty value", CallRequest{Providers: map[string]string{"u": ""}}, "u", unknownProvider},
		{"whitespace value", CallRequest{Providers: map[string]string{"u": "   "}}, "u", unknownProvider},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := providerFor(c.req, c.url); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// newTracedClient builds a Client with a REAL tracer writing to a temp log, so
// the assertion observes what actually reaches the log sink — not a mock.
func newTracedClient(t *testing.T) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "trace.log")

	cfg := &config.Config{
		App: config.App{Name: "test", Version: "0", Environment: "development"},
		Logging: config.Logging{
			Level: "info", File: logPath, MaxSizeMB: 1, MaxBackups: 1, JSON: true,
		},
		Paths: config.Paths{
			MemoryDir: dir, OutputsDir: dir, LogsDir: dir, CacheDir: dir, PipelinesDir: dir,
		},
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

	return NewClient(observability.NewTracer(logger)), logPath
}

func providerEchoServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, werr := w.Write([]byte(`{"usage":{"completion_tokens":5}}`)); werr != nil {
			t.Logf("write response: %v", werr)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func readTrace(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read trace log: %v", err)
	}
	return string(raw)
}

func TestCall_LogsLogicalProviderNotURL(t *testing.T) {
	client, logPath := newTracedClient(t)
	srv := providerEchoServer(t)

	resp, err := client.Call(context.Background(), CallRequest{
		PipelineID: "news_blog",
		Method:     http.MethodPost,
		URLs:       []string{srv.URL},
		Body:       []byte(`{"model":"x"}`),
		Providers:  map[string]string{srv.URL: "omniroute"},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %d", resp.StatusCode)
	}

	trace := readTrace(t, logPath)
	if !strings.Contains(trace, `"provider":"omniroute"`) {
		t.Errorf("logical provider missing from trace:\n%s", trace)
	}
	if strings.Contains(trace, `"provider":"`+srv.URL+`"`) {
		t.Error("resolved URL leaked into the provider field (I2)")
	}
	// The endpoint must still be observable in its own field.
	if !strings.Contains(trace, `"url":"`+srv.URL+`"`) {
		t.Error("endpoint must remain logged in the url field")
	}
}

func TestCall_UnmappedProviderIsUnknownNotURL(t *testing.T) {
	client, logPath := newTracedClient(t)
	srv := providerEchoServer(t)

	if _, err := client.Call(context.Background(), CallRequest{
		PipelineID: "news_blog",
		Method:     http.MethodPost,
		URLs:       []string{srv.URL},
		Body:       []byte(`{"model":"x"}`),
	}); err != nil {
		t.Fatalf("call: %v", err)
	}

	trace := readTrace(t, logPath)
	if !strings.Contains(trace, `"provider":"unknown"`) {
		t.Errorf("unmapped provider must log unknown:\n%s", trace)
	}
	if strings.Contains(trace, `"provider":"`+srv.URL+`"`) {
		t.Error("URL must never occupy the provider field (I2)")
	}
}

// A first unnamed call must not pin "unknown" onto the URL forever.
func TestTransportCache_KeyedByProvider(t *testing.T) {
	client, _ := newTracedClient(t)
	a := client.transportFor("http://x/v1", unknownProvider)
	b := client.transportFor("http://x/v1", "omniroute")
	if a == b {
		t.Error("cache must distinguish provider names for the same URL")
	}
	if again := client.transportFor("http://x/v1", "omniroute"); again != b {
		t.Error("same provider+url must reuse the cached transport")
	}
}
