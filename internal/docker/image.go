package docker

import (
	"context"
	"errors"
	"fmt"

	"github.com/MohsenParandvar/reployer/internal/errs"
	cerrdefs "github.com/containerd/errdefs"
	dockerimage "github.com/docker/docker/api/types/image"
	dockerclient "github.com/docker/docker/client"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// Function variables so tests can stub the docker daemon calls without a
// running Docker daemon.
var (
	dockerPing    = pingDockerDaemon
	dockerInspect = inspectLocalImage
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

func GetLocalImageDigest(ctx context.Context, imageName string) (string, error) {
	ref, err := name.ParseReference(imageName)
	if err != nil {
		return "", err
	}

	if err := ensureDockerDaemon(ctx); err != nil {
		return "", err
	}

	insp, err := dockerInspect(ctx, ref.String())
	if err != nil {
		return "", classifyLocalImageError(err, imageName)
	}

	return insp.ID, nil
}

func GetRemoteImageDigest(ctx context.Context, imageName string) (string, error) {
	ref, err := name.ParseReference(imageName)
	if err != nil {
		return "", err
	}

	remoteImage, err := remote.Head(ref, remote.WithContext(ctx))
	if err != nil {
		return "", err
	}

	return remoteImage.Digest.String(), nil
}

func CompareDigest(ctx context.Context, imageName string) (bool, error) {
	li, err := GetLocalImageDigest(ctx, imageName)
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

	ri, err := GetRemoteImageDigest(ctx, imageName)
	if err != nil {
		return false, err
	}

	return li == ri, nil
}
