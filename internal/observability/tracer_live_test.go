package observability

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

type liveEvent struct {
	Type    string
	Payload map[string]any
}

type recordingBroadcaster struct {
	mu     sync.Mutex
	events []liveEvent
}

func (r *recordingBroadcaster) Broadcast(eventType string, payload map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, liveEvent{Type: eventType, Payload: payload})
}

func (r *recordingBroadcaster) snapshot() []liveEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]liveEvent, len(r.events))
	copy(out, r.events)
	return out
}

// liveTestTracer reuses the package's own test logger: in-memory sink, and it
// deliberately does NOT install the global zerolog logger. Calling New(cfg)
// here instead mutated log.Logger process-wide and leaked across the package.
func liveTestTracer(t *testing.T) *Tracer {
	t.Helper()
	return NewTracer(newLoggerForTest(io.Discard))
}

func liveEchoServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, werr := w.Write([]byte(`{"choices":[{"text":"article body"}]}`)); werr != nil {
			t.Logf("write: %v", werr)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func livePost(t *testing.T, client *http.Client, url string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(
		WithPipelineID(context.Background(), "news_blog"), http.MethodPost, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	return client.Do(req)
}

func closeBody(t *testing.T, resp *http.Response) {
	t.Helper()
	if resp == nil {
		return
	}
	if err := resp.Body.Close(); err != nil {
		t.Logf("body close: %v", err)
	}
}

func TestTracerLive_EmitsRequestAndResponse(t *testing.T) {
	tracer := liveTestTracer(t)
	rec := &recordingBroadcaster{}
	tracer.SetBroadcaster(rec)
	srv := liveEchoServer(t)

	client := &http.Client{Transport: tracer.WrapTransport(nil, "omniroute")}
	resp, err := livePost(t, client, srv.URL)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	closeBody(t, resp)

	got := rec.snapshot()
	if len(got) != 2 {
		t.Fatalf("want 2 live events, got %d", len(got))
	}
	if got[0].Type != "http_request" || got[1].Type != "http_response" {
		t.Errorf("event order: %q then %q", got[0].Type, got[1].Type)
	}
	if got[1].Payload["provider"] != "omniroute" {
		t.Errorf("provider must be the logical name, got %v", got[1].Payload["provider"])
	}
	if got[1].Payload["pipeline_id"] != "news_blog" {
		t.Errorf("pipeline_id lost: %v", got[1].Payload["pipeline_id"])
	}
	if got[1].Payload["response_status"] != http.StatusOK {
		t.Errorf("status: %v", got[1].Payload["response_status"])
	}
}

// The WebSocket has no auth yet (G2.4). Bodies and headers must never ride it.
func TestTracerLive_NeverBroadcastsBodiesOrHeaders(t *testing.T) {
	tracer := liveTestTracer(t)
	rec := &recordingBroadcaster{}
	tracer.SetBroadcaster(rec)
	srv := liveEchoServer(t)

	client := &http.Client{Transport: tracer.WrapTransport(nil, "openrouter")}
	resp, err := livePost(t, client, srv.URL)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	closeBody(t, resp)

	for _, ev := range rec.snapshot() {
		for _, forbidden := range []string{"response_body", "headers", "error_body"} {
			if _, present := ev.Payload[forbidden]; present {
				t.Errorf("%s must not broadcast %q", ev.Type, forbidden)
			}
		}
	}
}

func TestTracerLive_NilBroadcasterIsSafe(t *testing.T) {
	tracer := liveTestTracer(t)
	srv := liveEchoServer(t)

	client := &http.Client{Transport: tracer.WrapTransport(nil, "omniroute")}
	resp, err := livePost(t, client, srv.URL)
	if err != nil {
		t.Fatalf("do without broadcaster: %v", err)
	}
	closeBody(t, resp)
}

func TestTracerLive_NetworkErrorIsBroadcast(t *testing.T) {
	tracer := liveTestTracer(t)
	rec := &recordingBroadcaster{}
	tracer.SetBroadcaster(rec)

	srv := liveEchoServer(t)
	url := srv.URL
	srv.Close() // force a connection refusal

	client := &http.Client{Transport: tracer.WrapTransport(nil, "omniroute")}
	resp, doErr := livePost(t, client, url)
	if doErr == nil {
		closeBody(t, resp)
		t.Fatal("expected a network error")
	}

	got := rec.snapshot()
	if len(got) != 2 || got[1].Type != "http_error" {
		t.Fatalf("want request+error, got %+v", got)
	}
	if got[1].Payload["error"] == "" {
		t.Error("error text must be present")
	}
}
