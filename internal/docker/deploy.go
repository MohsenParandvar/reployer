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

func DeployComposeService(ctx context.Context, service config.Service, logger *slog.Logger) error {
	composeServices, err := GetComposeServices(service.Spec.File)

	if err != nil {
		return err
	}

	if csName, csExists := composeServices[service.Name]; csExists {
		digestMatch, err := CompareDigest(ctx, csName, logger)
		if err != nil {
			return err
		}

		if !digestMatch {
			logger.Info("New image found for", "service", service.Name, "update_policy", service.Policy)

			if service.Policy == config.PolicyUpdate {
				logger.Info("Start Deploying", "service", service.Name)

				if err := PullComposeImage(ctx, service.Spec.File, service.Name); err != nil {
					return err
				}

				logger.Info("Image pulled from remote registry", "image", csName, "service", service.Name)
				logger.Info("Restarting container", "service", service.Name)

				if err := RestartContainer(ctx, service.Spec.File, service.Name); err != nil {
					return err
				}

				logger.Info("Container restarted", "service", service.Name)
			}
		}
	}

	return nil
}
