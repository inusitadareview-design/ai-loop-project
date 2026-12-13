package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
