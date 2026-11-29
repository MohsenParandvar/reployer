package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/MohsenParandvar/reployer/internal/config"
	"github.com/MohsenParandvar/reployer/internal/errs"
)

// stubDeploy replaces the deploy function variables for the duration of a
// test.
func stubDeploy(t *testing.T, deploy func(context.Context, config.Service, *slog.Logger) error) {
	t.Helper()
	orig := deployComposeService
	t.Cleanup(func() { deployComposeService = orig })
	deployComposeService = deploy
}

func testService(name, deployer, policy string) config.Service {
	return config.Service{
		Name:     name,
		Image:    name,
		Deployer: deployer,
		Policy:   policy,
		Spec:     config.Spec{File: "compose.yml"},
	}
}

func testLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func TestCheckRunsAllServices(t *testing.T) {
	cfg := &config.Config{Services: []config.Service{
		testService("a", config.DeployerCompose, config.PolicyUpdate),
		testService("b", config.DeployerCompose, config.PolicyUpdate),
		testService("c", config.DeployerCompose, config.PolicyUpdate),
	}}
	var called []string
	stubDeploy(t, func(_ context.Context, svc config.Service, _ *slog.Logger) error {
		called = append(called, svc.Name)
		return nil
	})

	var buf bytes.Buffer
	if err := New(cfg, testLogger(&buf)).Check(context.Background()); err != nil {
		t.Fatalf("Check() = %v, want nil", err)
	}
	if strings.Join(called, ",") != "a,b,c" {
		t.Errorf("deployed services = %v, want [a b c]", called)
	}
}

func TestCheckContinuesAfterFailure(t *testing.T) {
	boom := errors.New("boom")
	cfg := &config.Config{Services: []config.Service{
		testService("a", config.DeployerCompose, config.PolicyUpdate),
		testService("b", config.DeployerCompose, config.PolicyUpdate),
		testService("c", config.DeployerCompose, config.PolicyUpdate),
	}}
	var called []string
	stubDeploy(t, func(_ context.Context, svc config.Service, _ *slog.Logger) error {
		called = append(called, svc.Name)
		if svc.Name == "b" {
			return boom
		}
		return nil
	})

	var buf bytes.Buffer
	err := New(cfg, testLogger(&buf)).Check(context.Background())
	if err == nil {
		t.Fatal("Check() must report the failed service")
	}
	if !errors.Is(err, boom) {
		t.Errorf("errors.Is(%v, boom) = false, want true", err)
	}
	if strings.Join(called, ",") != "a,b,c" {
		t.Errorf("one failing service must not stop the others; deployed = %v, want [a b c]", called)
	}
	// The failure must be logged with its service name.
	if !strings.Contains(buf.String(), `"service"=b`) && !strings.Contains(buf.String(), "service=b") {
		t.Errorf("expected a per-service log line, got %q", buf.String())
	}
	// The joined error must name the failing service.
	if !strings.Contains(err.Error(), "b") {
		t.Errorf("joined error must mention the failing service, got %q", err)
	}
}

func TestCheckPreservesFatalDaemonError(t *testing.T) {
	cfg := &config.Config{Services: []config.Service{
		testService("a", config.DeployerCompose, config.PolicyUpdate),
		testService("b", config.DeployerCompose, config.PolicyUpdate),
	}}
	stubDeploy(t, func(_ context.Context, svc config.Service, _ *slog.Logger) error {
		if svc.Name == "a" {
			return fmt.Errorf("%w: connection refused", errs.ErrDockerDaemon)
		}
		return nil
	})

	var buf bytes.Buffer
	err := New(cfg, testLogger(&buf)).Check(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	// The scheduler relies on errors.Is over the joined error to detect a
	// fatal daemon failure.
	if !errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("errors.Is(%v, ErrDockerDaemon) = false, want true", err)
	}
}

