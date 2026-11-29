package docker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/MohsenParandvar/reployer/internal/errs"
	cerrdefs "github.com/containerd/errdefs"
	dockerimage "github.com/docker/docker/api/types/image"
	dockerclient "github.com/docker/docker/client"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// Function variables so tests can stub the docker daemon and registry calls
// without a running Docker daemon or network access.
var (
	dockerPing            = pingDockerDaemon
	dockerInspect         = inspectLocalImage
	fetchLocalRepoDigests = GetLocalRepoDigests
	fetchRemoteDigest     = GetRemoteImageDigest
)

// wrapDockerDaemonError wraps err with the errs.ErrDockerDaemon sentinel
// instead of reassigning it, so errors.Is keeps working on the result and the
// package-level sentinel keeps its original text.
func wrapDockerDaemonError(err error) error {
	return fmt.Errorf("%w: %v", errs.ErrDockerDaemon, err)
}

func newDockerClient() (*dockerclient.Client, error) {
	return dockerclient.NewClientWithOpts(dockerclient.FromEnv, dockerclient.WithAPIVersionNegotiation())
}

// pingDockerDaemon explicitly checks that the Docker daemon is reachable.
func pingDockerDaemon(ctx context.Context) error {
	cli, err := newDockerClient()
	if err != nil {
		return err
	}
	defer cli.Close()

	_, err = cli.Ping(ctx)
	return err
}

// inspectLocalImage inspects an image reference through the docker client and
// returns the daemon's inspect response (including RepoDigests).
func inspectLocalImage(ctx context.Context, ref string) (dockerimage.InspectResponse, error) {
	cli, err := newDockerClient()
	if err != nil {
		return dockerimage.InspectResponse{}, err
	}
	defer cli.Close()

	insp, _, err := cli.ImageInspectWithRaw(ctx, ref)
	return insp, err
}

// ensureDockerDaemon returns an error wrapping errs.ErrDockerDaemon when the
// Docker daemon cannot be reached.
func ensureDockerDaemon(ctx context.Context) error {
	if err := dockerPing(ctx); err != nil {
		return wrapDockerDaemonError(err)
	}
	return nil
}

// classifyLocalImageError maps an image inspection failure onto one of the
// three cases the scheduler distinguishes: the daemon is unreachable (fatal),
// the image is missing locally (means "needs deploy"), or any other error.
// Both checks are typed, not string matching.
func classifyLocalImageError(err error, imageName string) error {
	switch {
	case cerrdefs.IsNotFound(err):
		return fmt.Errorf("%w: %s", errs.ErrImageNotFound, imageName)
	case dockerclient.IsErrConnectionFailed(err):
		return wrapDockerDaemonError(err)
	default:
		return fmt.Errorf("inspect local image %s: %w", imageName, err)
	}
}

// GetLocalRepoDigests returns the repo digests docker recorded for the image
// (e.g. "nginx@sha256:..."). After a pull these hold the manifest (or index,
// for multi-arch images) digest from the registry, which is what
// remote.Head reports, so they are directly comparable.
func GetLocalRepoDigests(ctx context.Context, imageName string) ([]string, error) {
	ref, err := name.ParseReference(imageName)
	if err != nil {
		return nil, err
	}

	if err := ensureDockerDaemon(ctx); err != nil {
		return nil, err
	}

	insp, err := dockerInspect(ctx, ref.String())
	if err != nil {
		return nil, classifyLocalImageError(err, imageName)
	}

	return insp.RepoDigests, nil
}

func GetRemoteImageDigest(ctx context.Context, imageName string) (string, error) {
	ref, err := name.ParseReference(imageName)
	if err != nil {
		return "", err
	}

	remoteImage, err := remote.Head(ref, remote.WithContext(ctx), remote.WithAuthFromKeychain(authn.DefaultKeychain))
	if err != nil {
		return "", err
	}

	return remoteImage.Digest.String(), nil
}

