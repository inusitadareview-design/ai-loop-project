// ws.go — WebSocket hub for real-time dashboard updates.
// Broadcasts pipeline events to all connected clients.
//
// Architecture:
//   - Each client gets its own context (NOT derived from the HTTP request
//     context, which is canceled as soon as HandleUpgrade returns).
//   - Three goroutines per client: readPump, writePump, pingPump.
//   - Liveness is owned by pingPump. There is NO per-read deadline: the
//     browser never sends data messages, so a read timeout would drop a
//     perfectly healthy connection on every interval.
//   - Any pump failing cancels the client context and tears down the others.
//   - Unregistration and close are sync.Once-guarded, so three pumps may
//     both call them without racing.
package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"nhooyr.io/websocket"
)

// Liveness and buffer sizing. Ping interval must stay well under any proxy
// idle timeout; the timeout is short so a dead peer is detected quickly.
const (
	defaultPingInterval = 30 * time.Second
	defaultPingTimeout  = 5 * time.Second

	sendBuffer       = 64
	registerBuffer   = 16
	unregisterBuffer = 16
	broadcastBuffer  = 256
	readLimitBytes   = 4096
)

// WSEvent is a message broadcast to all connected clients.
type WSEvent struct {
	Type      string         `json:"type"`
	Timestamp time.Time      `json:"timestamp"`
	Payload   map[string]any `json:"payload,omitempty"`
}

// wsClient represents a single WebSocket connection.
type wsClient struct {
	conn   *websocket.Conn
	send   chan []byte
	ctx    context.Context
	cancel context.CancelFunc

	unregOnce sync.Once
	closeOnce sync.Once
}

// close tears down the client's connection. Safe to call multiple times and
// safe with a nil conn, so hub-level tests need no network.
func (c *wsClient) close(reason string) {
	c.closeOnce.Do(func() {
		c.cancel()
		if c.conn != nil {
			_ = c.conn.Close(websocket.StatusNormalClosure, reason)
		}
	})
}

// unregister signals the hub to remove this client. Safe to call repeatedly.
func (c *wsClient) unregister(hub *WSHub) {
	c.unregOnce.Do(func() {
		select {
		case hub.unregister <- c:
		default:
			// Hub already shut down or saturated; nothing left to remove.
		}
	})
}

// WSHub manages WebSocket connections and broadcasts.
type WSHub struct {
	clients    map[*wsClient]bool
	broadcast  chan WSEvent
	register   chan *wsClient
	unregister chan *wsClient
	mu         sync.RWMutex

	pingInterval time.Duration
	pingTimeout  time.Duration

	done      chan struct{}
	closeOnce sync.Once
}

// NewWSHub creates a new hub. Start it with Start().
func NewWSHub() *WSHub {
	return &WSHub{
		clients:      make(map[*wsClient]bool),
		broadcast:    make(chan WSEvent, broadcastBuffer),
		register:     make(chan *wsClient, registerBuffer),
		unregister:   make(chan *wsClient, unregisterBuffer),
		pingInterval: defaultPingInterval,
		pingTimeout:  defaultPingTimeout,
		done:         make(chan struct{}),
	}
}

// Start runs the hub's event loop. Blocks until ctx is canceled.
func (h *WSHub) Start(ctx context.Context) {
	defer h.closeOnce.Do(func() { close(h.done) })

	for {
		select {
		case <-ctx.Done():
			h.shutdown()
			return
		case client := <-h.register:
			h.mu.Lock()
			h.clients[client] = true
			count := len(h.clients)
			h.mu.Unlock()
			log.Printf("ws: client connected, total=%d", count)

		case client := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				close(client.send)
			}
			count := len(h.clients)
			h.mu.Unlock()
			log.Printf("ws: client disconnected, total=%d", count)

		case event := <-h.broadcast:
			h.fanout(event)
		}
	}
}

// broadcastEvent enqueues a pre-built event. Non-blocking: a full queue drops
// the event with a log rather than stalling the caller. After shutdown it is
// a no-op, so a late broadcaster cannot spam the log.
func (h *WSHub) broadcastEvent(event WSEvent) {
	select {
	case <-h.done:
		return
	default:
	}

	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	select {
	case h.broadcast <- event:
	default:
		log.Printf("ws: broadcast queue full, dropping event type=%s", event.Type)
	}
}

// Broadcast constructs a WSEvent from primitive types and enqueues it for
// delivery to all connected clients. Implements events.Broadcaster, allowing
// the scheduler and engine to emit domain events without importing api.
func (h *WSHub) Broadcast(eventType string, payload map[string]any) {
	h.broadcastEvent(WSEvent{
		Type:      eventType,
		Timestamp: time.Now(),
		Payload:   payload,
	})
}

