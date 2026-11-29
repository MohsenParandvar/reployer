package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/MohsenParandvar/reployer/internal/config"
	"github.com/MohsenParandvar/reployer/internal/docker"
	"github.com/MohsenParandvar/reployer/internal/errs"
)

// Function variables so tests can stub the docker layer without a running
// Docker daemon.
var (
	deployComposeService      = docker.DeployComposeService
	forceDeployComposeService = docker.ForceDeployComposeService
	changeServiceTag          = docker.ChangeServiceTag
	checkContainerHealth      = docker.CheckContainerHealth
)

type Engine struct {
	cfg *config.Config
	log *slog.Logger
}

func New(configs *config.Config, logger *slog.Logger) *Engine {
	return &Engine{
		cfg: configs,
		log: logger,
	}
}

// Check inspects every configured service. A failure in one service is
// logged with its service name and collected, but never stops the remaining
// services. The collected errors are returned joined so callers can still
// detect a fatal condition (e.g. an unreachable docker daemon) through
// errors.Is.
func (e *Engine) Check(ctx context.Context) error {
	var failures []error

	for _, service := range e.cfg.Services {
		if err := e.checkService(ctx, service); err != nil {
			e.log.Error("service check failed", "service", service.Name, "error", err)
			failures = append(failures, fmt.Errorf("service %q: %w", service.Name, err))
		}
	}

	return errors.Join(failures...)
}

func (e *Engine) checkService(ctx context.Context, service config.Service) error {
	switch service.Deployer {
	case config.DeployerCompose:
		if !config.IsSupportedUpdatePolicy(service.Policy) {
			return fmt.Errorf("%w: %q", errs.ErrUnknownUpdatePolicy, service.Policy)
		}
		return deployComposeService(ctx, service, e.log)
	default:
		return fmt.Errorf("%w: %q", errs.ErrUnknownDeployer, service.Deployer)
	}
}

func (e *Engine) ManualDeploy(ctx context.Context, serviceName string, tag string) error {
	for _, service := range e.cfg.Services {
		if service.Name != serviceName {
			continue
		}

		switch service.Deployer {
		case config.DeployerCompose:
			if tag != "" {
				e.log.Info("Changing image tag", "service", serviceName, "tag", tag)

				if err := changeServiceTag(service.Spec.File, serviceName, tag); err != nil {
					return err
				}

				e.log.Info("Image tag changed", "service", serviceName, "tag", tag)
			}

			if err := forceDeployComposeService(ctx, service, e.log); err != nil {
				return err
			}
			e.log.Info("Image deployed", "service", serviceName)

			if service.Rollback.Enabled {
				e.log.Warn("rollback.enabled is monitoring only and not implemented yet: container status will be reported, no rollback will happen",
					"service", serviceName)

				containerStatus, err := checkContainerHealth(ctx, service.Spec.File, serviceName)

				if err != nil {
					return err
				}

				e.log.Info("Checking Container...", "status", containerStatus, "service", serviceName)
			}

			return nil
		default:
			return fmt.Errorf("%w: %q", errs.ErrUnknownDeployer, service.Deployer)
		}
	}

	return errs.ErrServiceNotFound
}
