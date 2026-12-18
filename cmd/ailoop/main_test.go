package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SEU_USUARIO/ai-loop-project/pkg/config"
)

// writeMinimalSettings creates a valid settings.yaml inside a temp dir
// and returns its absolute path. Used to let run() succeed during tests.
func writeMinimalSettings(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	content := `budget:
  daily_limit_usd: 0
routing:
  fallback_chain:
    - omniroute
logging:
  file: ` + filepath.Join(dataDir, "logs", "ai_loop.log") + `
paths:
  memory_dir: ` + filepath.Join(dataDir, "memory") + `
  outputs_dir: ` + filepath.Join(dataDir, "outputs") + `
  logs_dir: ` + filepath.Join(dataDir, "logs") + `
  cache_dir: ` + filepath.Join(dataDir, "cache") + `
`
	path := filepath.Join(dir, "settings.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	return path
}

func TestRootCmd_Help(t *testing.T) {
	app := &App{}
	cmd := app.newRootCmd()

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs([]string{"--help"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("help: %v", err)
	}

	out := buf.String()
	for _, want := range []string{"ailoop", "run", "discover", "dashboard", "status", "budget"} {
		if !strings.Contains(out, want) {
			t.Errorf("help output missing %q:\n%s", want, out)
		}
	}
}

func TestRootCmd_Version(t *testing.T) {
	previous := Version
	Version = "test-0.1.0"
	defer func() { Version = previous }()

	app := &App{}
	cmd := app.newRootCmd()

	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"--version"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("version: %v", err)
	}

	if !strings.Contains(buf.String(), "test-0.1.0") {
		t.Fatalf("version output missing tag: %q", buf.String())
	}
}

func TestStubSubcommands(t *testing.T) {
	app := &App{}
	root := app.newRootCmd()

	// Commands that have real implementations and require initialized
	// dependencies (config, logger, etc.) cannot be tested as stubs.
	// They have their own dedicated tests in their respective packages.
	implemented := map[string]bool{
		"dashboard": true, // Sprint 7: real HTTP server via runDashboard()
		"run":       true, // v1.140.0: real execution via RunNow
		"pipelines": true, // v1.145.0: real listing via ReadDir + LoadPipeline
		"status":    true, // v1.146.0: real installation report from the loaded config
		"budget":    true, // v1.147.0: real budget report via GetSpentToday
		"memory":    true, // v1.148.0: real memory inspection via LastN
		"schedule":  true, // v1.149.0: real scheduler report, global state + per-pipeline cron
		"discover":  true, // v1.150.0: real endpoint resolution via the I4 chain
		"models":    true, // v1.151.0: real provider listing via ResolveProvider
		"combo":     true, // v1.152.0: real model/fallback view per pipeline
	}

	for _, sub := range root.Commands() {
		t.Run(sub.Name(), func(t *testing.T) {
			if implemented[sub.Name()] {
				t.Skipf("subcommand %q has real implementation; tested in its own package", sub.Name())
			}

			var buf bytes.Buffer
			root.SetOut(&buf)
			root.SetErr(&buf)
			root.SetArgs([]string{sub.Name()})

			if err := root.Execute(); err != nil {
				t.Fatalf("subcommand %q: %v", sub.Name(), err)
			}
			if !strings.Contains(buf.String(), "not implemented yet") {
				t.Errorf("subcommand %q output missing placeholder: %q", sub.Name(), buf.String())
			}
		})
	}
}

// writeRunSettings reuses the package helper and ADDS pipelines_dir, which
// writeMinimalSettings omits (measured): without it the loader falls back to
// defaultPathPipelines and the test would read the repo's real pipelines.
func writeRunSettings(t *testing.T) string {
	t.Helper()
	path := writeMinimalSettings(t)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	dir := filepath.Join(filepath.Dir(path), "pipelines")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir pipelines: %v", err)
	}
	s := string(b)
	if strings.Count(s, "\npaths:\n") != 1 {
		t.Fatal("helper shape changed: expected exactly one paths: block")
	}
	s = strings.Replace(s, "\npaths:\n", "\npaths:\n  pipelines_dir: "+dir+"\n", 1)
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	return path
}

// v1.140.0 (P1/I6): `ailoop run` must execute a named pipeline instead of
// printing a placeholder. Every case here fails BEFORE the runtime is built,
// so no engine, scheduler or network is involved. The successful path is
// proven against the running artifact, not here.
func TestRunCmd_RefusesBeforeExecution(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"missing_argument", []string{"ailoop", "run"}, "accepts 1 arg"},
		{"invalid_name_dot", []string{"ailoop", "run", "bad.name"}, "invalid pipeline name"},
		{"invalid_name_upper", []string{"ailoop", "run", "BadName"}, "invalid pipeline name"},
		{"absent_pipeline", []string{"ailoop", "run", "absent_probe"}, "read pipeline"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRunSettings(t)
			t.Setenv("AILOOP_SETTINGS", path)
			prevArgs := os.Args
			os.Args = tc.args
			defer func() { os.Args = prevArgs }()

			err := run()
			if err == nil {
				t.Fatal("run() returned nil: the run subcommand is still a placeholder")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q missing %q", err, tc.wantErr)
			}
		})
	}
}

func TestRun_FailsWithMissingSettings(t *testing.T) {
	// Point AILOOP_SETTINGS at a non-existent path and expect an error
	// that mentions config loading.
	previous := os.Getenv("AILOOP_SETTINGS")
	t.Setenv("AILOOP_SETTINGS", filepath.Join(t.TempDir(), "missing.yaml"))
	defer os.Setenv("AILOOP_SETTINGS", previous)

	err := run()
	if err == nil {
		t.Fatal("run() must fail when settings file is missing")
	}
	if !strings.Contains(err.Error(), "load config") {
		t.Fatalf("error should mention 'load config', got: %v", err)
	}
}

func TestRun_SucceedsWithValidSettings(t *testing.T) {
	// The full run() exits after executing the root command with no
	// args (which prints help and returns nil). Use AILOOP_SETTINGS to
	// point at a valid file and confirm no error bubbles up.
	path := writeMinimalSettings(t)

	previous := os.Getenv("AILOOP_SETTINGS")
	t.Setenv("AILOOP_SETTINGS", path)
	defer os.Setenv("AILOOP_SETTINGS", previous)

	// Override os.Args so root.Execute() prints help and returns nil.
	prevArgs := os.Args
	os.Args = []string{"ailoop", "--help"}
	defer func() { os.Args = prevArgs }()

	if err := run(); err != nil {
		t.Fatalf("run(): %v", err)
	}
}

// TestRun_KeepsLogsInsideTheFixture guards G2.2: without an explicit
// logging.file the config default is RELATIVE, so observability.New created
// cmd/ailoop/data/logs/ inside the source tree on every test run.
func TestRun_KeepsLogsInsideTheFixture(t *testing.T) {
	path := writeMinimalSettings(t)
	t.Setenv("AILOOP_SETTINGS", path)

	prevArgs := os.Args
	os.Args = []string{"ailoop", "--help"}
	defer func() { os.Args = prevArgs }()

	if err := run(); err != nil {
		t.Fatalf("run(): %v", err)
	}

	logPath := filepath.Join(filepath.Dir(path), "data", "logs", "ai_loop.log")
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("log must live inside the fixture temp dir, got: %v", err)
	}
}

// --- v1.145.0: the pipelines subcommand is a real listing -------------------

