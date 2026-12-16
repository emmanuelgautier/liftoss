// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/discover"
	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
)

// formatText is the default output format of the maintainer commands.
const formatText = "text"

func newGenerateCommand() *cobra.Command {
	var format, repo, dir string
	cmd := &cobra.Command{
		Use:   "generate [registry...]",
		Short: "Render listing snippets and a checklist from .liftoss.yaml",
		Long: `Renders the listing section of .liftoss.yaml as ready-to-paste snippets
for the files that feed each registry (package.json, pyproject.toml,
Cargo.toml, Dockerfile OCI labels, doc.go, Homebrew formula, snapcraft.yaml,
.nuspec, winget locale manifest, Scoop manifest), for an MCP server the
server.json entry and an install section (Claude Code, Cursor, VS Code,
Codex, Gemini CLI and a generic config) built from the declared packages,
and lists the fields only
a registry's website can set (GitHub About and social preview, Docker Hub
short description and overview, Snap Store icon, screenshots and
categories) with the page to edit them on.

Nothing is fetched and nothing is written: copy what you need. Without
arguments, the registries are those declared in the manifest plus GitHub,
or every supported registry when the manifest declares none.`,
		Example: `  liftoss generate
  liftoss generate npm dockerhub
  liftoss generate --format json`,
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return append(lint.Generators(), string(connectors.GitHub)), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			path := filepath.Join(dir, manifest.FileName)
			b, err := os.ReadFile(path) //nolint:gosec // reading the user's own file is the point
			if errors.Is(err, fs.ErrNotExist) {
				return exitError{code: 2, msg: fmt.Sprintf("%s not found", path)}
			}
			if err != nil {
				return err
			}
			m, issues, err := manifest.Parse(b)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if len(issues) > 0 {
				return fmt.Errorf("%s: %s (run liftoss lint --offline)", path, issues[0])
			}
			if m.Listing == nil {
				return exitError{code: 2, msg: path + " has no listing section: nothing to generate from"}
			}
			repoURL := repo
			if repoURL == "" {
				repoURL = discover.OriginURL(dir)
			}
			in := lint.Input{Manifest: m.Listing, MCP: m.MCP}
			if owner, name, err := github.ParseRepoURL(repoURL); err == nil {
				in.Repo = owner + "/" + name
			}
			registries := args
			for _, r := range registries {
				if !connectors.IsSupported(r) {
					return fmt.Errorf("unknown registry %q", r)
				}
			}
			if len(registries) == 0 {
				registries = defaultGenerateRegistries(m)
			}
			for _, d := range m.Distributions {
				if id, err := connectors.NormalizeIdentifier(connectors.Registry(d.Registry), d.Name); err == nil {
					in.Listings = append(in.Listings, lint.RegistryListing{Registry: d.Registry, Identifier: id})
				}
			}
			return printKit(cmd.OutOrStdout(), format, lint.BuildKit(in, registries...))
		},
	}
	cmd.Flags().StringVar(&format, "format", formatText, "output format: text or json")
	cmd.Flags().StringVar(&repo, "repo", "", "GitHub repository (default: the checkout's origin remote)")
	cmd.Flags().StringVarP(&dir, "dir", "C", ".", "the checkout holding .liftoss.yaml")
	return cmd
}

func defaultGenerateRegistries(m manifest.Manifest) []string {
	gh := string(connectors.GitHub)
	out := []string{gh}
	seen := map[string]bool{gh: true}
	for _, d := range m.Distributions {
		if connectors.IsSupported(d.Registry) && !seen[d.Registry] {
			seen[d.Registry] = true
			out = append(out, d.Registry)
		}
	}
	if len(out) == 1 {
		// The MCP kit only makes sense for an MCP server: it is generated
		// when declared or requested.
		for _, r := range lint.Generators() {
			if r != string(connectors.MCP) {
				out = append(out, r)
			}
		}
	}
	return out
}

func printKit(w io.Writer, format string, k lint.Kit) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(k)
	case formatText:
		for _, s := range k.Snippets {
			fmt.Fprintf(w, "## %s: %s\n\n%s", s.Registry, s.File, s.Content)
			if s.Note != "" {
				fmt.Fprintf(w, "\nNote: %s\n", s.Note)
			}
			fmt.Fprintln(w)
		}
		if len(k.Checklist) > 0 {
			fmt.Fprintln(w, "## Set by hand on the registry websites")
			fmt.Fprintln(w)
			for _, c := range k.Checklist {
				line := fmt.Sprintf("- [ ] %s %s: %s", c.Registry, c.Identifier, c.Label)
				if c.Value != "" {
					line += " = " + strings.ReplaceAll(c.Value, "\n", " ")
				}
				fmt.Fprintf(w, "%s\n      %s\n", strings.TrimRight(line, " "), c.SettingsURL)
			}
		}
		return nil
	}
	return fmt.Errorf("unknown format %q (text, json)", format)
}