// remoteOptions returns the default remote options that include authentication
// from the Docker credential store (~/.docker/config.json or DOCKER_CONFIG).
// This enables reployer to pull digests from private registries where the user
// has previously run `docker login`. The keychain falls back to anonymous access
// when no credentials are configured.
func remoteOptions(ctx context.Context) []remote.Option {
	return []remote.Option{
		remote.WithContext(ctx),
		remote.WithAuthFromKeychain(authn.DefaultKeychain),
	}
}

// CompareDigest reports whether the local image for imageName is up to date
// with the registry: true when the remote digest is recorded in the image's
// RepoDigests for the same repository.
func CompareDigest(ctx context.Context, imageName string, logger *slog.Logger) (bool, error) {
	ref, err := name.ParseReference(imageName)
	if err != nil {
		return false, err
	}

	localRepoDigests, err := fetchLocalRepoDigests(ctx, imageName)
	if err != nil {
		if errors.Is(err, errs.ErrImageNotFound) {
			// The image was never pulled locally: it needs to be deployed.
			// That is not an error, the service just needs an update.
			return false, nil
		}
		return false, err
	}

	if err := ctx.Err(); err != nil {
		return false, err
	}

	if len(localRepoDigests) == 0 {
		// Locally built or never pulled from a registry: docker recorded no
		// repo digest, so the image cannot be proven current. Treat it as
		// needing an update; the redeploy only happens when the service's
		// update_policy allows it.
		if logger != nil {
			logger.Warn("image has no repo digests (locally built or never pulled from a registry); treating as needs update",
				"image", imageName, "update_policy", "only policies that allow updates will redeploy")
		}
		return false, nil
	}

	remoteDigest, err := fetchRemoteDigest(ctx, imageName)
	if err != nil {
		return false, err
	}

	return digestsMatch(localRepoDigests, remoteDigest, ref.Context().Name()), nil
}

// digestsMatch reports whether remoteDigest is one of the local repo digests
// recorded for the same repository. localRepoDigests entries look like
// "name@sha256:..."; repo is a repository without a tag
// (e.g. "index.docker.io/library/nginx", "localhost:5000/app").
func digestsMatch(localRepoDigests []string, remoteDigest, repo string) bool {
	remoteDigest = strings.TrimSpace(remoteDigest)
	if remoteDigest == "" {
		return false
	}

	want := canonicalRepo(repo)
	if want == "" {
		return false
	}

	for _, rd := range localRepoDigests {
		name, digest, ok := strings.Cut(strings.TrimSpace(rd), "@")
		if !ok || name == "" || digest != remoteDigest {
			continue
		}
		if canonicalRepo(name) == want {
			return true
		}
	}
	return false
}

// canonicalRepo normalizes a repository name for comparison:
// lowercase, no tag, registry defaults to docker.io, "index.docker.io" is
// treated as docker.io and official single-component names get "library/".
func canonicalRepo(repo string) string {
	repo = strings.ToLower(strings.TrimSpace(repo))
	if repo == "" {
		return ""
	}

	// Strip a tag ("nginx:1.0") or digest suffix if present.
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	if i := strings.Index(repo, "@"); i != -1 {
		repo = repo[:i]
	}
	if repo == "" {
		return ""
	}

	registry, rest, ok := strings.Cut(repo, "/")
	if !ok {
		// Official image name without registry, e.g. "nginx".
		return "docker.io/library/" + registry
	}
	if !isRegistryHost(registry) {
		// Path on docker hub, e.g. "org/app" or "library/nginx".
		return "docker.io/" + repo
	}

	if registry == "index.docker.io" {
		registry = "docker.io"
	}
	if registry == "docker.io" && !strings.Contains(rest, "/") {
		rest = "library/" + rest
	}
	return registry + "/" + rest
}

// isRegistryHost reports whether the first path component of a repository
// looks like a registry (contains a dot or a colon, or is "localhost").
func isRegistryHost(s string) bool {
	return s == "localhost" || strings.ContainsAny(s, ".:")
}
