// Package middleware implements API access control (G2.4, decision tree D8).
// Origin validation is NOT CORS: cors.Handler only sets response headers — a
// cross-origin simple POST still executes. This middleware rejects the request
// BEFORE the handler runs.
package middleware

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/rs/zerolog/log"
)

// TokenEnvVar holds the bearer token required when the server binds beyond
// loopback. Env-only by design: no settings field, no KnownFields migration.
// #nosec G101 -- this constant holds the env var NAME, not a credential. The token
// itself is read at run time by os.Getenv(TokenEnvVar) below and is never stored
// in source; gosec matched the identifier substring "Token" (confidence LOW).
const TokenEnvVar = "AILOOP_API_TOKEN"

// Security returns a chi-compatible middleware enforcing D8:
//   - Loopback bind: state-changing verbs and WS upgrades MUST carry an Origin
//     whose host is loopback (any port); missing/mismatched → 403. Read-only
//     GETs pass (CORS isolates cross-origin reads).
//   - Beyond loopback: every request MUST carry a valid bearer token, else 401.
//     Fail closed: no token configured means every request is rejected.
func Security(bindHost string) func(http.Handler) http.Handler {
	beyondLoopback := !isLoopbackHost(bindHost)
	token := os.Getenv(TokenEnvVar)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if beyondLoopback {
				if !validBearer(r, token) {
					log.Warn().
						Str("method", r.Method).
						Str("path", r.URL.Path).
						Msg("security: missing/invalid bearer token beyond loopback (G2.4)")
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			if requiresOrigin(r) && !loopbackOrigin(r.Header.Get("Origin")) {
				log.Warn().
					Str("method", r.Method).
					Str("path", r.URL.Path).
					Str("origin", r.Header.Get("Origin")).
					Msg("security: cross-origin or missing Origin on state-changing request (G2.4/D8)")
				http.Error(w, "forbidden: cross-origin request", http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// requiresOrigin reports whether D8 demands a validated Origin: any
// state-changing verb, or a WebSocket upgrade (regardless of verb).
func requiresOrigin(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// loopbackOrigin reports whether the Origin header is present and its host is
// loopback. Any port is allowed (dev: Vite on :3000 → Go on :8080, D9).
func loopbackOrigin(origin string) bool {
	if origin == "" || origin == "null" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

// isLoopbackHost matches localhost, 127.0.0.0/8 and ::1 — port ignored.
func isLoopbackHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// validBearer compares the Authorization header against the configured token
// in constant time. An empty configured token never matches (fail closed).
func validBearer(r *http.Request, token string) bool {
	if token == "" {
		return false
	}
	const prefix = "Bearer "
	got := r.Header.Get("Authorization")
	if len(got) <= len(prefix) || !strings.EqualFold(got[:len(prefix)], prefix) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got[len(prefix):]), []byte(token)) == 1
}
