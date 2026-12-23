//go:build integration
// +build integration

package engine

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestDoctorIntegration_ListCombosReal(t *testing.T) {
	baseURL := os.Getenv("OMNI_ROUTE_URL")
	apiKey := os.Getenv("OMNIROUTE_MANAGEMENT_KEY")
	
	if baseURL == "" || apiKey == "" {
		t.Skip("OMNI_ROUTE_URL or OMNIROUTE_MANAGEMENT_KEY not set")
	}
	
	// Remove trailing slash
	if baseURL[len(baseURL)-1] == '/' {
		baseURL = baseURL[:len(baseURL)-1]
	}
	
	client := NewOmniRouteClient(baseURL, apiKey, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	
	combos, err := client.ListCombos(ctx)
	if err != nil {
		t.Fatalf("ListCombos failed: %v", err)
	}
	
	if len(combos) == 0 {
		t.Fatal("expected at least one combo, got 0")
	}
	
	t.Logf("Found %d combos:", len(combos))
	for _, c := range combos {
		t.Logf("  %s: strategy=%s, models=%d", c.Name, c.Strategy, len(c.Models))
		
		// Validate diversification
		err := ValidateDiversification(&c)
		if err != nil {
			t.Logf("  WARNING: diversification issue: %v", err)
		}
		
		// Validate min models
		err = ValidateMinModels(&c)
		if err != nil {
			t.Errorf("  ERROR: min models violation: %v", err)
		}
	}
}

func TestDoctorIntegration_TestModelHealthReal(t *testing.T) {
	baseURL := os.Getenv("OMNI_ROUTE_URL")
	apiKey := os.Getenv("OMNIROUTE_MANAGEMENT_KEY")
	
	if baseURL == "" || apiKey == "" {
		t.Skip("OMNI_ROUTE_URL or OMNIROUTE_MANAGEMENT_KEY not set")
	}
	
	if baseURL[len(baseURL)-1] == '/' {
		baseURL = baseURL[:len(baseURL)-1]
	}
	
	client := NewOmniRouteClient(baseURL, apiKey, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	
	// Get first combo and test its first model
	combos, err := client.ListCombos(ctx)
	if err != nil {
		t.Fatalf("ListCombos failed: %v", err)
	}
	
	if len(combos) == 0 || len(combos[0].Models) == 0 {
		t.Skip("no combos or models available")
	}
	
	model := combos[0].Models[0].Model
	t.Logf("Testing health of model: %s", model)
	
	healthy, err := client.TestModelHealth(ctx, model)
	if err != nil {
		t.Fatalf("TestModelHealth failed: %v", err)
	}
	
	if !healthy {
		t.Errorf("model %s is not healthy", model)
	} else {
		t.Logf("Model %s is healthy", model)
	}
}
