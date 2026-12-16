// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/discover"
	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
)

// exitError carries a process exit code.
type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string { return e.msg }
func (e exitError) ExitCode() int { return e.code }

// discoverThreshold is the confidence above which discovered
// distributions are linted without being declared.
const discoverThreshold = 0.9

func newLintCommand() *cobra.Command {
	var format, repo, failOn string
	var offline bool
	cmd := &cobra.Command{
		Use:   "lint [path]",
		Short: "Check .liftoss.yaml and compare it with live registry listings",
		Long: `Validates the repository manifest (.liftoss.yaml) against its schema
(schema/liftoss/v1.schema.json), then fetches the live listing of every
distribution (those declared in the manifest, plus those discovered with
high confidence) and compares descriptions, keywords, licenses, links and
registry limits with the manifest's listing section (or, without one, with
the GitHub repository).

path is a checkout (default ".") or the manifest file itself. Exit code 1
when a finding reaches --fail-on (default: error), 2 when the manifest is
missing. Formats: text (default), json, github (workflow annotations).

Only collectors.* settings are read from the config. Set
LIFTOSS_COLLECTORS__GITHUB__TOKEN (or GITHUB_TOKEN in GitHub Actions) to
avoid GitHub's anonymous rate limit.`,
		Example: `  liftoss lint
  liftoss lint --offline .liftoss.yaml
  liftoss lint --format github --fail-on warning`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			minSev, err := parseFailOn(failOn)
			if err != nil {
				return err
			}
			path := "."
			if len(args) == 1 {
				path = args[0]
			}
			root := path
			if st, err := os.Stat(path); err == nil && st.IsDir() {
				path = filepath.Join(path, manifest.FileName)
			} else {
				root = filepath.Dir(path)
			}
			b, err := os.ReadFile(path) //nolint:gosec // reading the user's own file is the point
			if errors.Is(err, fs.ErrNotExist) {
				return exitError{code: 2, msg: fmt.Sprintf("%s not found", path)}
			}
			if err != nil {
				return err
			}
			rep := lint.Manifest(path, b)
			if !offline && !rep.Failed() {
				listings, err := liveListings(cmd.Context(), root, repo, b)
				if err != nil {
					return err
				}
				rep.Listings = listings
			}
			if err := printLint(cmd.OutOrStdout(), format, rep); err != nil {
				return err
			}
			if n := rep.CountAtLeast(minSev); n > 0 {
				return exitError{code: 1, msg: fmt.Sprintf("%d finding(s) at %s level or above", n, minSev)}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "text", "output format: text, json or github")
	cmd.Flags().StringVar(&repo, "repo", "", "GitHub repository (default: the checkout's origin remote)")
	cmd.Flags().StringVar(&failOn, "fail-on", "error", "lowest severity that fails: error, warning or info")
	cmd.Flags().BoolVar(&offline, "offline", false, "only validate the manifest; fetch nothing")
	return cmd
}

func parseFailOn(s string) (lint.Severity, error) {
	switch lint.Severity(s) {
	case lint.SeverityError, lint.SeverityWarning, lint.SeverityInfo:
		return lint.Severity(s), nil
	}
	return "", fmt.Errorf("--fail-on must be error, warning or info")
}

// liveListings fetches the public listing of every distribution of the
// repository and runs the listing rules.
func liveListings(ctx context.Context, root, repoFlag string, manifestBytes []byte) ([]lint.ListingFinding, error) {
	c, err := loadConfig()
	if err != nil {
		return nil, err
	}
	if c.Collectors.GitHub.Token == "" {
		c.Collectors.GitHub.Token = os.Getenv("GITHUB_TOKEN") // GitHub Actions
	}
	repoURL := repoFlag
	if repoURL == "" {
		repoURL = discover.OriginURL(root)
	}
	owner, name, err := github.ParseRepoURL(repoURL)
	if err != nil {
		return nil, fmt.Errorf("cannot tell which GitHub repository this is; pass --repo: %w", err)
	}
	repo := owner + "/" + name
	set := all.New(c.Collectors, slog.New(slog.DiscardHandler))
	m, _, _ := manifest.Parse(manifestBytes)

	// What to lint: GitHub, the manifest's distributions, and confident
	// discoveries (ignoring what the manifest ignores).
	targets := map[string]lint.RegistryListing{"github\x00" + repo: {Registry: "github", Identifier: repo}}
	add := func(registry, id string) {
		if !connectors.IsSupported(registry) || m.Ignored(registry, id) {
			return
		}
		if norm, err := connectors.NormalizeIdentifier(connectors.Registry(registry), id); err == nil {
			targets[registry+"\x00"+norm] = lint.RegistryListing{Registry: registry, Identifier: norm}
		}
	}
	for _, d := range m.Distributions {
		add(d.Registry, d.Name)
	}
	res, err := (&discover.Discoverer{Set: set}).Local(ctx, root, "https://github.com/"+repo)
	if err != nil {
		return nil, err
	}
	for _, cand := range res.Candidates {
		if cand.Confidence >= discoverThreshold {
			add(cand.Registry, cand.Identifier)
		}
	}

	in := lint.Input{Repo: repo, Manifest: m.Listing, MCP: m.MCP}
	var missing []lint.ListingFinding
	keys := make([]string, 0, len(targets))
	for k := range targets {
		keys = append(keys, k)
	}
	sort.Strings(keys) // stable output for CI
	for _, k := range keys {
		t := targets[k]
		conn := set.Get(connectors.Registry(t.Registry))
		r, err := conn.Collect(ctx, connectors.Target{Identifier: t.Identifier}, nil)
		switch {
		case errors.Is(err, connectors.ErrNotFound):
			missing = append(missing, lint.ListingFinding{Finding: lint.Finding{Rule: t.Registry + "/not-found", Severity: lint.SeverityWarning,
				Message: "not found on the registry (not published yet?)"}, Registry: t.Registry, Identifier: t.Identifier})
			continue
		case err != nil:
			return nil, fmt.Errorf("%s %s: %w", t.Registry, t.Identifier, err)
		}
		if r.Listing != nil {
			t.Listing = *r.Listing
		}
		in.Listings = append(in.Listings, t)
	}
	readToolsFile(root, m.MCP, in.Listings)
	return append(lint.Listings(in), missing...), nil
}

// readToolsFile adds the manifest's tools file (a saved tools/list result in
// the checkout) to the GitHub listing, where the tool rules read it.
func readToolsFile(root string, m *manifest.MCP, listings []lint.RegistryListing) {
	if m == nil || m.ToolsFile == "" {
		return
	}
	for i := range listings {
		if listings[i].Registry != string(connectors.GitHub) {
			continue
		}
		if listings[i].Listing.Extra == nil {
			listings[i].Listing.Extra = map[string]any{}
		}
		x := listings[i].Listing.Extra
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(m.ToolsFile))) //nolint:gosec // a path of the checkout the user points at, validated to stay inside it
		if err == nil {
			var tools []mcptools.Tool
			if tools, err = mcptools.Parse(b); err == nil {
				x["mcp_tools"] = tools
				return
			}
		}
		x["mcp_tools_error"] = "mcp.tools_file " + m.ToolsFile + ": " + err.Error()
	}
}

