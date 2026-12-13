package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var validEnvironments = map[string]bool{"development": true, "staging": true, "production": true}

// Only fallback is implemented: cheapest/fastest were accepted but never branched.
var validStrategies = map[string]bool{"fallback": true}
var validLogLevels = map[string]bool{"trace": true, "debug": true, "info": true, "warn": true, "error": true}

// numericBounds caps every numeric settings field. A non-empty law marks a bound fixed
// by a law (not overridable); the rest are sanity ceilings (owner decision 2026-12-07).
// max_concurrent_pipelines is pinned to 1 until the backoff() *rand.Rand race is fixed.
type numericBound struct {
	min, max int
	law      string
}

var numericBounds = map[string]numericBound{
	"providers.timeout_seconds":          {1, 180, ""},
	"routing.timeout_seconds":            {1, 180, ""},
	"routing.max_requests_retries":       {0, 5, "G1.2"},
	"budget.max_requests_per_minute":     {1, 1000, ""},
	"budget.backoff_base_seconds":        {1, 60, ""},
	"logging.max_size_mb":                {1, 1024, ""},
	"logging.max_backups":                {0, 5, "G3.3"},
	"scheduler.max_concurrent_pipelines": {1, 1, ""},
	"scheduler.lock_stale_seconds":       {60, 86400, ""},
	"pipeline.max_iterations":            {1, 500, ""},
	"pipeline.dead_loop_failures":        {1, 10, ""},
	"server.port":                        {1024, 65535, ""},
}

// Config is the immutable runtime configuration of the AI Loop Project.
type Config struct {
	App       App
	Providers Providers
	Routing   Routing
	Budget    Budget
	Logging   Logging
	Paths     Paths
	Scheduler Scheduler
	Pipeline  Pipeline
	Server    Server
	Webhooks  Webhooks // NEW: webhook HMAC signing config (Sprint 11 increment 11c)
	// Sprint 18c: failure/pause alerts via configurable channels.
	Alerts  Alerts `yaml:"alerts"`
	secrets map[string]string
	// v1.137.1: values accepted above a SOFT bound via limits_override.
	limitWarnings []string
	// v1.137.3: overrides that had no effect because the value was already in range.
	limitNotices []string
}

type Alerts struct {
	// Enabled controls whether alerts are sent at all.
	// Default: false (alerts disabled).
	Enabled bool `yaml:"enabled"`

	// Channels is the list of alert channels to use.
	// Supported: "ntfy", "telegram", "email" (extensible).
	// Default: empty (no alerts even if Enabled=true).
	Channels []AlertChannel `yaml:"channels"`

	// MinSeverity is the minimum event severity to alert on.
	// Values: "warning", "error", "critical"
	// Default: "error"
	MinSeverity string `yaml:"min_severity"`
}

type AlertChannel struct {
	// Type is the channel type: "ntfy", "telegram", "email"
	Type string `yaml:"type"`

	// Config is the channel-specific configuration.
	// For ntfy: {url, topic, priority}
	// For telegram: {bot_token, chat_id}
	// For email: {smtp_host, smtp_port, from, to, username, password_env}
	Config map[string]interface{} `yaml:"config"`
}

// Webhooks configures webhook authentication for http_post stages.
type Webhooks struct {
	// SecretEnvVar is the name of the environment variable containing
	// the shared secret for HMAC-SHA256 signature. If empty, no signature
	// is added (backwards compatible with unprotected webhooks).
	SecretEnvVar string `yaml:"secret_env_var,omitempty"`
}

type App struct {
	Name        string
	Version     string
	Environment string
}

type Provider struct {
	Name         string
	BaseURL      string
	FreeTier     bool
	RateLimitRPM int
}

type Providers struct {
	Default        string
	TimeoutSeconds int
	MaxRetries     int
	list           []Provider
}

