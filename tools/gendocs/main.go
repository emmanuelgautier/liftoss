// SPDX-License-Identifier: AGPL-3.0-only

// Command gendocs generates docs/configuration.md from the internal/config
// structs, by reflection over config.Root and its koanf tags, so key names,
// env var names and defaults in the doc can never drift from what
// config.Load parses. Descriptions are hand-written below; a test fails when
// a config key has none.
//
// Run: go run ./tools/gendocs > docs/configuration.md
package main

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/config"
)

type row struct {
	Path    string
	EnvVar  string
	Type    string
	Default string
}

var descriptions = map[string]string{
	"log.level":  "Log level: debug, info, warn, error.",
	"log.format": "Log format: json (default, for production) or text.",

	"storage.dsn":                   "Postgres connection string (`postgres://…`). No default. Prefer the env var so the password stays out of files.",
	"storage.api_pool.max_conns":    "Max connections in the `serve api` pool.",
	"storage.api_pool.min_conns":    "Min (kept-warm) connections in the `serve api` pool.",
	"storage.public_pool.max_conns": "Max connections in the `serve public` pool. Independent from the API pool so dashboard load can never starve badge serving.",
	"storage.public_pool.min_conns": "Min connections in the `serve public` pool.",
	"storage.worker_pool.max_conns": "Max connections in the `worker` pool.",
	"storage.worker_pool.min_conns": "Min connections in the `worker` pool.",

	"api.listen_addr":                    "Listen address of `serve api` (REST API, web UI, MCP).",
	"api.base_url":                       "Externally reachable base URL of `serve api`. Used for MCP OAuth protected-resource metadata (RFC 9728) and OIDC redirect URIs.",
	"api.public_base_url":                "Externally reachable base URL of `serve public`, shown in the UI for badge snippets.",
	"api.dev_mode":                       "Serve `/openapi.yaml` and `/docs` unauthenticated. Off by default; never enable in production without a reason.",
	"api.openapi_spec_path":              "Path of the OpenAPI document served in dev mode.",
	"api.cors_allowed_origins":           "Browser origins allowed to call the API cross-origin (the embedded UI is same-origin and needs none). Exact `scheme://host[:port]` matches; `*` is rejected. Credentials are never allowed.",
	"api.read_timeout":                   "HTTP read timeout.",
	"api.write_timeout":                  "HTTP write timeout.",
	"api.max_body_bytes":                 "Maximum request body size.",
	"api.rate_limit.requests_per_sec":    "Per-identity request rate (token bucket), after authentication.",
	"api.rate_limit.burst":               "Per-identity burst size.",
	"api.mcp_enabled":                    "Serve the read-only MCP server (streamable HTTP) at `/mcp`.",
	"api.web.enabled":                    "Serve the embedded web UI.",
	"api.web.oidc_client_id":             "OIDC client ID of the web UI (a public client using Authorization Code + PKCE). Served to the browser at `/config.json`, so it must not be secret.",
	"api.web.oidc_scopes":                "Scopes the web UI requests at login.",
	"api.web.oidc_resource":              "Optional RFC 8707 `resource` the web UI sends at login and token exchange, so the provider issues access tokens whose `aud` is this API (set it to `auth.oidc.audience`). Leave empty for providers that set the audience another way (Keycloak mappers, Zitadel project roles, Auth0 default audience).",
	"public.listen_addr":                 "Listen address of `serve public` (badges, public project data, telemetry).",
	"public.base_url":                    "Externally reachable base URL of `serve public`.",
	"public.read_timeout":                "HTTP read timeout.",
	"public.write_timeout":               "HTTP write timeout.",
	"public.rate_limit.requests_per_sec": "Per-client-IP request rate (token bucket). The IP is only used in memory.",
	"public.rate_limit.burst":            "Per-client-IP burst size.",
	"public.badge_cache_ttl":             "`Cache-Control: max-age` of badges and endpoint JSON, and how long rendered values are cached in memory.",
	"public.trusted_proxies":             "CIDRs of reverse proxies whose `X-Forwarded-For` is trusted to find the client IP. Empty means the TCP peer address is used.",

	"public.telemetry.enabled":                     "Serve the telemetry endpoints (README pixel `/p/`, docs beacon `/b/`, download redirect `/r/`, policy page `/t/`). Off by default; when on, each project still has to turn telemetry on (owner, Settings). Read docs/privacy.md first.",
	"public.telemetry.geoip_db":                    "Optional path of a local MaxMind DB country database (DB-IP Lite Country, CC BY 4.0, or GeoLite2 Country) for the country breakdown. Empty disables countries. No lookup service is ever called.",
	"public.telemetry.geoip_attribution":           "Attribution shown with country data (policy page and UI) when `geoip_db` is set. Match it to your database's license.",
	"public.telemetry.min_breakdown_count":         "A breakdown value (page, referrer, country, asset) is shown only for days where it has at least this many hits; smaller buckets are merged into \"other\".",
	"public.telemetry.flush_interval":              "How often in-memory counters are written to `telemetry_daily` (between 1s and 1h). Counters not yet flushed are lost if the process is killed.",
	"public.telemetry.rate_limit.requests_per_sec": "Counted hits per client IP and project (token bucket). Hits past the limit are still served (pixel, redirect) but not counted. GitHub's image proxy gets 20 times this budget.",
	"public.telemetry.rate_limit.burst":            "Burst of counted hits per client IP and project.",

	"worker.concurrency":      "Jobs run in parallel by one worker process.",
	"worker.poll_interval":    "How often an idle worker polls the job table.",
	"worker.collect_interval": "How often every enabled distribution is collected (minimum 1h; daily is enough for most registries).",
	"worker.scheduler_tick":   "How often the scheduler looks for distributions due for collection.",
	"worker.lock_ttl":         "How long a claimed job stays locked before another worker may retry it (crash recovery).",
	"worker.max_attempts":     "Attempts before a job is marked failed. Retries back off exponentially.",
	"worker.backfill_days":    "Days of history fetched when a distribution whose registry supports it (npm) is added. 0 disables backfill.",
	"worker.health_addr":      "Listen address of the worker's `/healthz` endpoint, used by `liftoss healthcheck worker`.",

	"auth.methods":                               "Accepted auth methods for `serve api` and MCP: `api_key` (`lft_…` keys) and/or `oidc` (access tokens from any OIDC provider). A token is routed by shape: an `lft_` prefix is an API key, a JWS goes to OIDC verification, and any other token is introspected when introspection is enabled.",
	"auth.api_key_cache_ttl":                     "How long API-key and membership lookups are cached in memory. A revoked key or removed member stops working within this long.",
	"auth.oidc.issuer_url":                       "OIDC issuer, exactly as the discovery document states it (a trailing slash matters). Members are keyed on (issuer, subject).",
	"auth.oidc.internal_issuer_url":              "Optional. Where this server reaches the provider when the issuer's public address is not reachable from inside your network (typically Docker Compose: the browser uses `http://localhost:5556/dex`, the container uses `http://dex:5556/dex`). Discovery, JWKS and introspection requests to the issuer's origin are sent to this origin instead; tokens are still checked against `issuer_url`.",
	"auth.oidc.audience":                         "Value every access token's `aud` must contain. Use a dedicated API resource identifier, such as this API's base URL; providers that support RFC 8707 issue it when the web UI sends `api.web.oidc_resource`.",
	"auth.oidc.required_scopes":                  "Scopes every access token must carry. Empty means none.",
	"auth.oidc.jwks_cache_ttl":                   "How long a fetched JWKS is trusted. An unknown `kid` triggers one rate-limited refresh.",
	"auth.oidc.require_access_token_typ":         "Reject JWTs whose `typ` header is not `at+jwt` (RFC 9068).",
	"auth.oidc.introspection.enabled":            "Verify opaque access tokens with RFC 7662 introspection.",
	"auth.oidc.introspection.endpoint":           "Introspection endpoint. Defaults to the discovery document's `introspection_endpoint`.",
	"auth.oidc.introspection.client_id":          "Client ID used to authenticate to the introspection endpoint.",
	"auth.oidc.introspection.client_secret":      "Client secret for the introspection endpoint. Prefer the env var.",
	"auth.oidc.introspection.cache_ttl":          "How long an active result is reused (cached by SHA-256 of the token). Also the worst-case revocation latency.",
	"auth.oidc.introspection.negative_cache_ttl": "How long a rejection is remembered.",

	"collectors.user_agent":                      "User-Agent of every outbound request. Generic by default; set it to something that identifies your instance (a URL, never a personal email unless you want to).",
	"collectors.timeout":                         "Timeout of one outbound request.",
	"collectors.max_response_bytes":              "Response body size cap. Larger responses are rejected.",
	"collectors.max_retries":                     "Retries (with exponential backoff and jitter) on 429, 5xx and network errors.",
	"collectors.extra_allowed_hosts":             "Hosts added to the outbound allowlist, on top of the hosts each connector declares (for example a GitHub Enterprise API host).",
	"collectors.allow_private_ips":               "Allow outbound requests to private, loopback and link-local addresses. Off by default (SSRF protection); only for registries inside your own network.",
	"collectors.github.api_url":                  "GitHub REST API base URL.",
	"collectors.github.token":                    "Instance-wide GitHub token for public data (raises the rate limit from 60 to 5000 requests/hour). A fine-grained token with **no permissions** (public repositories, read-only) is enough. Owner-only data (traffic) uses per-workspace credentials instead.",
	"collectors.pypi_bigquery.enabled":           "Allow `liftoss pypi-backfill`, which fills PyPI download history older than pypistats.org's ~180 days from the public BigQuery dataset. Off by default: queries are billed to your Google Cloud project.",
	"collectors.pypi_bigquery.project_id":        "The Google Cloud project billed for the queries (not `bigquery-public-data`, which only holds the data).",
	"collectors.pypi_bigquery.credentials_file":  "Path to a service account JSON key with `roles/bigquery.jobUser` on that project, and nothing else. Read only by `liftoss pypi-backfill`.",
	"collectors.pypi_bigquery.max_bytes_billed":  "Hard cap on the bytes one query may bill (sent as `maximumBytesBilled`: BigQuery refuses the query rather than exceed it). Default 10 GiB.",
	"collectors.pypi_bigquery.price_per_tib_usd": "On-demand price per TiB scanned, only used to show a cost estimate before a run. Check your BigQuery pricing; 0 hides the cost.",
	"collectors.pypistats.include_mirrors":       "Count downloads from PyPI mirrors (pypistats `with_mirrors`). Off by default: mirrors inflate counts.",
	"collectors.ecosystems.enabled":              "Enrich with ecosyste.ms data (dependents, normalized metadata). CC BY-SA 4.0, attributed in the UI.",
	"collectors.ecosystems.packages_url":         "packages.ecosyste.ms base URL.",
	"collectors.ecosystems.requests_per_hour":    "Client-side rate limit for packages.ecosyste.ms. Their anonymous limit is 5000/hour; stay well below it.",
	"collectors.osv.enabled":                     "Look up known vulnerabilities of published versions in OSV (api.osv.dev) for npm, PyPI, crates.io and Go distributions (security advice).",
	"collectors.scorecard.enabled":               "Read OpenSSF Scorecard results (api.scorecard.dev) of GitHub repositories (security advice).",
	"collectors.agent.enabled":                   "Check projects that ship an MCP server, a skill or a plugin for AI agents: files agents read (AGENTS.md, llms.txt, SKILL.md…), curated lists that mention them, Context7 indexing (context7.com). Only projects tracked on an MCP registry, or whose repository holds such files, are checked.",
	"collectors.agent.usage_search":              "Count the repositories that reference an agent project in agent configuration files, through GitHub code search (estimated numbers). Needs `collectors.github.token`; costs about 7 seconds per search because of GitHub's rate limit.",
	"collectors.agent.extra_lists":               "Curated lists (awesome lists, plugin marketplaces) to check besides the built-in ones, each written `owner/repo[:path][=kind,kind]`: the path defaults to `README.md`, the kinds to `mcp,skill,plugin`. Only public GitHub files are read.",

	"notifications.allowed_hosts": "Hosts a notification channel may send to over HTTP (an outbound allowlist, like the collectors'): webhook, Slack, Discord and Matrix homeserver URLs. Channels are rejected when their host is not listed. Add the host of your own webhook receiver or Matrix homeserver.",
	"notifications.timeout":       "Timeout of one notification request (HTTP or SMTP).",
	"notifications.smtp.host":     "SMTP server email channels send through. Empty disables email channels. Unlike webhooks, this host is fixed by you and is not subject to the HTTP allowlist.",
	"notifications.smtp.port":     "SMTP port (587 for starttls, 465 for tls).",
	"notifications.smtp.username": "SMTP username (optional).",
	"notifications.smtp.password": "SMTP password. Prefer the env var.",
	"notifications.smtp.from":     "Sender address of the emails, e.g. `liftoss@example.com`.",
	"notifications.smtp.security": "Connection security: `starttls` (default), `tls` (implicit TLS) or `none` (only for a local relay on a trusted network).",

	"secrets.backend":    "Secrets backend for stored credentials. Only `local` (envelope encryption with a master key) exists today; KMS/Vault backends can be added behind the same interface.",
	"secrets.master_key": "Master key wrapping each credential's data key: 32 random bytes, base64. Generate with `liftoss secrets genkey`. Required by `serve api` and `worker`. Losing it makes stored credentials unreadable. Pass it by env var.",
}

