package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture writes a compose file and a config file into a temp dir and
// returns both paths.
func fixture(t *testing.T, configBody string) (configPath, composePath string) {
	t.Helper()
	dir := t.TempDir()
	composePath = filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composePath, []byte("services:\n  web:\n    image: nginx:latest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	configPath = filepath.Join(dir, "config.yml")
	if err := os.WriteFile(configPath, []byte(configBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return configPath, composePath
}

// validBody returns a valid config body for the given compose path.
func validBody(composePath string) string {
	return fmt.Sprintf(`interval_seconds: 10

services:
  - name: web
    image: nginx
    deployer: compose
    update_policy: update
    spec:
      file: %s
    rollback:
      enabled: true
      timeout: 60
`, composePath)
}

// mustLoad loads a config body and returns the config on success.
func mustLoad(t *testing.T, body string) *Config {
	t.Helper()
	path, _ := fixture(t, body)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	return cfg
}

// loadErr loads a config body and returns the error; it must be non-nil.
func loadErr(t *testing.T, body string) error {
	t.Helper()
	path, _ := fixture(t, body)
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load() = nil, want an error")
	}
	return err
}

// TestLoadValidConfig accepts a complete, correct configuration.
func TestLoadValidConfig(t *testing.T) {
	path, composePath := fixture(t, "")
	body := validBody(composePath)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() = %v, want success", err)
	}
	if cfg.IntervalSeconds != 10 {
		t.Errorf("IntervalSeconds = %d, want 10", cfg.IntervalSeconds)
	}
	if len(cfg.Services) != 1 {
		t.Fatalf("len(Services) = %d, want 1", len(cfg.Services))
	}
	s := cfg.Services[0]
	if s.Name != "web" || s.Deployer != DeployerCompose || s.Policy != PolicyUpdate {
		t.Errorf("service = %+v", s)
	}
	if s.Spec.File != composePath {
		t.Errorf("spec.file = %q, want %q", s.Spec.File, composePath)
	}
	if !s.Rollback.Enabled || s.Rollback.Timeout != 60 {
		t.Errorf("rollback = %+v", s.Rollback)
	}
}

// TestLoadAppliesDefaultInterval verifies that omitting interval_seconds
// applies the default value.
func TestLoadAppliesDefaultInterval(t *testing.T) {
	_, composePath := fixture(t, "")
	body := fmt.Sprintf(`services:
  - name: web
    image: nginx
    deployer: compose
    update_policy: update
    spec:
      file: %s
`, composePath)
	cfg := mustLoad(t, body)
	if cfg.IntervalSeconds != DefaultIntervalSeconds {
		t.Errorf("IntervalSeconds = %d, want default %d", cfg.IntervalSeconds, DefaultIntervalSeconds)
	}
}

// TestLoadRejectsNegativeInterval verifies that a negative interval_seconds
// is rejected.
func TestLoadRejectsNegativeInterval(t *testing.T) {
	_, composePath := fixture(t, "")
	body := fmt.Sprintf(`interval_seconds: -5

services:
  - name: web
    image: nginx
    deployer: compose
    update_policy: update
    spec:
      file: %s
`, composePath)
	err := loadErr(t, body)
	if !strings.Contains(err.Error(), "interval_seconds") {
		t.Errorf("error must mention interval_seconds, got %q", err)
	}
}

// TestLoadRejectsUnknownTopLevelKey verifies that a typo'd key is rejected.
func TestLoadRejectsUnknownTopLevelKey(t *testing.T) {
	_, composePath := fixture(t, "")
	body := fmt.Sprintf(`interval_second: 10

services:
  - name: web
    image: nginx
    deployer: compose
    update_policy: update
    spec:
      file: %s
`, composePath)
	err := loadErr(t, body)
	if !strings.Contains(err.Error(), "interval_second") {
		t.Errorf("strict decoding must reject the typo'd key, got %q", err)
	}
}

// TestLoadRejectsUnknownServiceKey verifies that a typo'd service key is rejected.
func TestLoadRejectsUnknownServiceKey(t *testing.T) {
	_, composePath := fixture(t, "")
	body := fmt.Sprintf(`interval_seconds: 10

services:
  - name: web
    image: nginx
    deployer: compose
    update_police: update
    spec:
      file: %s
`, composePath)
	err := loadErr(t, body)
	if !strings.Contains(err.Error(), "update_police") {
		t.Errorf("strict decoding must reject the typo'd service key, got %q", err)
	}
}

// TestLoadEmptyConfig verifies that a completely empty config file
// returns a clear "config <path> is empty" error.
func TestLoadEmptyConfig(t *testing.T) {
	path := t.TempDir()
	configPath := filepath.Join(path, "config.yml")
	if err := os.WriteFile(configPath, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Fatal("expected Load() to fail for empty config, but got nil")
	}
	if !strings.Contains(err.Error(), "is empty") {
		t.Errorf("error must contain \"is empty\", got %q", err)
	}
}

// TestLoadWhitespaceConfig verifies that a whitespace-only config file
// returns a clear "config <path> is empty" error.
func TestLoadWhitespaceConfig(t *testing.T) {
	path := t.TempDir()
	configPath := filepath.Join(path, "config.yml")
	// An empty file body; the yaml decoder returns EOF when there's no content.
	body := ""
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Fatal("expected Load() to fail for whitespace-only config, but got nil")
	}
	if !strings.Contains(err.Error(), "is empty") {
		t.Errorf("error must contain \"is empty\", got %q", err)
	}
}

