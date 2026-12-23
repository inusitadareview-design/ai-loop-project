package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// writeTestPipeline creates a temporary YAML file for testing.
func writeTestPipeline(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test_pipeline.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write test pipeline: %v", err)
	}
	return path
}

const validPipelineYAML = `
name: test_pipeline
description: Test pipeline for unit tests

schedule:
  enabled: false
  cron: "0 8 * * *"

model:
  preferred: omniroute/test-model
  fallbacks:
    - openrouter/fallback-model
  max_tokens: 1024
  temperature: 0.5

stages:
  - id: plan
    action: generate
    prompt_file: templates/plan.md
    output_key: plan

  - id: execute
    action: generate
    depends_on: [plan]
    prompt_file: templates/execute.md
    input_keys: [plan]
    output_key: draft

  - id: review
    action: self_review
    depends_on: [execute]
    criteria:
      - no_prompt_leak
    output_key: reviewed

  - id: publish
    action: http_post
    depends_on: [review]
    endpoint_env: TEST_WEBHOOK
    input_keys: [reviewed]

limits:
  require_review: true
  max_cost_per_run_usd: 0.0
  max_retries_per_stage: 3
  dead_loop_failures: 3

cache:
  enabled: true
  ttl_minutes: 60
  dir: data/cache

memory:
  enabled: true
  store_outputs: true
  compress_after_runs: 5
`

// v1.138.0: every INTEGER numeric field of the pipeline YAML carries a bound.
// Floors are 0 because THIS loader applies no defaults (yaml.Unmarshal leaves zero
// for an absent field) - a floor of 1 would refuse every YAML that omits the field.
// Each case writes its OWN minimal YAML through the package helper.
func TestLoadPipeline_NumericBounds(t *testing.T) {
	cases := []struct {
		name    string
		section string
		line    string
		wantErr string
	}{
		{"model_max_tokens", "model", "max_tokens: 999999", "model.max_tokens: got 999999 (allowed 0-131072)"},
		{"limits_max_retries", "limits", "max_retries_per_stage: 999", "limits.max_retries_per_stage: got 999 (allowed 0-10)"},
		{"limits_dead_loop", "limits", "dead_loop_failures: 999", "limits.dead_loop_failures: got 999 (allowed 0-10)"},
		{"cache_ttl", "cache", "ttl_minutes: 999999", "cache.ttl_minutes: got 999999 (allowed 0-10080)"},
		{"cache_max_entries", "cache", "max_entries: 9999999", "cache.max_entries: got 9999999 (allowed 0-100000)"},
		{"cache_max_bytes", "cache", "max_bytes: 999999999999", "cache.max_bytes: got 999999999999 (allowed 0-10737418240)"},
		{"memory_compress", "memory", "compress_after_runs: 999999", "memory.compress_after_runs: got 999999 (allowed 0-10000)"},
		{"negative_ttl", "cache", "ttl_minutes: -5", "cache.ttl_minutes: got -5 (allowed 0-10080)"},
		{"boundary_max_bytes_accepted", "cache", "max_bytes: 10737418240", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			y := "name: bound_probe\nstages:\n  - id: s1\n    action: generate\n    output_key: out\n" +
				tc.section + ":\n  " + tc.line + "\n"
			_, err := LoadPipeline(context.Background(), writeTestPipeline(t, y))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("boundary value must be accepted: %v", err)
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

// v1.138.1: the pipeline YAML gets the SAME valve settings.yaml has. Every symbol
// referenced here pre-exists (LoadPipeline, writeTestPipeline, log.Logger), so this
// test compiles against pre-change production and yields a GENUINE RED.
// captureEngineLog swaps the package-global zerolog logger and RESTORES it: RULES
// records that mutating log.Logger without restoring leaked state across tests.
// No engine helper existed; observability.newLoggerForTest is unexported.
func captureEngineLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = prev })
	return &buf
}

