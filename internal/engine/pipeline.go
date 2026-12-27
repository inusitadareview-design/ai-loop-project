// Package engine implements the pipeline orchestrator (Maestro) that
// reads pipeline YAML definitions and executes stages sequentially.
// This is Sprint 4's core deliverable per ARCHITECTURE.md 4.6.
//
// pipeline.go handles YAML parsing and validation. loop.go handles
// execution. State persistence and router integration come in later
// increments (Sprint 5+).
package engine

import (
	"context"
	"fmt"
	"os"

	"github.com/rs/zerolog/log"
	"gopkg.in/yaml.v3"
)

// Pipeline represents a named workflow loaded from YAML.
// It is immutable after loading — treat as read-only.
type Pipeline struct {
	Name        string   `yaml:"name" json:"name"`
	Description string   `yaml:"description" json:"description"`
	Schedule    Schedule `yaml:"schedule" json:"schedule"`
	Model       Model    `yaml:"model" json:"model"`
	Stages      []Stage  `yaml:"stages" json:"stages"`
	Limits      Limits   `yaml:"limits" json:"limits"`
	Cache       Cache    `yaml:"cache" json:"cache"`
	Memory      Memory   `yaml:"memory" json:"memory"`
	// v1.138.1: the same valve settings.yaml has. omitempty keeps the API response
	// byte-identical when absent (G6.1); both tag sets per RULES -> Serialization.
	LimitsOverride map[string]int64 `yaml:"limits_override,omitempty" json:"limits_override,omitempty"`
	Healing        *Healing         `yaml:"healing,omitempty" json:"healing,omitempty"`
}

// Schedule defines when the pipeline should be triggered by the scheduler.
type Schedule struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Cron    string `yaml:"cron" json:"cron"`
}

// Model specifies the AI model configuration for generation stages.
type Model struct {
	Preferred   string   `yaml:"preferred" json:"preferred"`
	Fallbacks   []string `yaml:"fallbacks" json:"fallbacks"`
	MaxTokens   int      `yaml:"max_tokens" json:"max_tokens"`
	Temperature float64  `yaml:"temperature" json:"temperature"`
}

// Stage represents a single step in the pipeline (plan, execute, review, publish).
type Stage struct {
	ID          string                 `yaml:"id" json:"id"`
	Action      string                 `yaml:"action" json:"action"`
	DependsOn   []string               `yaml:"depends_on" json:"depends_on"`
	PromptFile  string                 `yaml:"prompt_file" json:"prompt_file"`
	InputKeys   []string               `yaml:"input_keys" json:"input_keys"`
	OutputKey   string                 `yaml:"output_key" json:"output_key"`
	Criteria    []string               `yaml:"criteria" json:"criteria"`
	EndpointEnv string                 `yaml:"endpoint_env" json:"endpoint_env"`
	Config      map[string]interface{} `yaml:"config" json:"config"`
}

// Limits enforces guardrails G1 (budget), G3.2 (require_review), G4.1 (dead-loop).
type Limits struct {
	RequireReview      bool    `yaml:"require_review" json:"require_review"`
	ReviewGate         string  `yaml:"review_gate" json:"review_gate,omitempty"`
	MaxCostPerRunUSD   float64 `yaml:"max_cost_per_run_usd" json:"max_cost_per_run_usd"`
	MaxRetriesPerStage int     `yaml:"max_retries_per_stage" json:"max_retries_per_stage"`
	DeadLoopFailures   int     `yaml:"dead_loop_failures" json:"dead_loop_failures"`
}

// Cache configures response caching (D3 decision tree).
// Sprint 18a: MaxEntries and MaxBytes enforce bounded growth (G3.4).
// Zero values disable the corresponding limit (both zero = no eviction).
type Cache struct {
	Enabled    bool   `yaml:"enabled" json:"enabled"`
	TTLMinutes int    `yaml:"ttl_minutes" json:"ttl_minutes"`
	Dir        string `yaml:"dir" json:"dir"`
	MaxEntries int    `yaml:"max_entries" json:"max_entries"` // 0 = unlimited (default: 200 via engine)
	MaxBytes   int64  `yaml:"max_bytes" json:"max_bytes"`     // 0 = unlimited (default: 50MB via engine)
}

// Memory configures persistent memory (I5, G3.1).
type Memory struct {
	Enabled           bool `yaml:"enabled" json:"enabled"`
	StoreOutputs      bool `yaml:"store_outputs" json:"store_outputs"`
	CompressAfterRuns int  `yaml:"compress_after_runs" json:"compress_after_runs"`
}

// Healing configures self-healing behaviour (Sprint 20b).
// Default-off per G6.1; absent = current behaviour (no healing).
type Healing struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

// LoadPipeline reads and validates a pipeline YAML file.
// Returns an error if the file is missing, malformed, or structurally invalid.
func LoadPipeline(ctx context.Context, path string) (*Pipeline, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}

	// #nosec G304 -- callers pass Join(PipelinesDir, name+".yaml") where name is gated by pipelineNameRegex or entry.Name(); PipelinesDir is boot-resolved
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("engine: read pipeline %q: %w", path, err)
	}

	var p Pipeline
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("engine: parse pipeline %q: %w", path, err)
	}

	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("engine: validate pipeline %q: %w", path, err)
	}

	return &p, nil
}