// ClientCount returns the current number of connected clients.
func (h *WSHub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// HandleUpgrade upgrades an HTTP request to a WebSocket connection.
// Each client gets its OWN context: r.Context() is canceled as soon as this
// returns, which would immediately tear down the pumps.
func (h *WSHub) HandleUpgrade(w http.ResponseWriter, r *http.Request) {
	select {
	case <-h.done:
		http.Error(w, "hub is shut down", http.StatusServiceUnavailable)
		return
	default:
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// G2.4/D8: the security middleware (server.go) is the authoritative
		// gate and already rejected cross-origin/missing-Origin upgrades.
		// This library check is defense-in-depth. Verified nhooyr semantics:
		// patterns match u.Host WITH port via filepath.Match; the request
		// host is always authorized; an empty Origin passes the lib (the
		// middleware covers that case). "[" is a character class in
		// filepath.Match — "[[]" matches a literal bracket for IPv6.
		OriginPatterns: []string{
			"localhost", "localhost:*",
			"127.0.0.1", "127.0.0.1:*",
			"[[]::1]", "[[]::1]:*",
		},
	})
	if err != nil {
		log.Printf("ws: upgrade failed: %v", err)
		return
	}

	clientCtx, cancel := context.WithCancel(context.Background())
	client := &wsClient{
		conn:   conn,
		send:   make(chan []byte, sendBuffer),
		ctx:    clientCtx,
		cancel: cancel,
	}

	// Buffered channel: a momentary busy loop must not reject a healthy
	// connection. Only a genuinely saturated or shut-down hub refuses.
	select {
	case h.register <- client:
	case <-h.done:
		cancel()
		_ = conn.Close(websocket.StatusGoingAway, "hub shut down")
		return
	default:
		cancel()
		_ = conn.Close(websocket.StatusGoingAway, "hub busy")
		return
	}

	go h.writePump(client)
	go h.readPump(client)
	go h.pingPump(client)
}

// writePump drains the send queue to the client.
func (h *WSHub) writePump(client *wsClient) {
	defer func() {
		client.unregister(h)
		client.close("write pump done")
	}()

	for {
		select {
		case <-client.ctx.Done():
			return
		case msg, ok := <-client.send:
			if !ok {
				return // channel closed by the hub
			}
			writeCtx, cancel := context.WithTimeout(client.ctx, 10*time.Second)
			err := client.conn.Write(writeCtx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				log.Printf("ws: write failed: %v", err)
				return
			}
		}
	}
}

// readPump detects client disconnection. There is deliberately NO per-read
// deadline: browsers send no data messages on this socket, so a timeout here
// would kill a healthy connection every interval. Pong frames are control
// frames handled inside the library and do NOT satisfy Read. Liveness belongs
// to pingPump; cancellation arrives via client.ctx.
func (h *WSHub) readPump(client *wsClient) {
	defer func() {
		client.unregister(h)
		client.close("read pump done")
	}()

	client.conn.SetReadLimit(readLimitBytes)

	for {
		_, _, err := client.conn.Read(client.ctx)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return
			}
			if client.ctx.Err() != nil {
				return // deliberate teardown, not a fault
			}
			log.Printf("ws: read ended: %v", err)
			return
		}
		// Client→server messages are ignored in this increment.
	}
}

// pingPump keeps the connection alive and detects a dead peer. It runs in its
// own goroutine so a blocking Ping never stalls the send queue — the library
// permits Ping concurrently with Write.
func (h *WSHub) pingPump(client *wsClient) {
	defer func() {
		client.unregister(h)
		client.close("ping pump done")
	}()

	ticker := time.NewTicker(h.pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-client.ctx.Done():
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(client.ctx, h.pingTimeout)
			err := client.conn.Ping(pingCtx)
			cancel()
			if err != nil {
				if client.ctx.Err() != nil {
					return
				}
				log.Printf("ws: ping failed, dropping client: %v", err)
				return
			}
		}
	}
}

// fanout sends an event to every connected client.
func (h *WSHub) fanout(event WSEvent) {
	data, err := json.Marshal(event)
	if err != nil {
		log.Printf("ws: marshal failed: %v", err)
		return
	}

	h.mu.RLock()
	clients := make([]*wsClient, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.RUnlock()

	for _, c := range clients {
		select {
		case c.send <- data:
		default:
			log.Printf("ws: slow client, disconnecting")
			c.close("slow client")
		}
	}
}

// shutdown closes all active connections. Buffered unregister means the pumps'
// deferred sends cannot block forever after Start has returned.
func (h *WSHub) shutdown() {
	h.mu.Lock()
	defer h.mu.Unlock()

	for client := range h.clients {
		client.close("server shutting down")
		close(client.send)
		delete(h.clients, client)
	}
	log.Printf("ws: hub shut down, all clients disconnected")
}

// handleWS adapts HandleUpgrade to chi's handler signature.
func handleWS(hub *WSHub) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hub.HandleUpgrade(w, r)
	}
}
