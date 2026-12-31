// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/emmanuelgautier/liftoss/internal/api"
	"github.com/emmanuelgautier/liftoss/internal/authn"
	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/public"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/telemetry"
	"github.com/emmanuelgautier/liftoss/internal/verify"
	"github.com/emmanuelgautier/liftoss/web"
)

func newServeCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "serve", Short: "Run a server (api or public)"}
	cmd.AddCommand(&cobra.Command{
		Use:   procAPI,
		Short: "Run the authenticated API, web UI and MCP server (internal)",
		RunE:  func(cmd *cobra.Command, _ []string) error { return runAPI(cmd.Context()) },
	}, &cobra.Command{
		Use:   procPublic,
		Short: "Run the internet-facing server: badges, public project data and telemetry",
		RunE:  func(cmd *cobra.Command, _ []string) error { return runPublic(cmd.Context()) },
	})
	return cmd
}

func runAPI(ctx context.Context) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	if err := firstErr(c.ValidateStorage(), c.ValidateAPI()); err != nil {
		return err
	}
	log := newLogger(c.Log, os.Stdout)
	pool, err := storage.NewPool(ctx, c.Storage.DSN, c.Storage.APIPool, procAPI)
	if err != nil {
		return err
	}
	defer pool.Close()

	identity := storage.NewIdentity(pool)
	verifier := newVerifier(c, identity)
	startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := verifier.CheckStartup(startCtx); err != nil {
		// The IdP may start after us (docker compose): warn, verification
		// retries lazily on each request.
		log.Warn("OIDC provider not reachable at startup", "error", err)
	}
	sealer, err := newSealer(c.Secrets)
	if err != nil {
		return err
	}
	set := all.New(c.Collectors, log)
	srv := api.New(api.Deps{
		Config: c, Store: storage.NewStore(pool), Verifier: verifier, Identity: identity, Sealer: sealer, Log: log, WebFS: web.Dist(),
		Connectors: set, Verify: &verify.Verifier{GitHub: set.GitHub, Resolver: net.DefaultResolver}, Version: Version,
	})
	return srv.Run(ctx)
}

func runPublic(ctx context.Context) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	if err := firstErr(c.ValidateStorage(), c.ValidatePublic()); err != nil {
		return err
	}
	log := newLogger(c.Log, os.Stdout)
	pool, err := storage.NewPool(ctx, c.Storage.DSN, c.Storage.PublicPool, procPublic)
	if err != nil {
		return err
	}
	defer pool.Close()
	var opts []public.Option
	if t := c.Public.Telemetry; t.Enabled && t.GeoIPDB != "" {
		geo, err := telemetry.OpenMMDB(t.GeoIPDB)
		if err != nil {
			return err
		}
		defer func() { _ = geo.Close() }()
		opts = append(opts, public.WithGeo(geo))
	}
	return public.New(c.Public, storage.NewPublicStore(pool), log, opts...).Run(ctx)
}

// newVerifier builds the authn verifier. Requests to the identity provider
// go through httpx restricted to the issuer's host. Private addresses are
// allowed there: the issuer is operator configuration, often an internal
// service (e.g. the stub provider in docker compose), never user input.
func newVerifier(c *config.Root, id *storage.Identity) *authn.Verifier {
	cache := authn.NewCache(id, c.Auth.APIKeyCache)
	issuer, err := url.Parse(c.Auth.OIDC.IssuerURL)
	if err != nil || issuer.Host == "" {
		return authn.New(c.Auth, cache, nil)
	}
	hosts := []string{issuer.Hostname()}
	internal, _ := url.Parse(c.Auth.OIDC.InternalIssuerURL)
	if internal != nil && internal.Host != "" {
		hosts = append(hosts, internal.Hostname())
	}
	hc := httpx.New(httpx.Options{
		UserAgent: c.Collectors.UserAgent, Timeout: 10 * time.Second, MaxBodyBytes: 1 << 20,
		AllowedHosts: hosts, AllowPrivateIPs: true,
	}).StdClient()
	if internal != nil && internal.Host != "" {
		hc.Transport = rewriteOrigin(hc.Transport, issuer, internal)
	}
	return authn.New(c.Auth, cache, hc)
}

// rewriteOrigin sends requests for from's origin to to's origin.
func rewriteOrigin(next http.RoundTripper, from, to *url.URL) http.RoundTripper {
	return roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme == from.Scheme && r.URL.Host == from.Host {
			r = r.Clone(r.Context())
			r.URL.Scheme, r.URL.Host, r.Host = to.Scheme, to.Host, ""
		}
		return next.RoundTrip(r)
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newSealer(c config.SecretsConfig) (*secrets.Sealer, error) {
	kr, err := secrets.NewLocalKeyring(c.MasterKey)
	if err != nil {
		return nil, err
	}
	return secrets.NewSealer(kr), nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