func main() {
	if err := render(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func render(w io.Writer) error {
	rows := walk(reflect.TypeOf(config.Root{}), "", config.Defaults())
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

	p("# Configuration reference\n\n")
	p("<!-- Generated by `go run ./tools/gendocs > docs/configuration.md`. Do not edit by hand. -->\n\n")
	p("Key names, env var names, types and defaults come from the code in `internal/config`; only the descriptions are written by hand.\n\n")
	p("Layering: **defaults → YAML file(s) → environment variables** (highest precedence wins). One document covers every subcommand; pass it with `liftoss -c config.yaml <command>` (`-c` is repeatable, later files override earlier ones). See [`config.example.yaml`](../config.example.yaml).\n\n")
	p("Env vars use the prefix `LIFTOSS_` and `__` as the nesting separator (a single `_` is part of a key name), e.g. `LIFTOSS_STORAGE__API_POOL__MAX_CONNS`. List values take a comma-separated string, e.g. `LIFTOSS_AUTH__METHODS=api_key,oidc`.\n\n")
	p("Each subcommand validates only the sections it uses: `serve api` (log, storage, api, auth, collectors, notifications, secrets), `serve public` (log, storage, public), `worker` (log, storage, worker, collectors, notifications, secrets).\n\n")

	sections := []struct{ title, prefix string }{
		{"Logging", "log."},
		{"Storage", "storage."},
		{"API server (`liftoss serve api`)", "api."},
		{"Public server (`liftoss serve public`)", "public."},
		{"Worker (`liftoss worker`)", "worker."},
		{"Authentication", "auth."},
		{"Collectors and outbound HTTP", "collectors."},
		{"Notifications", "notifications."},
		{"Secrets", "secrets."},
	}
	for _, s := range sections {
		p("## %s\n\n| Key | Env var | Type | Default | Description |\n|---|---|---|---|---|\n", s.title)
		for _, r := range rows {
			if !strings.HasPrefix(r.Path, s.prefix) {
				continue
			}
			desc := descriptions[r.Path]
			if desc == "" {
				desc = "—"
			}
			p("| `%s` | `%s` | %s | `%s` | %s |\n", r.Path, r.EnvVar, r.Type, r.Default, desc)
		}
		p("\n")
	}
	return nil
}

func walk(t reflect.Type, prefix string, defaults map[string]any) []row {
	var rows []row
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("koanf")
		if tag == "" || tag == "-" {
			continue
		}
		path := tag
		if prefix != "" {
			path = prefix + "." + tag
		}
		ft := f.Type
		if ft.Kind() == reflect.Struct && ft != reflect.TypeOf(time.Duration(0)) {
			rows = append(rows, walk(ft, path, defaults)...)
			continue
		}
		rows = append(rows, row{
			Path:    path,
			EnvVar:  config.EnvPrefix + strings.ToUpper(strings.ReplaceAll(path, ".", "__")),
			Type:    typeName(ft),
			Default: formatDefault(defaults[path]),
		})
	}
	return rows
}

func typeName(t reflect.Type) string {
	if t == reflect.TypeOf(time.Duration(0)) {
		return "duration"
	}
	switch t.Kind() {
	case reflect.Pointer:
		return typeName(t.Elem())
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "bool"
	case reflect.Int, reflect.Int32, reflect.Int64:
		return "int"
	case reflect.Float64:
		return "float"
	case reflect.Slice:
		return "[]" + typeName(t.Elem())
	default:
		return t.String()
	}
}

func formatDefault(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []string:
		return "[" + strings.Join(x, ", ") + "]"
	default:
		return fmt.Sprintf("%v", v)
	}
}
