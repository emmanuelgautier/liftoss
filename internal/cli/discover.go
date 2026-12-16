// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/discover"
)

func newDiscoverCommand() *cobra.Command {
	var repo string
	var asJSON, offline bool
	cmd := &cobra.Command{
		Use:   "discover <github-url | path>",
		Short: "List the distributions detected for a repository",
		Long: `Detects where a repository is published (npm, PyPI, Go modules, Docker Hub,
GHCR, Homebrew…) from its manifests, build files and workflows, then checks
each candidate on its registry. Takes a GitHub URL (read through the GitHub
API) or a local checkout.

Only collectors.* settings are read from the config; no database is needed.
Set LIFTOSS_COLLECTORS__GITHUB__TOKEN to avoid GitHub's anonymous rate limit.`,
		Example: `  liftoss discover https://github.com/acme/widget
  liftoss discover . --offline
  liftoss discover ./checkout --repo github.com/acme/tool --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			d := &discover.Discoverer{}
			if !offline {
				d.Set = all.New(c.Collectors, slog.New(slog.DiscardHandler))
			}
			target := args[0]
			var res discover.Result
			if st, serr := os.Stat(target); serr == nil && st.IsDir() {
				res, err = d.Local(cmd.Context(), target, repo)
			} else {
				if offline {
					return fmt.Errorf("--offline needs a local path")
				}
				res, err = d.Repo(cmd.Context(), target)
			}
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(res)
			}
			printDiscovery(cmd.OutOrStdout(), res)
			return nil
		},
	}
	cmd.Flags().StringVar(&repo, "repo", "", "GitHub repository of a local checkout (default: the origin remote)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.Flags().BoolVar(&offline, "offline", false, "only read files; no registry or ecosyste.ms checks (local paths only)")
	return cmd
}

func printDiscovery(w io.Writer, r discover.Result) {
	fmt.Fprintf(w, "Repository: %s\n\n", r.RepoURL)
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "REGISTRY\tIDENTIFIER\tCONFIDENCE\tSUPPORTED\tSOURCE")
	for _, c := range r.Candidates {
		sup := "yes"
		if !c.Supported {
			sup = "not yet"
		}
		fmt.Fprintf(tw, "%s\t%s\t%.0f%%\t%s\t%s\n", c.Registry, c.Identifier, c.Confidence*100, sup, c.Source)
	}
	_ = tw.Flush()
	if len(r.Candidates) == 0 {
		fmt.Fprintln(w, "(no distributions detected)")
	}
	fmt.Fprintln(w)
	for _, c := range r.Candidates {
		fmt.Fprintf(w, "- %s %s: %s\n", c.Registry, c.Identifier, c.Reason)
	}
	if len(r.Warnings) > 0 {
		fmt.Fprintf(w, "\nWarnings:\n  %s\n", strings.Join(r.Warnings, "\n  "))
	}
	fmt.Fprintf(w, "\nFiles checked: %s\n", strings.Join(r.FilesChecked, ", "))
}