// Validate checks pipeline structural integrity:
// - Name is required
// - At least one stage
// - No duplicate stage IDs
// - All depends_on references point to existing stages
func (p *Pipeline) Validate() error {
	if p.Name == "" {
		return fmt.Errorf("pipeline name is required")
	}
	if len(p.Stages) == 0 {
		return fmt.Errorf("pipeline %q has no stages", p.Name)
	}

	stageIDs := make(map[string]bool, len(p.Stages))
	for _, s := range p.Stages {
		if s.ID == "" {
			return fmt.Errorf("pipeline %q: stage ID is required", p.Name)
		}
		if stageIDs[s.ID] {
			return fmt.Errorf("pipeline %q: duplicate stage ID %q", p.Name, s.ID)
		}
		stageIDs[s.ID] = true
	}

	// Validate depends_on references exist.
	for _, s := range p.Stages {
		for _, dep := range s.DependsOn {
			if !stageIDs[dep] {
				return fmt.Errorf("pipeline %q: stage %q depends on unknown stage %q",
					p.Name, s.ID, dep)
			}
		}
	}

	numeric := map[string]int64{
		"model.max_tokens":             int64(p.Model.MaxTokens),
		"limits.max_retries_per_stage": int64(p.Limits.MaxRetriesPerStage),
		"limits.dead_loop_failures":    int64(p.Limits.DeadLoopFailures),
		"cache.ttl_minutes":            int64(p.Cache.TTLMinutes),
		"cache.max_entries":            int64(p.Cache.MaxEntries),
		"cache.max_bytes":              p.Cache.MaxBytes,
		"memory.compress_after_runs":   int64(p.Memory.CompressAfterRuns),
	}
	warnings, notices, err := validatePipelineBounds(p.Name, pipelineNumericBounds, numeric, p.LimitsOverride)
	if err != nil {
		return err
	}
	// The engine already logs through the package-global zerolog logger (loop.go, git_publish.go),
	// so ONE emission here covers all six LoadPipeline callers with no signature change.
	for _, w := range warnings {
		log.Warn().Str("pipeline", p.Name).Str("detail", w).Msg("limits_override accepted a value outside the recommended bound")
	}
	for _, n := range notices {
		log.Info().Str("pipeline", p.Name).Str("detail", n).Msg("limits_override has no effect")
	}

	return nil
}

// v1.138.0: bounds for every INTEGER numeric field. Floors are 0 because this loader
// applies NO defaults - yaml.Unmarshal leaves zero for an absent field, so a floor of 1
// would refuse every YAML that omits it (G6.1). int64 covers Cache.MaxBytes losslessly.
type pipelineBound struct{ min, max int64 }

var pipelineNumericBounds = map[string]pipelineBound{
	"model.max_tokens":             {0, 131072},
	"limits.max_retries_per_stage": {0, 10},
	"limits.dead_loop_failures":    {0, 10},
	"cache.ttl_minutes":            {0, 10080},
	"cache.max_entries":            {0, 100000},
	"cache.max_bytes":              {0, 10737418240},
	"memory.compress_after_runs":   {0, 10000},
}

// validatePipelineBounds fails LOUDLY on a bound with no matching value (G5.1).
// Extracted so a test can drive the orphan guard directly.
func validatePipelineBounds(name string, bounds map[string]pipelineBound, values map[string]int64, overrides map[string]int64) ([]string, []string, error) {
	var notices []string
	for field, declared := range overrides {
		b, ok := bounds[field]
		if !ok {
			return nil, nil, fmt.Errorf("pipeline %q: limits_override names unknown field %q", name, field)
		}
		if v, has := values[field]; has && v >= b.min && v <= b.max {
			notices = append(notices, fmt.Sprintf("%s: limits_override declares %d but the value %d is already within the recommended %d-%d; no effect", field, declared, v, b.min, b.max))
		}
	}
	var warnings []string
	for field, b := range bounds {
		v, ok := values[field]
		if !ok {
			return nil, nil, fmt.Errorf("pipeline %q: bound declared for unknown field %q", name, field)
		}
		if v < b.min || v > b.max {
			if declared, ok := overrides[field]; ok {
				if declared != v {
					return nil, nil, fmt.Errorf("pipeline %q: limits_override for %s declares %d but the value is %d; they must match", name, field, declared, v)
				}
				warnings = append(warnings, fmt.Sprintf("%s = %d is outside the recommended %d-%d; accepted via limits_override", field, v, b.min, b.max))
				continue
			}
			return nil, nil, fmt.Errorf("pipeline %q: invalid value for %s: got %d (allowed %d-%d)", name, field, v, b.min, b.max)
		}
	}
	return warnings, notices, nil
}

// StageByID returns the stage with the given ID, or nil if not found.
func (p *Pipeline) StageByID(id string) *Stage {
	for i := range p.Stages {
		if p.Stages[i].ID == id {
			return &p.Stages[i]
		}
	}
	return nil
}
