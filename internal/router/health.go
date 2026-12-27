// Package router — health.go tracks provider health for the 20a
// self-healing layer. A provider marked unhealthy is skipped for a
// cooldown period, preventing repeated 5xx hammering.
package router

import (
	"sync"
	"time"
)

// DefaultUnhealthyCooldown is the duration a provider stays unhealthy
// after exhausting 5xx retries (20a: "5xx mark unhealthy 10min").
const DefaultUnhealthyCooldown = 10 * time.Minute

// ProviderHealthTracker tracks per-URL health state with time-based
// cooldown. Safe for concurrent use.
type ProviderHealthTracker struct {
	mu         sync.RWMutex
	unhealthy  map[string]time.Time // url -> expires-at
	cooldown   time.Duration
	nowFn      func() time.Time // test seam
}

// NewProviderHealthTracker creates a tracker with the default 10min cooldown.
func NewProviderHealthTracker() *ProviderHealthTracker {
	return &ProviderHealthTracker{
		unhealthy: make(map[string]time.Time),
		cooldown:  DefaultUnhealthyCooldown,
		nowFn:     time.Now,
	}
}

// NewProviderHealthTrackerWithCooldown creates a tracker with a custom cooldown.
func NewProviderHealthTrackerWithCooldown(d time.Duration) *ProviderHealthTracker {
	return &ProviderHealthTracker{
		unhealthy: make(map[string]time.Time),
		cooldown:  d,
		nowFn:     time.Now,
	}
}

// MarkUnhealthy marks a provider URL as unhealthy for the cooldown period.
func (t *ProviderHealthTracker) MarkUnhealthy(url string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.unhealthy[url] = t.nowFn().Add(t.cooldown)
}

// IsHealthy returns true if the provider URL is not currently marked
// unhealthy, or if its cooldown has expired.
func (t *ProviderHealthTracker) IsHealthy(url string) bool {
	if t == nil {
		return true
	}
	t.mu.RLock()
	expires, ok := t.unhealthy[url]
	t.mu.RUnlock()
	if !ok {
		return true
	}
	if t.nowFn().After(expires) {
		// Cooldown expired — clean up and report healthy.
		t.mu.Lock()
		// Re-check under write lock to avoid races.
		if exp, ok2 := t.unhealthy[url]; ok2 && t.nowFn().After(exp) {
			delete(t.unhealthy, url)
		}
		t.mu.Unlock()
		return true
	}
	return false
}

// UnhealthyCount returns the number of currently unhealthy providers.
func (t *ProviderHealthTracker) UnhealthyCount() int {
	if t == nil {
		return 0
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	count := 0
	now := t.nowFn()
	for _, expires := range t.unhealthy {
		if now.Before(expires) {
			count++
		}
	}
	return count
}

// Reset clears all unhealthy state (used by tests and admin reset).
func (t *ProviderHealthTracker) Reset() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.unhealthy = make(map[string]time.Time)
}