// List returns a defensive copy of the configured providers.
func (p Providers) List() []Provider {
	out := make([]Provider, len(p.list))
	copy(out, p.list)
	return out
}

type Routing struct {
	Strategy           string
	fallbackChain      []string
	TimeoutSeconds     int
	MaxRequestsRetries int
}

// FallbackChain returns a defensive copy of the provider fallback chain.
func (r Routing) FallbackChain() []string {
	out := make([]string, len(r.fallbackChain))
	copy(out, r.fallbackChain)
	return out
}

type Budget struct {
	DailyLimitUSD         float64
	MaxRequestsPerMinute  int
	CostPer1kInputTokens  float64
	CostPer1kOutputTokens float64
	BackoffBaseSeconds    int
}

type Logging struct {
	Level      string
	File       string
	MaxSizeMB  int
	MaxBackups int
	JSON       bool
}

type Paths struct {
	MemoryDir    string
	OutputsDir   string
	LogsDir      string
	CacheDir     string
	PipelinesDir string
	SecretsFile  string
	SettingsPath string // path to settings.yaml, set at boot for PUT /settings
}

type Scheduler struct {
	Enabled                bool
	Timezone               string
	MaxConcurrentPipelines int
	LockStaleSeconds       int
}

type Pipeline struct {
	RequireReview    bool
	MaxIterations    int
	DeadLoopFailures int
}

type Server struct {
	Host string
	Port int
}

// --- YAML Decoding Structs ---

type fileConfig struct {
	App       fileApp       `yaml:"app"`
	Providers fileProviders `yaml:"providers"`
	Routing   fileRouting   `yaml:"routing"`
	Budget    fileBudget    `yaml:"budget"`
	Logging   fileLogging   `yaml:"logging"`
	Paths     filePaths     `yaml:"paths"`
	Scheduler fileScheduler `yaml:"scheduler"`
	Pipeline  filePipeline  `yaml:"pipeline"`
	Server    fileServer    `yaml:"server"`
	Webhooks  fileWebhooks  `yaml:"webhooks"`
	Alerts    fileAlerts    `yaml:"alerts"`
	// v1.137.1: deliberate per-field exceptions to the SOFT numeric bounds only.
	LimitsOverride map[string]int `yaml:"limits_override"`
}

type fileApp struct {
	Name        *string `yaml:"name"`
	Version     *string `yaml:"version"`
	Environment *string `yaml:"environment"`
}

type fileProvider struct {
	Name         *string `yaml:"name"`
	BaseURL      *string `yaml:"base_url"`
	FreeTier     *bool   `yaml:"free_tier"`
	RateLimitRPM *int    `yaml:"rate_limit_rpm"`
}

type fileProviders struct {
	Default        *string        `yaml:"default"`
	TimeoutSeconds *int           `yaml:"timeout_seconds"`
	MaxRetries     *int           `yaml:"max_retries"`
	List           []fileProvider `yaml:"list"`
}

type fileRouting struct {
	Strategy           *string  `yaml:"strategy"`
	FallbackChain      []string `yaml:"fallback_chain"`
	TimeoutSeconds     *int     `yaml:"timeout_seconds"`
	MaxRequestsRetries *int     `yaml:"max_requests_retries"`
}

type fileBudget struct {
	DailyLimitUSD         *float64 `yaml:"daily_limit_usd"`
	MaxRequestsPerMinute  *int     `yaml:"max_requests_per_minute"`
	CostPer1kInputTokens  *float64 `yaml:"cost_per_1k_input_tokens"`
	CostPer1kOutputTokens *float64 `yaml:"cost_per_1k_output_tokens"`
	BackoffBaseSeconds    *int     `yaml:"backoff_base_seconds"`
}

type fileLogging struct {
	Level      *string `yaml:"level"`
	File       *string `yaml:"file"`
	MaxSizeMB  *int    `yaml:"max_size_mb"`
	MaxBackups *int    `yaml:"max_backups"`
	JSON       *bool   `yaml:"json"`
}

