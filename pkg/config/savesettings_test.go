package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeValidSettings writes a minimal but COMPLETE settings.yaml that passes
// all buildConfig validations. This is the test fixture for SaveSettings.
func writeValidSettings(t *testing.T, path string) {
	t.Helper()
	valid := `app:
  name: test-app
  version: "1.0.0"
  environment: development
providers:
  default: omniroute
  timeout_seconds: 90
  max_retries: 3
  list:
    - name: omniroute
      base_url: https://api.omniroute.ai/v1
      free_tier: true
      rate_limit_rpm: 20
routing:
  strategy: fallback
  fallback_chain:
    - omniroute
  timeout_seconds: 60
  max_requests_retries: 5
budget:
  daily_limit_usd: 10.0
  max_requests_per_minute: 20
  cost_per_1k_input_tokens: 0.0
  cost_per_1k_output_tokens: 0.0
  backoff_base_seconds: 2
scheduler:
  enabled: false
  timezone: UTC
  max_concurrent_pipelines: 1
  lock_stale_seconds: 3600
pipeline:
  require_review: true
  max_iterations: 50
  dead_loop_failures: 3
logging:
  level: info
  file: ` + filepath.Join(filepath.Dir(path), "test.log") + `
  max_size_mb: 10
  max_backups: 5
  json: true
paths:
  memory_dir: ` + filepath.Join(filepath.Dir(path), "memory") + `
  outputs_dir: ` + filepath.Join(filepath.Dir(path), "outputs") + `
  logs_dir: ` + filepath.Join(filepath.Dir(path), "logs") + `
  cache_dir: ` + filepath.Join(filepath.Dir(path), "cache") + `
  pipelines_dir: ` + filepath.Join(filepath.Dir(path), "pipelines") + `
server:
  host: 127.0.0.1
  port: 8080
alerts:
  enabled: false
  min_severity: error
`
	if err := os.WriteFile(path, []byte(valid), 0644); err != nil {
		t.Fatalf("write valid settings: %v", err)
	}
}

func TestSaveSettings_Creates0644(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")

	writeValidSettings(t, path)

	updates := map[string]any{
		"budget.daily_limit_usd": 25.5,
	}

	changed, err := SaveSettings(context.Background(), path, path, dir, updates)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0644 {
		t.Errorf("permissions: want 0644, got %o", info.Mode().Perm())
	}

	if len(changed) != 1 || changed[0] != "budget.daily_limit_usd" {
		t.Errorf("changed: want [budget.daily_limit_usd], got %v", changed)
	}

	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	if cfg.Budget.DailyLimitUSD != 25.5 {
		t.Errorf("DailyLimitUSD: want 25.5, got %f", cfg.Budget.DailyLimitUSD)
	}
	if cfg.Budget.MaxRequestsPerMinute != 20 {
		t.Errorf("MaxRequestsPerMinute not preserved: want 20, got %d", cfg.Budget.MaxRequestsPerMinute)
	}
}

func TestSaveSettings_RejectsUnknownKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)

	updates := map[string]any{
		"budget.unknown_field": 10.0,
	}

	_, err := SaveSettings(context.Background(), path, path, dir, updates)
	if err == nil {
		t.Fatal("expected error for unknown key, got nil")
	}
}

func TestSaveSettings_RejectsInvalidType(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)

	updates := map[string]any{
		"budget.daily_limit_usd": "not a number",
	}

	_, err := SaveSettings(context.Background(), path, path, dir, updates)
	if err == nil {
		t.Fatal("expected error for invalid type, got nil")
	}
}

func TestSaveSettings_RejectsInvalidLogLevel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)

	updates := map[string]any{
		"logging.level": "invalid_level",
	}

	_, err := SaveSettings(context.Background(), path, path, dir, updates)
	if err == nil {
		t.Fatal("expected error for invalid log level, got nil")
	}
}