func printLint(w io.Writer, format string, r lint.Report) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	case "github":
		for _, f := range r.Findings {
			fmt.Fprintf(w, "::%s file=%s,title=%s::%s\n", f.Severity.Annotation(), r.File, f.Rule, escapeAnnotation(f.Message))
		}
		for _, f := range r.Listings {
			fmt.Fprintf(w, "::%s file=%s,title=%s::%s\n", f.Severity.Annotation(), r.File, f.Rule, escapeAnnotation(listingText(f)))
		}
		return nil
	case formatText:
		if len(r.Findings) == 0 && len(r.Listings) == 0 {
			fmt.Fprintf(w, "%s: ok\n", r.File)
			return nil
		}
		for _, f := range r.Findings {
			fmt.Fprintf(w, "%s: %s [%s] %s\n", r.File, f.Severity, f.Rule, f.Message)
		}
		for _, f := range r.Listings {
			fmt.Fprintf(w, "%s [%s] %s\n", f.Severity, f.Rule, listingText(f))
		}
		return nil
	}
	return fmt.Errorf("unknown format %q (text, json, github)", format)
}

func listingText(f lint.ListingFinding) string {
	s := f.Message
	if f.Expected != "" || f.Actual != "" {
		s += fmt.Sprintf(" (expected %q, found %q)", f.Expected, f.Actual)
	}
	if f.Fix != "" {
		s += ": " + f.Fix
	}
	if f.Registry != "" {
		s = f.Registry + " " + f.Identifier + ": " + s
	}
	return s
}

// escapeAnnotation applies the GitHub workflow command escaping.
func escapeAnnotation(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}