func TestCheckCollectsEveryFailure(t *testing.T) {
	errA := errors.New("fail a")
	errB := errors.New("fail b")
	cfg := &config.Config{Services: []config.Service{
		testService("a", config.DeployerCompose, config.PolicyUpdate),
		testService("b", config.DeployerCompose, config.PolicyUpdate),
		testService("c", config.DeployerCompose, config.PolicyUpdate),
	}}
	stubDeploy(t, func(_ context.Context, svc config.Service, _ *slog.Logger) error {
		switch svc.Name {
		case "a":
			return errA
		case "b":
			return errB
		}
		return nil
	})

	var buf bytes.Buffer
	err := New(cfg, testLogger(&buf)).Check(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Errorf("joined error must keep every failure: %v", err)
	}
}

func TestCheckUnknownDeployer(t *testing.T) {
	cfg := &config.Config{Services: []config.Service{
		testService("a", "kubernetes", config.PolicyUpdate),
		testService("b", config.DeployerCompose, config.PolicyUpdate),
	}}
	var called []string
	stubDeploy(t, func(_ context.Context, svc config.Service, _ *slog.Logger) error {
		called = append(called, svc.Name)
		return nil
	})

	var buf bytes.Buffer
	err := New(cfg, testLogger(&buf)).Check(context.Background())
	if err == nil {
		t.Fatal("an unsupported deployer must be an error")
	}
	if !errors.Is(err, errs.ErrUnknownDeployer) {
		t.Errorf("errors.Is(%v, ErrUnknownDeployer) = false, want true", err)
	}
	if !strings.Contains(err.Error(), "kubernetes") {
		t.Errorf("error must name the unsupported deployer, got %q", err)
	}
	// The valid service must still be checked.
	if strings.Join(called, ",") != "b" {
		t.Errorf("deployed = %v, want [b]", called)
	}
}

// TestManualDeployWarnsRollbackIsMonitoringOnly verifies the rollback
// config only reports container status and that this is clearly warned
// about instead of implying a rollback happens.
func TestManualDeployWarnsRollbackIsMonitoringOnly(t *testing.T) {
	svc := testService("web", config.DeployerCompose, config.PolicyUpdate)
	svc.Rollback.Enabled = true
	cfg := &config.Config{Services: []config.Service{svc}}

	stubDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
		return nil
	})
	origHealth := checkContainerHealth
	t.Cleanup(func() { checkContainerHealth = origHealth })
	checkContainerHealth = func(context.Context, string, string) (string, error) {
		return "running", nil
	}

	var buf bytes.Buffer
	if err := New(cfg, testLogger(&buf)).ManualDeploy(context.Background(), "web", ""); err != nil {
		t.Fatalf("ManualDeploy() = %v, want nil", err)
	}

	msg := buf.String()
	if !strings.Contains(msg, "rollback.enabled") {
		t.Errorf("expected a rollback warning, got %q", msg)
	}
	if !strings.Contains(msg, "not implemented") {
		t.Errorf("warning must state rollback is not implemented, got %q", msg)
	}
	// The container status must still be reported.
	if !strings.Contains(msg, "running") {
		t.Errorf("expected the container status to be reported, got %q", msg)
	}
}

func TestCheckRejectsUnknownUpdatePolicy(t *testing.T) {
	cfg := &config.Config{Services: []config.Service{
		testService("a", config.DeployerCompose, "stop"),
		testService("b", config.DeployerCompose, ""),
	}}
	called := 0
	stubDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
		called++
		return nil
	})

	var buf bytes.Buffer
	err := New(cfg, testLogger(&buf)).Check(context.Background())
	if err == nil {
		t.Fatal("an unsupported update_policy must be an error")
	}
	if !errors.Is(err, errs.ErrUnknownUpdatePolicy) {
		t.Errorf("errors.Is(%v, ErrUnknownUpdatePolicy) = false, want true", err)
	}
	if called != 0 {
		t.Errorf("services with an invalid update_policy must not be deployed (called %d times)", called)
	}
}
