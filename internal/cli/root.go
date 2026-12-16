// SPDX-License-Identifier: AGPL-3.0-only

// Package cli wires up the liftoss binary's subcommands. One binary, one
// entrypoint: `serve api`, `serve public` and `worker` are long-lived
// processes; `migrate`, `workspace`, `apikey`, `secrets` and `healthcheck`
// are the operator CLI; `discover`, `lint` and `mcp` are maintainer tools.
package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/config"
)

// Version, Commit and Date are set through -ldflags (see .goreleaser.yaml).
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// Process names, shared by serve/worker/healthcheck.
const (
	procAPI    = "api"
	procPublic = "public"
	procWorker = "worker"
)

// configPaths backs the repeatable -c/--config flag: one config document for
// every subcommand, later files layered over earlier ones.
var configPaths []string

// NewRootCommand builds the command tree.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "liftoss",
		Short:         "liftoss: adoption tracking for open-source maintainers",
		Version:       fmt.Sprintf("%s (commit %s, built %s)", Version, Commit, Date),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringArrayVarP(&configPaths, "config", "c", nil,
		"config YAML file (repeatable; later files override earlier ones; LIFTOSS_* env vars override files)")

	root.AddCommand(
		newServeCommand(),
		newWorkerCommand(),
		newMigrateCommand(),
		newWorkspaceCommand(),
		newAPIKeyCommand(),
		newSecretsCommand(),
		newHealthcheckCommand(),
		newDiscoverCommand(),
		newLintCommand(),
		newGenerateCommand(),
		newMCPCommand(),
		newPyPIBackfillCommand(),
	)
	return root
}

// Execute runs the root command and returns the exit code.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := NewRootCommand().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		var ec exitCoder
		if asExitCoder(err, &ec) {
			return ec.ExitCode()
		}
		return 1
	}
	return 0
}

type exitCoder interface{ ExitCode() int }

func asExitCoder(err error, target *exitCoder) bool {
	for err != nil {
		if ec, ok := err.(exitCoder); ok { //nolint:errorlint // walking the chain by hand
			*target = ec
			return true
		}
		u, ok := err.(interface{ Unwrap() error }) //nolint:errorlint
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func loadConfig() (*config.Root, error) {
	c, err := config.Load(configPaths)
	if err != nil {
		return nil, fmt.Errorf("config error:\n%w", err)
	}
	return c, nil
}

func newLogger(c config.LogConfig, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: parseLevel(c.Level)}
	var h slog.Handler = slog.NewJSONHandler(w, opts)
	if c.Format == "text" {
		h = slog.NewTextHandler(w, opts)
	}
	log := slog.New(h).With("version", Version)
	slog.SetDefault(log)
	return log
}

func parseLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
