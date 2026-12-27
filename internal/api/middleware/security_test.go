package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func TestSecurity_OriginPolicy(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		origin  string
		upgrade string
		want    int
	}{
		{"GET no origin passes", "GET", "", "", 200},
		{"GET evil origin passes (CORS isolates reads)", "GET", "http://evil.example", "", 200},
		{"POST localhost any port passes", "POST", "http://localhost:3000", "", 200},
		{"POST 127 loopback passes", "POST", "http://127.0.0.1:8080", "", 200},
		{"POST ipv6 loopback passes", "POST", "http://[::1]:5173", "", 200},
		{"POST evil rejected", "POST", "http://evil.example", "", 403},
		{"POST missing rejected", "POST", "", "", 403},
		{"POST null rejected", "POST", "null", "", 403},
		{"POST lookalike host rejected", "POST", "http://localhost.evil.example", "", 403},
		{"POST userinfo trick rejected", "POST", "http://evil.example@127.0.0.1", "", 403},
		{"DELETE evil rejected", "DELETE", "http://evil.example", "", 403},
		{"PATCH evil rejected", "PATCH", "http://evil.example", "", 403},
		{"PUT evil rejected", "PUT", "http://evil.example", "", 403},
		{"WS upgrade evil rejected", "GET", "http://evil.example", "websocket", 403},
		{"WS upgrade missing rejected", "GET", "", "websocket", 403},
		{"WS upgrade loopback passes", "GET", "http://localhost:3000", "websocket", 200},
	}
	next := Security("127.0.0.1")(okHandler())
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, "/x", nil)
			if c.origin != "" {
				req.Header.Set("Origin", c.origin)
			}
			if c.upgrade != "" {
				req.Header.Set("Upgrade", c.upgrade)
			}
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("got %d, want %d", rec.Code, c.want)
			}
		})
	}
}

func TestSecurity_BearerBeyondLoopback(t *testing.T) {
	t.Setenv(TokenEnvVar, "test-token-123")
	next := Security("0.0.0.0")(okHandler())

	cases := []struct {
		name string
		auth string
		want int
	}{
		{"no token rejected", "", 401},
		{"wrong token rejected", "Bearer wrong", 401},
		{"valid token passes", "Bearer test-token-123", 200},
		{"case-insensitive scheme passes", "bearer test-token-123", 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			if c.auth != "" {
				req.Header.Set("Authorization", c.auth)
			}
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("got %d, want %d", rec.Code, c.want)
			}
		})
	}
}

func TestSecurity_BeyondLoopbackFailsClosedWithoutToken(t *testing.T) {
	t.Setenv(TokenEnvVar, "")
	next := Security("0.0.0.0")(okHandler())

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer ")
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d, want 401 (no configured token must fail closed)", rec.Code)
	}
}