type filePaths struct {
	MemoryDir    *string `yaml:"memory_dir"`
	OutputsDir   *string `yaml:"outputs_dir"`
	LogsDir      *string `yaml:"logs_dir"`
	CacheDir     *string `yaml:"cache_dir"`
	PipelinesDir *string `yaml:"pipelines_dir"`
	SecretsFile  *string `yaml:"secrets_file"`
}

type fileScheduler struct {
	Enabled                *bool   `yaml:"enabled"`
	Timezone               *string `yaml:"timezone"`
	MaxConcurrentPipelines *int    `yaml:"max_concurrent_pipelines"`
	LockStaleSeconds       *int    `yaml:"lock_stale_seconds"`
}

type filePipeline struct {
	RequireReview    *bool `yaml:"require_review"`
	MaxIterations    *int  `yaml:"max_iterations"`
	DeadLoopFailures *int  `yaml:"dead_loop_failures"`
}

type fileServer struct {
	Host *string `yaml:"host"`
	Port *int    `yaml:"port"`
}

type fileWebhooks struct {
	SecretEnvVar *string `yaml:"secret_env_var"`
}

type fileAlerts struct {
	Enabled     *bool              `yaml:"enabled"`
	MinSeverity *string            `yaml:"min_severity"`
	Channels    []fileAlertChannel `yaml:"channels"`
}

type fileAlertChannel struct {
	Type   *string                `yaml:"type"`
	Config map[string]interface{} `yaml:"config"`
}

// --- Defaults ---

const (
	defaultAppEnv         = "development"
	defaultProvTimeout    = 30
	defaultProvMaxRetries = 3
	defaultRoutStrategy   = "fallback"
	defaultRoutTimeout    = 30
	defaultRoutMaxRetries = 5
	defaultBudgetLimit    = 0.0
	defaultBudgetRPM      = 20
	defaultBudgetBackoff  = 2
	defaultLogLevel       = "info"
	defaultLogFile        = "data/logs/ai_loop.log"
	defaultLogMaxSize     = 10
	defaultLogMaxBackups  = 5
	defaultLogJSON        = true
	defaultPathMemory     = "data/memory"
	defaultPathOutputs    = "data/outputs"
	defaultPathLogs       = "data/logs"
	defaultPathCache      = "data/cache"
	defaultPathPipelines  = "config/pipelines"
	defaultPathSecrets    = "data/secrets.yaml"
	defaultSchedTimezone  = "UTC"
	defaultSchedMaxConc   = 1
	defaultSchedStale     = 3600
	defaultPipMaxIter     = 50
	defaultPipDeadLoop    = 3
	defaultServerHost     = "127.0.0.1"
	defaultServerPort     = 8080
)

// Load reads the YAML settings file, applies defaults, validates, and ensures directories exist.
func Load(ctx context.Context, path string) (*Config, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("config: load canceled: %w", err)
	}

	// #nosec G304 -- path is cfg.Paths.SettingsPath, boot-resolved via AILOOP_SETTINGS env or default, never request-supplied
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read settings file %q: %w", path, err)
	}

	var fc fileConfig
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true) // Strict decoding: rejects typos/unknown fields
	if err := dec.Decode(&fc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("config: parse settings file %q: settings file is empty", path)
		}
		return nil, fmt.Errorf("config: parse settings file %q: %w", path, err)
	}

	cfg, err := buildConfig(fc)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	cfg.Paths.SettingsPath = path

	if err := createDataDirs(cfg.Paths); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}

	secrets, err := loadSecrets(ctx, cfg.Paths.SecretsFile)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	cfg.secrets = secrets

	return cfg, nil
}

