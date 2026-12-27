package alerts

import (
	"testing"

	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

func TestNewManager_Disabled(t *testing.T) {
	cfg := config.Alerts{Enabled: false}
	m := NewManager(cfg)
	if m != nil {
		t.Error("expected nil manager when disabled")
	}
}

func TestNewManager_NoChannels(t *testing.T) {
	cfg := config.Alerts{Enabled: true, Channels: []config.AlertChannel{}}
	m := NewManager(cfg)
	if m != nil {
		t.Error("expected nil manager when no channels")
	}
}

func TestNewManager_AllChannelsFail(t *testing.T) {
	// telegram and email are stubs that always error — manager should be nil.
	cfg := config.Alerts{
		Enabled: true,
		Channels: []config.AlertChannel{
			{Type: "telegram", Config: map[string]interface{}{}},
			{Type: "email", Config: map[string]interface{}{}},
		},
	}
	m := NewManager(cfg)
	if m != nil {
		t.Error("expected nil manager when all channels fail to build")
	}
}

func TestNewManager_NtfyMissingTopic(t *testing.T) {
	// ntfy without topic should be skipped (not crash the manager).
	cfg := config.Alerts{
		Enabled: true,
		Channels: []config.AlertChannel{
			{Type: "ntfy", Config: map[string]interface{}{"url": "https://ntfy.sh"}},
		},
	}
	m := NewManager(cfg)
	if m != nil {
		t.Error("expected nil manager when ntfy channel has no topic")
	}
}

func TestNewManager_NtfyValid(t *testing.T) {
	cfg := config.Alerts{
		Enabled:     true,
		MinSeverity: "warning",
		Channels: []config.AlertChannel{
			{
				Type: "ntfy",
				Config: map[string]interface{}{
					"url":      "https://ntfy.sh",
					"topic":    "test-topic",
					"priority": "high",
				},
			},
		},
	}
	m := NewManager(cfg)
	if m == nil {
		t.Fatal("expected non-nil manager for valid ntfy config")
	}
	if len(m.channels) != 1 {
		t.Errorf("expected 1 channel, got %d", len(m.channels))
	}
	if m.channels[0].Name() != "ntfy" {
		t.Errorf("channel name = %q, want 'ntfy'", m.channels[0].Name())
	}
}

func TestShouldAlert(t *testing.T) {
	m := &Manager{minSeverity: "error"}

	if !m.shouldAlert("error") {
		t.Error("should alert on error when min_severity=error")
	}
	if !m.shouldAlert("critical") {
		t.Error("should alert on critical when min_severity=error")
	}
	if m.shouldAlert("warning") {
		t.Error("should NOT alert on warning when min_severity=error")
	}
	// Unknown severity defaults to "error" level.
	if !m.shouldAlert("unknown") {
		t.Error("should alert on unknown severity (defaults to error)")
	}
}

func TestShouldAlert_WarningThreshold(t *testing.T) {
	m := &Manager{minSeverity: "warning"}

	if !m.shouldAlert("warning") {
		t.Error("should alert on warning when min_severity=warning")
	}
	if !m.shouldAlert("error") {
		t.Error("should alert on error when min_severity=warning")
	}
	if !m.shouldAlert("critical") {
		t.Error("should alert on critical when min_severity=warning")
	}
}

func TestSendAsync_NilManager(t *testing.T) {
	// SendAsync on nil manager must not panic.
	var m *Manager
	m.SendAsync(Alert{
		Pipeline: "test",
		Event:    "pipeline_paused",
		Severity: "critical",
		Message:  "test",
	})
	// If we got here, no panic — pass.
}