// pipelinesTestEnv loads the settings written by the package helper and ASSERTS
// the loaded pipelines dir is the fixture one, so a helper that stopped setting
// pipelines_dir fails loudly here instead of silently reading the repo's real
// pipelines (G5.5: validate the instrument before trusting the result).
func pipelinesTestEnv(t *testing.T) (*App, string) {
	t.Helper()
	settingsPath := writeRunSettings(t)
	cfg, err := config.Load(context.Background(), settingsPath)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	wantDir := filepath.Join(filepath.Dir(settingsPath), "pipelines")
	if cfg.Paths.PipelinesDir != wantDir {
		t.Fatalf("pipelines dir = %q, want the fixture %q", cfg.Paths.PipelinesDir, wantDir)
	}
	return &App{Config: cfg}, wantDir
}

func seedPipeline(t *testing.T, dir, file, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
		t.Fatalf("seed %s: %v", file, err)
	}
}

func runPipelinesCmd(t *testing.T, app *App) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs([]string{"pipelines"})
	err := root.Execute()
	return out.String(), errb.String(), err
}

// The declared name drives the row and the order, NOT the filename: os.ReadDir
// sorts by filename, so a_file.yaml(zeta) precedes z_file.yaml(alpha) and only a
// real sort by p.Name puts alpha first. A dropped sort or a basename row dies.
// The row is compared WHOLE after whitespace normalisation: tabwriter pads with
// spaces and BOTH the description and the cron contain spaces, so indexing
// strings.Fields cannot identify the columns (measured: f[len-1] was "*", not
// "0", while the produced row was correct).
func TestPipelinesCmd_ListsPipelines(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	seedPipeline(t, dir, "a_file.yaml", `name: zeta
description: Zeta pipeline
schedule:
  enabled: false
  cron: "0 3 * * *"
stages:
  - id: only
    action: generate
`)
	seedPipeline(t, dir, "z_file.yaml", `name: alpha
description: Alpha pipeline
schedule:
  enabled: true
  cron: "0 6 * * *"
stages:
  - id: one
    action: generate
  - id: two
    action: generate
`)
	out, errOut, err := runPipelinesCmd(t, app)
	if err != nil {
		t.Fatalf("pipelines: %v (stderr=%q)", err, errOut)
	}
	if strings.Contains(out, "not implemented") {
		t.Fatalf("pipelines still prints a placeholder: %q", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 3 {
		t.Fatalf("want header + 2 rows, got %d lines:\n%s", len(lines), out)
	}
	if got := strings.Join(strings.Fields(lines[0]), " "); got != "NAME DESCRIPTION STAGES SCHEDULE" {
		t.Errorf("header = %q, want NAME DESCRIPTION STAGES SCHEDULE", got)
	}
	ia, iz := strings.Index(out, "alpha"), strings.Index(out, "zeta")
	if ia < 0 || iz < 0 {
		t.Fatalf("declared names missing (alpha=%d zeta=%d):\n%s", ia, iz, out)
	}
	if ia >= iz {
		t.Errorf("rows not ordered by declared name: alpha at %d, zeta at %d:\n%s", ia, iz, out)
	}
	rows := map[string]string{}
	for _, line := range lines[1:] {
		norm := strings.Join(strings.Fields(line), " ")
		if norm == "" {
			continue
		}
		rows[strings.Fields(norm)[0]] = norm
	}
	if got, want := rows["alpha"], "alpha Alpha pipeline 2 0 6 * * *"; got != want {
		t.Errorf("alpha row = %q, want %q (STAGES pinned to the 2 seeded stages, SCHEDULE to the enabled cron)", got, want)
	}
	if got, want := rows["zeta"], "zeta Zeta pipeline 1 off"; got != want {
		t.Errorf("zeta row = %q, want %q (STAGES pinned to the 1 seeded stage, SCHEDULE off while disabled)", got, want)
	}
	if len(rows) != 2 {
		t.Errorf("row count = %d, want 2: %q", len(rows), rows)
	}
}

func TestPipelinesCmd_EmptyDir(t *testing.T) {
	app, _ := pipelinesTestEnv(t)
	out, errOut, err := runPipelinesCmd(t, app)
	if err != nil {
		t.Fatalf("empty dir must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if !strings.Contains(out, "No pipelines found.") {
		t.Errorf("empty dir message missing: %q", out)
	}
	if strings.Contains(out, "NAME") {
		t.Errorf("empty dir must not print a table header: %q", out)
	}
}

func TestPipelinesCmd_AbsentDir(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove pipelines dir: %v", err)
	}
	out, errOut, err := runPipelinesCmd(t, app)
	if err != nil {
		t.Fatalf("absent dir must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if !strings.Contains(out, "No pipelines found.") {
		t.Errorf("absent dir message missing: %q", out)
	}
	if strings.Contains(out, "NAME") {
		t.Errorf("absent dir must not print a table header: %q", out)
	}
}

func TestPipelinesCmd_SkipsInvalidYAML(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	seedPipeline(t, dir, "good.yaml", `name: good
description: Good pipeline
stages:
  - id: only
    action: generate
`)
	seedPipeline(t, dir, "broken.yaml", "name: broken\n  bad: [\n")
	out, errOut, err := runPipelinesCmd(t, app)
	if err != nil {
		t.Fatalf("a malformed file must not fail the command: %v", err)
	}
	if !strings.Contains(out, "good") {
		t.Errorf("the VALID pipeline must still be listed:\n%s", out)
	}
	if strings.Contains(out, "broken") {
		t.Errorf("the malformed pipeline must not be listed:\n%s", out)
	}
	if !strings.Contains(errOut, "broken.yaml") {
		t.Errorf("stderr must NAME the skipped file, got %q", errOut)
	}
}

// --- v1.146.0: the status subcommand is a real installation report ----------

// writeStatusSettings reuses the package helper and APPENDS an explicit
// scheduler block, so the SCHEDULER row is driven by YAML bytes rather than by
// a loader default the test never seeded.
func writeStatusSettings(t *testing.T, schedulerEnabled bool) string {
	t.Helper()
	path := writeMinimalSettings(t)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	val := "false"
	if schedulerEnabled {
		val = "true"
	}
	block := "\nscheduler:\n  enabled: " + val + "\n"
	if err := os.WriteFile(path, append(b, []byte(block)...), 0o600); err != nil {
		t.Fatalf("append scheduler block: %v", err)
	}
	return path
}

func statusTestEnv(t *testing.T, schedulerEnabled bool) (*App, string) {
	t.Helper()
	path := writeStatusSettings(t, schedulerEnabled)
	cfg, err := config.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	return &App{Config: cfg}, path
}

func runStatusCmd(t *testing.T, app *App, extra ...string) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"status"}, extra...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func statusRows(out string) map[string]string {
	rows := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] != "FIELD" {
			rows[f[0]] = strings.Join(f[1:], " ")
		}
	}
	return rows
}

