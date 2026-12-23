// Package engine — doctor.go implements the 20b Doctor LLM for self-healing
// provider routing. The Doctor diagnoses stage failures and proposes remediation
// plans validated against an operation allowlist (G2.3).
package engine

import (
	"github.com/SEU_USUARIO/ai-loop-project/internal/observability"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// DoctorOperation defines allowed remediation actions (G2.3 allowlist).
type DoctorOperation string

const (
	OpTestModel       DoctorOperation = "test_model"
	OpListCombos      DoctorOperation = "list_combos"
	OpGetCombo        DoctorOperation = "get_combo"
)

// DoctorPlan represents a structured remediation plan from the Doctor.
type DoctorPlan struct {
	Diagnosis     string            `json:"diagnosis"`
	Operations    []DoctorOperation `json:"operations"`
	RequiresHuman bool              `json:"requires_human"`
	TargetCombo   string            `json:"target_combo,omitempty"`
	TargetModel   string            `json:"target_model,omitempty"`
}

// OmniRouteClient is the HTTP client for OmniRoute management API.
type OmniRouteClient struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
	tracer     *observability.Tracer

	// Rate limiting: track last successful health check per model.
	mu              sync.Mutex
	lastHealthCheck map[string]time.Time
	minInterval     time.Duration
}

// NewOmniRouteClient creates a new OmniRoute API client.
func NewOmniRouteClient(baseURL, apiKey string, tracer *observability.Tracer) *OmniRouteClient {
	base := &http.Client{
		Timeout: 30 * time.Second,
	}

	var transport http.RoundTripper = base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	if tracer != nil {
		transport = tracer.WrapTransport(transport, "omniroute")
	}
	base.Transport = transport

	return &OmniRouteClient{
		baseURL:         baseURL,
		apiKey:          apiKey,
		httpClient:      base,
		tracer:          tracer,
		lastHealthCheck: make(map[string]time.Time),
		minInterval:     1 * time.Minute,
	}
}

// Combo represents an OmniRoute combo.
type Combo struct {
	Name         string          `json:"name"`
	Strategy     string          `json:"strategy"`
	Models       []ComboModel    `json:"models"`
	Capabilities map[string]bool `json:"capabilities,omitempty"`
}

// ComboModel represents a model in a combo.
type ComboModel struct {
	Kind          string `json:"kind,omitempty"`
	ProviderID    string `json:"providerId"`
	Model         string `json:"model"`
	AccountPinned bool   `json:"accountPinned"`
}