func buildConfig(fc fileConfig) (*Config, error) {
	app := App{
		Name:        strVal(fc.App.Name, "ai-loop-project"),
		Version:     strVal(fc.App.Version, "0.1.0"),
		Environment: strVal(fc.App.Environment, defaultAppEnv),
	}
	if !validEnvironments[app.Environment] {
		return nil, fmt.Errorf("invalid value for app.environment: must be one of development, staging, production, got %q", app.Environment)
	}

	prov := Providers{
		Default:        strVal(fc.Providers.Default, "omniroute"),
		TimeoutSeconds: intVal(fc.Providers.TimeoutSeconds, defaultProvTimeout),
		MaxRetries:     intVal(fc.Providers.MaxRetries, defaultProvMaxRetries),
	}
	for _, fp := range fc.Providers.List {
		prov.list = append(prov.list, Provider{
			Name:         strVal(fp.Name, ""),
			BaseURL:      strVal(fp.BaseURL, ""),
			FreeTier:     boolVal(fp.FreeTier, true),
			RateLimitRPM: intVal(fp.RateLimitRPM, 20),
		})
	}

	rout := Routing{
		Strategy:           strVal(fc.Routing.Strategy, defaultRoutStrategy),
		TimeoutSeconds:     intVal(fc.Routing.TimeoutSeconds, defaultRoutTimeout),
		MaxRequestsRetries: intVal(fc.Routing.MaxRequestsRetries, defaultRoutMaxRetries),
	}
	if !validStrategies[rout.Strategy] {
		return nil, fmt.Errorf("invalid value for routing.strategy: got %q (only fallback is implemented)", rout.Strategy)
	}
	for _, p := range fc.Routing.FallbackChain {
		if p != "" {
			rout.fallbackChain = append(rout.fallbackChain, p)
		}
	}
	if len(rout.fallbackChain) == 0 {
		return nil, errors.New("invalid value for routing.fallback_chain: must contain at least one provider")
	}

	bud := Budget{
		DailyLimitUSD:         floatVal(fc.Budget.DailyLimitUSD, defaultBudgetLimit),
		MaxRequestsPerMinute:  intVal(fc.Budget.MaxRequestsPerMinute, defaultBudgetRPM),
		CostPer1kInputTokens:  floatVal(fc.Budget.CostPer1kInputTokens, 0.0),
		CostPer1kOutputTokens: floatVal(fc.Budget.CostPer1kOutputTokens, 0.0),
		BackoffBaseSeconds:    intVal(fc.Budget.BackoffBaseSeconds, defaultBudgetBackoff),
	}
	if bud.DailyLimitUSD < 0 {
		return nil, errors.New("invalid value for budget.daily_limit_usd: must be >= 0")
	}

	log := Logging{
		Level:      strings.ToLower(strVal(fc.Logging.Level, defaultLogLevel)),
		File:       strVal(fc.Logging.File, defaultLogFile),
		MaxSizeMB:  intVal(fc.Logging.MaxSizeMB, defaultLogMaxSize),
		MaxBackups: intVal(fc.Logging.MaxBackups, defaultLogMaxBackups),
		JSON:       boolVal(fc.Logging.JSON, defaultLogJSON),
	}
	if !validLogLevels[log.Level] {
		return nil, fmt.Errorf("invalid value for logging.level: got %q", log.Level)
	}

	pat := Paths{
		MemoryDir:    strVal(fc.Paths.MemoryDir, defaultPathMemory),
		OutputsDir:   strVal(fc.Paths.OutputsDir, defaultPathOutputs),
		LogsDir:      strVal(fc.Paths.LogsDir, defaultPathLogs),
		CacheDir:     strVal(fc.Paths.CacheDir, defaultPathCache),
		PipelinesDir: strVal(fc.Paths.PipelinesDir, defaultPathPipelines),
		SecretsFile:  strVal(fc.Paths.SecretsFile, defaultPathSecrets),
	}

	sch := Scheduler{
		Enabled:                boolVal(fc.Scheduler.Enabled, false),
		Timezone:               strVal(fc.Scheduler.Timezone, defaultSchedTimezone),
		MaxConcurrentPipelines: intVal(fc.Scheduler.MaxConcurrentPipelines, defaultSchedMaxConc),
		LockStaleSeconds:       intVal(fc.Scheduler.LockStaleSeconds, defaultSchedStale),
	}

	pip := Pipeline{
		RequireReview:    boolVal(fc.Pipeline.RequireReview, true),
		MaxIterations:    intVal(fc.Pipeline.MaxIterations, defaultPipMaxIter),
		DeadLoopFailures: intVal(fc.Pipeline.DeadLoopFailures, defaultPipDeadLoop),
	}

	srv := Server{
		Host: strVal(fc.Server.Host, defaultServerHost),
		Port: intVal(fc.Server.Port, defaultServerPort),
	}

	// NEW: process webhooks config (Sprint 11 increment 11c).
	wh := Webhooks{
		SecretEnvVar: strVal(fc.Webhooks.SecretEnvVar, ""),
	}

	alerts := Alerts{
		Enabled:     boolVal(fc.Alerts.Enabled, false),
		MinSeverity: strVal(fc.Alerts.MinSeverity, "error"),
	}
	for _, fc := range fc.Alerts.Channels {
		alerts.Channels = append(alerts.Channels, AlertChannel{
			Type:   strVal(fc.Type, ""),
			Config: fc.Config,
		})
	}

	// One table-driven pass. A bound declared for a field absent from the value map
	// fails LOUDLY instead of silently skipping validation (G5.1).
	numeric := map[string]int{
		"providers.timeout_seconds":          prov.TimeoutSeconds,
		"routing.timeout_seconds":            rout.TimeoutSeconds,
		"routing.max_requests_retries":       rout.MaxRequestsRetries,
		"budget.max_requests_per_minute":     bud.MaxRequestsPerMinute,
		"budget.backoff_base_seconds":        bud.BackoffBaseSeconds,
		"logging.max_size_mb":                log.MaxSizeMB,
		"logging.max_backups":                log.MaxBackups,
		"scheduler.max_concurrent_pipelines": sch.MaxConcurrentPipelines,
		"scheduler.lock_stale_seconds":       sch.LockStaleSeconds,
		"pipeline.max_iterations":            pip.MaxIterations,
		"pipeline.dead_loop_failures":        pip.DeadLoopFailures,
		"server.port":                        srv.Port,
	}
	warnings, notices, err := validateNumericBounds(numericBounds, numeric, fc.LimitsOverride)
	if err != nil {
		return nil, err
	}

	return &Config{
		App: app, Providers: prov, Routing: rout, Budget: bud,
		Logging: log, Paths: pat, Scheduler: sch, Pipeline: pip, Server: srv,
		Webhooks:      wh,
		Alerts:        alerts,
		limitWarnings: warnings,
		limitNotices:  notices,
	}, nil
}

