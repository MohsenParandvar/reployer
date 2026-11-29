package docker

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
