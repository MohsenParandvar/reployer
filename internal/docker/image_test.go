package docker

import (
	"errors"
	"strings"
	"testing"

	"github.com/MohsenParandvar/reployer/internal/errs"
)

func TestWrapDockerDaemonError(t *testing.T) {
	sentinelBefore := errs.ErrDockerDaemon.Error()
	inner := errors.New("boom")

	wrapped := wrapDockerDaemonError(inner)

	if !errors.Is(wrapped, errs.ErrDockerDaemon) {
		t.Fatalf("errors.Is(%q, ErrDockerDaemon) = false, want true", wrapped)
	}
	if !strings.Contains(wrapped.Error(), inner.Error()) {
		t.Errorf("wrapped error %q does not preserve the original message %q", wrapped, inner)
	}
	if got := errs.ErrDockerDaemon.Error(); got != sentinelBefore {
		t.Fatalf("sentinel was mutated: got %q, want %q", got, sentinelBefore)
	}
}

// TestGetLocalImageDigestDoesNotMutateSentinel ensures a failed local image
// lookup wraps the sentinel instead of reassigning it.
func TestGetLocalImageDigestDoesNotMutateSentinel(t *testing.T) {
	sentinelBefore := errs.ErrDockerDaemon.Error()

	_, err := GetLocalImageDigest("reployer-test/no-such-image:latest")
	if err == nil {
		t.Fatal("expected an error for an image that is not present locally")
	}
	if !errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("errors.Is(%q, ErrDockerDaemon) = false, want true", err)
	}
	if got := errs.ErrDockerDaemon.Error(); got != sentinelBefore {
		t.Fatalf("sentinel was mutated: got %q, want %q", got, sentinelBefore)
	}
}