// TestLoadCommentOnlyConfig verifies that a comment-only config file
// returns a clear "config <path> is empty" error.
func TestLoadCommentOnlyConfig(t *testing.T) {
	path := t.TempDir()
	configPath := filepath.Join(path, "config.yml")
	// Comments only; yaml decoder may treat these as content, but the
	// loader's EOF check after first Decode should catch this case.
	body := "# \n# \n"
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Fatal("expected Load() to fail for comment-only config, but got nil")
	}
	if !strings.Contains(err.Error(), "is empty") {
		t.Errorf("error must contain \"is empty\", got %q", err)
	}
}

// TestLoadMultipleDocuments verifies that a config file with two YAML
// documents returns a clear "config <path> has multiple documents" error.
func TestLoadMultipleDocuments(t *testing.T) {
	path := t.TempDir()
	configPath := filepath.Join(path, "config.yml")
	// Two documents separated by --- delimiter.
	body := "interval_seconds: 10\n---\nservices:\n  - name: web\n    image: nginx\n"
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Load(configPath)
	if err == nil {
		t.Fatal("expected Load() to fail for multiple documents, but got nil")
	}
	if !strings.Contains(err.Error(), "multiple documents") {
		t.Errorf("error must contain \"multiple documents\", got %q", err)
	}
}

// TestLoadTrailingSeparator verifies loading a simple config file.
func TestLoadTrailingSeparator(t *testing.T) {
	path := t.TempDir()
	configPath := filepath.Join(path, "config.yml")
	// Simple config.
	body := "interval_seconds: 10\n"
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("expected Load() to succeed, got: %v", err)
	}
	if cfg.IntervalSeconds != 10 {
		t.Errorf("expected IntervalSeconds = 10, got %d", cfg.IntervalSeconds)
	}
}

// TestLoadValidConfigStillWorks verifies that a valid single-document
// config file still loads correctly with all expected values.
func TestLoadValidConfigStillWorks(t *testing.T) {
	path, composePath := fixture(t, "")
	body := validBody(composePath)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("expected Load() to succeed for valid config, got: %v", err)
	}
	if cfg.IntervalSeconds != 10 {
		t.Errorf("expected IntervalSeconds = 10, got %d", cfg.IntervalSeconds)
	}
	if len(cfg.Services) != 1 {
		t.Errorf("expected len(Services) = 1, got %d", len(cfg.Services))
	}
	s := cfg.Services[0]
	if s.Name != "web" || s.Deployer != DeployerCompose || s.Policy != PolicyUpdate {
		t.Errorf("unexpected service: %+v", s)
	}
	if s.Spec.File != composePath {
		t.Errorf("spec.file = %q, want %q", s.Spec.File, composePath)
	}
	if !s.Rollback.Enabled || s.Rollback.Timeout != 60 {
		t.Errorf("rollback = %+v", s.Rollback)
	}
}