func TestLoadPipeline_LimitsOverride(t *testing.T) {
	cases := []struct {
		name       string
		extra      string
		line       string
		wantErr    string
		wantWarn   string
		wantNotice string
	}{
		{
			name:     "exceeded_with_override_loads",
			extra:    "limits_override:\n  cache.ttl_minutes: 20160\n",
			line:     "ttl_minutes: 20160",
			wantWarn: "cache.ttl_minutes = 20160 is outside the recommended 0-10080; accepted via limits_override",
		},
		{
			name:    "no_override_same_value_refused",
			line:    "ttl_minutes: 20160",
			wantErr: "cache.ttl_minutes: got 20160 (allowed 0-10080)",
		},
		{
			name:    "override_value_diverges_refused",
			extra:   "limits_override:\n  cache.ttl_minutes: 9000\n",
			line:    "ttl_minutes: 20160",
			wantErr: "limits_override for cache.ttl_minutes declares 9000 but the value is 20160; they must match",
		},
		{
			name:    "override_names_unknown_field",
			extra:   "limits_override:\n  ghost.field: 5\n",
			line:    "ttl_minutes: 60",
			wantErr: `limits_override names unknown field "ghost.field"`,
		},
		{
			name:       "unused_override_reports_no_effect",
			extra:      "limits_override:\n  cache.ttl_minutes: 9000\n",
			line:       "ttl_minutes: 60",
			wantNotice: "cache.ttl_minutes: limits_override declares 9000 but the value 60 is already within the recommended 0-10080; no effect",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureEngineLog(t)
			y := "name: bound_probe\nstages:\n  - id: s1\n    action: generate\n    output_key: out\n" +
				"cache:\n  " + tc.line + "\n"
			if tc.extra != "" {
				y = tc.extra + y
			}
			_, err := LoadPipeline(context.Background(), writeTestPipeline(t, y))
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected rejection containing %q", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q missing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("override should let the bound pass: %v", err)
			}
			out := buf.String()
			if tc.wantWarn != "" {
				if !strings.Contains(out, tc.wantWarn) {
					t.Fatalf("emitted log missing warning %q; got %s", tc.wantWarn, out)
				}
				if strings.Contains(out, "has no effect") {
					t.Fatalf("an accepted exception must not also report no effect: %s", out)
				}
			}
			if tc.wantNotice != "" {
				if !strings.Contains(out, tc.wantNotice) {
					t.Fatalf("emitted log missing notice %q; got %s", tc.wantNotice, out)
				}
				if strings.Contains(out, "accepted a value outside") {
					t.Fatalf("a no-effect override must not report an accepted exception: %s", out)
				}
			}
		})
	}
}

// The orphan guard is production code, so it needs a test that can drive it directly.
func TestValidatePipelineBounds_UnknownField(t *testing.T) {
	bounds := map[string]pipelineBound{"ghost.field": {0, 5}}
	_, _, err := validatePipelineBounds("probe", bounds, map[string]int64{"other.field": 3}, nil)
	if err == nil {
		t.Fatal("expected a loud error for a bound with no matching value")
	}
	if !strings.Contains(err.Error(), `bound declared for unknown field "ghost.field"`) {
		t.Fatalf("error %q does not name the orphan bound", err)
	}
	if _, _, err := validatePipelineBounds("probe", map[string]pipelineBound{"a.b": {0, 5}},
		map[string]int64{"a.b": 5}, nil); err != nil {
		t.Fatalf("boundary value 5 must be accepted: %v", err)
	}
}

func TestLoadPipeline_Valid(t *testing.T) {
	path := writeTestPipeline(t, validPipelineYAML)

	p, err := LoadPipeline(context.Background(), path)
	if err != nil {
		t.Fatalf("LoadPipeline: %v", err)
	}

	// Verify basic fields
	if p.Name != "test_pipeline" {
		t.Errorf("Name = %q, want test_pipeline", p.Name)
	}
	if p.Description != "Test pipeline for unit tests" {
		t.Errorf("Description = %q", p.Description)
	}

	// Verify schedule
	if p.Schedule.Enabled != false {
		t.Errorf("Schedule.Enabled = %v, want false", p.Schedule.Enabled)
	}
	if p.Schedule.Cron != "0 8 * * *" {
		t.Errorf("Schedule.Cron = %q", p.Schedule.Cron)
	}

	// Verify model
	if p.Model.Preferred != "omniroute/test-model" {
		t.Errorf("Model.Preferred = %q", p.Model.Preferred)
	}
	if len(p.Model.Fallbacks) != 1 {
		t.Errorf("Model.Fallbacks len = %d, want 1", len(p.Model.Fallbacks))
	}
	if p.Model.MaxTokens != 1024 {
		t.Errorf("Model.MaxTokens = %d, want 1024", p.Model.MaxTokens)
	}

	// Verify stages
	if len(p.Stages) != 4 {
		t.Fatalf("Stages len = %d, want 4", len(p.Stages))
	}

	// Verify stage order and fields
	expectedIDs := []string{"plan", "execute", "review", "publish"}
	for i, expected := range expectedIDs {
		if p.Stages[i].ID != expected {
			t.Errorf("Stage[%d].ID = %q, want %q", i, p.Stages[i].ID, expected)
		}
	}

	// Verify depends_on
	executeStage := p.StageByID("execute")
	if executeStage == nil {
		t.Fatal("StageByID(execute) returned nil")
	}
	if len(executeStage.DependsOn) != 1 || executeStage.DependsOn[0] != "plan" {
		t.Errorf("execute.DependsOn = %v, want [plan]", executeStage.DependsOn)
	}

	// Verify limits
	if p.Limits.RequireReview != true {
		t.Errorf("Limits.RequireReview = %v, want true", p.Limits.RequireReview)
	}
	if p.Limits.DeadLoopFailures != 3 {
		t.Errorf("Limits.DeadLoopFailures = %d, want 3", p.Limits.DeadLoopFailures)
	}
}

