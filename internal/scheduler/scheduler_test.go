package scheduler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MohsenParandvar/reployer/internal/errs"
)

func testLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, nil))
}

func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// TestRunFirstRunIsImmediate verifies the job runs right away, not only
// after the first tick, and that canceling the context stops Run cleanly.
func TestRunFirstRunIsImmediate(t *testing.T) {
	var runs atomic.Int64
	first := make(chan struct{}, 1)
	job := func(context.Context) error {
		if runs.Add(1) == 1 {
			first <- struct{}{}
		}
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- New(10*time.Millisecond).Run(ctx, job, testLogger(&bytes.Buffer{}))
	}()

	waitFor(t, first, "first immediate run")
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() = %v after context cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not return after context cancel")
	}
}

// TestRunLogsNonFatalErrorsAndKeepsGoing verifies a non-fatal error on the
// first (immediate) run is logged like the loop errors and does not stop
// the scheduler.
func TestRunLogsNonFatalErrorsAndKeepsGoing(t *testing.T) {
	var buf bytes.Buffer
	var runs atomic.Int64
	second := make(chan struct{}, 1)
	job := func(context.Context) error {
		if runs.Add(1) == 2 {
			second <- struct{}{}
		}
		return errors.New("transient failure")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- New(5*time.Millisecond).Run(ctx, job, testLogger(&buf))
	}()

	// Reaching the second run proves the loop continued after the first
	// run's non-fatal error.
	waitFor(t, second, "second run after a non-fatal error")
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() = %v, want nil for non-fatal errors", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not return after context cancel")
	}

	if got := buf.String(); got == "" || !bytes.Contains([]byte(got), []byte("transient failure")) {
		t.Errorf("non-fatal error must be logged, got %q", got)
	}
}

// TestRunFatalErrorOnFirstRun verifies a fatal docker daemon failure on the
// immediate run aborts with the error.
func TestRunFatalErrorOnFirstRun(t *testing.T) {
	job := func(context.Context) error {
		return fmt.Errorf("%w: connection refused", errs.ErrDockerDaemon)
	}

	err := New(time.Hour).Run(context.Background(), job, testLogger(&bytes.Buffer{}))
	if err == nil {
		t.Fatal("Run() must return the fatal error")
	}
	if !errors.Is(err, errs.ErrDockerDaemon) {
		t.Errorf("errors.Is(%v, ErrDockerDaemon) = false, want true", err)
	}
}

// TestRunFatalErrorInLoop verifies a fatal docker daemon failure during the
// tick loop aborts the scheduler.
func TestRunFatalErrorInLoop(t *testing.T) {
	var runs atomic.Int64
	job := func(context.Context) error {
		if runs.Add(1) == 1 {
			return nil // first (immediate) run succeeds
		}
		return fmt.Errorf("%w: connection refused", errs.ErrDockerDaemon)
	}

	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		done <- New(5*time.Millisecond).Run(ctx, job, testLogger(&bytes.Buffer{}))
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Run() must return the fatal error")
		}
		if !errors.Is(err, errs.ErrDockerDaemon) {
			t.Errorf("errors.Is(%v, ErrDockerDaemon) = false, want true", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not abort on a fatal error")
	}
}