// validateNumericBounds is the single table-driven pass. A bound declared for a
// field absent from values fails LOUDLY instead of silently skipping (G5.1).
// Extracted so a test can drive the mismatch directly.
func validateNumericBounds(bounds map[string]numericBound, values map[string]int, overrides map[string]int) ([]string, []string, error) {
	var notices []string
	for field, declared := range overrides {
		b, ok := bounds[field]
		if !ok {
			return nil, nil, fmt.Errorf("limits_override names unknown field %q", field)
		}
		// v1.137.3: an override whose value is already inside the range does nothing.
		// Say so, or a stale authorisation stays invisible at boot (G5.1).
		if v, has := values[field]; has && v >= b.min && v <= b.max {
			notices = append(notices, fmt.Sprintf("%s: limits_override declares %d but the value %d is already within the recommended %d-%d; no effect", field, declared, v, b.min, b.max))
		}
	}
	var warnings []string
	for field, b := range bounds {
		v, ok := values[field]
		if !ok {
			return nil, nil, fmt.Errorf("bound declared for unknown field %q", field)
		}
		if v < b.min || v > b.max {
			if b.law != "" {
				return nil, nil, fmt.Errorf("invalid value for %s: got %d (allowed %d-%d, fixed by %s)", field, v, b.min, b.max, b.law)
			}
			if declared, ok := overrides[field]; ok {
				if declared != v {
					return nil, nil, fmt.Errorf("limits_override for %s declares %d but the value is %d; they must match", field, declared, v)
				}
				warnings = append(warnings, fmt.Sprintf("%s = %d is outside the recommended %d-%d; accepted via limits_override", field, v, b.min, b.max))
				continue
			}
			return nil, nil, fmt.Errorf("invalid value for %s: got %d (allowed %d-%d)", field, v, b.min, b.max)
		}
	}
	return warnings, notices, nil
}

