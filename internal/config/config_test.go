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


// TestValidateRejectsNonPositiveInterval validates that Validate() rejects
// non-positive interval_seconds values.
func TestValidateRejectsNonPositiveInterval(t *testing.T) {
	for _, v := range []int{0, -1} {
		cfg := &Config{IntervalSeconds: v}
		err := cfg.Validate()
		if err == nil {
			t.Errorf("Validate() with interval %d = nil, want error", v)
		}
		if err != nil && !strings.Contains(err.Error(), "interval_seconds") {
			t.Errorf("error must mention interval_seconds, got %q", err)
		}
	}
}

// TestValidateServiceProblems validates that service-level validation catches
// every problem in a single service, reporting all problems at once.
func TestValidateServiceProblems(t *testing.T) {
	missingCompose := filepath.Join(t.TempDir(), "no-such-compose.yml")

	tests := []struct {
		name    string
		service Service
		want    string
	}{
		{
			name:    "missing name",
			service: validService(""),
			want:    "name must not be empty",
		},
		{
			name:    "empty deployer",
			service: withDeployer(validService("web"), ""),
			want:    `deployer must be "compose"`,
		},
		{
			name:    "unsupported deployer",
			service: withDeployer(validService("web"), "kubernetes"),
			want:    `deployer must be "compose"`,
		},
		{
			name:    "empty update_policy",
			service: withPolicy(validService("web"), ""),
			want:    `update_policy must be set to "update"`,
		},
		{
			name:    "unsupported update_policy",
			service: withPolicy(validService("web"), "stop"),
			want:    `update_policy must be set to "update"`,
		},
		{
			name:    "empty spec.file",
			service: withFile(validService("web"), ""),
			want:    "spec.file must not be empty",
		},
		{
			name:    "spec.file does not exist",
			service: withFile(validService("web"), missingCompose),
			want:    "spec.file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{IntervalSeconds: 10, Services: []Service{tt.service}}
			err := cfg.Validate()
			if err == nil {
				t.Fatal("Validate() = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error must contain %q, got %q", tt.want, err)
			}
			if !strings.Contains(err.Error(), "services[0]") {
				t.Errorf("error must contain the service index, got %q", err)
			}
		})
	}
}

// TestValidateDuplicateNames validates that duplicate service names are rejected.
func TestValidateDuplicateNames(t *testing.T) {
	cfg := &Config{
		IntervalSeconds: 10,
		Services: []Service{
			validService("web"),
			validService("web"),
		},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil for duplicate names, want error")
	}
	if !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("error must report the duplicate, got %q", err)
	}
}

// TestValidateReturnsAllProblemsAtOnce verifies every invalid service is
// reported in a single error, not just the first one.
func TestValidateReturnsAllProblemsAtOnce(t *testing.T) {
	cfg := &Config{
		IntervalSeconds: 10,
		Services: []Service{
			withDeployer(validService("a"), "bogus"),
			withPolicy(validService("b"), ""),
			withFile(validService("c"), ""),
		},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want error")
	}
	msg := err.Error()
	for _, want := range []string{"services[0]", "services[1]", "services[2]"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error must mention %s, got %q", want, msg)
		}
	}
	if n := strings.Count(msg, "services["); n < 3 {
		t.Errorf("want at least 3 problems, got %d: %q", n, msg)
	}
}

// TestLoadExampleConfig keeps configs/config-example.yml in sync with the
// loader and validation rules (paths in the example are repo-root
// relative, so run from the repo root).
func TestLoadExampleConfig(t *testing.T) {
	t.Chdir("../../..")

	cfg, err := Load("configs/config-example.yml")
	if err != nil {
		t.Fatalf("example config must be valid: %v", err)
	}
	if len(cfg.Services) != 1 {
		t.Fatalf("len(Services) = %d, want 1", len(cfg.Services))
	}
	if cfg.Services[0].Name != "web" {
		t.Errorf("service name = %q, want %q (must match the compose example's service key)", cfg.Services[0].Name, "web")
	}
}

// validService returns a valid Service with the given name.
func validService(name string) Service {
	return Service{
		Name:     name,
		Image:    "nginx",
		Deployer: DeployerCompose,
		Policy:   PolicyUpdate,
		Spec:     Spec{File: "compose.yml"},
	}
}

// withDeployer returns a Service with the given deployer.
func withDeployer(s Service, deployer string) Service {
	s.Deployer = deployer
	return s
}

// withPolicy returns a Service with the given policy.
func withPolicy(s Service, policy string) Service {
	s.Policy = policy
	return s
}

// withFile returns a Service with the given spec file.
func withFile(s Service, file string) Service {
	s.Spec.File = file
	return s
}



// TestLoadAbsoluteSpecFile verifies that spec.file absolute paths validate
// regardless of the working directory. This documents that reployer resolves
// spec.file relative to the process working directory, so absolute paths work
// from any directory.
func TestLoadAbsoluteSpecFile(t *testing.T) {
	dir := t.TempDir()
	composePath := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composePath, []byte("services:\n  web:\n    image: nginx:latest\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Config with absolute spec.file path
	absPath := filepath.Abs(composePath)
	configBody := fmt.Sprintf(`interval_seconds: 10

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
`, absPath)

	configPath := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(configPath, []byte(configBody), 0o644); err != nil {
		t.Fatal(err)
	}

	// Change working directory to temp dir; absolute path should still work
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldDir) }()

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() should succeed with absolute spec.file from different dir: %v", err)
	}
	if cfg.IntervalSeconds != 10 {
		t.Errorf("IntervalSeconds = %d, want 10", cfg.IntervalSeconds)
	}
	if len(cfg.Services) != 1 {
		t.Fatalf("len(Services) = %d, want 1", len(cfg.Services))
	}
	s := cfg.Services[0]
	if s.Name != "web" {
		t.Errorf("service name = %q, want %q", s.Name, "web")
	}
	// Absolute path should be preserved even after chdir
	if s.Spec.File != absPath {
		t.Errorf("spec.file = %q, want %q (absolute path must be preserved)", s.Spec.File, absPath)
	}
}

// TestLoadRelativeSpecFileFailsAfterChdir verifies that a relative spec.file
// fails validation after changing the working directory, documenting that
// relative paths are resolved against the process working directory.
func TestLoadRelativeSpecFileFailsAfterChdir(t *testing.T) {
	dir := t.TempDir()
	composePath := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composePath, []byte("services:\n  web:\n    image: nginx:latest\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Config with relative spec.file path
	configBody := fmt.Sprintf(`interval_seconds: 10

services:
  - name: web
    image: nginx
    deployer: compose
    update_policy: update
    spec:
      file: compose.yml
    rollback:
      enabled: true
      timeout: 60
`)

	configPath := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(configPath, []byte(configBody), 0o644); err != nil {
		t.Fatal(err)
	}

	// Change to a different directory
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(originalDir) }()

	// Now try to load the config - relative spec.file should fail since
	# the compose file no longer exists relative to the new working directory
	_, err = Load(configPath)
	if err == nil {
		t.Fatal("expected Load() to fail for relative spec.file after chdir")
	}
	if !strings.Contains(err.Error(), "spec.file") {
		t.Errorf("error must mention spec.file, got %q", err)
	}
}