// ListCombos fetches all combos from OmniRoute.
func (c *OmniRouteClient) ListCombos(ctx context.Context) ([]Combo, error) {
	url := fmt.Sprintf("%s/api/v1/combos", c.baseURL)

	ctx = observability.WithPipelineID(ctx, "doctor")
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.apiKey))

	start := time.Now()
	resp, err := c.httpClient.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		log.Error().
			Str("provider", "omniroute").
			Str("pipeline_id", "doctor").
			Str("method", "GET").
			Str("url", url).
			Int("request_tokens_est", 0).
			Int64("response_latency_ms", latency).
			Err(err).
			Msg("doctor: ListCombos http request failed")
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	log.Info().
		Str("provider", "omniroute").
		Str("pipeline_id", "doctor").
		Str("method", "GET").
		Str("url", url).
		Int("request_tokens_est", 0).
		Int("response_status", resp.StatusCode).
		Int64("response_latency_ms", latency).
		Msg("doctor: ListCombos completed")

	if resp.StatusCode != http.StatusOK {
		body, errRead := io.ReadAll(resp.Body)
		if errRead != nil {
			return nil, fmt.Errorf("read response body: %w", errRead)
		}
		log.Error().
			Str("provider", "omniroute").
			Str("pipeline_id", "doctor").
			Str("method", "GET").
			Str("url", url).
			Int("request_tokens_est", 0).
			Int("response_status", resp.StatusCode).
			Int64("response_latency_ms", latency).
			Str("error_body", string(body)).
			Msg("doctor: ListCombos non-200 response")
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}

	var listResp struct {
		Data []Combo `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	return listResp.Data, nil
}

// GetCombo fetches a specific combo by name.
func (c *OmniRouteClient) GetCombo(ctx context.Context, name string) (*Combo, error) {
	combos, err := c.ListCombos(ctx)
	if err != nil {
		return nil, err
	}

	for _, combo := range combos {
		if combo.Name == name {
			return &combo, nil
		}
	}

	return nil, fmt.Errorf("combo %q not found", name)
}

// TestModelHealth tests if a model is healthy by sending a minimal request.
func (c *OmniRouteClient) TestModelHealth(ctx context.Context, model string) (bool, error) {
	// Rate limit check
	c.mu.Lock()
	lastCheck, exists := c.lastHealthCheck[model]
	if exists && time.Since(lastCheck) < c.minInterval {
		c.mu.Unlock()
		return false, fmt.Errorf("rate limit: last check %v ago (min %v)",
			time.Since(lastCheck), c.minInterval)
	}
	c.mu.Unlock()

	// Build minimal request
	url := fmt.Sprintf("%s/v1/chat/completions", c.baseURL)
	payload := map[string]interface{}{
		"model": model,
		"messages": []map[string]string{
			{"role": "user", "content": "ping"},
		},
		"max_tokens": 5,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return false, fmt.Errorf("marshal payload: %w", err)
	}

	start := time.Now()
	ctx = observability.WithPipelineID(ctx, "doctor")
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return false, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.apiKey))
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		log.Error().
			Str("provider", "omniroute").
			Str("pipeline_id", "doctor").
			Str("method", "POST").
			Str("url", url).
			Str("model", model).
			Int("request_tokens_est", len(body)/4).
			Int64("response_latency_ms", latency).
			Err(err).
			Msg("doctor: TestModelHealth http request failed")
		return false, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	// Healthy ONLY if 200. 4xx/5xx are unhealthy (400 = invalid model).
	healthy := resp.StatusCode == http.StatusOK

	// Read error body for non-200 responses (I2). A read failure is EVIDENCE,
	// not an outcome: health is decided on StatusCode, so a partial body
	// degrades the record and never changes it (precedent v1.141.2).
	var errorBody string
	if !healthy {
		errBody, readErr := io.ReadAll(resp.Body)
		errorBody = string(errBody)
		if readErr != nil {
			log.Warn().
				Str("provider", "omniroute").
				Str("pipeline_id", "doctor").
				Str("method", "POST").
				Str("url", url).
				Str("model", model).
				Int("response_status", resp.StatusCode).
				Err(readErr).
				Msg("doctor: health response body error (partial body recorded)")
		}
	}

	// Emit structured log with conditional error_body
	evt := log.Info().
		Str("provider", "omniroute").
		Str("pipeline_id", "doctor").
		Str("method", "POST").
		Str("url", url).
		Str("model", model).
		Int("request_tokens_est", len(body)/4).
		Int("response_status", resp.StatusCode).
		Int64("response_latency_ms", latency)
	if errorBody != "" {
		evt = evt.Str("error_body", errorBody)
	}
	evt.Msg("doctor: TestModelHealth completed")

	// Update rate limit timestamp ONLY on successful request.
	if healthy {
		c.mu.Lock()
		c.lastHealthCheck[model] = time.Now()
		c.mu.Unlock()
	}

	return healthy, nil
}

// ValidateDiversification checks that no provider has >60% of models in a combo.
func ValidateDiversification(combo *Combo) error {
	if len(combo.Models) == 0 {
		return fmt.Errorf("combo has no models")
	}

	providerCount := make(map[string]int)
	for _, m := range combo.Models {
		providerCount[m.ProviderID]++
	}

	threshold := int(float64(len(combo.Models)) * 0.6)
	for provider, count := range providerCount {
		if count > threshold {
			return fmt.Errorf("provider %q has %d/%d models (%.0f%%), exceeds 60%% threshold",
				provider, count, len(combo.Models), float64(count)/float64(len(combo.Models))*100)
		}
	}

	return nil
}

// ValidateMinModels checks that a combo has at least 2 models.
func ValidateMinModels(combo *Combo) error {
	if len(combo.Models) < 2 {
		return fmt.Errorf("combo has %d models, minimum is 2", len(combo.Models))
	}
	return nil
}

// DiagnoseFailure produces a deterministic remediation plan for a failed stage.
// This is a constructor, not an LLM call; the call site LLM is planned for v1.1.
func DiagnoseFailure(ctx context.Context, stageID string, err error) (*DoctorPlan, error) {
	if ctx.Err() != nil {
		return nil, fmt.Errorf("diagnose failure: %w", ctx.Err())
	}
	diagnosis := fmt.Sprintf("Stage %q failed: %v", stageID, err)
	plan := &DoctorPlan{
		Diagnosis:     diagnosis,
		Operations:    []DoctorOperation{OpListCombos, OpTestModel},
		RequiresHuman: true, // G3.2: plan proposing operations requires human approval
	}
	if validateErr := ValidatePlan(plan); validateErr != nil {
		return nil, fmt.Errorf("diagnose failure: generated plan invalid: %w", validateErr)
	}
	return plan, nil
}

// ValidatePlan checks that all operations in the plan are allowed (G2.3) AND
// that write operations (remove_from_combo, add_to_combo) require RequiresHuman=true (G3.2).
func ValidatePlan(plan *DoctorPlan) error {
	allowed := map[DoctorOperation]bool{
		OpTestModel:       true,
		OpListCombos:      true,
		OpGetCombo:        true,
	}

	writeOps := map[DoctorOperation]bool{
	}

	for _, op := range plan.Operations {
		if !allowed[op] {
			return fmt.Errorf("operation %q not in allowlist (G2.3 violation)", op)
		}
		// G3.2: write operations require human approval.
		if writeOps[op] && !plan.RequiresHuman {
			return fmt.Errorf("operation %q requires RequiresHuman=true (G3.2 violation)", op)
		}
	}

	// G1.3: never propose paid upgrades.
	// (Would require checking if the target model is free-tier.)

	return nil
}
