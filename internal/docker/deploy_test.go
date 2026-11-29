package docker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohsenParandvar/reployer/internal/config"
)

func TestLimitOutput(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{name: "trims whitespace", in: []byte("  hello world \n"), want: "hello world"},
		{name: "empty", in: nil, want: ""},
		{name: "only whitespace", in: []byte("  \n\t "), want: ""},
		{
			name: "size limited",
			in:   bytes.Repeat([]byte("x"), maxCommandOutput+100),
			want: strings.Repeat("x", maxCommandOutput) + "... (output truncated)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := limitOutput(tt.in); got != tt.want {
				t.Errorf("limitOutput() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCommandError(t *testing.T) {
	inner := errors.New("exit status 1")

	withOut := commandError("docker compose pull web", inner, []byte("no space left on device\n"))
	if !errors.Is(withOut, inner) {
		t.Errorf("errors.Is(%q, inner) = false, want true", withOut)
	}
	if !strings.Contains(withOut.Error(), "docker compose pull web") {
		t.Errorf("command name missing from %q", withOut)
	}
	if !strings.Contains(withOut.Error(), "no space left on device") {
		t.Errorf("command output missing from %q", withOut)
	}

	withoutOut := commandError("docker compose up web", inner, nil)
	if !errors.Is(withoutOut, inner) {
		t.Errorf("errors.Is(%q, inner) = false, want true", withoutOut)
	}
	if strings.HasSuffix(withoutOut.Error(), ": ") {
		t.Errorf("error must not end with an empty output suffix: %q", withoutOut)
	}
}

// TestPullComposeImageCanceledContext verifies the command is context
// aware: a canceled context fails fast without running docker.
func TestPullComposeImageCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := PullComposeImage(ctx, "docker-compose.yml", "web")
	if err == nil {
		t.Fatal("expected an error for a canceled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(%v, context.Canceled) = false, want true", err)
	}
}

func TestRestartContainerCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := RestartContainer(ctx, "docker-compose.yml", "web")
	if err == nil {
		t.Fatal("expected an error for a canceled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(%v, context.Canceled) = false, want true", err)
	}
}

// TestPullComposeImageFailureIncludesOutput runs the real docker CLI against
// a compose file that does not exist and checks the underlying error and
// output survive. Requires the docker CLI binary; skipped otherwise.
func TestPullComposeImageFailureIncludesOutput(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skipf("docker CLI not available: %v", err)
	}
	composeFile := filepath.Join(t.TempDir(), "no-such-compose.yml")

	err := PullComposeImage(context.Background(), composeFile, "web")
	if err == nil {
		t.Fatal("expected docker compose pull to fail for a missing compose file")
	}
	msg := err.Error()
	if !strings.Contains(msg, "docker compose pull web") {
		t.Errorf("command name missing from %q", msg)
	}
	if !strings.Contains(msg, composeFile) {
		t.Errorf("compose file path missing from %q (real docker error lost): %q", composeFile, msg)
	}
}