func TestLoadPipeline_MissingFile(t *testing.T) {
	_, err := LoadPipeline(context.Background(), "/nonexistent/path.yaml")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestLoadPipeline_MalformedYAML(t *testing.T) {
	path := writeTestPipeline(t, "invalid: [yaml: content")
	_, err := LoadPipeline(context.Background(), path)
	if err == nil {
		t.Fatal("expected error for malformed YAML")
	}
}

func TestLoadPipeline_MissingName(t *testing.T) {
	yaml := `
description: No name
stages:
  - id: test
    action: generate
`
	path := writeTestPipeline(t, yaml)
	_, err := LoadPipeline(context.Background(), path)
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

func TestLoadPipeline_NoStages(t *testing.T) {
	yaml := `
name: empty
stages: []
`
	path := writeTestPipeline(t, yaml)
	_, err := LoadPipeline(context.Background(), path)
	if err == nil {
		t.Fatal("expected error for empty stages")
	}
}

func TestLoadPipeline_DuplicateStageID(t *testing.T) {
	yaml := `
name: dup
stages:
  - id: same
    action: generate
  - id: same
    action: generate
`
	path := writeTestPipeline(t, yaml)
	_, err := LoadPipeline(context.Background(), path)
	if err == nil {
		t.Fatal("expected error for duplicate stage ID")
	}
}

func TestLoadPipeline_UnknownDependency(t *testing.T) {
	yaml := `
name: bad_dep
stages:
  - id: stage1
    action: generate
    depends_on: [nonexistent]
`
	path := writeTestPipeline(t, yaml)
	_, err := LoadPipeline(context.Background(), path)
	if err == nil {
		t.Fatal("expected error for unknown dependency")
	}
}

func TestLoadPipeline_ContextCanceled(t *testing.T) {
	path := writeTestPipeline(t, validPipelineYAML)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := LoadPipeline(ctx, path)
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
}

func TestPipeline_StageByID(t *testing.T) {
	path := writeTestPipeline(t, validPipelineYAML)
	p, err := LoadPipeline(context.Background(), path)
	if err != nil {
		t.Fatalf("LoadPipeline: %v", err)
	}

	// Existing stage
	stage := p.StageByID("review")
	if stage == nil {
		t.Fatal("StageByID(review) returned nil")
	}
	if stage.Action != "self_review" {
		t.Errorf("review.Action = %q, want self_review", stage.Action)
	}

	// Non-existing stage
	stage = p.StageByID("nonexistent")
	if stage != nil {
		t.Errorf("StageByID(nonexistent) = %v, want nil", stage)
	}
}

func TestLoadPipeline_HealingBlock(t *testing.T) {
	t.Run("present", func(t *testing.T) {
		dir := t.TempDir()
		yamlContent := `name: healing_probe
description: test healing block
stages:
  - id: s1
    action: generate
    prompt_file: p.md
    output_key: out
healing:
  enabled: true
`
		path := filepath.Join(dir, "healing_probe.yaml")
		if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}
		p, err := LoadPipeline(context.Background(), path)
		if err != nil {
			t.Fatalf("LoadPipeline failed: %v", err)
		}
		if p.Healing == nil {
			t.Fatal("Healing is nil, want non-nil")
		}
		if !p.Healing.Enabled {
			t.Error("Healing.Enabled = false, want true")
		}
	})
	t.Run("absent", func(t *testing.T) {
		dir := t.TempDir()
		yamlContent := `name: no_healing_probe
description: no healing block
stages:
  - id: s1
    action: generate
    prompt_file: p.md
    output_key: out
`
		path := filepath.Join(dir, "no_healing_probe.yaml")
		if err := os.WriteFile(path, []byte(yamlContent), 0644); err != nil {
			t.Fatal(err)
		}
		p, err := LoadPipeline(context.Background(), path)
		if err != nil {
			t.Fatalf("LoadPipeline failed: %v", err)
		}
		if p.Healing != nil {
			t.Errorf("Healing = %+v, want nil when absent", p.Healing)
		}
	})
}
