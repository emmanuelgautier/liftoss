// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/spf13/cobra"
)

const healthcheckTimeout = 3 * time.Second

// newHealthcheckCommand probes a running process's /healthz from inside its
// own container: the image is distroless (no shell, no curl), so the binary
// does the request itself. It reads the same config as the process, so it
// follows listen-address overrides.
func newHealthcheckCommand() *cobra.Command {
	return &cobra.Command{
		Use:       "healthcheck <api|public|worker>",
		Short:     "Probe a running process's /healthz (for container healthchecks)",
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		ValidArgs: []string{procAPI, procPublic, procWorker},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			addr := map[string]string{procAPI: c.API.ListenAddr, procPublic: c.Public.ListenAddr, procWorker: c.Worker.HealthAddr}[args[0]]
			u, err := healthURL(addr)
			if err != nil {
				return err
			}
			return probe(cmd.Context(), u)
		},
	}
}

// healthURL turns a listen address into a loopback URL: a wildcard bind is
// not dialable, but 127.0.0.1 reaches it from inside the container.
func healthURL(listenAddr string) (string, error) {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "", fmt.Errorf("invalid listen address %q: %w", listenAddr, err)
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func probe(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // loopback URL built from our own config
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: %s returned %s", url, resp.Status)
	}
	return nil
}
