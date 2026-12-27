package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func writeSecretsFixture(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "runtime")
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	secretsPath := filepath.Join(dataDir, "secrets.yaml")
	if err := os.WriteFile(secretsPath, []byte(content), mode); err != nil {
		t.Fatalf("write secrets: %v", err)
	}
	settings := minimalSettings(dataDir) + fmt.Sprintf("  secrets_file: %q\nlogging:\n  file: %q\n",
		secretsPath, filepath.Join(dataDir, "logs", "ai_loop.log"))
	return writeSettingsFile(t, settings)
}

func TestLoad_SecretsLoaded(t *testing.T) {
	path := writeSecretsFixture(t, "AILOOP_TEST_API_KEY: sk-***\nAILOOP_GITHUB_PAT: ghp_***\n", 0o600)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := cfg.Secrets()
	if got["AILOOP_TEST_API_KEY"] != "sk-***" || got["AILOOP_GITHUB_PAT"] != "ghp_***" {
		t.Fatalf("Secrets() = %v, want the two placeholder keys", got)
	}
}

func TestLoad_SecretsDefensiveCopy(t *testing.T) {
	path := writeSecretsFixture(t, "AILOOP_TEST_API_KEY: sk-***\n", 0o600)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Secrets()["AILOOP_TEST_API_KEY"] = "tampered"
	if cfg.Secrets()["AILOOP_TEST_API_KEY"] != "sk-***" {
		t.Fatal("Secrets() must return a defensive copy")
	}
}

func TestLoad_SecretsAbsentIsNoop(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "runtime")
	settings := minimalSettings(dataDir) + fmt.Sprintf("  secrets_file: %q\nlogging:\n  file: %q\n",
		filepath.Join(dataDir, "absent-secrets.yaml"), filepath.Join(dataDir, "logs", "ai_loop.log"))
	cfg, err := Load(context.Background(), writeSettingsFile(t, settings))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Secrets()) != 0 {
		t.Fatalf("Secrets() = %v, want empty when file absent", cfg.Secrets())
	}
}

func TestLoad_SecretsMalformed(t *testing.T) {
	path := writeSecretsFixture(t, ":\n\t[", 0o600)
	if _, err := Load(context.Background(), path); err == nil {
		t.Fatal("expected parse error for malformed secrets YAML")
	}
}

func TestLoad_SecretsNonStringValue(t *testing.T) {
	path := writeSecretsFixture(t, "AILOOP_TEST_API_KEY: 12345\n", 0o600)
	if _, err := Load(context.Background(), path); err == nil {
		t.Fatal("expected error for non-string secret value")
	}
}

func TestLoad_SecretsNullValue(t *testing.T) {
	path := writeSecretsFixture(t, "AILOOP_TEST_API_KEY: null\n", 0o600)
	if _, err := Load(context.Background(), path); err == nil {
		t.Fatal("expected error for null secret value")
	}
}

// Guard against over-rejection: a QUOTED numeric is a legitimate string secret.
func TestLoad_SecretsQuotedNumericIsString(t *testing.T) {
	path := writeSecretsFixture(t, "AILOOP_NUMERIC_KEY: \"12345\"\n", 0o600)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v (quoted numeric must be accepted as a string)", err)
	}
	if cfg.Secrets()["AILOOP_NUMERIC_KEY"] != "12345" {
		t.Fatalf("Secrets() = %v, want 12345", cfg.Secrets())
	}
}

func TestSecretOrEnv_EnvWins(t *testing.T) {
	t.Setenv("AILOOP_PRECEDENCE_KEY", "sk-***")
	path := writeSecretsFixture(t, "AILOOP_PRECEDENCE_KEY: sk-***\n", 0o600)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.SecretOrEnv("AILOOP_PRECEDENCE_KEY"); got != "sk-***" {
		t.Fatalf("SecretOrEnv = %q, want sk-*** (env must win)", got)
	}
}

func TestSecretOrEnv_FileFillsGap(t *testing.T) {
	t.Setenv("AILOOP_FILE_ONLY_KEY", "")
	path := writeSecretsFixture(t, "AILOOP_FILE_ONLY_KEY: sk-***\n", 0o600)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.SecretOrEnv("AILOOP_FILE_ONLY_KEY"); got != "sk-***" {
		t.Fatalf("SecretOrEnv = %q, want sk-*** (file must fill the gap)", got)
	}
}

func TestSecretOrEnv_AbsentEverywhere(t *testing.T) {
	t.Setenv("AILOOP_NOWHERE_KEY", "")
	path := writeSecretsFixture(t, "AILOOP_OTHER_KEY: sk-***\n", 0o600)
	cfg, err := Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.SecretOrEnv("AILOOP_NOWHERE_KEY"); got != "" {
		t.Fatalf("SecretOrEnv = %q, want empty", got)
	}
	if got := cfg.SecretOrEnv(""); got != "" {
		t.Fatalf("SecretOrEnv(\"\") = %q, want empty", got)
	}
}

func TestSaveSecrets_Creates0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	names, err := SaveSecrets(context.Background(), path, map[string]string{"AILOOP_TEST_API_KEY": "sk-***"})
	if err != nil {
		t.Fatalf("SaveSecrets: %v", err)
	}
	if len(names) != 1 || names[0] != "AILOOP_TEST_API_KEY" {
		t.Fatalf("names = %v, want [AILOOP_TEST_API_KEY]", names)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %04o, want 0600 (G2.5)", info.Mode().Perm())
	}
}

func TestSaveSecrets_Merges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	ctx := context.Background()
	if _, err := SaveSecrets(ctx, path, map[string]string{"AILOOP_FIRST_KEY": "sk-***"}); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := SaveSecrets(ctx, path, map[string]string{"AILOOP_SECOND_KEY": "sk-***"}); err != nil {
		t.Fatalf("second: %v", err)
	}
	names, err := SecretNames(ctx, path)
	if err != nil {
		t.Fatalf("SecretNames: %v", err)
	}
	if len(names) != 2 || names[0] != "AILOOP_FIRST_KEY" || names[1] != "AILOOP_SECOND_KEY" {
		t.Fatalf("names = %v, want both, sorted", names)
	}
}

func TestSaveSecrets_RejectsBadName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	if _, err := SaveSecrets(context.Background(), path, map[string]string{"lowercase": "sk-***"}); err == nil {
		t.Fatal("expected error for a non UPPER_SNAKE name")
	}
}

func TestSaveSecrets_RejectsEmptyValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	if _, err := SaveSecrets(context.Background(), path, map[string]string{"AILOOP_TEST_API_KEY": ""}); err == nil {
		t.Fatal("expected error for an empty value")
	}
}

// The writer must quote numeric-looking strings so the loader's string-only
// gate accepts what the writer produced.
func TestSaveSecrets_NumericStringRoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.yaml")
	ctx := context.Background()
	if _, err := SaveSecrets(ctx, path, map[string]string{"AILOOP_NUMERIC_KEY": "12345"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	settings := minimalSettings(dir) + fmt.Sprintf("  secrets_file: %q\nlogging:\n  file: %q\n",
		path, filepath.Join(dir, "logs", "ai_loop.log"))
	cfg, err := Load(ctx, writeSettingsFile(t, settings))
	if err != nil {
		t.Fatalf("Load: %v (writer must quote numeric-looking strings)", err)
	}
	if cfg.Secrets()["AILOOP_NUMERIC_KEY"] != "12345" {
		t.Fatalf("round-trip = %q, want 12345", cfg.Secrets()["AILOOP_NUMERIC_KEY"])
	}
}