func strVal(p *string, def string) string {
	if p == nil {
		return def
	}
	return strings.TrimSpace(*p)
}
func intVal(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}
func floatVal(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}
func boolVal(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func createDataDirs(p Paths) error {
	dirs := []string{p.MemoryDir, p.OutputsDir, p.LogsDir, p.CacheDir}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create directory %q: %w", dir, err)
		}
		// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
		// #nosec G302 -- a directory needs the traverse bit; 0600 makes it unusable. Not a secret file.
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("chmod directory %q: %w", dir, err)
		}
	}
	// The data root itself, when configured and present. Never a shared sticky dir,
	// and never "." — an empty SecretsFile resolves Dir to the CWD (G2.2).
	if p.SecretsFile != "" {
		root := filepath.Dir(p.SecretsFile)
		if info, err := os.Stat(root); err == nil && info.Mode()&os.ModeSticky == 0 {
			// #nosec G302 -- a directory needs the traverse bit; 0600 makes it unusable. Not a secret file.
			if err := os.Chmod(root, 0o700); err != nil {
				return fmt.Errorf("chmod data root %q: %w", root, err)
			}
		}
	}
	return nil
}

// loadSecrets reads the secrets file when present and enforces G2.5: no
// group/other permission bits (target 0600). Absent file = no secrets
// (greenfield, G6.1 — env-only behaviour preserved). Parse errors withhold
// the YAML detail so a secret value is never echoed into logs (G2.1/G2.6).
func loadSecrets(ctx context.Context, path string) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("load secrets canceled: %w", err)
	}
	if path == "" {
		return map[string]string{}, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("stat secrets file %q: %w", path, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("secrets file %q has permission %04o: refusing to load a secrets file readable beyond its owner (G2.5 requires 0600)", path, info.Mode().Perm())
	}
	// #nosec G304 -- path is cfg.SecretsFile, boot-resolved via config; permissions 0600 gate at :609 enforces G2.5 before this ReadFile
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read secrets file %q: %w", path, err)
	}
	// yaml.v3 coerces plain scalars (12345, true, null) into a string target,
	// so decoding straight into map[string]string would accept them silently.
	// Decode generically and require an actual string per key (G5.1).
	var decoded map[string]interface{}
	if err := yaml.NewDecoder(bytes.NewReader(raw)).Decode(&decoded); err != nil {
		if errors.Is(err, io.EOF) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("parse secrets file %q: invalid YAML (detail withheld, G2.1)", path)
	}
	out := make(map[string]string, len(decoded))
	for k, v := range decoded {
		s, ok := v.(string)
		if !ok {
			// Name the KEY only; the value is a secret (G2.1/G2.6).
			return nil, fmt.Errorf("secrets file %q: key %q must have a string value — quote numeric/boolean values or remove the entry", path, k)
		}
		out[k] = s
	}
	return out, nil
}

// Secrets returns a defensive copy of the loaded secrets. Never expose via
// the API — secrets are write-only from the UI (G2.1/G2.8).
func (c *Config) Secrets() map[string]string {
	out := make(map[string]string, len(c.secrets))
	for k, v := range c.secrets {
		out[k] = v
	}
	return out
}

