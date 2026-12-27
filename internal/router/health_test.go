package router

import (
	"testing"
	"time"
)

func TestProviderHealthTracker_HealthyByDefault(t *testing.T) {
	tr := NewProviderHealthTracker()
	if !tr.IsHealthy("https://api.example.com") {
		t.Fatal("expected provider to be healthy by default")
	}
}

func TestProviderHealthTracker_MarkUnhealthy(t *testing.T) {
	tr := NewProviderHealthTracker()
	tr.MarkUnhealthy("https://api.example.com")
	if tr.IsHealthy("https://api.example.com") {
		t.Fatal("expected provider to be unhealthy after MarkUnhealthy")
	}
	if tr.UnhealthyCount() != 1 {
		t.Fatalf("expected 1 unhealthy, got %d", tr.UnhealthyCount())
	}
}

func TestProviderHealthTracker_OtherProvidersUnaffected(t *testing.T) {
	tr := NewProviderHealthTracker()
	tr.MarkUnhealthy("https://bad.example.com")
	if !tr.IsHealthy("https://good.example.com") {
		t.Fatal("other provider should remain healthy")
	}
}

func TestProviderHealthTracker_CooldownExpires(t *testing.T) {
	now := time.Now()
	tr := NewProviderHealthTrackerWithCooldown(5 * time.Second)
	tr.nowFn = func() time.Time { return now }

	tr.MarkUnhealthy("https://api.example.com")
	if tr.IsHealthy("https://api.example.com") {
		t.Fatal("should be unhealthy immediately after marking")
	}

	// Advance past cooldown.
	tr.nowFn = func() time.Time { return now.Add(6 * time.Second) }
	if !tr.IsHealthy("https://api.example.com") {
		t.Fatal("should be healthy after cooldown expires")
	}
	if tr.UnhealthyCount() != 0 {
		t.Fatalf("expected 0 unhealthy after expiry, got %d", tr.UnhealthyCount())
	}
}

func TestProviderHealthTracker_Reset(t *testing.T) {
	tr := NewProviderHealthTracker()
	tr.MarkUnhealthy("https://api.example.com")
	tr.Reset()
	if !tr.IsHealthy("https://api.example.com") {
		t.Fatal("expected healthy after Reset")
	}
}

func TestProviderHealthTracker_NilSafe(t *testing.T) {
	var tr *ProviderHealthTracker
	tr.MarkUnhealthy("https://api.example.com") // must not panic
	if !tr.IsHealthy("https://api.example.com") {
		t.Fatal("nil tracker should report healthy")
	}
	if tr.UnhealthyCount() != 0 {
		t.Fatal("nil tracker should report 0")
	}
	tr.Reset() // must not panic
}
