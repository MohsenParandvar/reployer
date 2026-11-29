package docker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MohsenParandvar/reployer/internal/errs"
	dockerimage "github.com/docker/docker/api/types/image"
	dockerclient "github.com/docker/docker/client"
)

// stubDocker replaces the docker daemon function variables for the duration
// of a test.
func stubDocker(t *testing.T, ping func(context.Context) error, inspect func(context.Context, string) (dockerimage.InspectResponse, error)) {
	t.Helper()
	origPing, origInspect := dockerPing, dockerInspect
	t.Cleanup(func() {
		dockerPing, dockerInspect = origPing, origInspect
	})
	if ping != nil {
		dockerPing = ping
	}
	if inspect != nil {
		dockerInspect = inspect
	}
}

// notFoundError mimics the typed "not found" error returned by the docker
// client (it implements the NotFound marker interface).
type notFoundError struct{ msg string }

func (e notFoundError) Error() string { return e.msg }
func (e notFoundError) NotFound()     {}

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

// TestGetLocalImageDigestDaemonUnreachable verifies that an unreachable
// daemon is reported through the ErrDockerDaemon sentinel without ever
// reassigning the sentinel itself.
func TestGetLocalImageDigestDaemonUnreachable(t *testing.T) {
	sentinelBefore := errs.ErrDockerDaemon.Error()
	stubDocker(t, func(context.Context) error {
		return errors.New("connection refused")
	}, nil)

	_, err := GetLocalImageDigest(context.Background(), "nginx:latest")
	if err == nil {
		t.Fatal("expected an error when the daemon is unreachable")
	}
	if !errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("errors.Is(%q, ErrDockerDaemon) = false, want true", err)
	}
	if got := errs.ErrDockerDaemon.Error(); got != sentinelBefore {
		t.Fatalf("sentinel was mutated: got %q, want %q", got, sentinelBefore)
	}
}

// TestGetLocalImageDigestImageMissing verifies that a missing local image is
// reported as ErrImageNotFound and not as a daemon failure.
func TestGetLocalImageDigestImageMissing(t *testing.T) {
	stubDocker(t, func(context.Context) error { return nil }, func(context.Context, string) (dockerimage.InspectResponse, error) {
		return dockerimage.InspectResponse{}, notFoundError{msg: "No such image: nginx:latest"}
	})

	_, err := GetLocalImageDigest(context.Background(), "nginx:latest")
	if err == nil {
		t.Fatal("expected an error for a missing local image")
	}
	if !errors.Is(err, errs.ErrImageNotFound) {
		t.Errorf("errors.Is(%q, ErrImageNotFound) = false, want true", err)
	}
	if errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("a missing image must not be reported as a daemon failure: %q", err)
	}
}

// TestGetLocalImageDigestOtherError verifies that unrelated inspection
// failures are neither daemon nor not-found errors.
func TestGetLocalImageDigestOtherError(t *testing.T) {
	stubDocker(t, func(context.Context) error { return nil }, func(context.Context, string) (dockerimage.InspectResponse, error) {
		return dockerimage.InspectResponse{}, errors.New("boom")
	})

	_, err := GetLocalImageDigest(context.Background(), "nginx:latest")
	if err == nil {
		t.Fatal("expected an error")
	}
	if errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("unexpected daemon error: %q", err)
	}
	if errors.Is(err, errs.ErrImageNotFound) {
		t.Errorf("unexpected not-found error: %q", err)
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("original message lost: %q", err)
	}
}

// TestClassifyLocalImageErrorConnectionFailed feeds a real connection
// failure (dialing a unix socket that does not exist) through the typed
// docker client check; no Docker daemon is needed.
func TestClassifyLocalImageErrorConnectionFailed(t *testing.T) {
	cli, err := dockerclient.NewClientWithOpts(
		dockerclient.WithHost("unix:///tmp/reployer-test-no-such-socket"),
		dockerclient.WithAPIVersionNegotiation(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	_, _, err = cli.ImageInspectWithRaw(context.Background(), "nginx:latest")
	if err == nil {
		t.Fatal("expected a connection error for a non-existent socket")
	}
	if !dockerclient.IsErrConnectionFailed(err) {
		t.Fatalf("docker client did not classify the error as connection failure: %v", err)
	}

	wrapped := classifyLocalImageError(err, "nginx:latest")
	if !errors.Is(wrapped, errs.ErrDockerDaemon) {
		t.Errorf("errors.Is(%q, ErrDockerDaemon) = false, want true", wrapped)
	}
}

// TestCompareDigestImageMissingIsNotAnError verifies that CompareDigest
// reports "needs update" (false) instead of an error when the image is not
// present locally, so the daemon keeps running and pulls the image.
func TestCompareDigestImageMissingIsNotAnError(t *testing.T) {
	stubDocker(t, func(context.Context) error { return nil }, func(context.Context, string) (dockerimage.InspectResponse, error) {
		return dockerimage.InspectResponse{}, notFoundError{msg: "No such image: nginx:latest"}
	})

	upToDate, err := CompareDigest(context.Background(), "nginx:latest")
	if err != nil {
		t.Fatalf("CompareDigest returned an error for a missing local image: %v", err)
	}
	if upToDate {
		t.Fatal("a missing local image must be reported as not up to date")
	}
}

// TestCompareDigestDaemonUnreachableIsFatal verifies the daemon failure
// still propagates so the scheduler can abort.
func TestCompareDigestDaemonUnreachableIsFatal(t *testing.T) {
	stubDocker(t, func(context.Context) error { return errors.New("connection refused") }, nil)

	_, err := CompareDigest(context.Background(), "nginx:latest")
	if err == nil {
		t.Fatal("expected an error when the daemon is unreachable")
	}
	if !errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("errors.Is(%q, ErrDockerDaemon) = false, want true", err)
	}
}
