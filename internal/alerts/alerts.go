// Package alerts provides pluggable notification channels for pipeline
// failures and pauses. Implements Sprint 18c (24/7 Hardening).
//
// Guardrails enforced:
// - I2: alerts are non-fatal; failures logged but never crash the pipeline
// - G5.1: explicit errors, no panics
// - G2.1: secrets (API tokens, passwords) loaded from env vars, not config
package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
	"github.com/rs/zerolog/log"
)

// Alert represents a notification about a pipeline event.
type Alert struct {
	// Pipeline is the pipeline name.
	Pipeline string

	// Event is the event type: "pipeline_paused", "pipeline_failed", etc.
	Event string

	// Severity is "warning", "error", or "critical".
	Severity string

	// Message is the human-readable description.
	Message string

	// Timestamp is when the event occurred.
	Timestamp time.Time

	// Metadata contains additional context (failure count, error message, etc.)
	Metadata map[string]interface{}
}

// Channel is the interface all alert channels must implement.
type Channel interface {
	// Send delivers the alert. Returns error if delivery fails.
	// The caller logs the error but does not propagate it (I2: non-fatal).
	Send(ctx context.Context, alert Alert) error

	// Name returns the channel type for logging.
	Name() string
}

// Manager orchestrates alert delivery to multiple channels.
type Manager struct {
	channels    []Channel
	minSeverity string
}

// NewManager builds a Manager from config. Returns nil if alerts are disabled.
func NewManager(cfg config.Alerts) *Manager {
	if !cfg.Enabled || len(cfg.Channels) == 0 {
		return nil
	}

	minSev := cfg.MinSeverity
	if minSev == "" {
		minSev = "error"
	}

	m := &Manager{
		channels:    make([]Channel, 0, len(cfg.Channels)),
		minSeverity: minSev,
	}

	for _, ch := range cfg.Channels {
		channel, err := buildChannel(ch)
		if err != nil {
			log.Error().Err(err).
				Str("type", ch.Type).
				Msg("alerts: failed to build channel, skipping")
			continue
		}
		m.channels = append(m.channels, channel)
	}

	if len(m.channels) == 0 {
		log.Warn().Msg("alerts: all channels failed to build, alerts disabled")
		return nil
	}

	log.Info().
		Int("channels", len(m.channels)).
		Str("min_severity", minSev).
		Msg("alerts: manager initialized")

	return m
}

// SendAsync delivers the alert to all channels in a detached goroutine.
// Failures are logged but never propagate (I2: observability must not cause outage).
// The goroutine uses a 10-second timeout to prevent hanging.
func (m *Manager) SendAsync(alert Alert) {
	if m == nil {
		return
	}

	// Filter by severity
	if !m.shouldAlert(alert.Severity) {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		for _, ch := range m.channels {
			if err := ch.Send(ctx, alert); err != nil {
				log.Error().Err(err).
					Str("channel", ch.Name()).
					Str("pipeline", alert.Pipeline).
					Str("event", alert.Event).
					Msg("alerts: failed to send alert (non-fatal)")
			} else {
				log.Debug().
					Str("channel", ch.Name()).
					Str("pipeline", alert.Pipeline).
					Str("event", alert.Event).
					Msg("alerts: alert sent")
			}
		}
	}()
}

// shouldAlert returns true if the alert's severity meets the minimum threshold.
func (m *Manager) shouldAlert(severity string) bool {
	levels := map[string]int{
		"warning":  1,
		"error":    2,
		"critical": 3,
	}

	alertLevel, ok := levels[severity]
	if !ok {
		alertLevel = 2 // default to "error"
	}

	minLevel, ok := levels[m.minSeverity]
	if !ok {
		minLevel = 2
	}

	return alertLevel >= minLevel
}

// buildChannel constructs a Channel from config.
func buildChannel(cfg config.AlertChannel) (Channel, error) {
	switch cfg.Type {
	case "ntfy":
		return newNtfyChannel(cfg.Config)
	case "telegram":
		return newTelegramChannel(cfg.Config)
	case "email":
		return newEmailChannel(cfg.Config)
	default:
		return nil, fmt.Errorf("unknown channel type: %s", cfg.Type)
	}
}

// newNtfyChannel builds an ntfy channel from config.
// Required config: topic (string). Optional: url (default https://ntfy.sh),
// priority (default "default").
func newNtfyChannel(cfg map[string]interface{}) (Channel, error) {
	url := "https://ntfy.sh"
	if u, ok := cfg["url"].(string); ok && u != "" {
		url = u
	}

	topic, _ := cfg["topic"].(string)
	if topic == "" {
		return nil, fmt.Errorf("ntfy: 'topic' is required in channel config")
	}

	priority := "default"
	if p, ok := cfg["priority"].(string); ok && p != "" {
		priority = p
	}

	return &ntfyChannel{
		url:      url,
		topic:    topic,
		priority: priority,
		client:   &http.Client{Timeout: 10 * time.Second},
	}, nil
}

// newTelegramChannel is a stub — Telegram integration is out of scope for
// Sprint 18c initial increment. Returns an error so the Manager logs a clear
// "skipping channel" message and continues with the remaining channels.
func newTelegramChannel(cfg map[string]interface{}) (Channel, error) {
	return nil, fmt.Errorf("telegram channel not yet implemented (backlog)")
}

// newEmailChannel is a stub — SMTP integration is out of scope for
// Sprint 18c initial increment.
func newEmailChannel(cfg map[string]interface{}) (Channel, error) {
	return nil, fmt.Errorf("email channel not yet implemented (backlog)")
}

// ntfyChannel sends alerts via ntfy (https://ntfy.sh). Implements Channel.
type ntfyChannel struct {
	url      string
	topic    string
	priority string
	client   *http.Client
}

func (c *ntfyChannel) Send(ctx context.Context, a Alert) error {
	endpoint := fmt.Sprintf("%s/%s", strings.TrimRight(c.url, "/"), c.topic)

	// Build ntfy payload per https://docs.ntfy.sh/publish/
	payload := map[string]interface{}{
		"title":    fmt.Sprintf("[%s] %s — %s", strings.ToUpper(a.Severity), a.Pipeline, a.Event),
		"message":  a.Message,
		"priority": c.priority,
		"tags":     []string{"pipeline", a.Event, a.Severity},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("ntfy: marshal payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("ntfy: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy: HTTP request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("ntfy: HTTP %d %s", resp.StatusCode, resp.Status)
	}
	return nil
}

func (c *ntfyChannel) Name() string {
	return "ntfy"
}
