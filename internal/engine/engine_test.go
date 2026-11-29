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

// stubForceDeploy replaces the manual (force) deploy function variable for
// the duration of a test.
func stubForceDeploy(t *testing.T, deploy func(context.Context, config.Service, *slog.Logger) error) {
	t.Helper()
	orig := forceDeployComposeService
	t.Cleanup(func() { forceDeployComposeService = orig })
	forceDeployComposeService = deploy
}

// stubChangeTag replaces the compose tag rewrite function variable for the
// duration of a test.
func stubChangeTag(t *testing.T, change func(file, service, tag string) error) {
	t.Helper()
	orig := changeServiceTag
	t.Cleanup(func() { changeServiceTag = orig })
	changeServiceTag = change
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

	stubForceDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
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

// TestManualDeployAlwaysForceDeploys verifies ManualDeploy goes through the
// digest-free force path and never through the digest-comparing daemon path.
func TestManualDeployAlwaysForceDeploys(t *testing.T) {
	cfg := &config.Config{Services: []config.Service{
		testService("web", config.DeployerCompose, config.PolicyUpdate),
	}}

	daemonCalls := 0
	forced := 0
	stubDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
		daemonCalls++
		return nil
	})
	stubForceDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
		forced++
		return nil
	})

	var buf bytes.Buffer
	if err := New(cfg, testLogger(&buf)).ManualDeploy(context.Background(), "web", ""); err != nil {
		t.Fatalf("ManualDeploy() = %v, want nil", err)
	}
	if forced != 1 {
		t.Errorf("force deploy called %d times, want 1", forced)
	}
	if daemonCalls != 0 {
		t.Errorf("manual deploy must not use the digest-comparing daemon path (called %d times)", daemonCalls)
	}
	if !strings.Contains(buf.String(), "Image deployed") {
		t.Errorf("expected a success log, got %q", buf.String())
	}
}

// TestManualDeployChangesTagBeforeDeploy verifies the tag rewrite happens
// before the deploy and that the success log is only written after both.
func TestManualDeployChangesTagBeforeDeploy(t *testing.T) {
	cfg := &config.Config{Services: []config.Service{
		testService("web", config.DeployerCompose, config.PolicyUpdate),
	}}

	var order []string
	stubChangeTag(t, func(file, service, tag string) error {
		order = append(order, "tag:"+tag)
		return nil
	})
	stubForceDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
		order = append(order, "deploy")
		return nil
	})

	var buf bytes.Buffer
	if err := New(cfg, testLogger(&buf)).ManualDeploy(context.Background(), "web", "1.25"); err != nil {
		t.Fatalf("ManualDeploy() = %v, want nil", err)
	}
	if strings.Join(order, ",") != "tag:1.25,deploy" {
		t.Errorf("call order = %v, want [tag:1.25 deploy]", order)
	}
	if !strings.Contains(buf.String(), "Image deployed") {
		t.Errorf("expected a success log, got %q", buf.String())
	}
}

// TestManualDeployTagFailurePreventsDeploy verifies a failing tag rewrite
// aborts before any deploy happens and no success is logged.
func TestManualDeployTagFailurePreventsDeploy(t *testing.T) {
	boom := errors.New("cannot rewrite compose file")
	cfg := &config.Config{Services: []config.Service{
		testService("web", config.DeployerCompose, config.PolicyUpdate),
	}}

	stubChangeTag(t, func(file, service, tag string) error {
		return boom
	})
	forced := 0
	stubForceDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
		forced++
		return nil
	})

	var buf bytes.Buffer
	err := New(cfg, testLogger(&buf)).ManualDeploy(context.Background(), "web", "1.25")
	if err == nil {
		t.Fatal("ManualDeploy() must report the tag change failure")
	}
	if !errors.Is(err, boom) {
		t.Errorf("errors.Is(%v, boom) = false, want true", err)
	}
	if forced != 0 {
		t.Errorf("a failed tag change must prevent the deploy (called %d times)", forced)
	}
	if strings.Contains(buf.String(), "Image deployed") {
		t.Errorf("nothing was deployed, but the log says so: %q", buf.String())
	}
}

// TestManualDeployFailureIsNotLoggedAsSuccess verifies the success log is
// only written when the deploy itself succeeded.
func TestManualDeployFailureIsNotLoggedAsSuccess(t *testing.T) {
	boom := errors.New("pull failed")
	cfg := &config.Config{Services: []config.Service{
		testService("web", config.DeployerCompose, config.PolicyUpdate),
	}}
	stubForceDeploy(t, func(context.Context, config.Service, *slog.Logger) error {
		return boom
	})

	var buf bytes.Buffer
	err := New(cfg, testLogger(&buf)).ManualDeploy(context.Background(), "web", "")
	if !errors.Is(err, boom) {
		t.Fatalf("errors.Is(%v, boom) = false, want true", err)
	}
	if strings.Contains(buf.String(), "Image deployed") {
		t.Errorf("a failed deploy must not be logged as deployed: %q", buf.String())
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
