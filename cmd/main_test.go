package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/MohsenParandvar/reployer/cmd/flags"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestRunRejectsInvalidFlagCombinations covers the invocations that must
// exit with a non-zero code.
func TestRunRejectsInvalidFlagCombinations(t *testing.T) {
	tests := []struct {
		name  string
		flags flags.CLIFlags
	}{
		{
			name:  "daemon and update together",
			flags: flags.CLIFlags{Daemon: true, Update: true, ConfigPath: "reployer.yml"},
		},
		{
			name:  "neither daemon nor update",
			flags: flags.CLIFlags{ConfigPath: "reployer.yml"},
		},
		{
			name:  "update without service",
			flags: flags.CLIFlags{Update: true, ConfigPath: "reployer.yml"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := run(context.Background(), tt.flags, discardLogger())
			if err == nil {
				t.Fatal("run() = nil, want an error (must exit non-zero)")
			}
		})
	}
}

// TestRunMissingConfigIsAnError verifies configuration failures propagate
// out of run so main exits non-zero (previously -update failures only
// logged and exited 0).
func TestRunMissingConfigIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-config.yml")

	err := run(context.Background(), flags.CLIFlags{
		Update:     true,
		Service:    "web",
		ConfigPath: missing,
	}, discardLogger())
	if err == nil {
		t.Fatal("run() = nil for a missing config, want an error (must exit non-zero)")
	}

	err = run(context.Background(), flags.CLIFlags{
		Daemon:     true,
		ConfigPath: missing,
	}, discardLogger())
	if err == nil {
		t.Fatal("run() = nil for a missing config in daemon mode, want an error")
	}
}

// TestRunInvalidConfigIsAnError verifies configuration failures from config
// loading also produce an error (non-zero exit).
func TestRunInvalidConfigIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	// Malformed YAML: fails to parse with both lenient and strict decoders.
	if err := os.WriteFile(path, []byte("services: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := run(context.Background(), flags.CLIFlags{
		Daemon:     true,
		ConfigPath: path,
	}, discardLogger())
	if err == nil {
		t.Fatal("run() = nil for an invalid config, want an error")
	}
}
