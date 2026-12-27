package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestOmniRouteClient_ListCombos(t *testing.T) {
	// Mock server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/combos" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{
				"object": "list",
				"data": [
					{
						"name": "test-combo",
						"strategy": "p2c",
						"models": [
							{"model": "groq/openai/gpt-oss-120b", "providerId": "groq"},
							{"model": "mistral/codestral-latest", "providerId": "mistral"}
						],
						"capabilities": {"reasoning": true}
					}
				]
			}`))
		}
	}))
	defer server.Close()

	client := NewOmniRouteClient(server.URL, "test-key", nil)
	combos, err := client.ListCombos(context.Background())
	if err != nil {
		t.Fatalf("ListCombos failed: %v", err)
	}

	if len(combos) != 1 {
		t.Errorf("expected 1 combo, got %d", len(combos))
	}
	if combos[0].Name != "test-combo" {
		t.Errorf("expected name test-combo, got %s", combos[0].Name)
	}
	if len(combos[0].Models) != 2 {
		t.Errorf("expected 2 models, got %d", len(combos[0].Models))
	}
}

func TestOmniRouteClient_TestModelHealth(t *testing.T) {
	// Mock server that returns 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"choices": [{"message": {"content": "pong"}}]}`))
		}
	}))
	defer server.Close()

	client := NewOmniRouteClient(server.URL, "test-key", nil)
	healthy, err := client.TestModelHealth(context.Background(), "test-model")
	if err != nil {
		t.Fatalf("TestModelHealth failed: %v", err)
	}
	if !healthy {
		t.Error("expected model to be healthy")
	}
}

func TestOmniRouteClient_TestModelHealth_RateLimit(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices": [{"message": {"content": "pong"}}]}`))
	}))
	defer server.Close()

	client := NewOmniRouteClient(server.URL, "test-key", nil)

	// First call should succeed
	_, err := client.TestModelHealth(context.Background(), "test-model")
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}

	// Second call within rate limit window should fail
	_, err = client.TestModelHealth(context.Background(), "test-model")
	if err == nil {
		t.Error("expected rate limit error, got nil")
	}

	if callCount != 1 {
		t.Errorf("expected 1 HTTP call (rate limited), got %d", callCount)
	}
}

