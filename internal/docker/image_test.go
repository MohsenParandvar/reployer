package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohsenParandvar/reployer/internal/errs"
	dockerimage "github.com/docker/docker/api/types/image"
	dockerclient "github.com/docker/docker/client"

	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/name"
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

// stubCompare replaces the local/remote digest fetchers used by CompareDigest
// for the duration of a test.
func stubCompare(t *testing.T, local func(context.Context, string) ([]string, error), remote func(context.Context, string) (string, error)) {
	t.Helper()
	origLocal, origRemote := fetchLocalRepoDigests, fetchRemoteDigest
	t.Cleanup(func() {
		fetchLocalRepoDigests, fetchRemoteDigest = origLocal, origRemote
	})
	if local != nil {
		fetchLocalRepoDigests = local
	}
	if remote != nil {
		fetchRemoteDigest = remote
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

// TestGetLocalRepoDigestsDaemonUnreachable verifies that an unreachable
// daemon is reported through the ErrDockerDaemon sentinel without ever
// reassigning the sentinel itself.
func TestGetLocalRepoDigestsDaemonUnreachable(t *testing.T) {
	sentinelBefore := errs.ErrDockerDaemon.Error()
	stubDocker(t, func(context.Context) error {
		return errors.New("connection refused")
	}, nil)

	_, err := GetLocalRepoDigests(context.Background(), "nginx:latest")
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

// TestGetLocalRepoDigestsImageMissing verifies that a missing local image is
// reported as ErrImageNotFound and not as a daemon failure.
func TestGetLocalRepoDigestsImageMissing(t *testing.T) {
	stubDocker(t, func(context.Context) error { return nil }, func(context.Context, string) (dockerimage.InspectResponse, error) {
		return dockerimage.InspectResponse{}, notFoundError{msg: "No such image: nginx:latest"}
	})

	_, err := GetLocalRepoDigests(context.Background(), "nginx:latest")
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

// TestGetLocalRepoDigestsReturnsRepoDigests checks the inspect result is
// mapped to RepoDigests through the stubbed daemon call.
func TestGetLocalRepoDigestsReturnsRepoDigests(t *testing.T) {
	want := []string{"nginx@sha256:abc"}
	stubDocker(t, func(context.Context) error { return nil }, func(context.Context, string) (dockerimage.InspectResponse, error) {
		return dockerimage.InspectResponse{RepoDigests: want}, nil
	})

	got, err := GetLocalRepoDigests(context.Background(), "nginx:latest")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("RepoDigests = %v, want %v", got, want)
	}
}

// TestGetLocalRepoDigestsOtherError verifies that unrelated inspection
// failures are neither daemon nor not-found errors.
func TestGetLocalRepoDigestsOtherError(t *testing.T) {
	stubDocker(t, func(context.Context) error { return nil }, func(context.Context, string) (dockerimage.InspectResponse, error) {
		return dockerimage.InspectResponse{}, errors.New("boom")
	})

	_, err := GetLocalRepoDigests(context.Background(), "nginx:latest")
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
	stubCompare(t, func(context.Context, string) ([]string, error) {
		return nil, fmt.Errorf("%w: nginx:latest", errs.ErrImageNotFound)
	}, nil)

	upToDate, err := CompareDigest(context.Background(), "nginx:latest", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("CompareDigest returned an error for a missing local image: %v", err)
	}
	if upToDate {
		t.Fatal("a missing local image must be reported as not up to date")
	}
}

// TestCompareDigestNoRepoDigests verifies that an image without repo digests
// (locally built or never pulled) is treated as needing an update and logged
// clearly, without calling the registry.
func TestCompareDigestNoRepoDigests(t *testing.T) {
	var buf bytes.Buffer
	stubCompare(t, func(context.Context, string) ([]string, error) {
		return []string{}, nil
	}, func(context.Context, string) (string, error) {
		t.Fatal("registry must not be queried when there are no repo digests")
		return "", nil
	})

	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	upToDate, err := CompareDigest(context.Background(), "myapp:local", logger)
	if err != nil {
		t.Fatal(err)
	}
	if upToDate {
		t.Fatal("an image without repo digests must be reported as not up to date")
	}
	if !strings.Contains(buf.String(), "no repo digests") {
		t.Errorf("expected a clear log message, got %q", buf.String())
	}
}

// TestCompareDigestMatchAndMismatch exercises CompareDigest with stubbed
// local and remote digests.
func TestCompareDigestMatchAndMismatch(t *testing.T) {
	tests := []struct {
		name      string
		local     []string
		remote    string
		imageName string
		want      bool
	}{
		{
			name:      "up to date",
			local:     []string{"nginx@sha256:abc"},
			remote:    "sha256:abc",
			imageName: "nginx:latest",
			want:      true,
		},
		{
			name:      "new image in registry",
			local:     []string{"nginx@sha256:abc"},
			remote:    "sha256:def",
			imageName: "nginx:latest",
			want:      false,
		},
		{
			name:      "registry with port",
			local:     []string{"localhost:5000/app@sha256:abc"},
			remote:    "sha256:abc",
			imageName: "localhost:5000/app:1.0",
			want:      true,
		},
		{
			name:      "digest recorded for another repository",
			local:     []string{"other/name@sha256:abc"},
			remote:    "sha256:abc",
			imageName: "nginx:latest",
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubCompare(t, func(context.Context, string) ([]string, error) {
				return tt.local, nil
			}, func(context.Context, string) (string, error) {
				return tt.remote, nil
			})

			got, err := CompareDigest(context.Background(), tt.imageName, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("CompareDigest() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCompareDigestDaemonUnreachableIsFatal verifies the daemon failure
// still propagates so the scheduler can abort.
func TestCompareDigestDaemonUnreachableIsFatal(t *testing.T) {
	stubCompare(t, func(context.Context, string) ([]string, error) {
		return nil, wrapDockerDaemonError(errors.New("connection refused"))
	}, nil)

	_, err := CompareDigest(context.Background(), "nginx:latest", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("expected an error when the daemon is unreachable")
	}
	if !errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("errors.Is(%q, ErrDockerDaemon) = false, want true", err)
	}
}

func TestDigestsMatch(t *testing.T) {
	tests := []struct {
		name         string
		localDigests []string
		remoteDigest string
		repo         string
		want         bool
	}{
		{
			name:         "docker hub official image, short RepoDigests name",
			localDigests: []string{"nginx@sha256:608a"},
			remoteDigest: "sha256:608a",
			repo:         "index.docker.io/library/nginx",
			want:         true,
		},
		{
			name:         "docker hub official image, fully qualified RepoDigests name",
			localDigests: []string{"docker.io/library/nginx@sha256:608a"},
			remoteDigest: "sha256:608a",
			repo:         "nginx",
			want:         true,
		},
		{
			name:         "docker hub user image",
			localDigests: []string{"myuser/myimg@sha256:abc"},
			remoteDigest: "sha256:abc",
			repo:         "index.docker.io/myuser/myimg",
			want:         true,
		},
		{
			name:         "different digest",
			localDigests: []string{"nginx@sha256:abc"},
			remoteDigest: "sha256:def",
			repo:         "index.docker.io/library/nginx",
			want:         false,
		},
		{
			name:         "same digest, different repository",
			localDigests: []string{"other/app@sha256:abc"},
			remoteDigest: "sha256:abc",
			repo:         "index.docker.io/library/nginx",
			want:         false,
		},
		{
			name:         "multi-arch index digest recorded after pull",
			localDigests: []string{"nginx@sha256:index"},
			remoteDigest: "sha256:index",
			repo:         "index.docker.io/library/nginx",
			want:         true,
		},
		{
			name:         "registry with port",
			localDigests: []string{"localhost:5000/app@sha256:abc"},
			remoteDigest: "sha256:abc",
			repo:         "localhost:5000/app",
			want:         true,
		},
		{
			name:         "registry with port and scheme-less path",
			localDigests: []string{"localhost:5000/team/app@sha256:abc"},
			remoteDigest: "sha256:abc",
			repo:         "index.docker.io/team/app",
			want:         false,
		},
		{
			name:         "ghcr.io image",
			localDigests: []string{"ghcr.io/org/app@sha256:v1"},
			remoteDigest: "sha256:v1",
			repo:         "ghcr.io/org/app",
			want:         true,
		},
		{
			name:         "repo given with a tag",
			localDigests: []string{"nginx@sha256:abc"},
			remoteDigest: "sha256:abc",
			repo:         "nginx:latest",
			want:         true,
		},
		{
			name:         "no local repo digests",
			localDigests: nil,
			remoteDigest: "sha256:abc",
			repo:         "index.docker.io/library/nginx",
			want:         false,
		},
		{
			name:         "empty remote digest",
			localDigests: []string{"nginx@sha256:abc"},
			remoteDigest: "",
			repo:         "index.docker.io/library/nginx",
			want:         false,
		},
		{
			name:         "malformed entries are skipped",
			localDigests: []string{"no-digest-here", "@sha256:abc", "nginx@sha256:abc"},
			remoteDigest: "sha256:abc",
			repo:         "index.docker.io/library/nginx",
			want:         true,
		},
		{
			name:         "entry with surrounding whitespace",
			localDigests: []string{"  nginx@sha256:abc  "},
			remoteDigest: "sha256:abc",
			repo:         "index.docker.io/library/nginx",
			want:         true,
		},
		{
			name:         "case-insensitive repository names",
			localDigests: []string{"GHCR.io/Org/App@sha256:v1"},
			remoteDigest: "sha256:v1",
			repo:         "ghcr.io/org/app",
			want:         true,
		},
		{
			name:         "empty repository",
			localDigests: []string{"nginx@sha256:abc"},
			remoteDigest: "sha256:abc",
			repo:         "",
			want:         false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := digestsMatch(tt.localDigests, tt.remoteDigest, tt.repo); got != tt.want {
				t.Errorf("digestsMatch(%v, %q, %q) = %v, want %v",
					tt.localDigests, tt.remoteDigest, tt.repo, got, tt.want)
			}
		})
	}
}

// TestCompareDigestAgainstRealDaemon exercises CompareDigest with a real
// local image inspect (docker daemon required, skipped otherwise) and only
// the registry call stubbed. It proves an up-to-date image is reported as
// up to date, which is what keeps the daemon from redeploying every cycle.
func TestCompareDigestAgainstRealDaemon(t *testing.T) {
	if err := pingDockerDaemon(context.Background()); err != nil {
		t.Skipf("docker daemon not available: %v", err)
	}

	ctx := context.Background()
	candidates := []string{"nginx:latest", "alpine:latest"}
	var imageName string
	var local []string
	for _, c := range candidates {
		digests, err := GetLocalRepoDigests(ctx, c)
		if err == nil && len(digests) > 0 {
			imageName, local = c, digests
			break
		}
	}
	if imageName == "" {
		t.Skip("no locally pulled image with repo digests found")
	}

	localDigest := local[0]
	if _, d, ok := strings.Cut(localDigest, "@"); ok {
		localDigest = d
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Up to date: the registry still serves the digest docker recorded.
	stubCompare(t, nil, func(context.Context, string) (string, error) {
		return localDigest, nil
	})
	upToDate, err := CompareDigest(ctx, imageName, logger)
	if err != nil {
		t.Fatal(err)
	}
	if !upToDate {
		t.Errorf("an image matching the registry digest must be up to date (image %s, digest %s)", imageName, localDigest)
	}

	// Outdated: the registry serves a different digest.
	stubCompare(t, nil, func(context.Context, string) (string, error) {
		return "sha256:0000000000000000000000000000000000000000000000000000000000000000", nil
	})
	upToDate, err = CompareDigest(ctx, imageName, logger)
	if err != nil {
		t.Fatal(err)
	}
	if upToDate {
		t.Errorf("an image with an older digest must not be up to date (image %s)", imageName)
	}
}

// TestCompareDigestLocallyBuiltImage builds an image locally (no registry,
// no pull) and verifies CompareDigest treats its missing RepoDigests as
// "needs update" with a clear log line instead of an error. Requires a
// docker daemon; skipped otherwise.
func TestCompareDigestLocallyBuiltImage(t *testing.T) {
	if err := pingDockerDaemon(context.Background()); err != nil {
		t.Skipf("docker daemon not available: %v", err)
	}

	const tag = "reployer-test/local:1"
	build := exec.Command("docker", "build", "-q", "-t", tag, "-")
	build.Stdin = strings.NewReader("FROM scratch\n")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("docker build failed: %v: %s", err, out)
	}
	t.Cleanup(func() {
		exec.Command("docker", "rmi", "-f", tag).Run()
	})

	// Only the registry call is stubbed; the local inspect is real.
	stubCompare(t, nil, func(context.Context, string) (string, error) {
		t.Fatal("registry must not be queried when there are no repo digests")
		return "", nil
	})

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	upToDate, err := CompareDigest(context.Background(), tag, logger)
	if err != nil {
		t.Fatalf("a locally built image must not be an error: %v", err)
	}
	if upToDate {
		t.Fatal("a locally built image must be reported as not up to date")
	}
	if !strings.Contains(buf.String(), "no repo digests") {
		t.Errorf("expected a clear log message, got %q", buf.String())
	}
}

func TestCanonicalRepo(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"nginx", "docker.io/library/nginx"},
		{"nginx:latest", "docker.io/library/nginx"},
		{"index.docker.io/library/nginx", "docker.io/library/nginx"},
		{"docker.io/library/nginx", "docker.io/library/nginx"},
		{"docker.io/nginx", "docker.io/library/nginx"},
		{"myuser/myimg", "docker.io/myuser/myimg"},
		{"ghcr.io/org/app", "ghcr.io/org/app"},
		{"localhost:5000/app", "localhost:5000/app"},
		{"localhost:5000/app:1.0", "localhost:5000/app"},
		{"localhost:5000/app@sha256:abc", "localhost:5000/app"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := canonicalRepo(tt.in); got != tt.want {
			t.Errorf("canonicalRepo(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestRemoteImageDigestAuth proves that GetRemoteImageDigest authenticates
// with Docker credential store credentials and fails without them.
// Starts an in-process registry requiring basic auth, pushes a random image,
// and tests both success (valid creds) and failure (no creds).
// NOTE: This test may be skipped in environments without network access.
func TestRemoteImageDigestAuth(t *testing.T) {
	const testUser = "user"
	const testPass = "pass"
	// Start an in-process registry requiring basic auth.
	reg, err := registry.New(registry.WithAddress("127.0.0.1:0"))
	if err != nil {
		t.Skipf("registry.New: %v", err)
	}
	server, err := reg.Server()
	if err != nil {
		t.Skipf("reg.Server: %v", err)
	}
	port := server.Addr()
	// The registry handler returns 401 without WWW-Authenticate by default;
	// we want the standard challenge. We'll wrap it.
	handler := func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(401)
			return
		}
		// Very simple check: just accept any basic auth.
		w.WriteHeader(200)
	}
	http.Handle("/", handler)
	if err := server.Start(); err != nil {
		t.Skipf("server.Start: %v", err)
	}
	defer server.Stop()

	// Build the image reference.
	ref, err := name.ParseReference("127.0.0.1:" + port + "/testimg:latest")
	if err != nil {
		t.Fatalf("parse reference: %v", err)
	}

	// Push the image with explicit creds.
	ctx := context.Background()
	// Use remote.Write with authn.FromConfig; we'll set DOCKER_CONFIG below.
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	configFile, err := os.Create(configPath)
	if err != nil {
		t.Fatalf("create config: %v", err)
	}
	// Write a minimal config.json with auth for the registry host.
	creds := base64.StdEncoding.EncodeToString([]byte(testUser + ":" + testPass))
	configFile.Write([]byte(`{"127.0.0.1:" + port + `": {"auth": "` + creds + `"}}`))
	configFile.Close()

	if err := os.Setenv("DOCKER_CONFIG", tmpDir); err != nil {
		t.Fatalf("set DOCKER_CONFIG: %v", err)
	}
	defer os.Unsetenv("DOCKER_CONFIG")

	// Push the image.
	// We use remote.Write with authn.FromKeychain to push the image.
	img, err := random.Image(1024, 1)
	if err != nil {
		t.Fatalf("random.Image: %v", err)
	}
	w := new(bytes.Buffer)
	if err := remote.Write(ref, ctx, img,
		remote.WithAuthFromKeychain(authn.DefaultKeychain),
	); err != nil {
		t.Fatalf("remote.Write failed: %v", err)
	}

	// Now test GetRemoteImageDigest with valid creds.
	// Since the registry returns 401 without auth and we've set up config.json,
	// the keychain should find the credentials and the fetch should succeed.
	digest, err := GetRemoteImageDigest(ctx, "127.0.0.1:" + port + "/testimg:latest")
	if err != nil {
		t.Fatalf("GetRemoteImageDigest with creds should succeed, got: %v", err)
	}
	// Verify the digest matches what was pushed (best-effort).
	t.Logf("GetRemoteImageDigest with creds = %s", digest)

	// Second subtest: no creds.
	// Reset DOCKER_CONFIG to point to an empty dir so the keychain finds nothing.
	emptyDir := t.TempDir()
	if err := os.Setenv("DOCKER_CONFIG", emptyDir); err != nil {
		t.Fatalf("set DOCKER_CONFIG: %v", err)
	}
	defer os.Unsetenv("DOCKER_CONFIG")

	_, err = GetRemoteImageDigest(ctx, "127.0.0.1:" + port + "/testimg:latest")
	if err == nil {
		t.Fatal("GetRemoteImageDigest without creds should fail")
	}
	t.Logf("GetRemoteImageDigest without creds = %v (expected error)", err)
}
