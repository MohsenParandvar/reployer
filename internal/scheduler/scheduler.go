package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/MohsenParandvar/reployer/internal/errs"
)

type Scheduler struct {
	interval time.Duration
}

func New(interval time.Duration) *Scheduler {
	return &Scheduler{
		interval: interval,
	}
}

// Run executes job immediately and then on every tick until ctx is
// canceled. Non-fatal job errors are logged and the loop keeps going; only
// a fatal docker daemon failure (errors.Is errs.ErrDockerDaemon) aborts.
func (s *Scheduler) Run(ctx context.Context, job func(context.Context) error, logger *slog.Logger) error {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	runJob := func() error {
		if err := job(ctx); err != nil {
			if errors.Is(err, errs.ErrDockerDaemon) {
				return err
			}
			logger.Warn(err.Error())
		}
		return nil
	}

	// first run (immediate)
	if err := runJob(); err != nil {
		return err
	}

	for {
		select {
		case <-ticker.C:
			if err := runJob(); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}
