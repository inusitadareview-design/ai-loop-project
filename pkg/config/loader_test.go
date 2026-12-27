package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeSettingsFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write settings fixture: %v", err)
	}
	return path
}

func minimalSettings(dataDir string) string {
	return fmt.Sprintf(`
budget:
  daily_limit_usd: 1
routing:
  fallback_chain:
    - omniroute
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, dataDir, dataDir, dataDir, dataDir)
}

func TestLoad(t *testing.T) {
	var secretsPath string
	tests := []struct {
		name      string
		setup     func(t *testing.T) string
		cancelCtx bool
		wantErr   string
		wantErrIs error
		check     func(t *testing.T, cfg *Config)
	}{
		{
			name: "valid_full_config",
			setup: func(t *testing.T) string {
				dataDir := filepath.Join(t.TempDir(), "runtime")
				content := fmt.Sprintf(`
app:
  name: ai-loop
  version: "0.2.0"
  environment: production
providers:
  default: omniroute
  timeout_seconds: 45
  list:
    - name: omniroute
      base_url: https://api.omniroute.ai/v1
      free_tier: true
      rate_limit_rpm: 20
routing:
  strategy: fallback
  timeout_seconds: 60
  max_requests_retries: 5
  fallback_chain: [omniroute, openrouter]
budget:
  daily_limit_usd: 2.5
logging:
  level: DEBUG
  file: %q
  max_size_mb: 20
  max_backups: 3
  json: true
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
  pipelines_dir: %q
scheduler:
  enabled: true
  timezone: America/Sao_Paulo
pipeline:
  require_review: true
server:
  host: 0.0.0.0
  port: 9090
`, filepath.Join(dataDir, "logs", "ai_loop.log"), dataDir, dataDir, filepath.Join(dataDir, "logs"), dataDir, filepath.Join("config", "pipelines"))
				return writeSettingsFile(t, content)
			},
			check: func(t *testing.T, cfg *Config) {
				if cfg.App.Environment != "production" {
					t.Fatalf("App.Environment = %q, want production", cfg.App.Environment)
				}
				if cfg.Budget.DailyLimitUSD != 2.5 {
					t.Fatalf("Budget.DailyLimitUSD = %v, want 2.5", cfg.Budget.DailyLimitUSD)
				}
				if cfg.Logging.Level != "debug" {
					t.Fatalf("Logging.Level = %q, want debug", cfg.Logging.Level)
				}
				if cfg.Server.Port != 9090 {
					t.Fatalf("Server.Port = %d, want 9090", cfg.Server.Port)
				}
				chain := cfg.Routing.FallbackChain()
				if !slices.Equal(chain, []string{"omniroute", "openrouter"}) {
					t.Fatalf("FallbackChain = %v", chain)
				}
			},
		},
		{
			name: "defaults_applied",
			setup: func(t *testing.T) string {
				dataDir := filepath.Join(t.TempDir(), "data")
				return writeSettingsFile(t, minimalSettings(dataDir))
			},
			check: func(t *testing.T, cfg *Config) {
				if cfg.App.Environment != "development" {
					t.Fatalf("App.Environment default failed")
				}
				if cfg.Routing.Strategy != "fallback" {
					t.Fatalf("Routing.Strategy default failed")
				}
				if cfg.Logging.Level != "info" {
					t.Fatalf("Logging.Level default failed")
				}
				if !cfg.Logging.JSON {
					t.Fatalf("Logging.JSON default failed")
				}
				if !cfg.Pipeline.RequireReview {
					t.Fatalf("Pipeline.RequireReview default failed")
				}
				if cfg.Server.Host != "127.0.0.1" {
					t.Fatalf("Server.Host default failed")
				}
				if cfg.Paths.SecretsFile != "data/secrets.yaml" {
					t.Fatalf("Paths.SecretsFile default = %q, want data/secrets.yaml (G2.2: secrets must live in the data volume)", cfg.Paths.SecretsFile)
				}
			},
		},
		{
			name: "missing_file",
			setup: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "missing.yaml")
			},
			wantErrIs: fs.ErrNotExist,
		},
		{
			name: "malformed_yaml",
			setup: func(t *testing.T) string {
				return writeSettingsFile(t, ":\n\t[")
			},
			wantErr: "parse settings file",
		},
		{
			name: "unknown_field_rejected",
			setup: func(t *testing.T) string {
				return writeSettingsFile(t, "unknown_key: true\n"+minimalSettings(t.TempDir()))
			},
			wantErr: "parse settings file",
		},
		{
			name: "strategy_cheapest_rejected",
			setup: func(t *testing.T) string {
				dataDir := t.TempDir()
				// logging.file MUST be absolute: the relative default writes into the
				// source tree (G2.2, RULES -> Config). minimalSettings omits it.
				content := fmt.Sprintf(`routing:
  strategy: cheapest
  fallback_chain:
    - omniroute
budget:
  daily_limit_usd: 1
logging:
  file: %q
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, filepath.Join(dataDir, "ai_loop.log"), dataDir, dataDir, dataDir, dataDir)
				return writeSettingsFile(t, content)
			},
			wantErr: `got "cheapest" (only fallback is implemented)`,
		},
		{
			name: "strategy_fastest_rejected",
			setup: func(t *testing.T) string {
				dataDir := t.TempDir()
				// logging.file MUST be absolute: the relative default writes into the
				// source tree (G2.2, RULES -> Config). minimalSettings omits it.
				content := fmt.Sprintf(`routing:
  strategy: fastest
  fallback_chain:
    - omniroute
budget:
  daily_limit_usd: 1
logging:
  file: %q
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, filepath.Join(dataDir, "ai_loop.log"), dataDir, dataDir, dataDir, dataDir)
				return writeSettingsFile(t, content)
			},
			wantErr: `got "fastest" (only fallback is implemented)`,
		},
		{
			name: "strategy_bogus_rejected",
			setup: func(t *testing.T) string {
				dataDir := t.TempDir()
				// logging.file MUST be absolute: the relative default writes into the
				// source tree (G2.2, RULES -> Config). minimalSettings omits it.
				content := fmt.Sprintf(`routing:
  strategy: bogus
  fallback_chain:
    - omniroute
budget:
  daily_limit_usd: 1
logging:
  file: %q
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, filepath.Join(dataDir, "ai_loop.log"), dataDir, dataDir, dataDir, dataDir)
				return writeSettingsFile(t, content)
			},
			wantErr: `got "bogus" (only fallback is implemented)`,
		},
		{
			name: "negative_budget_rejected",
			setup: func(t *testing.T) string {
				dataDir := t.TempDir()
				content := fmt.Sprintf(`budget:
  daily_limit_usd: -1
routing:
  fallback_chain:
    - omniroute
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, dataDir, dataDir, dataDir, dataDir)
				return writeSettingsFile(t, content)
			},
			wantErr: "budget.daily_limit_usd",
		},
		{
			name: "invalid_environment_rejected",
			setup: func(t *testing.T) string {
				dataDir := t.TempDir()
				content := fmt.Sprintf(`app:
  environment: invalid
routing:
  fallback_chain:
    - omniroute
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, dataDir, dataDir, dataDir, dataDir)
				return writeSettingsFile(t, content)
			},
			wantErr: "app.environment",
		},
		{
			name: "secrets_file_permission_gate",
			setup: func(t *testing.T) string {
				dataDir := filepath.Join(t.TempDir(), "runtime")
				secretsPath = filepath.Join(dataDir, "secrets.yaml")
				if err := os.MkdirAll(dataDir, 0o750); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(secretsPath, []byte("AILOOP_TEST_API_KEY: sk-***\n"), 0o600); err != nil {
					t.Fatalf("write secrets: %v", err)
				}
				content := minimalSettings(dataDir) + fmt.Sprintf("  secrets_file: %q\nlogging:\n  file: %q\n",
					secretsPath, filepath.Join(dataDir, "logs", "ai_loop.log"))
				return writeSettingsFile(t, content)
			},
			check: func(t *testing.T, _ *Config) {
				for _, mode := range []fs.FileMode{0o644, 0o640, 0o600} {
					if err := os.Chmod(secretsPath, mode); err != nil {
						t.Fatalf("chmod %o: %v", mode, err)
					}
					_, err := Load(context.Background(), writeSettingsFile(t,
						minimalSettings(filepath.Dir(secretsPath))+fmt.Sprintf("  secrets_file: %q\nlogging:\n  file: %q\n",
							secretsPath, filepath.Join(filepath.Dir(secretsPath), "logs", "ai_loop.log"))))
					if mode == 0o600 {
						if err != nil {
							t.Fatalf("mode %o: expected success, got %v", mode, err)
						}
					} else if err == nil || !strings.Contains(err.Error(), "permission") {
						t.Fatalf("mode %o: expected permission refusal, got %v", mode, err)
					}
				}
			},
		},
		{
			name: "canceled_context",
			setup: func(t *testing.T) string {
				return writeSettingsFile(t, minimalSettings(t.TempDir()))
			},
			cancelCtx: true,
			wantErrIs: context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.setup(t)
			ctx := context.Background()
			if tt.cancelCtx {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			cfg, err := Load(ctx, path)
			if tt.wantErr != "" || tt.wantErrIs != nil {
				if err == nil {
					t.Fatalf("expected error")
				}
				if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q missing %q", err, tt.wantErr)
				}
				if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
					t.Fatalf("error %v not %v", err, tt.wantErrIs)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}

// v1.137.0: every numeric settings field carries a bound. The needle covers field,
// value AND allowed range, so a hostile implementation dropping any of them fails.
// Each case builds its OWN yaml with an absolute logging.file: minimalSettings omits
// it and the relative default writes into the source tree (G2.2).
func TestLoad_NumericBounds(t *testing.T) {
	cases := []struct {
		field string
		block string
		line  string
		want  string
	}{
		{
			field: "providers.timeout_seconds",
			block: "providers",
			line:  "timeout_seconds: 9000",
			want:  `providers.timeout_seconds: got 9000 (allowed 1-180)`,
		},
		{
			field: "routing.timeout_seconds",
			block: "routing",
			line:  "timeout_seconds: 9000",
			want:  `routing.timeout_seconds: got 9000 (allowed 1-180)`,
		},
		{
			field: "routing.max_requests_retries",
			block: "routing",
			line:  "max_requests_retries: 50",
			want:  `routing.max_requests_retries: got 50 (allowed 0-5, fixed by G1.2)`,
		},
		{
			field: "budget.max_requests_per_minute",
			block: "budget",
			line:  "max_requests_per_minute: 99999",
			want:  `budget.max_requests_per_minute: got 99999 (allowed 1-1000)`,
		},
		{
			field: "budget.backoff_base_seconds",
			block: "budget",
			line:  "backoff_base_seconds: 900",
			want:  `budget.backoff_base_seconds: got 900 (allowed 1-60)`,
		},
		{
			field: "logging.max_size_mb",
			block: "logging",
			line:  "max_size_mb: 99999",
			want:  `logging.max_size_mb: got 99999 (allowed 1-1024)`,
		},
		{
			field: "logging.max_backups",
			block: "logging",
			line:  "max_backups: 50",
			want:  `logging.max_backups: got 50 (allowed 0-5, fixed by G3.3)`,
		},
		{
			field: "scheduler.max_concurrent_pipelines",
			block: "scheduler",
			line:  "max_concurrent_pipelines: 64",
			want:  `scheduler.max_concurrent_pipelines: got 64 (allowed 1-1)`,
		},
		{
			field: "scheduler.lock_stale_seconds",
			block: "scheduler",
			line:  "lock_stale_seconds: 9999999",
			want:  `scheduler.lock_stale_seconds: got 9999999 (allowed 60-86400)`,
		},
		{
			field: "pipeline.max_iterations",
			block: "pipeline",
			line:  "max_iterations: 50000",
			want:  `pipeline.max_iterations: got 50000 (allowed 1-500)`,
		},
		{
			field: "pipeline.dead_loop_failures",
			block: "pipeline",
			line:  "dead_loop_failures: 9999",
			want:  `pipeline.dead_loop_failures: got 9999 (allowed 1-10)`,
		},
		{
			field: "server.port",
			block: "server",
			line:  "port: 99999",
			want:  `server.port: got 99999 (allowed 1024-65535)`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			d := t.TempDir()
			y := fmt.Sprintf(`routing:
  fallback_chain:
    - omniroute
budget:
  daily_limit_usd: 1
logging:
  file: %q
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, filepath.Join(d, "ai_loop.log"), d, d, d, d)
			if tc.block == "routing" || tc.block == "logging" || tc.block == "budget" {
				y = strings.Replace(y, tc.block+":\n", tc.block+":\n  "+tc.line+"\n", 1)
			} else {
				y = tc.block + ":\n  " + tc.line + "\n" + y
			}
			_, err := Load(context.Background(), writeSettingsFile(t, y))
			if err == nil {
				t.Fatalf("expected rejection of %s", tc.line)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q missing %q", err, tc.want)
			}
		})
	}
}

// v1.137.0: a bound whose field is absent from the value map must fail LOUDLY,
// never silently skip validation (G5.1). Drives the guard directly, plus the
// accepted boundary value so the instrument is not rejection-only.
func TestValidateNumericBounds_UnknownField(t *testing.T) {
	bounds := map[string]numericBound{"ghost.field": {1, 5, ""}}
	_, _, err := validateNumericBounds(bounds, map[string]int{"other.field": 3}, nil)
	if err == nil {
		t.Fatal("expected a loud error for a bound with no matching value")
	}
	if !strings.Contains(err.Error(), `bound declared for unknown field "ghost.field"`) {
		t.Fatalf("error %q does not name the orphan bound", err)
	}
	if _, _, err := validateNumericBounds(map[string]numericBound{"a.b": {1, 5, ""}},
		map[string]int{"a.b": 5}, nil); err != nil {
		t.Fatalf("boundary value 5 must be accepted: %v", err)
	}
}

// v1.137.1: a SOFT bound may be exceeded deliberately via limits_override; a LAW bound
// may not. Same value 9000 as TestLoad_NumericBounds/routing.timeout_seconds, which is
// REFUSED without the override - the differential is the instrument.
// Each case writes its OWN yaml with an absolute logging.file (G2.2).
func TestLoad_LimitsOverride(t *testing.T) {
	cases := []struct {
		name       string
		extra      string
		line       string
		wantErr    string
		wantWarn   string
		wantNotice string
	}{
		{
			name: "soft_exceeded_with_override_loads",
			extra: `limits_override:
  routing.timeout_seconds: 9000
`,
			line:     "timeout_seconds: 9000",
			wantErr:  "",
			wantWarn: "routing.timeout_seconds = 9000 is outside the recommended 1-180; accepted via limits_override",
		},
		{
			name: "override_value_diverges_refused",
			extra: `limits_override:
  routing.timeout_seconds: 9000
`,
			line:    "timeout_seconds: 999999",
			wantErr: `limits_override for routing.timeout_seconds declares 9000 but the value is 999999; they must match`,
		},
		{
			name: "below_min_with_override_loads",
			extra: `limits_override:
  routing.timeout_seconds: 0
`,
			line:     "timeout_seconds: 0",
			wantErr:  "",
			wantWarn: "routing.timeout_seconds = 0 is outside the recommended 1-180",
		},
		{
			name: "unused_override_reports_no_effect",
			extra: `limits_override:
  routing.timeout_seconds: 9000
`,
			line:       "timeout_seconds: 60",
			wantErr:    "",
			wantNotice: "routing.timeout_seconds: limits_override declares 9000 but the value 60 is already within the recommended 1-180; no effect",
		},
		{
			name: "law_bound_ignores_override",
			extra: `limits_override:
  routing.max_requests_retries: 50
`,
			line:    "max_requests_retries: 50",
			wantErr: `routing.max_requests_retries: got 50 (allowed 0-5, fixed by G1.2)`,
		},
		{
			name: "override_names_unknown_field",
			extra: `limits_override:
  ghost.field: 9
`,
			line:    "timeout_seconds: 60",
			wantErr: `limits_override names unknown field "ghost.field"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			y := fmt.Sprintf(`routing:
  fallback_chain:
    - omniroute
budget:
  daily_limit_usd: 1
logging:
  file: %q
paths:
  memory_dir: %q
  outputs_dir: %q
  logs_dir: %q
  cache_dir: %q
`, filepath.Join(d, "ai_loop.log"), d, d, d, d)
			y = tc.extra + strings.Replace(y, "routing:\n", "routing:\n  "+tc.line+"\n", 1)
			cfg, err := Load(context.Background(), writeSettingsFile(t, y))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("override should let the soft bound pass: %v", err)
				}
				w := cfg.LimitWarnings()
				n := cfg.LimitNotices()
				if tc.wantNotice != "" {
					if len(w) != 0 {
						t.Fatalf("LimitWarnings() = %v, want none", w)
					}
					if len(n) != 1 {
						t.Fatalf("LimitNotices() = %d entries, want 1: %v", len(n), n)
					}
					if !strings.Contains(n[0], tc.wantNotice) {
						t.Fatalf("notice %q missing %q", n[0], tc.wantNotice)
					}
					return
				}
				if len(n) != 0 {
					t.Fatalf("LimitNotices() = %v, want none", n)
				}
				if len(w) != 1 {
					t.Fatalf("LimitWarnings() = %d entries, want 1: %v", len(w), w)
				}
				if !strings.Contains(w[0], tc.wantWarn) {
					t.Fatalf("warning %q missing %q", w[0], tc.wantWarn)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected rejection containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q missing %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_WebhooksSecretEnvVar(t *testing.T) {
	tmp := t.TempDir()
	settingsPath := filepath.Join(tmp, "settings.yaml")
	yaml := `
app:
  environment: development
providers:
  default: test
  list:
    - name: test
      base_url: http://localhost
routing:
  fallback_chain: [test]
webhooks:
  secret_env_var: AILOOP_WEBHOOK_SECRET
`
	if err := os.WriteFile(settingsPath, []byte(yaml), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	cfg, err := Load(context.Background(), settingsPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Webhooks.SecretEnvVar != "AILOOP_WEBHOOK_SECRET" {
		t.Errorf("Webhooks.SecretEnvVar = %q, want AILOOP_WEBHOOK_SECRET", cfg.Webhooks.SecretEnvVar)
	}
}

func TestLoad_WebhooksEmpty_IsBackwardsCompatible(t *testing.T) {
	tmp := t.TempDir()
	settingsPath := filepath.Join(tmp, "settings.yaml")
	yaml := `
app:
  environment: development
providers:
  default: test
  list:
    - name: test
      base_url: http://localhost
routing:
  fallback_chain: [test]
`
	if err := os.WriteFile(settingsPath, []byte(yaml), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	cfg, err := Load(context.Background(), settingsPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Webhooks.SecretEnvVar != "" {
		t.Errorf("Webhooks.SecretEnvVar = %q, want empty (backwards compat)", cfg.Webhooks.SecretEnvVar)
	}
}

func TestLoad_AlertsConfig(t *testing.T) {
	yamlContent := `
app:
  name: test
  environment: development
providers:
  default: omniroute
  list:
    - name: omniroute
      base_url: https://test.com
routing:
  strategy: fallback
  fallback_chain: [omniroute]
budget:
  daily_limit_usd: 0.0
logging:
  level: info
  file: data/logs/test.log
paths:
  memory_dir: data/memory
  outputs_dir: data/outputs
  logs_dir: data/logs
  cache_dir: data/cache
  pipelines_dir: config/pipelines
scheduler:
  enabled: false
pipeline:
  require_review: true
server:
  host: 127.0.0.1
  port: 8080
alerts:
  enabled: true
  min_severity: warning
  channels:
    - type: ntfy
      config:
        url: "https://ntfy.sh"
        topic: "test-topic"
        priority: "high"
    - type: telegram
      config:
        bot_token_env: "TEST_BOT_TOKEN"
        chat_id: "123456"
`
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.yaml")
	if err := os.WriteFile(settingsPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}

	cfg, err := Load(context.Background(), settingsPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	// Verify alerts config was parsed
	if !cfg.Alerts.Enabled {
		t.Error("expected Alerts.Enabled = true")
	}
	if cfg.Alerts.MinSeverity != "warning" {
		t.Errorf("MinSeverity = %q, want 'warning'", cfg.Alerts.MinSeverity)
	}
	if len(cfg.Alerts.Channels) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(cfg.Alerts.Channels))
	}

	// Verify first channel (ntfy)
	ch0 := cfg.Alerts.Channels[0]
	if ch0.Type != "ntfy" {
		t.Errorf("channel[0].Type = %q, want 'ntfy'", ch0.Type)
	}
	if ch0.Config["topic"] != "test-topic" {
		t.Errorf("channel[0].Config[topic] = %v, want 'test-topic'", ch0.Config["topic"])
	}

	// Verify second channel (telegram)
	ch1 := cfg.Alerts.Channels[1]
	if ch1.Type != "telegram" {
		t.Errorf("channel[1].Type = %q, want 'telegram'", ch1.Type)
	}
	if ch1.Config["chat_id"] != "123456" {
		t.Errorf("channel[1].Config[chat_id] = %v, want '123456'", ch1.Config["chat_id"])
	}
}

func TestLoad_AlertsDisabled(t *testing.T) {
	yamlContent := `
app:
  name: test
  environment: development
providers:
  default: omniroute
  list:
    - name: omniroute
      base_url: https://test.com
routing:
  strategy: fallback
  fallback_chain: [omniroute]
budget:
  daily_limit_usd: 0.0
logging:
  level: info
  file: data/logs/test.log
paths:
  memory_dir: data/memory
  outputs_dir: data/outputs
  logs_dir: data/logs
  cache_dir: data/cache
  pipelines_dir: config/pipelines
scheduler:
  enabled: false
pipeline:
  require_review: true
server:
  host: 127.0.0.1
  port: 8080
# No alerts block — should use defaults (disabled)
`
	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.yaml")
	if err := os.WriteFile(settingsPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}

	cfg, err := Load(context.Background(), settingsPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	// Verify defaults
	if cfg.Alerts.Enabled {
		t.Error("expected Alerts.Enabled = false (default)")
	}
	if cfg.Alerts.MinSeverity != "error" {
		t.Errorf("MinSeverity = %q, want 'error' (default)", cfg.Alerts.MinSeverity)
	}
	if len(cfg.Alerts.Channels) != 0 {
		t.Errorf("expected 0 channels, got %d", len(cfg.Alerts.Channels))
	}
}

func TestCreateDataDirs_TightensExistingDirs(t *testing.T) {
	base := t.TempDir()
	dirs := map[string]string{"memory": filepath.Join(base, "memory"),
		"outputs": filepath.Join(base, "outputs"), "logs": filepath.Join(base, "logs"),
		"cache": filepath.Join(base, "cache")}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.Chmod(d, 0o750); err != nil {
			t.Fatalf("chmod: %v", err)
		}
	}
	p := Paths{MemoryDir: dirs["memory"], OutputsDir: dirs["outputs"],
		LogsDir: dirs["logs"], CacheDir: dirs["cache"]}
	if err := createDataDirs(p); err != nil {
		t.Fatalf("createDataDirs: %v", err)
	}
	for name, d := range dirs {
		t.Run(name, func(t *testing.T) {
			info, err := os.Stat(d)
			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if m := info.Mode().Perm(); m != 0o700 {
				t.Fatalf("%s mode = %o, want 700", name, m)
			}
		})
	}
}

func TestSaveSecrets_TightensExistingDir(t *testing.T) {
	sub := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(sub, 0o750); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if _, err := SaveSecrets(context.Background(), filepath.Join(sub, "secrets.yaml"),
		map[string]string{"AILOOP_TEST_KEY": "sk-***"}); err != nil {
		t.Fatalf("SaveSecrets: %v", err)
	}
	info, err := os.Stat(sub)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if m := info.Mode().Perm(); m != 0o700 {
		t.Fatalf("secrets dir mode = %o, want 700", m)
	}
}

func TestSaveSecrets_SkipsSharedStickyDir(t *testing.T) {
	sub := filepath.Join(t.TempDir(), "shared")
	if err := os.MkdirAll(sub, 0o777); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(sub, 0o777|os.ModeSticky); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if _, err := SaveSecrets(context.Background(), filepath.Join(sub, "secrets.yaml"),
		map[string]string{"AILOOP_TEST_KEY": "sk-***"}); err != nil {
		t.Fatalf("SaveSecrets: %v", err)
	}
	info, err := os.Stat(sub)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode()&os.ModeSticky == 0 {
		t.Fatalf("sticky bit lost: the shared dir was chmodded")
	}
	if m := info.Mode().Perm(); m != 0o777 {
		t.Fatalf("shared dir mode = %o, want 777 preserved", m)
	}
}

func TestCreateDataDirs_TightensDataRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(root, 0o750); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	p := Paths{MemoryDir: filepath.Join(root, "memory"), OutputsDir: filepath.Join(root, "outputs"),
		LogsDir: filepath.Join(root, "logs"), CacheDir: filepath.Join(root, "cache"),
		SecretsFile: filepath.Join(root, "secrets.yaml")}
	if err := createDataDirs(p); err != nil {
		t.Fatalf("createDataDirs: %v", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if m := info.Mode().Perm(); m != 0o700 {
		t.Fatalf("data root mode = %o, want 700", m)
	}
}

func TestCreateDataDirs_EmptySecretsFileNeverTouchesCWD(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.Chmod(cwd, 0o750); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	base := t.TempDir()
	p := Paths{MemoryDir: filepath.Join(base, "memory"), OutputsDir: filepath.Join(base, "outputs"),
		LogsDir: filepath.Join(base, "logs"), CacheDir: filepath.Join(base, "cache")}
	if err := createDataDirs(p); err != nil {
		t.Fatalf("createDataDirs: %v", err)
	}
	info, err := os.Stat(cwd)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if m := info.Mode().Perm(); m != 0o750 {
		t.Fatalf("CWD mode = %o, want 750 - an empty SecretsFile must never resolve to the CWD", m)
	}
}
