package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MohsenParandvar/reployer/cmd/flags"
	"github.com/MohsenParandvar/reployer/internal/config"
	"github.com/MohsenParandvar/reployer/internal/engine"
	"github.com/MohsenParandvar/reployer/internal/scheduler"
)

func main() {
	logger := slog.Default()
	if err := runMain(logger); err != nil {
		logger.Error(err.Error())
		os.Exit(1)
	}
}

// runMain sets up the signal-aware context, parses the CLI flags and runs
// the requested mode. Returning the error (instead of calling os.Exit
// directly) lets the deferred cleanup run before the process exits.
func runMain(logger *slog.Logger) error {
	// Cancel the context on Ctrl+C (SIGINT) or `docker stop` (SIGTERM) so
	// the scheduler shuts down cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return run(ctx, flags.ParseFlags(), logger)
}

func run(ctx context.Context, cliFlags flags.CLIFlags, logger *slog.Logger) error {
	if cliFlags.Daemon && cliFlags.Update {
		return errors.New("don't use -daemon and -update at the same time")
	}
	if !cliFlags.Daemon && !cliFlags.Update {
		flag.Usage()
		return errors.New("one of -daemon (watch for updates) or -update (deploy a service once) is required")
	}
	if cliFlags.Update && cliFlags.Service == "" {
		return errors.New("set -service to the name of the service to update")
	}

	configs, err := config.Load(cliFlags.ConfigPath)
	if err != nil {
		return err
	}

	eng := engine.New(configs, logger)

	if cliFlags.Daemon {
		sch := scheduler.New(time.Duration(configs.IntervalSeconds) * time.Second)

		logger.Info("Daemon Mode Started...")
		return sch.Run(ctx, func(ctx context.Context) error {
			return eng.Check(ctx)
		}, logger)
	}

	if err := eng.ManualDeploy(ctx, cliFlags.Service, cliFlags.Tag); err != nil {
		return err
	}

	return nil
}