func TestSaveSettings_RejectsNegativeBudget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)

	updates := map[string]any{
		"budget.daily_limit_usd": -5.0,
	}

	_, err := SaveSettings(context.Background(), path, path, dir, updates)
	if err == nil {
		t.Fatal("expected error for negative budget, got nil")
	}
}

func TestSaveSettings_AcceptsJSONFloatForIntegerField(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	changed, err := SaveSettings(context.Background(), path, path, dir,
		map[string]any{"budget.max_requests_per_minute": float64(30)})
	if err != nil {
		t.Fatalf("SaveSettings with a JSON float64: %v", err)
	}
	if len(changed) != 1 || changed[0] != "budget.max_requests_per_minute" {
		t.Fatalf("changed = %v, want [budget.max_requests_per_minute]", changed)
	}
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load after save: %v", err)
	}
	if cfg.Budget.MaxRequestsPerMinute != 30 {
		t.Fatalf("MaxRequestsPerMinute = %d, want 30", cfg.Budget.MaxRequestsPerMinute)
	}
}

func TestSaveSettings_IdenticalValueReportsNoChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	changed, err := SaveSettings(context.Background(), path, path, dir,
		map[string]any{"budget.max_requests_per_minute": float64(20)})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if len(changed) != 0 {
		t.Fatalf("changed = %v, want [] for an identical value (YAML int vs JSON float64)", changed)
	}
}

func TestSaveSettings_RefusesTargetOutsideDataRoot(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, src)
	elsewhere := t.TempDir()
	dst := filepath.Join(elsewhere, "settings.yaml")
	_, err := SaveSettings(context.Background(), src, dst, dir,
		map[string]any{"logging.level": "debug"})
	if !errors.Is(err, ErrSettingsOutsideDataRoot) {
		t.Fatalf("err = %v, want ErrSettingsOutsideDataRoot", err)
	}
	if _, statErr := os.Stat(dst); !os.IsNotExist(statErr) {
		t.Fatal("wrote outside the data root (G2.2)")
	}
}

func TestSaveSettings_RefusesBareFilenameTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, src)
	// A bare name resolves Dir to the CWD. Run in a temp CWD so even a mutant
	// that skips the guard cannot touch the source tree (G2.2 test rule).
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() {
		if chErr := os.Chdir(cwd); chErr != nil {
			t.Errorf("restore cwd: %v", chErr)
		}
	})
	_, err = SaveSettings(context.Background(), src, "settings.yaml", ".",
		map[string]any{"logging.level": "debug"})
	if !errors.Is(err, ErrSettingsOutsideDataRoot) {
		t.Fatalf("err = %v, want ErrSettingsOutsideDataRoot (Dir of a bare name is the CWD)", err)
	}
}

func TestSaveSettings_MigratesFromShippedBase(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.yaml")
	writeValidSettings(t, base)
	dst := filepath.Join(dir, "settings.yaml")
	if _, err := SaveSettings(context.Background(), base, dst, dir,
		map[string]any{"logging.level": "warn"}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("data layer not created: %v", err)
	}
	if !strings.Contains(string(raw), "level: warn") {
		t.Fatalf("data layer = %q, want level: warn", raw)
	}
	baseRaw, err := os.ReadFile(base)
	if err != nil {
		t.Fatalf("re-read base: %v", err)
	}
	if strings.Contains(string(baseRaw), "level: warn") {
		t.Fatal("the shipped base was written (G2.2)")
	}
}

