// SPDX-License-Identifier: AGPL-3.0-only

// Command liftoss is the single entrypoint of every liftoss process: the
// long-lived servers (`serve api`, `serve public`, `worker`), the operator
// CLI and the maintainer tools. See internal/cli and docs/architecture.md.
package main

import (
	"os"

	"github.com/emmanuelgautier/liftoss/internal/cli"
)

// version, commit and date are set through -ldflags (see .goreleaser.yaml).
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	cli.Version = version
	cli.Commit = commit
	cli.Date = date
	os.Exit(cli.Execute())
}