func TestValidateDiversification(t *testing.T) {
	tests := []struct {
		name    string
		combo   *Combo
		wantErr bool
	}{
		{
			name: "diversified",
			combo: &Combo{
				Models: []ComboModel{
					{ProviderID: "groq"},
					{ProviderID: "mistral"},
					{ProviderID: "openrouter"},
				},
			},
			wantErr: false,
		},
		{
			name: "concentrated (67% from one provider)",
			combo: &Combo{
				Models: []ComboModel{
					{ProviderID: "groq"},
					{ProviderID: "groq"},
					{ProviderID: "mistral"},
				},
			},
			wantErr: true, // 2/3 = 67% > 60%
		},
		{
			name:    "empty",
			combo:   &Combo{Models: []ComboModel{}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateDiversification(tt.combo)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateDiversification() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateMinModels(t *testing.T) {
	tests := []struct {
		name    string
		combo   *Combo
		wantErr bool
	}{
		{
			name:    "2 models (minimum)",
			combo:   &Combo{Models: []ComboModel{{}, {}}},
			wantErr: false,
		},
		{
			name:    "1 model (below minimum)",
			combo:   &Combo{Models: []ComboModel{{}}},
			wantErr: true,
		},
		{
			name:    "0 models",
			combo:   &Combo{Models: []ComboModel{}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateMinModels(tt.combo)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateMinModels() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidatePlan(t *testing.T) {
	// Each case pins the EXACT error text, not a boolean: a mutant that returns
	// a different refusal must die. The three removed operations are named by
	// STRING so the test compiles against the pre-narrowing production too,
	// which is what makes the RED measurable (G5.6).
	tests := []struct {
		name        string
		plan        *DoctorPlan
		wantErrText string
	}{
		{
			name: "allowed operations",
			plan: &DoctorPlan{
				Operations: []DoctorOperation{OpListCombos, OpTestModel},
			},
			wantErrText: "",
		},
		{
			name: "forbidden operation",
			plan: &DoctorPlan{
				Operations: []DoctorOperation{DoctorOperation("upgrade_to_paid")},
			},
			wantErrText: `operation "upgrade_to_paid" not in allowlist (G2.3 violation)`,
		},
		{
			name: "removed_op_alert_owner_refused",
			plan: &DoctorPlan{
				Operations: []DoctorOperation{DoctorOperation("alert_owner")},
			},
			wantErrText: `operation "alert_owner" not in allowlist (G2.3 violation)`,
		},
		{
			name: "removed_op_remove_from_combo_refused",
			plan: &DoctorPlan{
				Operations: []DoctorOperation{DoctorOperation("remove_from_combo")},
			},
			wantErrText: `operation "remove_from_combo" not in allowlist (G2.3 violation)`,
		},
		{
			name: "removed_op_add_to_combo_refused",
			plan: &DoctorPlan{
				Operations: []DoctorOperation{DoctorOperation("add_to_combo")},
			},
			wantErrText: `operation "add_to_combo" not in allowlist (G2.3 violation)`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePlan(tt.plan)
			if tt.wantErrText == "" {
				if err != nil {
					t.Errorf("ValidatePlan() unexpected error = %v", err)
				}
				return
			}
			if err == nil {
				t.Errorf("ValidatePlan() ACCEPTED a refused operation: want %q, got nil", tt.wantErrText)
				return
			}
			if err.Error() != tt.wantErrText {
				t.Errorf("ValidatePlan() error = %q, want %q", err.Error(), tt.wantErrText)
			}
		})
	}
}

// === Testes do 20b — correções do REJECT v1.164.0 ===

func TestTestModelHealth_400IsUnhealthy(t *testing.T) {
	// 400 significa modelo inválido/inexistente — NÃO é "reachable but rejected",
	// é um modelo que não pode ser usado. Deve ser tratado como unhealthy.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"invalid model"}`))
	}))
	defer server.Close()

	client := NewOmniRouteClient(server.URL, "test-key", nil)
	healthy, err := client.TestModelHealth(context.Background(), "invalid-model")
	if err != nil {
		t.Fatalf("TestModelHealth failed: %v", err)
	}
	if healthy {
		t.Error("expected 400 to be unhealthy, got healthy")
	}
}

func TestTestModelHealth_RateLimitOnlyOnSuccess(t *testing.T) {
	// Rate limit deve ser atualizado APENAS após request bem-sucedido.
	// Um request que falha (unhealthy) NÃO deve consumir a janela de 1 min.
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		w.WriteHeader(http.StatusBadRequest) // unhealthy response
	}))
	defer server.Close()

	client := NewOmniRouteClient(server.URL, "test-key", nil)

	// Primeira chamada falha (unhealthy) — NÃO deve atualizar rate limit
	_, _ = client.TestModelHealth(context.Background(), "test-model")

	// Segunda chamada NÃO deve ser rate-limited porque a primeira falhou
	_, _ = client.TestModelHealth(context.Background(), "test-model")

	if callCount != 2 {
		t.Errorf("expected 2 HTTP calls (no rate limit on failure), got %d", callCount)
	}
}

// captureDoctorLog swaps the global zerolog logger with one writing to buf,
// and RESTORES the original on t.Cleanup (RULES → Tests).
func captureDoctorLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	original := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = original })
	return &buf
}

func parseDoctorLogLines(t *testing.T, buf *bytes.Buffer) []map[string]interface{} {
	t.Helper()
	var events []map[string]interface{}
	for _, line := range bytes.Split(buf.Bytes(), []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var ev map[string]interface{}
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("parse log line: %v\nline: %s", err, string(line))
		}
		events = append(events, ev)
	}
	return events
}

func findDoctorEvent(events []map[string]interface{}, msg string) map[string]interface{} {
	for _, ev := range events {
		if m, ok := ev["message"].(string); ok && m == msg {
			return ev
		}
	}
	return nil
}

