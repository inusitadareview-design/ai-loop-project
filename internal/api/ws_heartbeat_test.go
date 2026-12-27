package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nhooyr.io/websocket"
)

// This file guards the WebSocket liveness fixes. It is deliberately separate
// from ws_test.go so it cannot overwrite the pre-existing broadcast suite.
//
// NOTE: it references hub.pingInterval / hub.pingTimeout / hub.done. If those
// fields do not exist, the package fails to COMPILE — which is itself the
// signal that the heartbeat version of ws.go was never applied.

// heartbeatHub starts a hub with a short ping interval so liveness can be
// exercised in milliseconds rather than minutes.
func heartbeatHub(t *testing.T, interval time.Duration) (*WSHub, *httptest.Server) {
	t.Helper()
	hub := NewWSHub()
	hub.pingInterval = interval
	hub.pingTimeout = 2 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	go hub.Start(ctx)

	srv := httptest.NewServer(http.HandlerFunc(handleWS(hub)))
	t.Cleanup(func() {
		srv.Close()
		cancel()
	})
	return hub, srv
}

func heartbeatDial(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	dialCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(dialCtx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := conn.Close(websocket.StatusNormalClosure, "test done"); closeErr != nil {
			t.Logf("client close: %v", closeErr)
		}
	})
	return conn
}

func awaitClientCount(t *testing.T, hub *WSHub, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hub.ClientCount() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("ClientCount = %d, want %d", hub.ClientCount(), want)
}

// TestHeartbeat_IdleConnectionSurvives is THE regression guard for the 60s
// drop. The client sends nothing at all: liveness must come from server pings.
// A per-read deadline would kill this connection, because pong is a control
// frame and never satisfies conn.Read.
func TestHeartbeat_IdleConnectionSurvives(t *testing.T) {
	hub, srv := heartbeatHub(t, 20*time.Millisecond)
	conn := heartbeatDial(t, srv)
	awaitClientCount(t, hub, 1)

	// Many ping intervals with zero client→server traffic.
	time.Sleep(250 * time.Millisecond)

	if got := hub.ClientCount(); got != 1 {
		t.Fatalf("idle client was dropped: ClientCount = %d", got)
	}

	hub.Broadcast("pipeline_completed", nil)
	readCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := conn.Read(readCtx); err != nil {
		t.Fatalf("connection unusable after idling: %v", err)
	}
}

// TestHeartbeat_RapidRegistrationsAllSucceed guards the buffered register
// channel. With an unbuffered channel and a default branch, a momentarily busy
// event loop rejected healthy connections as "hub busy".
func TestHeartbeat_RapidRegistrationsAllSucceed(t *testing.T) {
	hub, srv := heartbeatHub(t, time.Hour)

	const n = 5
	for i := 0; i < n; i++ {
		heartbeatDial(t, srv)
	}
	awaitClientCount(t, hub, n)
}

// TestHeartbeat_BroadcastAfterShutdownIsNoop guards the done channel: a late
// broadcaster must neither block nor enqueue nor spam the log.
func TestHeartbeat_BroadcastAfterShutdownIsNoop(t *testing.T) {
	hub := NewWSHub()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		hub.Start(ctx)
		close(stopped)
	}()

	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("hub did not stop")
	}

	hub.Broadcast("late_event", nil)
	if queued := len(hub.broadcast); queued != 0 {
		t.Errorf("post-shutdown broadcast enqueued %d events", queued)
	}
}

// TestHeartbeat_UnregisterDoesNotBlockAfterShutdown guards the buffered
// unregister channel plus the non-blocking send. Before the fix, pump
// goroutines blocked forever on an unbuffered channel nobody drained once
// Start had returned.
func TestHeartbeat_UnregisterDoesNotBlockAfterShutdown(t *testing.T) {
	hub := NewWSHub()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		hub.Start(ctx)
		close(stopped)
	}()
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("hub did not stop")
	}

	// close() is nil-conn safe, so no network is needed here.
	client := &wsClient{
		send:   make(chan []byte, 1),
		ctx:    context.Background(),
		cancel: func() {},
	}

	returned := make(chan struct{})
	go func() {
		client.unregister(hub)
		close(returned)
	}()

	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("unregister blocked after shutdown — pump goroutines would leak")
	}
}

// TestHeartbeat_EventShapeIsStable pins the wire contract the console parses.
func TestHeartbeat_EventShapeIsStable(t *testing.T) {
	hub, srv := heartbeatHub(t, time.Hour)
	conn := heartbeatDial(t, srv)
	awaitClientCount(t, hub, 1)

	hub.Broadcast("stage_completed", map[string]any{"pipeline": "news_blog", "stage": "write_article"})

	readCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, data, err := conn.Read(readCtx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw["type"] != "stage_completed" {
		t.Errorf("type = %v", raw["type"])
	}
	if _, ok := raw["timestamp"].(string); !ok {
		t.Errorf("timestamp must be an RFC3339 string, got %T", raw["timestamp"])
	}
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		t.Fatalf("payload must be an object, got %T", raw["payload"])
	}
	if payload["pipeline"] != "news_blog" {
		t.Errorf("payload.pipeline = %v", payload["pipeline"])
	}
}
