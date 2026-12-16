// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/apikey"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/mcp"
)

// envAPIKey holds the API key for `liftoss mcp`. It is never a flag:
// command lines are visible to other users of the machine.
const envAPIKey = "LIFTOSS_API_KEY"

func newMCPCommand() *cobra.Command {
	var server string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run the read-only MCP server over stdio, against a liftoss server",
		Long: `Serves liftoss's read-only MCP tools (list_projects, get_project_stats,
compare_periods, metadata_diff, security_findings, release_propagation, distribution_gaps, adoption_index, milestones) over
stdio, for MCP clients that launch a local command. Data comes from a liftoss
server's REST API, authenticated with an API key that has the "read" scope,
read from the ` + envAPIKey + ` environment variable.

The server's own /mcp endpoint (streamable HTTP) offers the same tools to
clients that connect over HTTP.`,
		Example: `  ` + envAPIKey + `=lft_… liftoss mcp --server https://liftoss.example.com`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			key := os.Getenv(envAPIKey)
			if !strings.HasPrefix(key, apikey.Prefix) {
				return fmt.Errorf("set %s to a liftoss API key (lft_…) with the read scope", envAPIKey)
			}
			if server == "" {
				c, err := loadConfig()
				if err != nil {
					return err
				}
				server = c.API.BaseURL
			}
			u, err := url.Parse(server)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return errors.New("--server must be the liftoss server's base URL, e.g. https://liftoss.example.com")
			}
			// The server is chosen by the person running the command, often
			// on a private network: private addresses are allowed, but only
			// this one host is.
			hc := httpx.New(httpx.Options{
				UserAgent: "liftoss-mcp/" + Version, Timeout: 30 * time.Second, MaxBodyBytes: 8 << 20, MaxRetries: 1,
				AllowedHosts: []string{u.Hostname()}, AllowPrivateIPs: true,
			})
			s := mcp.NewServer(mcp.HTTPBackend{Client: hc, Base: server, Key: key}, Version)
			return s.Run(cmd.Context(), &sdk.StdioTransport{})
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "liftoss server base URL (default: api.base_url from the config)")
	return cmd
}