func TestDoctor_EmitsI2Fields(t *testing.T) {
	// Mock server returning 200 for combos and health
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/combos":
			w.Write([]byte(`{"object":"list","data":[{"name":"c","strategy":"p2c","models":[{"model":"m","providerId":"p"}]}]}`))
		case "/v1/chat/completions":
			w.Write([]byte(`{"choices":[{"message":{"content":"pong"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	// Create a logger that writes to a temp file
	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "test.log")
	cfg := &config.Config{
		Logging: config.Logging{
			File:  logFile,
			Level: "info",
		},
	}
	lg, err := observability.New(cfg)
	if err != nil {
		t.Fatalf("new logger: %v", err)
	}
	defer lg.Close()

	tracer := observability.NewTracer(lg)
	client := NewOmniRouteClient(server.URL, "test-key", tracer)

	_, err = client.ListCombos(context.Background())
	if err != nil {
		t.Fatalf("ListCombos: %v", err)
	}
	_, err = client.TestModelHealth(context.Background(), "test-model")
	if err != nil {
		t.Fatalf("TestModelHealth: %v", err)
	}

	// Read the log file and parse JSON lines
	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(string(logData)), "\n")
	var events []map[string]interface{}
	for _, line := range lines {
		var event map[string]interface{}
		if err := json.Unmarshal([]byte(line), &event); err == nil {
			events = append(events, event)
		}
	}

	// Assert http_response events have I2 fields from tracer
	httpRespEvents := 0
	for _, ev := range events {
		if ev["event"] == "http_response" {
			httpRespEvents++
			requiredFields := []string{"provider", "pipeline_id", "response_status", "response_latency_ms"}
			for _, f := range requiredFields {
				if _, ok := ev[f]; !ok {
					t.Errorf("http_response event missing I2 field %q", f)
				}
			}
			if ev["provider"] != "omniroute" {
				t.Errorf("provider = %v, want omniroute", ev["provider"])
			}
			if ev["pipeline_id"] != "doctor" {
				t.Errorf("pipeline_id = %v, want doctor", ev["pipeline_id"])
			}
		}
	}

	if httpRespEvents < 2 {
		t.Fatalf("expected at least 2 http_response events, got %d", httpRespEvents)
	}
}

func TestDoctor_EmitsErrorBodyOnNon200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"invalid model"}`))
	}))
	defer server.Close()

	buf := captureDoctorLog(t)
	client := NewOmniRouteClient(server.URL, "test-key", nil)

	// ListCombos non-200 should log error_body manually
	_, _ = client.ListCombos(context.Background())

	events := parseDoctorLogLines(t, buf)
	errEv := findDoctorEvent(events, "doctor: ListCombos non-200 response")
	if errEv == nil {
		t.Fatal("ListCombos non-200 event not found in log")
	}
	if eb, ok := errEv["error_body"]; !ok {
		t.Error("error_body missing from non-200 event")
	} else if s, ok := eb.(string); !ok || s == "" {
		t.Errorf("error_body empty or not string: %v", eb)
	}
}

