package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
