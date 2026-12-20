// Package engine — doctor.go implements the 20b Doctor LLM for self-healing
// provider routing. The Doctor diagnoses stage failures and proposes remediation
// plans validated against an operation allowlist (G2.3).
package engine

import (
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
	OpTestModel      DoctorOperation = "test_model"
	OpListCombos     DoctorOperation = "list_combos"
	OpGetCombo       DoctorOperation = "get_combo"
	OpAlertOwner     DoctorOperation = "alert_owner"
	OpRemoveFromCombo DoctorOperation = "remove_from_combo" // requires approval
	OpAddToCombo     DoctorOperation = "add_to_combo"       // requires approval
)

// DoctorPlan represents a structured remediation plan from the Doctor.
type DoctorPlan struct {
	Diagnosis      string            `json:"diagnosis"`
	Operations     []DoctorOperation `json:"operations"`
	RequiresHuman  bool              `json:"requires_human"`
	TargetCombo    string            `json:"target_combo,omitempty"`
	TargetModel    string            `json:"target_model,omitempty"`
}

// OmniRouteClient is the HTTP client for OmniRoute management API.
type OmniRouteClient struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
	
	// Rate limiting: track last health check per model
	mu              sync.Mutex
	lastHealthCheck map[string]time.Time
	minInterval     time.Duration // default 1 minute
}

// NewOmniRouteClient creates a new OmniRoute API client.
func NewOmniRouteClient(baseURL, apiKey string) *OmniRouteClient {
	return &OmniRouteClient{
		baseURL: baseURL,
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		lastHealthCheck: make(map[string]time.Time),
		minInterval:     1 * time.Minute,
	}
}

// Combo represents an OmniRoute combo structure.
type Combo struct {
	Name        string   `json:"name"`
	Strategy    string   `json:"strategy"`
	Models      []ComboModel  `json:"models"`
	Capabilities map[string]bool `json:"capabilities"`
}

// Model represents a model in a combo.
type ComboModel struct {
	Model      string `json:"model"`
	ProviderID string `json:"providerId"`
	AccountPinned bool `json:"accountPinned"`
}

// ComboListResponse is the response from GET /api/v1/combos.
type ComboListResponse struct {
	Object string  `json:"object"`
	Data   []Combo `json:"data"`
}

// ListCombos returns all combos from OmniRoute (OpListCombos).
func (c *OmniRouteClient) ListCombos(ctx context.Context) ([]Combo, error) {
	url := fmt.Sprintf("%s/api/v1/combos", c.baseURL)
	
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.apiKey))
	
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()
	
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	
	var listResp ComboListResponse
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	
	return listResp.Data, nil
}

// GetCombo returns a specific combo by name (OpGetCombo).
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

// TestModelHealth checks if a model responds to a minimal request (OpTestModel).
// Rate limited: max 1 check per minute per model.
func (c *OmniRouteClient) TestModelHealth(ctx context.Context, model string) (bool, error) {
	// Rate limit check
	c.mu.Lock()
	lastCheck, exists := c.lastHealthCheck[model]
	if exists && time.Since(lastCheck) < c.minInterval {
		c.mu.Unlock()
		return false, fmt.Errorf("rate limit: last check %v ago (min %v)", 
			time.Since(lastCheck), c.minInterval)
	}
	c.lastHealthCheck[model] = time.Now()
	c.mu.Unlock()
	
	// Send minimal request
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
	
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return false, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.apiKey))
	req.Header.Set("Content-Type", "application/json")
	
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()
	
	// Model is healthy if it returns 200 or 400 (valid request, just rejected)
	// Unhealthy if 5xx, timeout, or connection error
	healthy := resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusBadRequest
	
	return healthy, nil
}

// AlertOwner logs an alert for the owner (OpAlertOwner).
// In production, this could integrate with ntfy or dashboard notifications.
func (c *OmniRouteClient) AlertOwner(diagnosis string, plan *DoctorPlan) {
	log.Error().
		Str("diagnosis", diagnosis).
		Strs("operations", operationsToStrings(plan.Operations)).
		Bool("requires_human", plan.RequiresHuman).
		Str("target_combo", plan.TargetCombo).
		Str("target_model", plan.TargetModel).
		Msg("Doctor LLM: remediation plan proposed")
}

// DiagnoseFailure analyzes a stage failure and proposes a remediation plan.
func (c *OmniRouteClient) DiagnoseFailure(ctx context.Context, stageID string, err error) (*DoctorPlan, error) {
	diagnosis := fmt.Sprintf("Stage %q failed: %v", stageID, err)
	
	// For now, propose testing models in the combo used by the stage
	// In the future, this could analyze http_call_cost events to identify the failing provider
	plan := &DoctorPlan{
		Diagnosis:     diagnosis,
		Operations:    []DoctorOperation{OpListCombos, OpTestModel, OpAlertOwner},
		RequiresHuman: false,
	}
	
	return plan, nil
}

// ValidateDiversification checks that a combo doesn't have >60% models from one provider.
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

// ValidatePlan checks that all operations in the plan are allowed (G2.3).
func ValidatePlan(plan *DoctorPlan) error {
	allowed := map[DoctorOperation]bool{
		OpTestModel:      true,
		OpListCombos:     true,
		OpGetCombo:       true,
		OpAlertOwner:     true,
		OpRemoveFromCombo: true, // requires approval
		OpAddToCombo:     true,  // requires approval
	}
	
	for _, op := range plan.Operations {
		if !allowed[op] {
			return fmt.Errorf("operation %q not in allowlist (G2.3 violation)", op)
		}
	}
	
	// G1.3: never propose paid upgrades
	// (This would require checking if the target model is free-tier)
	
	return nil
}

// Helper function to convert operations to strings for logging.
func operationsToStrings(ops []DoctorOperation) []string {
	result := make([]string, len(ops))
	for i, op := range ops {
		result[i] = string(op)
	}
	return result
}