// LimitWarnings reports values accepted above a SOFT bound via limits_override.
// Defensive copy, mirroring Routing.FallbackChain().
func (c *Config) LimitWarnings() []string {
	out := make([]string, len(c.limitWarnings))
	copy(out, c.limitWarnings)
	return out
}

// LimitNotices reports overrides that had no effect. Defensive copy.
func (c *Config) LimitNotices() []string {
	out := make([]string, len(c.limitNotices))
	copy(out, c.limitNotices)
	return out
}

// SecretOrEnv resolves a secret by its env-var NAME: the process environment
// wins, the secrets file fills the gaps. Env-first keeps today's behaviour
// byte-identical (G6.1) and preserves a deliberate shell override.
// Returns "" when neither source has it. Never logs the value (G2.1).
func (c *Config) SecretOrEnv(name string) string {
	if name == "" {
		return ""
	}
	if v := os.Getenv(name); v != "" {
		return v
	}
	if c == nil {
		return ""
	}
	return c.secrets[name]
}

// secretNameRe accepts env-var style names only. Names are metadata; values
// are secrets and never leave this package through the API (G2.1/G2.8).
var secretNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// SecretNames returns the sorted NAMES present in the secrets file, never
// values. Reads through the same 0600 + string-only gate as startup.
func SecretNames(ctx context.Context, path string) ([]string, error) {
	m, err := loadSecrets(ctx, path)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names, nil
}

// SaveSecrets merges updates into the secrets file and writes it atomically
// at 0600 (G2.5). Returns the sorted names after the merge — never values.
// Each value is marshalled on its own so numeric-looking strings stay quoted
// and survive the loader's string-only gate.
func SaveSecrets(ctx context.Context, path string, updates map[string]string) ([]string, error) {
	if path == "" {
		return nil, errors.New("config: secrets path is empty")
	}
	if len(updates) == 0 {
		return nil, errors.New("config: no secrets provided")
	}
	for k, v := range updates {
		if !secretNameRe.MatchString(k) {
			return nil, fmt.Errorf("config: invalid secret name %q (want UPPER_SNAKE_CASE)", k)
		}
		if v == "" {
			return nil, fmt.Errorf("config: secret %q has an empty value", k)
		}
	}

	current, err := loadSecrets(ctx, path)
	if err != nil {
		return nil, err
	}
	for k, v := range updates {
		current[k] = v
	}
	names := make([]string, 0, len(current))
	for k := range current {
		names = append(names, k)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	for _, k := range names {
		line, err := yaml.Marshal(map[string]string{k: current[k]})
		if err != nil {
			return nil, fmt.Errorf("config: marshal secret %q: %w", k, err)
		}
		buf.Write(line)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("config: create secrets dir: %w", err)
	}
	// The creation mode does not apply to an existing path; force it (G2.5/G2.8).
	if info, err := os.Stat(filepath.Dir(path)); err != nil {
		return nil, fmt.Errorf("config: stat secrets dir: %w", err)
	} else if info.Mode()&os.ModeSticky == 0 {
		// #nosec G302 -- a directory needs the traverse bit; 0600 makes it unusable. Not a secret file.
		if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("config: chmod secrets dir: %w", err)
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return nil, fmt.Errorf("config: write secrets tmp: %w", err)
	}
	// WriteFile does not chmod an existing tmp; force the mode (G2.5).
	if err := os.Chmod(tmp, 0o600); err != nil {
		return nil, fmt.Errorf("config: chmod secrets tmp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		if rmErr := os.Remove(tmp); rmErr != nil && !os.IsNotExist(rmErr) {
			return nil, fmt.Errorf("config: rename secrets: %w (cleanup failed: %v)", err, rmErr)
		}
		return nil, fmt.Errorf("config: rename secrets: %w", err)
	}
	return names, nil
}