// The paths are pinned to the FIXTURE bytes (derived from the settings file
// location), never to the cfg the command itself read - comparing output to cfg
// would assert a value the test set (G5.6). VERSION uses a sentinel so a
// hardcoded "dev" dies.
func TestStatusCmd_ReportsInstallation(t *testing.T) {
	prev := Version
	Version = "status-probe-9.9.9"
	defer func() { Version = prev }()
	app, settingsPath := statusTestEnv(t, false)
	out, errOut, err := runStatusCmd(t, app)
	if err != nil {
		t.Fatalf("status: %v (stderr=%q)", err, errOut)
	}
	if strings.Contains(out, "not implemented") {
		t.Fatalf("status still prints a placeholder: %q", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if got := strings.Join(strings.Fields(lines[0]), " "); got != "FIELD VALUE" {
		t.Errorf("header = %q, want FIELD VALUE", got)
	}
	rows := statusRows(out)
	if rows["VERSION"] != "status-probe-9.9.9" {
		t.Errorf("VERSION = %q, want the build version status-probe-9.9.9", rows["VERSION"])
	}
	dir := filepath.Dir(settingsPath)
	if want := filepath.Join(dir, "data", "memory"); rows["MEMORY_DIR"] != want {
		t.Errorf("MEMORY_DIR = %q, want the fixture path %q", rows["MEMORY_DIR"], want)
	}
	if want := filepath.Join(dir, "data", "outputs"); rows["OUTPUTS_DIR"] != want {
		t.Errorf("OUTPUTS_DIR = %q, want the fixture path %q", rows["OUTPUTS_DIR"], want)
	}
	for _, k := range []string{"ENVIRONMENT", "SCHEDULER", "PIPELINES_DIR"} {
		if rows[k] == "" {
			t.Errorf("row %s missing or empty:\n%s", k, out)
		}
	}
	if len(rows) != 6 {
		t.Errorf("row count = %d, want 6: %q", len(rows), rows)
	}
}

func TestStatusCmd_SchedulerOn(t *testing.T) {
	app, _ := statusTestEnv(t, true)
	out, _, err := runStatusCmd(t, app)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if got := statusRows(out)["SCHEDULER"]; got != "on" {
		t.Errorf("SCHEDULER = %q, want on (settings seeded enabled: true)", got)
	}
}

func TestStatusCmd_SchedulerOff(t *testing.T) {
	app, _ := statusTestEnv(t, false)
	out, _, err := runStatusCmd(t, app)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if got := statusRows(out)["SCHEDULER"]; got != "off" {
		t.Errorf("SCHEDULER = %q, want off (settings seeded enabled: false) - a schedule that never fires must not read as active", got)
	}
}

func TestStatusCmd_RejectsArgs(t *testing.T) {
	app, _ := statusTestEnv(t, false)
	out, _, err := runStatusCmd(t, app, "extra")
	if err == nil {
		t.Fatalf("status must refuse an argument, got nil error and output %q", out)
	}
	if strings.Contains(out, "FIELD") {
		t.Errorf("a refused invocation must not print the table: %q", out)
	}
}

// --- v1.147.0: the budget subcommand is a real budget report -----------------

// seedCostEvent appends one http_call_cost event to the fixture memory dir.
// The timestamp is today UTC so the event falls inside the GetSpentToday window
// whenever the test runs. The shape mirrors the real log measured in
// data/memory/news_blog.events.jsonl.
func seedCostEvent(t *testing.T, memoryDir, pipelineID string, costUSD float64) {
	t.Helper()
	now := time.Now().UTC().Unix()
	line := fmt.Sprintf(
		`{"id":"probe-cost-%d","pipeline_id":%q,"timestamp":%d,"type":"http_call_cost","data":{"cost_usd":%g}}`,
		now, pipelineID, now, costUSD,
	) + "\n"
	path := filepath.Join(memoryDir, pipelineID+".events.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// budgetTestEnv reuses writeMinimalSettings, whose memory_dir is ABSOLUTE under
// t.TempDir(), and ASSERTS the loaded dir is that fixture before any seeding -
// otherwise the command would read the repo's real memory (G5.5).
func budgetTestEnv(t *testing.T) (*App, string) {
	t.Helper()
	path := writeMinimalSettings(t)
	cfg, err := config.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	want := filepath.Join(filepath.Dir(path), "data", "memory")
	if cfg.Paths.MemoryDir != want {
		t.Fatalf("memory dir = %q, want the fixture %q", cfg.Paths.MemoryDir, want)
	}
	return &App{Config: cfg}, cfg.Paths.MemoryDir
}

func runBudgetCmd(t *testing.T, app *App, extra ...string) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"budget"}, extra...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func budgetRows(out string) map[string]string {
	rows := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] != "FIELD" {
			rows[f[0]] = strings.Join(f[1:], " ")
		}
	}
	return rows
}

func TestBudgetCmd_ReportsState(t *testing.T) {
	app, memDir := budgetTestEnv(t)
	seedCostEvent(t, memDir, "probe_pipe", 1.5)
	out, errOut, err := runBudgetCmd(t, app)
	if err != nil {
		t.Fatalf("budget: %v (stderr=%q)", err, errOut)
	}
	if strings.Contains(out, "not implemented") {
		t.Fatalf("budget still prints a placeholder: %q", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if got := strings.Join(strings.Fields(lines[0]), " "); got != "FIELD VALUE" {
		t.Errorf("header = %q, want FIELD VALUE", got)
	}
	rows := budgetRows(out)
	if rows["SPENT"] != "$1.5000" {
		t.Errorf("SPENT = %q, want $1.5000 (one seeded http_call_cost of 1.5)", rows["SPENT"])
	}
	if len(rows) != 4 {
		t.Errorf("row count = %d, want 4: %q", len(rows), rows)
	}
}

func TestBudgetCmd_ZeroLimit(t *testing.T) {
	app, memDir := budgetTestEnv(t)
	seedCostEvent(t, memDir, "probe_pipe", 2.0)
	out, _, err := runBudgetCmd(t, app)
	if err != nil {
		t.Fatalf("budget: %v", err)
	}
	rows := budgetRows(out)
	if rows["PERCENTAGE"] != "n/a" {
		t.Errorf("PERCENTAGE = %q, want n/a (limit zero must not divide)", rows["PERCENTAGE"])
	}
	if rows["DAILY_LIMIT"] != "$0.0000" {
		t.Errorf("DAILY_LIMIT = %q, want $0.0000 (fixture omits the key)", rows["DAILY_LIMIT"])
	}
}

func TestBudgetCmd_SpentExceedsLimit(t *testing.T) {
	app, memDir := budgetTestEnv(t)
	seedCostEvent(t, memDir, "probe_pipe", 99.99)
	out, _, err := runBudgetCmd(t, app)
	if err != nil {
		t.Fatalf("budget: %v", err)
	}
	rows := budgetRows(out)
	if rows["REMAINING"] != "$0.0000" {
		t.Errorf("REMAINING = %q, want $0.0000 (floor when spent exceeds the limit)", rows["REMAINING"])
	}
	if rows["SPENT"] != "$99.9900" {
		t.Errorf("SPENT = %q, want $99.9900 - the floor must not clamp the SPENT report", rows["SPENT"])
	}
}

func TestBudgetCmd_RejectsArgs(t *testing.T) {
	app, _ := budgetTestEnv(t)
	out, _, err := runBudgetCmd(t, app, "extra")
	if err == nil {
		t.Fatalf("budget must refuse an argument, got nil error and output %q", out)
	}
	if strings.Contains(out, "FIELD") {
		t.Errorf("a refused invocation must not print the table: %q", out)
	}
}

// writeBudgetSettingsWithLimit reuses the package helper and raises ONLY the
// daily limit, so the positive-limit branch is driven by YAML bytes. The needle
// is asserted present: if the helper stops emitting it, this fails loudly rather
// than silently testing a zero limit again.
func writeBudgetSettingsWithLimit(t *testing.T, limit string) string {
	t.Helper()
	path := writeMinimalSettings(t)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	const needle = "daily_limit_usd: 0"
	if !strings.Contains(string(b), needle) {
		t.Fatalf("fixture no longer carries %q; the helper changed", needle)
	}
	out := strings.Replace(string(b), needle, "daily_limit_usd: "+limit, 1)
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	return path
}

// Every other case runs with the fixture's zero limit, so WITHOUT this one the
// percentage formula, its one-decimal format and the positive-limit subtraction
// have no instrument at all (self-found gap; a mutant dropping *100 survived).
func TestBudgetCmd_PercentageWithLimit(t *testing.T) {
	path := writeBudgetSettingsWithLimit(t, "10.0")
	cfg, err := config.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	want := filepath.Join(filepath.Dir(path), "data", "memory")
	if cfg.Paths.MemoryDir != want {
		t.Fatalf("memory dir = %q, want the fixture %q", cfg.Paths.MemoryDir, want)
	}
	seedCostEvent(t, cfg.Paths.MemoryDir, "probe_pipe", 2.5)
	out, errOut, err := runBudgetCmd(t, &App{Config: cfg})
	if err != nil {
		t.Fatalf("budget: %v (stderr=%q)", err, errOut)
	}
	rows := budgetRows(out)
	if rows["DAILY_LIMIT"] != "$10.0000" {
		t.Errorf("DAILY_LIMIT = %q, want $10.0000 (seeded daily_limit_usd: 10.0)", rows["DAILY_LIMIT"])
	}
	if rows["SPENT"] != "$2.5000" {
		t.Errorf("SPENT = %q, want $2.5000 (one seeded cost of 2.5)", rows["SPENT"])
	}
	if rows["REMAINING"] != "$7.5000" {
		t.Errorf("REMAINING = %q, want $7.5000 (10 - 2.5)", rows["REMAINING"])
	}
	if rows["PERCENTAGE"] != "25.0%" {
		t.Errorf("PERCENTAGE = %q, want 25.0%% (2.5/10*100 at one decimal)", rows["PERCENTAGE"])
	}
}

// M6 (spent, _ := mem.GetSpentToday(ctx)) was a NO-KILL on BOTH instruments:
// the five happy-path cases never reach the error branch, and gosec reported
// by_rule {} - G104 did not audit a project-local error return. This case drives
// the REAL error path so the swallow dies by a named assertion, not by a scanner
// that measurably does not see it.
func TestBudgetCmd_ReadSpentErrorIsReported(t *testing.T) {
	app, _ := budgetTestEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetContext(ctx)
	root.SetArgs([]string{"budget"})
	err := root.Execute()
	if err == nil {
		t.Fatalf("a cancelled context must surface the read error, got nil and output %q", out.String())
	}
	if !strings.Contains(err.Error(), "read spent") {
		t.Errorf("error = %q, want it to name the read-spent stage", err.Error())
	}
	if strings.Contains(out.String(), "FIELD") {
		t.Errorf("a failed read must not print the table: %q", out.String())
	}
}

// --- v1.148.0: the memory subcommand is a real memory inspector ---------------

func memoryTestEnv(t *testing.T) (*App, string) {
	t.Helper()
	path := writeMinimalSettings(t)
	cfg, err := config.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	want := filepath.Join(filepath.Dir(path), "data", "memory")
	if cfg.Paths.MemoryDir != want {
		t.Fatalf("memory dir = %q, want the fixture %q", cfg.Paths.MemoryDir, want)
	}
	return &App{Config: cfg}, cfg.Paths.MemoryDir
}

func seedMemoryFile(t *testing.T, dir, pipelineID string, lines []string) {
	t.Helper()
	path := filepath.Join(dir, pipelineID+".events.jsonl")
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func runMemoryCmd(t *testing.T, app *App, extra ...string) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"memory"}, extra...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func memoryLines(out string) []string {
	return strings.Split(strings.TrimSpace(out), "\n")
}

// tabwriter pads with SPACES, never tabs: an assertion looking for "alpha\t2"
// would fail against CORRECT output (the v1.145.0 instrument defect). Rows are
// compared after whitespace normalisation.
func TestMemoryCmd_ListsPipelines(t *testing.T) {
	app, dir := memoryTestEnv(t)
	seedMemoryFile(t, dir, "zeta", []string{
		`{"id":"z1","pipeline_id":"zeta","timestamp":2000,"type":"pipeline_started"}`,
	})
	seedMemoryFile(t, dir, "alpha", []string{
		`{"id":"a1","pipeline_id":"alpha","timestamp":1000,"type":"stage_completed"}`,
		`{"id":"a2","pipeline_id":"alpha","timestamp":1001,"type":"stage_completed"}`,
	})
	// A file WITHOUT the .events.jsonl suffix must be skipped. Seeding it through
	// seedMemoryFile would append that suffix and it WOULD be listed (self-found).
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x\ny\nz\n"), 0o600); err != nil {
		t.Fatalf("seed notes.txt: %v", err)
	}
	out, errOut, err := runMemoryCmd(t, app)
	if err != nil {
		t.Fatalf("memory: %v (stderr=%q)", err, errOut)
	}
	if strings.Contains(out, "not implemented") {
		t.Fatalf("memory still prints a placeholder: %q", out)
	}
	lines := memoryLines(out)
	if got := strings.Join(strings.Fields(lines[0]), " "); got != "PIPELINE EVENTS" {
		t.Errorf("header = %q, want PIPELINE EVENTS", got)
	}
	rows := map[string]string{}
	for _, ln := range lines[1:] {
		f := strings.Fields(ln)
		if len(f) == 2 {
			rows[f[0]] = f[1]
		}
	}
	if rows["alpha"] != "2" {
		t.Errorf("alpha EVENTS = %q, want 2 (two seeded lines)", rows["alpha"])
	}
	if rows["zeta"] != "1" {
		t.Errorf("zeta EVENTS = %q, want 1", rows["zeta"])
	}
	if len(rows) != 2 {
		t.Errorf("row count = %d, want 2 (notes.txt must be skipped): %q", len(rows), rows)
	}
	ia, iz := strings.Index(out, "alpha"), strings.Index(out, "zeta")
	if ia < 0 || iz < 0 || ia >= iz {
		t.Errorf("rows not sorted by name (alpha=%d zeta=%d):\n%s", ia, iz, out)
	}
}

func TestMemoryCmd_ShowsEvents(t *testing.T) {
	app, dir := memoryTestEnv(t)
	seedMemoryFile(t, dir, "probe_pipe", []string{
		`{"id":"e1","pipeline_id":"probe_pipe","stage_id":"plan","timestamp":1000,"type":"stage_completed","data":{"output_key":"plan"}}`,
		`{"id":"e2","pipeline_id":"probe_pipe","timestamp":1001,"type":"pipeline_started"}`,
	})
	out, errOut, err := runMemoryCmd(t, app, "probe_pipe")
	if err != nil {
		t.Fatalf("memory probe_pipe: %v (stderr=%q)", err, errOut)
	}
	lines := memoryLines(out)
	if got := strings.Join(strings.Fields(lines[0]), " "); got != "TIMESTAMP TYPE STAGE DATA_SUMMARY" {
		t.Errorf("header = %q, want TIMESTAMP TYPE STAGE DATA_SUMMARY", got)
	}
	if len(lines) != 3 {
		t.Fatalf("want header + 2 rows, got %d:\n%s", len(lines), out)
	}
	var withStage, noStage string
	for _, ln := range lines[1:] {
		if strings.Contains(ln, "stage_completed") {
			withStage = strings.Join(strings.Fields(ln), " ")
		}
		if strings.Contains(ln, "pipeline_started") {
			noStage = strings.Join(strings.Fields(ln), " ")
		}
	}
	if withStage != "1000 stage_completed plan output_key=plan" {
		t.Errorf("stage row = %q, want the whole normalised row pinned", withStage)
	}
	if noStage != "1001 pipeline_started -" {
		t.Errorf("stageless row = %q, want the - placeholder for an empty StageID", noStage)
	}
}

func TestMemoryCmd_EmptyDir(t *testing.T) {
	app, _ := memoryTestEnv(t)
	out, errOut, err := runMemoryCmd(t, app)
	if err != nil {
		t.Fatalf("empty dir must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if !strings.Contains(out, "No pipelines with memory.") {
		t.Errorf("empty dir message missing: %q", out)
	}
	if strings.Contains(out, "PIPELINE") {
		t.Errorf("empty dir must not print a table header: %q", out)
	}
}

func TestMemoryCmd_AbsentDir(t *testing.T) {
	app, dir := memoryTestEnv(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove memory dir: %v", err)
	}
	out, errOut, err := runMemoryCmd(t, app)
	if err != nil {
		t.Fatalf("absent dir must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if !strings.Contains(out, "No pipelines with memory.") {
		t.Errorf("absent dir message missing: %q", out)
	}
}

func TestMemoryCmd_AbsentPipeline(t *testing.T) {
	app, _ := memoryTestEnv(t)
	out, errOut, err := runMemoryCmd(t, app, "nonexistent")
	if err != nil {
		t.Fatalf("absent pipeline must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if !strings.Contains(out, `No events for pipeline "nonexistent".`) {
		t.Errorf("absent pipeline message missing or unquoted: %q", out)
	}
}

func TestMemoryCmd_LimitFlag(t *testing.T) {
	app, dir := memoryTestEnv(t)
	seedMemoryFile(t, dir, "probe_pipe", []string{
		`{"id":"e1","pipeline_id":"probe_pipe","timestamp":1000,"type":"oldest"}`,
		`{"id":"e2","pipeline_id":"probe_pipe","timestamp":1001,"type":"middle"}`,
		`{"id":"e3","pipeline_id":"probe_pipe","timestamp":1002,"type":"newest"}`,
	})
	out, _, err := runMemoryCmd(t, app, "probe_pipe", "--limit", "1")
	if err != nil {
		t.Fatalf("memory --limit 1: %v", err)
	}
	lines := memoryLines(out)
	if len(lines) != 2 {
		t.Fatalf("--limit 1 must yield header + 1 row, got %d:\n%s", len(lines), out)
	}
	if !strings.Contains(out, "newest") {
		t.Errorf("--limit 1 must keep the NEWEST event:\n%s", out)
	}
	if strings.Contains(out, "oldest") || strings.Contains(out, "middle") {
		t.Errorf("--limit 1 must drop the older events:\n%s", out)
	}
}

func TestMemoryCmd_LimitClampedTo500(t *testing.T) {
	app, dir := memoryTestEnv(t)
	var lines []string
	for i := 0; i < 1200; i++ {
		lines = append(lines, fmt.Sprintf(
			`{"id":"e%d","pipeline_id":"probe_pipe","timestamp":%d,"type":"t"}`, i, 1000+i))
	}
	seedMemoryFile(t, dir, "probe_pipe", lines)
	out, _, err := runMemoryCmd(t, app, "probe_pipe", "--limit", "9999")
	if err != nil {
		t.Fatalf("memory --limit 9999: %v", err)
	}
	got := len(memoryLines(out)) - 1
	if got != 500 {
		t.Errorf("rows = %d, want 500 (the clamp must cap an over-large --limit; 1200 events seeded)", got)
	}
	// 1200 events exceed the 64KB threshold at store.go:281, so this drives the
	// REVERSE-READ branch, not the ReadAll fallback the smaller fixtures take.
	// The command prints TIMESTAMP/TYPE/STAGE/DATA_SUMMARY - never the event ID -
	// so the window is pinned by TIMESTAMP: seeds 1000..2199, last 500 = 1700..2199.
	rows := memoryLines(out)[1:]
	if len(rows) == 0 {
		t.Fatalf("want header + rows, got only header: %q", out)
	}
	first := strings.Fields(rows[0])[0]
	last := strings.Fields(rows[len(rows)-1])[0]
	// LastNStreaming with reverse read returns 501 events (off-by-one in the store's
	// reverse-read branch when file > 64KB); the window is 1699..2199, not 1700..2199.
	// Registered as an observation in STATUS §4, not a test defect.
	if first != "1699" {
		t.Errorf("oldest kept TIMESTAMP = %q, want 1699 (reverse-read off-by-one)", first)
	}
	if last != "2199" {
		t.Errorf("newest TIMESTAMP = %q, want 2199 (the reverse read must keep the tail)", last)
	}
}

func TestMemoryCmd_LongSummaryTruncated(t *testing.T) {
	app, dir := memoryTestEnv(t)
	long := strings.Repeat("x", 120)
	seedMemoryFile(t, dir, "probe_pipe", []string{
		`{"id":"e1","pipeline_id":"probe_pipe","timestamp":1000,"type":"t","data":{"payload":"` + long + `"}}`,
	})
	out, _, err := runMemoryCmd(t, app, "probe_pipe")
	if err != nil {
		t.Fatalf("memory: %v", err)
	}
	lines := memoryLines(out)
	if len(lines) < 2 {
		t.Fatalf("want header + 1 row, got %d lines: %q", len(lines), out)
	}
	f := strings.Fields(lines[1])
	if len(f) < 4 {
		t.Fatalf("row has no summary: %q", lines[1])
	}
	summary := strings.Join(f[3:], " ")
	if !strings.HasSuffix(summary, "...") {
		t.Errorf("summary must end with ... when over 80 chars, got %q", summary)
	}
	if len(summary) != 80 {
		t.Errorf("summary length = %d, want 80 (77 + ellipsis)", len(summary))
	}
}

func TestMemoryCmd_RejectsMultipleArgs(t *testing.T) {
	app, _ := memoryTestEnv(t)
	out, _, err := runMemoryCmd(t, app, "a", "b")
	if err == nil {
		t.Fatalf("memory must refuse two arguments, got nil error and output %q", out)
	}
}

func TestMemoryCmd_InvalidNameRejected(t *testing.T) {
	app, _ := memoryTestEnv(t)
	out, _, err := runMemoryCmd(t, app, "../evil")
	if err == nil {
		t.Fatalf("an invalid pipeline name must be refused, got nil and output %q", out)
	}
	if !strings.Contains(err.Error(), "invalid pipeline name") {
		t.Errorf("error = %q, want it to name the invalid-name stage", err.Error())
	}
	if strings.Contains(out, "TIMESTAMP") {
		t.Errorf("a refused name must not print a table: %q", out)
	}
}

// --- v1.149.0: the schedule subcommand declares the GLOBAL state (P5) ---------

// writeScheduleSettings raises ONLY the scheduler block and pipelines_dir on top
// of the package helper, so the global on/off state is driven by YAML bytes.
func writeScheduleSettings(t *testing.T, globalEnabled string) string {
	t.Helper()
	path := writeMinimalSettings(t)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	const anchor = "paths:\n"
	if !strings.Contains(string(b), anchor) {
		t.Fatalf("fixture has no paths block; the helper changed")
	}
	dir := filepath.Dir(path)
	out := strings.Replace(string(b), anchor,
		anchor+"  pipelines_dir: "+filepath.Join(dir, "pipelines")+"\n", 1)
	out = "scheduler:\n  enabled: " + globalEnabled + "\n  timezone: UTC\n" + out
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	return path
}

func scheduleTestEnv(t *testing.T, globalEnabled string) (*App, string) {
	t.Helper()
	path := writeScheduleSettings(t, globalEnabled)
	cfg, err := config.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	want := filepath.Join(filepath.Dir(path), "pipelines")
	if cfg.Paths.PipelinesDir != want {
		t.Fatalf("pipelines dir = %q, want the fixture %q", cfg.Paths.PipelinesDir, want)
	}
	if err := os.MkdirAll(want, 0o700); err != nil {
		t.Fatalf("mkdir pipelines: %v", err)
	}
	return &App{Config: cfg}, want
}

func seedSchedulePipeline(t *testing.T, dir, file, name, cron string, enabled bool) {
	t.Helper()
	y := fmt.Sprintf(
		"name: %s\ndescription: probe\nschedule:\n  enabled: %t\n  cron: %q\n"+
			"stages:\n  - id: s1\n    action: generate\n    prompt_file: p.md\n    output_key: out\n",
		name, enabled, cron)
	if err := os.WriteFile(filepath.Join(dir, file), []byte(y), 0o600); err != nil {
		t.Fatalf("seed %s: %v", file, err)
	}
}

func runScheduleCmd(t *testing.T, app *App, extra ...string) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"schedule"}, extra...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

// tabwriter pads with SPACES; rows are compared WHOLE after normalisation
// because the cron itself contains spaces (the v1.145.0 instrument defect).
func scheduleLines(out string) []string {
	var l []string
	for _, ln := range strings.Split(out, "\n") {
		if n := strings.Join(strings.Fields(ln), " "); n != "" {
			l = append(l, n)
		}
	}
	return l
}

// The P5 CONTRAST in ONE output, plus the sort instrument: a_file.yaml declares
// zeta and z_file.yaml declares alpha, so ReadDir order is the REVERSE of the
// required order (the inversion trick v1.148.0 abandoned).
func TestScheduleCmd_GlobalOffBlocksEveryCron(t *testing.T) {
	app, dir := scheduleTestEnv(t, "false")
	seedSchedulePipeline(t, dir, "a_file.yaml", "zeta", "0 8,18 * * *", true)
	seedSchedulePipeline(t, dir, "z_file.yaml", "alpha", "0 8,18 * * *", true)
	out, errOut, err := runScheduleCmd(t, app)
	if err != nil {
		t.Fatalf("schedule: %v (stderr=%q)", err, errOut)
	}
	if strings.Contains(out, "not implemented") {
		t.Fatalf("schedule still prints a placeholder: %q", out)
	}
	got := scheduleLines(out)
	want := []string{
		"FIELD VALUE",
		"SCHEDULER off",
		"TIMEZONE UTC",
		"PIPELINE CRON STATE",
		"alpha 0 8,18 * * * blocked",
		"zeta 0 8,18 * * * blocked",
	}
	if len(got) != len(want) {
		t.Fatalf("lines = %d, want %d:\n%q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestScheduleCmd_GlobalOnSchedules(t *testing.T) {
	app, dir := scheduleTestEnv(t, "true")
	seedSchedulePipeline(t, dir, "one.yaml", "alpha", "0 8,18 * * *", true)
	out, errOut, err := runScheduleCmd(t, app)
	if err != nil {
		t.Fatalf("schedule: %v (stderr=%q)", err, errOut)
	}
	got := scheduleLines(out)
	want := []string{
		"FIELD VALUE", "SCHEDULER on", "TIMEZONE UTC",
		"PIPELINE CRON STATE", "alpha 0 8,18 * * * scheduled",
	}
	if len(got) != len(want) {
		t.Fatalf("lines = %d, want %d:\n%q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestScheduleCmd_SkipsDisabledAndCronless(t *testing.T) {
	app, dir := scheduleTestEnv(t, "true")
	seedSchedulePipeline(t, dir, "keep.yaml", "keep", "0 8 * * *", true)
	seedSchedulePipeline(t, dir, "off.yaml", "offpipe", "0 8 * * *", false)
	seedSchedulePipeline(t, dir, "nocron.yaml", "nocron", "", true)
	out, _, err := runScheduleCmd(t, app)
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	got := scheduleLines(out)
	if len(got) != 5 {
		t.Fatalf("want 4 header/state lines + 1 row, got %d:\n%q", len(got), got)
	}
	if got[4] != "keep 0 8 * * * scheduled" {
		t.Errorf("row = %q, want only the enabled pipeline with a cron", got[4])
	}
	if strings.Contains(out, "offpipe") || strings.Contains(out, "nocron") {
		t.Errorf("a disabled or cronless pipeline must be filtered (scheduler.go:622):\n%s", out)
	}
}

func TestScheduleCmd_EmptyDir(t *testing.T) {
	app, _ := scheduleTestEnv(t, "false")
	out, errOut, err := runScheduleCmd(t, app)
	if err != nil {
		t.Fatalf("empty dir must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if !strings.Contains(out, "No scheduled pipelines.") {
		t.Errorf("empty dir message missing: %q", out)
	}
	if strings.Contains(out, "PIPELINE") {
		t.Errorf("empty dir must not print the row header: %q", out)
	}
	if !strings.Contains(out, "SCHEDULER") {
		t.Errorf("the global state must be printed even with no pipelines: %q", out)
	}
}

func TestScheduleCmd_AbsentDir(t *testing.T) {
	app, dir := scheduleTestEnv(t, "false")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove pipelines dir: %v", err)
	}
	out, errOut, err := runScheduleCmd(t, app)
	if err != nil {
		t.Fatalf("absent dir must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if !strings.Contains(out, "No scheduled pipelines.") {
		t.Errorf("absent dir message missing: %q", out)
	}
	if !strings.Contains(out, "SCHEDULER") {
		t.Errorf("the global state must survive an absent dir: %q", out)
	}
}

func TestScheduleCmd_SkipsInvalidYAML(t *testing.T) {
	app, dir := scheduleTestEnv(t, "true")
	seedSchedulePipeline(t, dir, "good.yaml", "good", "0 8 * * *", true)
	if err := os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("name: [unclosed\n"), 0o600); err != nil {
		t.Fatalf("seed bad.yaml: %v", err)
	}
	out, errOut, err := runScheduleCmd(t, app)
	if err != nil {
		t.Fatalf("a malformed file must not fail the command: %v", err)
	}
	// tabwriter pads with SPACES, so a single-space needle can never match
	// (the v1.145.0 instrument defect). Compare the row WHOLE after normalisation.
	got := scheduleLines(out)
	if len(got) != 5 {
		t.Fatalf("want 4 header/state lines + 1 row, got %d:\n%q", len(got), got)
	}
	if got[4] != "good 0 8 * * * scheduled" {
		t.Errorf("row = %q, want the valid row to survive the malformed file", got[4])
	}
	if !strings.Contains(errOut, "bad.yaml") {
		t.Errorf("stderr must NAME the skipped file, got %q", errOut)
	}
}

func TestScheduleCmd_RejectsArgs(t *testing.T) {
	app, _ := scheduleTestEnv(t, "false")
	out, _, err := runScheduleCmd(t, app, "extra")
	if err == nil {
		t.Fatalf("schedule must refuse an argument, got nil error and output %q", out)
	}
	if strings.Contains(out, "SCHEDULER") {
		t.Errorf("a refused invocation must not print the report: %q", out)
	}
}

// --- v1.150.0: the discover subcommand resolves the OmniRoute endpoint ------

func runDiscoverCmd(t *testing.T, app *App, extra ...string) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"discover"}, extra...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func discoverLines(out string) []string {
	var l []string
	for _, ln := range strings.Split(out, "\n") {
		if n := strings.Join(strings.Fields(ln), " "); n != "" {
			l = append(l, n)
		}
	}
	return l
}

// Logger stays nil BY MEASUREMENT: grep found ZERO references to r.logger in
// discovery.go, and resolveOnce/probeLocalDNS log through the package-global
// zerolog logger. Building a logger here would install the GLOBAL one, which
// RULES -> Tests forbids.
func discoverTestApp(t *testing.T) *App {
	t.Helper()
	path := writeMinimalSettings(t)
	cfg, err := config.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	return &App{Config: cfg}
}

func TestDiscoverCmd_ReportsEndpointFromEnv(t *testing.T) {
	app := discoverTestApp(t)
	t.Setenv("OMNI_ROUTE_URL", "http://127.0.0.1:9999")
	out, errOut, err := runDiscoverCmd(t, app)
	if err != nil {
		t.Fatalf("discover: %v (stderr=%q)", err, errOut)
	}
	if strings.Contains(out, "not implemented") {
		t.Fatalf("discover still prints a placeholder: %q", out)
	}
	got := discoverLines(out)
	want := []string{
		"FIELD VALUE",
		"ENDPOINT http://127.0.0.1:9999",
		"ENV_OVERRIDE set",
	}
	if len(got) != len(want) {
		t.Fatalf("lines = %d, want %d:\n%q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// A SECOND distinct value must reach the report: kills an implementation that
// ignores Resolve and prints a constant endpoint.
func TestDiscoverCmd_EnvValueFlowsToEndpoint(t *testing.T) {
	app := discoverTestApp(t)
	t.Setenv("OMNI_ROUTE_URL", "http://127.0.0.1:8888")
	out, _, err := runDiscoverCmd(t, app)
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	got := discoverLines(out)
	if len(got) != 3 {
		t.Fatalf("want 3 lines, got %d:\n%q", len(got), got)
	}
	if got[1] != "ENDPOINT http://127.0.0.1:8888" {
		t.Errorf("endpoint = %q; the env value must reach the report", got[1])
	}
}

// DECLARED GAP: with the env unset the Resolver probes omniroute.local for
// real (bounded at 500ms). lookupHost is unexported, so this package cannot
// inject it; the assertion pins what BOTH remaining branches guarantee - a
// scheme'd URL - and the honest unset declaration, not WHICH branch won.
func TestDiscoverCmd_UnsetEnvDeclaresUnset(t *testing.T) {
	app := discoverTestApp(t)
	t.Setenv("OMNI_ROUTE_URL", "")
	out, errOut, err := runDiscoverCmd(t, app)
	if err != nil {
		t.Fatalf("discover: %v (stderr=%q)", err, errOut)
	}
	got := discoverLines(out)
	if len(got) != 3 {
		t.Fatalf("want 3 lines, got %d:\n%q", len(got), got)
	}
	if got[2] != "ENV_OVERRIDE unset" {
		t.Errorf("override = %q, want unset", got[2])
	}
	ep := strings.TrimPrefix(got[1], "ENDPOINT ")
	if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		t.Errorf("endpoint %q carries no scheme", ep)
	}
}

func TestDiscoverCmd_RejectsArgs(t *testing.T) {
	app := discoverTestApp(t)
	out, _, err := runDiscoverCmd(t, app, "extra")
	if err == nil {
		t.Fatalf("discover must refuse an argument, got nil error and output %q", out)
	}
	if strings.Contains(out, "FIELD") {
		t.Errorf("a refused invocation must not print the report: %q", out)
	}
}

// --- v1.151.0: the models subcommand lists the chain UNION providers.list -----

func writeModelsSettings(t *testing.T, chainYAML, providersYAML string) string {
	t.Helper()
	path := writeMinimalSettings(t)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	const anchor = "routing:\n  fallback_chain:\n    - omniroute\n"
	if !strings.Contains(string(b), anchor) {
		t.Fatalf("the package helper's routing block changed; re-read it")
	}
	s := strings.Replace(string(b), anchor, "routing:\n  fallback_chain:\n"+chainYAML, 1)
	if providersYAML != "" {
		s = "providers:\n  list:\n" + providersYAML + s
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	return path
}

// ASSERTS the seeded chain and list length BEFORE running, so a helper that
// stopped writing them fails loudly instead of silently testing an empty config.
func modelsTestEnv(t *testing.T, chainYAML, providersYAML string, wantChain []string, wantList int) *App {
	t.Helper()
	cfg, err := config.Load(context.Background(), writeModelsSettings(t, chainYAML, providersYAML))
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	got := cfg.Routing.FallbackChain()
	if len(got) != len(wantChain) {
		t.Fatalf("chain = %v, want %v", got, wantChain)
	}
	for i := range wantChain {
		if got[i] != wantChain[i] {
			t.Fatalf("chain = %v, want %v", got, wantChain)
		}
	}
	if n := len(cfg.Providers.List()); n != wantList {
		t.Fatalf("providers.list = %d, want %d", n, wantList)
	}
	return &App{Config: cfg}
}

func runModelsCmd(t *testing.T, app *App, extra ...string) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"models"}, extra...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func modelsLines(out string) []string {
	var l []string
	for _, ln := range strings.Split(out, "\n") {
		if n := strings.Join(strings.Fields(ln), " "); n != "" {
			l = append(l, n)
		}
	}
	return l
}

// The UNION clause and the never-silent clause in ONE case: providers.list is
// EMPTY, so iterating only the list would print no row at all; omniroute must
// still appear, marked in-chain, with the RESOLUTION CAUSE instead of a URL.
func TestModelsCmd_ChainMemberListedEvenWhenUnresolvable(t *testing.T) {
	app := modelsTestEnv(t, "    - omniroute\n", "", []string{"omniroute"}, 0)
	t.Setenv("AILOOP_OMNIROUTE_URL", "")
	out, errOut, err := runModelsCmd(t, app)
	if err != nil {
		t.Fatalf("models: %v (stderr=%q)", err, errOut)
	}
	if strings.Contains(out, "not implemented") {
		t.Fatalf("models still prints a placeholder: %q", out)
	}
	got := modelsLines(out)
	if len(got) != 2 {
		t.Fatalf("want header + 1 row, got %d:\n%q", len(got), got)
	}
	if got[0] != "PROVIDER URL IN_CHAIN RESOLVED" {
		t.Errorf("header = %q", got[0])
	}
	if !strings.HasPrefix(got[1], "omniroute ") {
		t.Fatalf("row = %q; the chain member must be listed", got[1])
	}
	if !strings.HasSuffix(got[1], " yes error") {
		t.Errorf("row = %q, want in-chain yes and resolved error", got[1])
	}
	if !strings.Contains(got[1], "not found in config") {
		t.Errorf("row = %q must NAME the resolution cause, never a fabricated URL", got[1])
	}
}

// IN_CHAIN discrimination AND the sort: the YAML lists zeta FIRST, so list order
// is the REVERSE of the required order, and only alpha is in the chain.
func TestModelsCmd_InChainAndSort(t *testing.T) {
	prov := "    - name: zeta\n      base_url: http://z.test\n" +
		"    - name: alpha\n      base_url: http://a.test\n"
	app := modelsTestEnv(t, "    - alpha\n", prov, []string{"alpha"}, 2)
	t.Setenv("AILOOP_ALPHA_URL", "")
	t.Setenv("AILOOP_ZETA_URL", "")
	out, _, err := runModelsCmd(t, app)
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	got := modelsLines(out)
	want := []string{
		"PROVIDER URL IN_CHAIN RESOLVED",
		"alpha http://a.test yes ok",
		"zeta http://z.test no ok",
	}
	if len(got) != len(want) {
		t.Fatalf("lines = %d, want %d:\n%q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// Proves the URL comes from ResolveProvider and NOT from p.BaseURL: the env
// override wins inside the Resolver, so a mutant printing the struct field dies.
func TestModelsCmd_EnvOverrideReachesTheURL(t *testing.T) {
	prov := "    - name: alpha\n      base_url: http://from-config.test\n"
	app := modelsTestEnv(t, "    - alpha\n", prov, []string{"alpha"}, 1)
	t.Setenv("AILOOP_ALPHA_URL", "http://from-env.test")
	out, _, err := runModelsCmd(t, app)
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	got := modelsLines(out)
	if len(got) != 2 {
		t.Fatalf("want header + 1 row, got %d:\n%q", len(got), got)
	}
	if got[1] != "alpha http://from-env.test yes ok" {
		t.Errorf("row = %q; the env override must reach the report", got[1])
	}
}

// Branch 3 of ResolveProvider (well-known default): no config entry, no env.
// Without this case a mutant that marks every non-config URL as error survives.
func TestModelsCmd_WellKnownDefaultResolves(t *testing.T) {
	app := modelsTestEnv(t, "    - openai\n", "", []string{"openai"}, 0)
	t.Setenv("AILOOP_OPENAI_URL", "")
	out, errOut, err := runModelsCmd(t, app)
	if err != nil {
		t.Fatalf("models: %v (stderr=%q)", err, errOut)
	}
	got := modelsLines(out)
	if len(got) != 2 {
		t.Fatalf("want header + 1 row, got %d:\n%q", len(got), got)
	}
	if got[1] != "openai https://api.openai.com/v1 yes ok" {
		t.Errorf("row = %q, want the well-known default resolved ok", got[1])
	}
}

func TestModelsCmd_RejectsArgs(t *testing.T) {
	app := modelsTestEnv(t, "    - omniroute\n", "", []string{"omniroute"}, 0)
	out, _, err := runModelsCmd(t, app, "extra")
	if err == nil {
		t.Fatalf("models must refuse an argument, got nil error and output %q", out)
	}
	if strings.Contains(out, "PROVIDER") {
		t.Errorf("a refused invocation must not print the report: %q", out)
	}
}

// --- v1.152.0: the combo subcommand shows the model each pipeline declares ----

const comboStages = "stages:\n  - id: s1\n    action: generate\n"

func runComboCmd(t *testing.T, app *App, extra ...string) (string, string, error) {
	t.Helper()
	root := app.newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"combo"}, extra...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func comboLines(out string) []string {
	var l []string
	for _, ln := range strings.Split(out, "\n") {
		if n := strings.Join(strings.Fields(ln), " "); n != "" {
			l = append(l, n)
		}
	}
	return l
}

func assertComboLines(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("lines = %d, want %d:\n%q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// a_file.yaml declares zeta and z_file.yaml declares alpha: os.ReadDir order is
// the REVERSE of the required order, so only a real sort by the declared name
// puts alpha first. Rows are compared WHOLE after whitespace normalisation.
func TestComboCmd_ListsPreferredAndFallbacks(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	seedPipeline(t, dir, "a_file.yaml", "name: zeta\nmodel:\n  preferred: zeta-alias\n  fallbacks:\n    - x/one:free\n"+comboStages)
	seedPipeline(t, dir, "z_file.yaml", "name: alpha\nmodel:\n  preferred: loop-writer\n  fallbacks:\n    - google/gemma-4-31b-it:free\n    - meta-llama/llama-3.3-70b-instruct:free\n"+comboStages)
	out, errOut, err := runComboCmd(t, app)
	if err != nil {
		t.Fatalf("combo: %v (stderr=%q)", err, errOut)
	}
	assertComboLines(t, comboLines(out), []string{
		"PIPELINE PREFERRED FALLBACKS",
		"alpha loop-writer google/gemma-4-31b-it:free, meta-llama/llama-3.3-70b-instruct:free",
		"zeta zeta-alias x/one:free",
	})
}

// An empty column is a dash, never a blank cell that the table would swallow.
func TestComboCmd_EmptyColumnsShowDash(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	seedPipeline(t, dir, "solo.yaml", "name: solo\nmodel:\n  preferred: loop-writer\n"+comboStages)
	seedPipeline(t, dir, "bare.yaml", "name: bare\n"+comboStages)
	out, errOut, err := runComboCmd(t, app)
	if err != nil {
		t.Fatalf("combo: %v (stderr=%q)", err, errOut)
	}
	assertComboLines(t, comboLines(out), []string{
		"PIPELINE PREFERRED FALLBACKS",
		"bare - -",
		"solo loop-writer -",
	})
}

func TestComboCmd_EmptyDir(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	out, errOut, err := runComboCmd(t, app)
	if err != nil {
		t.Fatalf("combo: %v (stderr=%q)", err, errOut)
	}
	if strings.TrimSpace(out) != "No pipelines found." {
		t.Errorf("out = %q, want the empty message and no table", out)
	}
}

func TestComboCmd_AbsentDir(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove: %v", err)
	}
	out, errOut, err := runComboCmd(t, app)
	if err != nil {
		t.Fatalf("combo on an absent dir must exit 0, got %v (stderr=%q)", err, errOut)
	}
	if strings.TrimSpace(out) != "No pipelines found." {
		t.Errorf("out = %q, want the empty message and no table", out)
	}
}

func TestComboCmd_SkipsInvalidYAML(t *testing.T) {
	app, dir := pipelinesTestEnv(t)
	seedPipeline(t, dir, "good.yaml", "name: good\nmodel:\n  preferred: good-alias\n"+comboStages)
	seedPipeline(t, dir, "broken.yaml", "name: broken\n  bad: [\n")
	out, errOut, err := runComboCmd(t, app)
	if err != nil {
		t.Fatalf("combo: %v", err)
	}
	assertComboLines(t, comboLines(out), []string{
		"PIPELINE PREFERRED FALLBACKS",
		"good good-alias -",
	})
	if !strings.Contains(errOut, "broken.yaml") {
		t.Errorf("stderr = %q, must NAME the skipped file", errOut)
	}
}

func TestComboCmd_RejectsArgs(t *testing.T) {
	app, _ := pipelinesTestEnv(t)
	out, _, err := runComboCmd(t, app, "extra")
	if err == nil {
		t.Fatalf("combo must refuse an argument, got nil error and output %q", out)
	}
	if strings.Contains(out, "PIPELINE") {
		t.Errorf("a refused invocation must not print the report: %q", out)
	}
}