func TestSaveSettings_WritesGeneratedHeader(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	if _, err := SaveSettings(context.Background(), path, path, dir,
		map[string]any{"logging.level": "warn"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if !strings.HasPrefix(string(raw), "# Generated by PUT /settings") {
		t.Fatalf("generated file must warn about comment loss, got %q", string(raw)[:60])
	}
}

func TestSaveSettings_TightensDataRootTo0700(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	if _, err := SaveSettings(context.Background(), path, path, dir,
		map[string]any{"logging.level": "warn"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("data root perm = %04o, want 0700 (v1.126.9 precedent)", info.Mode().Perm())
	}
}

func TestLoad_StoresSettingsPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Paths.SettingsPath != path {
		t.Fatalf("SettingsPath = %q, want %q - the PUT handler needs the resolved path", cfg.Paths.SettingsPath, path)
	}
}

func TestResolveSettingsPath(t *testing.T) {
	dir := t.TempDir()
	dataLayer := filepath.Join(dir, "data-settings.yaml")
	shipped := filepath.Join(dir, "config-settings.yaml")
	if got := ResolveSettingsPath("/explicit.yaml", dataLayer, shipped); got != "/explicit.yaml" {
		t.Fatalf("explicit override = %q, want /explicit.yaml", got)
	}
	if got := ResolveSettingsPath("", dataLayer, shipped); got != shipped {
		t.Fatalf("absent data layer = %q, want the shipped base %q (G6.1)", got, shipped)
	}
	if err := os.WriteFile(dataLayer, []byte("budget: {}\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if got := ResolveSettingsPath("", dataLayer, shipped); got != dataLayer {
		t.Fatalf("present data layer = %q, want %q", got, dataLayer)
	}
}

func TestSaveSettings_IdenticalFloatValueReportsNoChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read seed: %v", err)
	}
	// A hand-written YAML often holds an INTEGER literal for a float field.
	// yaml.v3 decodes it as int; encoding/json delivers float64. Same value.
	patched := strings.Replace(string(raw), "daily_limit_usd: 10.0", "daily_limit_usd: 10", 1)
	if patched == string(raw) {
		t.Fatal("seed lacks the expected literal - instrument would not reach the site")
	}
	if err := os.WriteFile(path, []byte(patched), 0o644); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	changed, err := SaveSettings(context.Background(), path, path, dir,
		map[string]any{"budget.daily_limit_usd": float64(10)})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if len(changed) != 0 {
		t.Fatalf("changed = %v, want [] - YAML int 10 and JSON float64(10) are the same value", changed)
	}
}

func TestSaveSettings_WritesIntegralFieldAsInt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	if _, err := SaveSettings(context.Background(), path, path, dir,
		map[string]any{"budget.max_requests_per_minute": float64(30)}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("re-read: %v", err)
	}
	line := ""
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.Contains(l, "max_requests_per_minute") {
			line = strings.TrimSpace(l)
		}
	}
	t.Logf("EMITTED LINE = %q", line)
	if line != "max_requests_per_minute: 30" {
		t.Fatalf("emitted %q, want an int scalar - a float scalar changes the YAML type of an int field", line)
	}
}

func TestSaveSettings_RejectsNonWholeIntegral(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	writeValidSettings(t, path)
	_, err := SaveSettings(context.Background(), path, path, dir,
		map[string]any{"budget.max_requests_per_minute": 2.5})
	if !errors.Is(err, ErrSettingsValidation) {
		t.Fatalf("err = %v, want ErrSettingsValidation", err)
	}
	if !strings.Contains(err.Error(), "whole number") {
		t.Fatalf("err = %v, want the whole-number rejection", err)
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("re-read: %v", readErr)
	}
	if strings.Contains(string(raw), "2.5") {
		t.Fatal("a rejected value reached the disk")
	}
}

func TestSaveSettings_IOErrorIsNotCallerFault(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src-is-a-directory")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dst := filepath.Join(dir, "settings.yaml")
	_, err := SaveSettings(context.Background(), src, dst, dir,
		map[string]any{"logging.level": "warn"})
	if err == nil {
		t.Fatal("expected an I/O error reading a directory")
	}
	if errors.Is(err, ErrSettingsValidation) {
		t.Fatal("I/O error typed as a caller fault would map to 400, not 500")
	}
	if errors.Is(err, ErrSettingsOutsideDataRoot) {
		t.Fatal("I/O error typed as outside-root would map to 409, not 500")
	}
}
