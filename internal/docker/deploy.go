package docker

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"

	"github.com/MohsenParandvar/reployer/internal/config"
)

// maxCommandOutput caps the docker command output included in an error so a
// chatty pull cannot flood the logs.
const maxCommandOutput = 4096

// Function variables so tests can observe the deploy steps without running
// the docker CLI or a Docker daemon.
var (
	pullComposeImage = PullComposeImage
	restartContainer = RestartContainer
)

// limitOutput trims surrounding whitespace and size-limits the combined
// command output for inclusion in an error message.
func limitOutput(out []byte) string {
	s := strings.TrimSpace(string(out))
	if len(s) > maxCommandOutput {
		s = s[:maxCommandOutput] + "... (output truncated)"
	}
	return s
}

// commandError wraps the underlying command error with its name and the
// trimmed, size-limited combined output (when there is any).
func commandError(what string, err error, out []byte) error {
	trimmed := limitOutput(out)
	if trimmed == "" {
		return fmt.Errorf("%s: %w", what, err)
	}
	return fmt.Errorf("%s: %w: %s", what, err, trimmed)
}

func PullComposeImage(ctx context.Context, composeFile string, serviceName string) error {
	command := exec.CommandContext(ctx, "docker", "compose", "-f", composeFile, "pull", serviceName)

	out, err := command.CombinedOutput()
	if err != nil {
		return commandError(fmt.Sprintf("docker compose pull %s", serviceName), err, out)
	}

	return nil
}

func RestartContainer(ctx context.Context, composeFile string, serviceName string) error {
	command := exec.CommandContext(ctx, "docker", "compose", "-f", composeFile, "up", "-d", serviceName)

	out, err := command.CombinedOutput()
	if err != nil {
		return commandError(fmt.Sprintf("docker compose up %s", serviceName), err, out)
	}

	return nil
}

// executeComposeDeploy runs the shared deploy steps: docker compose pull
// followed by docker compose up -d. up -d only recreates the container when
// the image or the configuration changed, so running it unconditionally is
// idempotent. The caller decides whether a deploy should happen at all.
func executeComposeDeploy(ctx context.Context, service config.Service, imageName string, logger *slog.Logger) error {
	logger.Info("Start Deploying", "service", service.Name)

	if err := pullComposeImage(ctx, service.Spec.File, service.Name); err != nil {
		return err
	}

	logger.Info("Image pulled from remote registry", "image", imageName, "service", service.Name)
	logger.Info("Restarting container", "service", service.Name)

	if err := restartContainer(ctx, service.Spec.File, service.Name); err != nil {
		return err
	}

	logger.Info("Container restarted", "service", service.Name)
	return nil
}

// DeployComposeService decides whether a service needs a redeploy and is used
// by the daemon (Check): it compares the local image digest against the
// registry and only pulls and runs up -d when they differ and the service's
// update policy allows it. An up-to-date image is left untouched.
func DeployComposeService(ctx context.Context, service config.Service, logger *slog.Logger) error {
	composeServices, err := GetComposeServices(service.Spec.File)

	if err != nil {
		return err
	}

	imageName, csExists := composeServices[service.Name]
	if !csExists {
		return nil
	}

	digestMatch, err := CompareDigest(ctx, imageName, logger)
	if err != nil {
		return err
	}

	if digestMatch {
		return nil
	}

	logger.Info("New image found for", "service", service.Name, "update_policy", service.Policy)

	if service.Policy != config.PolicyUpdate {
		return nil
	}

	return executeComposeDeploy(ctx, service, imageName, logger)
}

// ForceDeployComposeService always pulls the image and runs docker compose
// up -d without comparing digests. It is used by ManualDeploy (-update): an
// explicit update request must end with the container running the image
// from the compose file, even when that image is already current locally.
func ForceDeployComposeService(ctx context.Context, service config.Service, logger *slog.Logger) error {
	composeServices, err := GetComposeServices(service.Spec.File)

	if err != nil {
		return err
	}

	imageName, csExists := composeServices[service.Name]
	if !csExists {
		return fmt.Errorf("service %q not found in compose file %s", service.Name, service.Spec.File)
	}

	return executeComposeDeploy(ctx, service, imageName, logger)
}