// writeComposeFile writes body into a compose file in a temp dir and returns
// its path.
func writeComposeFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker-compose.yml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// stubDeploySteps replaces the pull and restart steps for the duration of a
// test and returns a pointer to the ordered call log ("pull:<service>",
// "up:<service>").
func stubDeploySteps(t *testing.T) *[]string {
	t.Helper()
	origPull, origRestart := pullComposeImage, restartContainer
	calls := new([]string)
	t.Cleanup(func() { pullComposeImage, restartContainer = origPull, origRestart })

	pullComposeImage = func(_ context.Context, _ string, service string) error {
		*calls = append(*calls, "pull:"+service)
		return nil
	}
	restartContainer = func(_ context.Context, _ string, service string) error {
		*calls = append(*calls, "up:"+service)
		return nil
	}
	return calls
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testComposeService(file, name string) config.Service {
	return config.Service{
		Name:     name,
		Deployer: config.DeployerCompose,
		Policy:   config.PolicyUpdate,
		Spec:     config.Spec{File: file},
	}
}

// TestForceDeployComposeServiceAlwaysPullsAndUps pins the manual (-update)
// behavior: even when the local image already matches the registry digest,
// the digest comparison is skipped and pull + up -d always run.
func TestForceDeployComposeServiceAlwaysPullsAndUps(t *testing.T) {
	file := writeComposeFile(t, "services:\n  web:\n    image: nginx:latest\n")

	var compared []string
	stubCompare(t,
		func(_ context.Context, image string) ([]string, error) {
			compared = append(compared, "local:"+image)
			return []string{"index.docker.io/library/nginx@sha256:abc"}, nil
		},
		func(_ context.Context, image string) (string, error) {
			compared = append(compared, "remote:"+image)
			return "sha256:abc", nil
		},
	)
	calls := stubDeploySteps(t)

	err := ForceDeployComposeService(context.Background(), testComposeService(file, "web"), discardLogger())
	if err != nil {
		t.Fatalf("ForceDeployComposeService() = %v, want nil", err)
	}
	if len(compared) != 0 {
		t.Errorf("manual deploy must not compare digests, but compared %v", compared)
	}
	if got := strings.Join(*calls, ","); got != "pull:web,up:web" {
		t.Errorf("deploy steps = %q, want %q", got, "pull:web,up:web")
	}
}

// TestForceDeployComposeServiceUnknownService verifies a service that is not
// in the compose file fails loudly instead of pretending a deploy happened.
func TestForceDeployComposeServiceUnknownService(t *testing.T) {
	file := writeComposeFile(t, "services:\n  db:\n    image: postgres:16\n")
	calls := stubDeploySteps(t)

	err := ForceDeployComposeService(context.Background(), testComposeService(file, "web"), discardLogger())
	if err == nil {
		t.Fatal("expected an error for a service missing from the compose file")
	}
	if !strings.Contains(err.Error(), "web") {
		t.Errorf("error must name the missing service, got %q", err)
	}
	if len(*calls) != 0 {
		t.Errorf("nothing must run for a missing service, got %v", *calls)
	}
}

// TestDeployComposeServiceSkipsWhenDigestMatches pins the daemon behavior:
// an up-to-date image must not be pulled or restarted.
func TestDeployComposeServiceSkipsWhenDigestMatches(t *testing.T) {
	file := writeComposeFile(t, "services:\n  web:\n    image: nginx:latest\n")
	stubCompare(t,
		func(context.Context, string) ([]string, error) {
			return []string{"index.docker.io/library/nginx@sha256:abc"}, nil
		},
		func(context.Context, string) (string, error) {
			return "sha256:abc", nil
		},
	)
	calls := stubDeploySteps(t)

	err := DeployComposeService(context.Background(), testComposeService(file, "web"), discardLogger())
	if err != nil {
		t.Fatalf("DeployComposeService() = %v, want nil", err)
	}
	if len(*calls) != 0 {
		t.Errorf("an up-to-date image must not be redeployed, got %v", *calls)
	}
}

// TestDeployComposeServiceDeploysWhenDigestMismatches verifies the daemon
// pulls and restarts when the local image is behind the registry.
func TestDeployComposeServiceDeploysWhenDigestMismatches(t *testing.T) {
	file := writeComposeFile(t, "services:\n  web:\n    image: nginx:latest\n")
	stubCompare(t,
		func(context.Context, string) ([]string, error) {
			return []string{"index.docker.io/library/nginx@sha256:abc"}, nil
		},
		func(context.Context, string) (string, error) {
			return "sha256:different", nil
		},
	)
	calls := stubDeploySteps(t)

	err := DeployComposeService(context.Background(), testComposeService(file, "web"), discardLogger())
	if err != nil {
		t.Fatalf("DeployComposeService() = %v, want nil", err)
	}
	if got := strings.Join(*calls, ","); got != "pull:web,up:web" {
		t.Errorf("deploy steps = %q, want %q", got, "pull:web,up:web")
	}
}