func TestListCombos_PreservesEveryFieldTheAPISent(t *testing.T) {
	// Payload measured from the real OmniRoute API (probe P, 2026-12-21).
	const payload = `{"object":"list","data":[{"name":"loop-writer","strategy":"p2c","models":[{"kind":"model","model":"groq/openai/gpt-oss-120b","providerId":"groq","accountPinned":true}],"capabilities":{"multimodal":false,"reasoning":true,"caching":false}}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(payload))
	}))
	defer server.Close()

	client := NewOmniRouteClient(server.URL, "test-key", nil)
	combos, err := client.ListCombos(context.Background())
	if err != nil {
		t.Fatalf("ListCombos: %v", err)
	}
	if len(combos) != 1 {
		t.Fatalf("combos = %d, want 1", len(combos))
	}

	// Re-marshal: a field the struct drops cannot survive the round-trip.
	out, err := json.Marshal(combos[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var top map[string]interface{}
	if err := json.Unmarshal(out, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	caps, ok := top["capabilities"].(map[string]interface{})
	if !ok {
		t.Errorf("capabilities lost in round-trip: %s", out)
	} else if caps["reasoning"] != true {
		t.Errorf("capabilities.reasoning = %v, want true", caps["reasoning"])
	}
	models, ok := top["models"].([]interface{})
	if !ok || len(models) != 1 {
		t.Fatalf("models lost in round-trip: %s", out)
	}
	m0 := models[0].(map[string]interface{})
	if m0["kind"] != "model" {
		t.Errorf("models[0].kind = %v, want model", m0["kind"])
	}
	if m0["accountPinned"] != true {
		t.Errorf("models[0].accountPinned = %v, want true", m0["accountPinned"])
	}
}

func TestTestModelHealth_TruncatedBodyWarns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Errorf("hijack unsupported")
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer conn.Close()
		conn.Write([]byte("HTTP/1.1 400 Bad Request\r\nContent-Length: 100\r\nContent-Type: application/json\r\n\r\n{\"e\":"))
	}))
	defer server.Close()

	buf := captureDoctorLog(t)
	client := NewOmniRouteClient(server.URL, "test-key", nil)
	healthy, err := client.TestModelHealth(context.Background(), "trunc-model")

	// Outcome is decided by StatusCode; a partial body must not change it.
	if err != nil {
		t.Errorf("a partial body escalated to an error: %v", err)
	}
	if healthy {
		t.Errorf("healthy = true on HTTP 400")
	}

	events := parseDoctorLogLines(t, buf)
	n := 0
	for _, ev := range events {
		if m, ok := ev["message"].(string); ok && m == "doctor: health response body error (partial body recorded)" {
			n++
			if e, ok := ev["error"].(string); !ok || e == "" {
				t.Errorf("body-error warn carries no cause: %v", ev["error"])
			}
		}
	}
	if n != 1 {
		t.Errorf("want exactly 1 body-error warn, got %d", n)
	}
}

func TestDiagnoseFailure_DeterministicPlan(t *testing.T) {
	ctx := context.Background()
	plan, err := DiagnoseFailure(ctx, "write_article", fmt.Errorf("provider timeout"))
	if err != nil {
		t.Fatalf("DiagnoseFailure returned error: %v", err)
	}
	if plan.Diagnosis != `Stage "write_article" failed: provider timeout` {
		t.Errorf("Diagnosis = %q, want %q", plan.Diagnosis, `Stage "write_article" failed: provider timeout`)
	}
	if len(plan.Operations) != 2 {
		t.Fatalf("Operations len = %d, want 2", len(plan.Operations))
	}
	if plan.Operations[0] != OpListCombos || plan.Operations[1] != OpTestModel {
		t.Errorf("Operations = %v, want [list_combos test_model]", plan.Operations)
	}
	if !plan.RequiresHuman {
		t.Error("RequiresHuman = false, want true (G3.2)")
	}
	// ValidatePlan must pass on the generated plan
	if err := ValidatePlan(plan); err != nil {
		t.Errorf("ValidatePlan rejected generated plan: %v", err)
	}
}

func TestDiagnoseFailure_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := DiagnoseFailure(ctx, "any_stage", fmt.Errorf("any error"))
	if err == nil {
		t.Fatal("expected error from cancelled context, got nil")
	}
	if !strings.Contains(err.Error(), "diagnose failure") {
		t.Errorf("error = %q, want wrapped with 'diagnose failure'", err.Error())
	}
}

func TestDiagnoseFailure_MasksSecrets(t *testing.T) {
	const fakeKey = "sk-AAAAAAAAAAAAAAAAAAAA" // placeholder; matches sk-[A-Za-z0-9]{20,}
	tests := []struct {
		name    string
		errText string
		want    string
	}{
		{
			name:    "redacts_secret",
			errText: "provider rejected key " + fakeKey,
			want:    `Stage "s" failed: provider rejected key ***REDACTED***`,
		},
		{
			name:    "no_secret_unchanged",
			errText: "provider timeout",
			want:    `Stage "s" failed: provider timeout`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := DiagnoseFailure(context.Background(), "s", fmt.Errorf("%s", tt.errText))
			if err != nil {
				t.Fatalf("DiagnoseFailure: %v", err)
			}
			if plan.Diagnosis != tt.want {
				t.Fatalf("Diagnosis = %q, want %q", plan.Diagnosis, tt.want)
			}
			if strings.Contains(plan.Diagnosis, fakeKey) {
				t.Fatalf("Diagnosis leaked fake key: %q", plan.Diagnosis)
			}
		})
	}
}
