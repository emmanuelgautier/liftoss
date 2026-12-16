// SPDX-License-Identifier: AGPL-3.0-only

// Package config holds the single liftoss configuration document shared by
// every subcommand: `serve api`, `serve public`, `worker` and the operator
// CLI all read the same layered YAML files plus LIFTOSS_* env vars, and each
// validates only the sections it uses.
package config

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

// Root is the whole configuration document.
type Root struct {
	Log        LogConfig        `koanf:"log"`
	Storage    StorageConfig    `koanf:"storage"`
	API        APIConfig        `koanf:"api"`
	Public     PublicConfig     `koanf:"public"`
	Worker     WorkerConfig     `koanf:"worker"`
	Auth       AuthConfig       `koanf:"auth"`
	Collectors CollectorsConfig `koanf:"collectors"`
	Secrets    SecretsConfig    `koanf:"secrets"`
	// Notifications is where alerts can be sent.
	Notifications NotificationsConfig `koanf:"notifications"`
}

// LogConfig configures the slog logger.
type LogConfig struct {
	Level  string `koanf:"level"`
	Format string `koanf:"format"`
}

// PoolConfig sizes one pgx connection pool. Each long-lived process has its
// own pool so a slow dashboard query can never starve badge serving or
// collection.
type PoolConfig struct {
	MaxConns int32 `koanf:"max_conns"`
	MinConns int32 `koanf:"min_conns"`
}

// StorageConfig configures Postgres.
type StorageConfig struct {
	DSN        string     `koanf:"dsn"`
	APIPool    PoolConfig `koanf:"api_pool"`
	PublicPool PoolConfig `koanf:"public_pool"`
	WorkerPool PoolConfig `koanf:"worker_pool"`
}

// RateLimitConfig is a token bucket.
type RateLimitConfig struct {
	RequestsPerSec float64 `koanf:"requests_per_sec"`
	Burst          int     `koanf:"burst"`
}

// WebConfig is what the embedded SPA needs to start an OIDC login. It is
// served unauthenticated at /config.json, so it must never hold secrets.
type WebConfig struct {
	Enabled      bool     `koanf:"enabled"`
	OIDCClientID string   `koanf:"oidc_client_id"`
	OIDCScopes   []string `koanf:"oidc_scopes"`
	// OIDCResource is sent as the RFC 8707 resource parameter so access
	// tokens are issued for this API's audience.
	OIDCResource string `koanf:"oidc_resource"`
}

// APIConfig configures `liftoss serve api`.
type APIConfig struct {
	ListenAddr      string          `koanf:"listen_addr"`
	BaseURL         string          `koanf:"base_url"`
	PublicBaseURL   string          `koanf:"public_base_url"`
	DevMode         bool            `koanf:"dev_mode"`
	OpenAPISpecPath string          `koanf:"openapi_spec_path"`
	CORSOrigins     []string        `koanf:"cors_allowed_origins"`
	ReadTimeout     time.Duration   `koanf:"read_timeout"`
	WriteTimeout    time.Duration   `koanf:"write_timeout"`
	MaxBodyBytes    int64           `koanf:"max_body_bytes"`
	RateLimit       RateLimitConfig `koanf:"rate_limit"`
	MCPEnabled      bool            `koanf:"mcp_enabled"`
	Web             WebConfig       `koanf:"web"`
}

// PublicConfig configures `liftoss serve public`, the internet-facing edge.
type PublicConfig struct {
	ListenAddr     string          `koanf:"listen_addr"`
	BaseURL        string          `koanf:"base_url"`
	ReadTimeout    time.Duration   `koanf:"read_timeout"`
	WriteTimeout   time.Duration   `koanf:"write_timeout"`
	RateLimit      RateLimitConfig `koanf:"rate_limit"`
	BadgeCacheTTL  time.Duration   `koanf:"badge_cache_ttl"`
	TrustedProxies []string        `koanf:"trusted_proxies"`
	Telemetry      TelemetryConfig `koanf:"telemetry"`
}

// TelemetryConfig configures project telemetry (README pixel, docs beacon,
// download redirect) on `serve public`. Off by default; when on, each
// project still has to turn it on (docs/telemetry.md).
type TelemetryConfig struct {
	Enabled           bool            `koanf:"enabled"`
	GeoIPDB           string          `koanf:"geoip_db"`
	GeoIPAttribution  string          `koanf:"geoip_attribution"`
	MinBreakdownCount int             `koanf:"min_breakdown_count"`
	FlushInterval     time.Duration   `koanf:"flush_interval"`
	RateLimit         RateLimitConfig `koanf:"rate_limit"`
}

// WorkerConfig configures `liftoss worker`.
type WorkerConfig struct {
	Concurrency     int           `koanf:"concurrency"`
	PollInterval    time.Duration `koanf:"poll_interval"`
	CollectInterval time.Duration `koanf:"collect_interval"`
	SchedulerTick   time.Duration `koanf:"scheduler_tick"`
	LockTTL         time.Duration `koanf:"lock_ttl"`
	MaxAttempts     int           `koanf:"max_attempts"`
	BackfillDays    int           `koanf:"backfill_days"`
	HealthAddr      string        `koanf:"health_addr"`
}

// AuthMethod names one way to authenticate to `serve api`.
type AuthMethod string

const (
	AuthMethodAPIKey AuthMethod = "api_key"
	AuthMethodOIDC   AuthMethod = "oidc"
)

// OIDCIntrospectionConfig configures RFC 7662 token introspection, how
// opaque (non-JWT) access tokens are verified.
type OIDCIntrospectionConfig struct {
	Enabled          bool          `koanf:"enabled"`
	Endpoint         string        `koanf:"endpoint"`
	ClientID         string        `koanf:"client_id"`
	ClientSecret     string        `koanf:"client_secret"`
	CacheTTL         time.Duration `koanf:"cache_ttl"`
	NegativeCacheTTL time.Duration `koanf:"negative_cache_ttl"`
}

// OIDCConfig configures third-party OIDC token verification.
type OIDCConfig struct {
	IssuerURL             string                  `koanf:"issuer_url"`
	InternalIssuerURL     string                  `koanf:"internal_issuer_url"`
	Audience              string                  `koanf:"audience"`
	RequiredScopes        []string                `koanf:"required_scopes"`
	JWKSCacheTTL          time.Duration           `koanf:"jwks_cache_ttl"`
	RequireAccessTokenTyp bool                    `koanf:"require_access_token_typ"`
	Introspection         OIDCIntrospectionConfig `koanf:"introspection"`
}

// AuthConfig configures authentication for `serve api` and `liftoss mcp`.
type AuthConfig struct {
	Methods     []AuthMethod  `koanf:"methods"`
	OIDC        OIDCConfig    `koanf:"oidc"`
	APIKeyCache time.Duration `koanf:"api_key_cache_ttl"`
}

// Has reports whether m is enabled.
func (a AuthConfig) Has(m AuthMethod) bool {
	for _, x := range a.Methods {
		if x == m {
			return true
		}
	}
	return false
}

// GitHubCollectorConfig configures the GitHub connector.
type GitHubCollectorConfig struct {
	APIURL string `koanf:"api_url"`
	Token  string `koanf:"token"`
}

// PyPIStatsConfig configures the pypistats.org downloads source.
type PyPIStatsConfig struct {
	IncludeMirrors bool `koanf:"include_mirrors"`
}

// PyPIBigQueryConfig configures the optional history backfill from the public
// PyPI dataset on BigQuery, run by `liftoss pypi-backfill`.
type PyPIBigQueryConfig struct {
	Enabled         bool    `koanf:"enabled"`
	ProjectID       string  `koanf:"project_id"`
	CredentialsFile string  `koanf:"credentials_file"`
	MaxBytesBilled  int64   `koanf:"max_bytes_billed"`
	PricePerTiBUSD  float64 `koanf:"price_per_tib_usd"`
}

// EcosystemsConfig configures ecosyste.ms enrichment.
type EcosystemsConfig struct {
	Enabled         bool    `koanf:"enabled"`
	PackagesURL     string  `koanf:"packages_url"`
	RequestsPerHour float64 `koanf:"requests_per_hour"`
}

// AgentConfig configures the checks on AI-agent channels: files shipped for
// agents, curated lists, Context7 and usage in repositories.
type AgentConfig struct {
	Enabled bool `koanf:"enabled"`
	// UsageSearch counts repositories that reference a project in agent
	// configuration files (GitHub code search; needs collectors.github.token).
	UsageSearch bool `koanf:"usage_search"`
	// ExtraLists adds curated lists to the built-in ones, each written
	// "owner/repo[:path][=kind,kind]" (path defaults to README.md, kinds to
	// all of mcp, skill, plugin).
	ExtraLists []string `koanf:"extra_lists"`
}

// ToggleConfig switches an optional data source on or off.
type ToggleConfig struct {
	Enabled bool `koanf:"enabled"`
}

// CollectorsConfig configures the shared outbound HTTP client and connectors.
type CollectorsConfig struct {
	UserAgent         string                `koanf:"user_agent"`
	Timeout           time.Duration         `koanf:"timeout"`
	MaxResponseBytes  int64                 `koanf:"max_response_bytes"`
	MaxRetries        int                   `koanf:"max_retries"`
	ExtraAllowedHosts []string              `koanf:"extra_allowed_hosts"`
	AllowPrivateIPs   bool                  `koanf:"allow_private_ips"`
	GitHub            GitHubCollectorConfig `koanf:"github"`
	PyPIStats         PyPIStatsConfig       `koanf:"pypistats"`
	PyPIBigQuery      PyPIBigQueryConfig    `koanf:"pypi_bigquery"`
	Ecosystems        EcosystemsConfig      `koanf:"ecosystems"`
	OSV               ToggleConfig          `koanf:"osv"`
	Scorecard         ToggleConfig          `koanf:"scorecard"`
	Agent             AgentConfig           `koanf:"agent"`
}

// NotificationsConfig configures outgoing notifications (webhooks, Slack,
// Discord).
type NotificationsConfig struct {
	AllowedHosts []string      `koanf:"allowed_hosts"`
	Timeout      time.Duration `koanf:"timeout"`
	SMTP         SMTPConfig    `koanf:"smtp"`
}

// SMTP security modes.
const (
	SMTPStartTLS = "starttls"
	SMTPTLS      = "tls"
	SMTPNone     = "none"
)

// SMTPConfig is the mail server email channels send through. Email
// channels are unavailable while Host is empty.
type SMTPConfig struct {
	Host     string `koanf:"host"`
	Port     int    `koanf:"port"`
	Username string `koanf:"username"`
	Password string `koanf:"password"`
	From     string `koanf:"from"`
	Security string `koanf:"security"`
}

func (c SMTPConfig) validate() []string {
	if c.Host == "" {
		return nil
	}
	var errs []string
	if strings.ContainsAny(c.Host, "/: ") {
		errs = append(errs, "notifications.smtp.host must be a bare hostname")
	}
	if c.Port < 1 || c.Port > 65535 {
		errs = append(errs, "notifications.smtp.port must be between 1 and 65535")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		errs = append(errs, "notifications.smtp.from must be an email address")
	}
	switch c.Security {
	case SMTPStartTLS, SMTPTLS, SMTPNone:
	default:
		errs = append(errs, "notifications.smtp.security must be starttls, tls or none")
	}
	return errs
}

// SecretsConfig configures envelope encryption of stored credentials.
type SecretsConfig struct {
	Backend   string `koanf:"backend"`
	MasterKey string `koanf:"master_key"`
}

// DefaultUserAgent is generic on purpose: it names the software, not a person.
const DefaultUserAgent = "liftoss (+https://github.com/emmanuelgautier/liftoss)"

func defaults() map[string]any {
	return map[string]any{
		"log.level":  "info",
		"log.format": "json",

		"storage.dsn":                   "",
		"storage.api_pool.max_conns":    int32(10),
		"storage.api_pool.min_conns":    int32(1),
		"storage.public_pool.max_conns": int32(10),
		"storage.public_pool.min_conns": int32(1),
		"storage.worker_pool.max_conns": int32(8),
		"storage.worker_pool.min_conns": int32(1),

		"api.listen_addr":                 "127.0.0.1:8080",
		"api.base_url":                    "http://localhost:8080",
		"api.public_base_url":             "http://localhost:8081",
		"api.dev_mode":                    false,
		"api.openapi_spec_path":           "openapi/openapi.yaml",
		"api.cors_allowed_origins":        []string{},
		"api.read_timeout":                15 * time.Second,
		"api.write_timeout":               30 * time.Second,
		"api.max_body_bytes":              int64(1 << 20),
		"api.rate_limit.requests_per_sec": 20.0,
		"api.rate_limit.burst":            40,
		"api.mcp_enabled":                 true,
		"api.web.enabled":                 true,
		"api.web.oidc_client_id":          "",
		"api.web.oidc_scopes":             []string{"openid", "profile", "email"},
		"api.web.oidc_resource":           "",

		"public.listen_addr":                 "127.0.0.1:8081",
		"public.base_url":                    "http://localhost:8081",
		"public.read_timeout":                5 * time.Second,
		"public.write_timeout":               10 * time.Second,
		"public.rate_limit.requests_per_sec": 5.0,
		"public.rate_limit.burst":            30,
		"public.badge_cache_ttl":             time.Hour,
		"public.trusted_proxies":             []string{},

		"public.telemetry.enabled":                     false,
		"public.telemetry.geoip_db":                    "",
		"public.telemetry.geoip_attribution":           "IP address to country data by DB-IP (https://db-ip.com), CC BY 4.0",
		"public.telemetry.min_breakdown_count":         10,
		"public.telemetry.flush_interval":              time.Minute,
		"public.telemetry.rate_limit.requests_per_sec": 0.2,
		"public.telemetry.rate_limit.burst":            10,

		"worker.concurrency":      4,
		"worker.poll_interval":    5 * time.Second,
		"worker.collect_interval": 24 * time.Hour,
		"worker.scheduler_tick":   time.Minute,
		"worker.lock_ttl":         10 * time.Minute,
		"worker.max_attempts":     5,
		"worker.backfill_days":    365,
		"worker.health_addr":      "127.0.0.1:8082",

		"auth.methods":                               []string{string(AuthMethodAPIKey), string(AuthMethodOIDC)},
		"auth.api_key_cache_ttl":                     30 * time.Second,
		"auth.oidc.issuer_url":                       "",
		"auth.oidc.internal_issuer_url":              "",
		"auth.oidc.audience":                         "",
		"auth.oidc.required_scopes":                  []string{},
		"auth.oidc.jwks_cache_ttl":                   time.Hour,
		"auth.oidc.require_access_token_typ":         false,
		"auth.oidc.introspection.enabled":            false,
		"auth.oidc.introspection.endpoint":           "",
		"auth.oidc.introspection.client_id":          "",
		"auth.oidc.introspection.client_secret":      "",
		"auth.oidc.introspection.cache_ttl":          time.Minute,
		"auth.oidc.introspection.negative_cache_ttl": 10 * time.Second,

		"collectors.user_agent":                      DefaultUserAgent,
		"collectors.timeout":                         20 * time.Second,
		"collectors.max_response_bytes":              int64(16 << 20),
		"collectors.max_retries":                     3,
		"collectors.extra_allowed_hosts":             []string{},
		"collectors.allow_private_ips":               false,
		"collectors.github.api_url":                  "https://api.github.com",
		"collectors.github.token":                    "",
		"collectors.pypistats.include_mirrors":       false,
		"collectors.pypi_bigquery.enabled":           false,
		"collectors.pypi_bigquery.project_id":        "",
		"collectors.pypi_bigquery.credentials_file":  "",
		"collectors.pypi_bigquery.max_bytes_billed":  int64(10 << 30),
		"collectors.pypi_bigquery.price_per_tib_usd": 6.25,
		"collectors.ecosystems.enabled":              true,
		"collectors.ecosystems.packages_url":         "https://packages.ecosyste.ms",
		"collectors.ecosystems.requests_per_hour":    1000.0,
		"collectors.osv.enabled":                     true,
		"collectors.scorecard.enabled":               true,
		"collectors.agent.enabled":                   true,
		"collectors.agent.usage_search":              true,
		"collectors.agent.extra_lists":               []string{},

		"notifications.allowed_hosts": []string{"hooks.slack.com", "discord.com", "discordapp.com"},
		"notifications.timeout":       10 * time.Second,
		"notifications.smtp.host":     "",
		"notifications.smtp.port":     587,
		"notifications.smtp.username": "",
		"notifications.smtp.password": "",
		"notifications.smtp.from":     "",
		"notifications.smtp.security": SMTPStartTLS,

		"secrets.backend":    "local",
		"secrets.master_key": "",
	}
}

// ValidateStorage checks what every DB-backed command needs.
func (c *Root) ValidateStorage() error {
	var errs []string
	if c.Storage.DSN == "" {
		errs = append(errs, "storage.dsn must be set")
	}
	for name, p := range map[string]PoolConfig{
		"storage.api_pool": c.Storage.APIPool, "storage.public_pool": c.Storage.PublicPool, "storage.worker_pool": c.Storage.WorkerPool,
	} {
		if p.MaxConns <= 0 {
			errs = append(errs, name+".max_conns must be > 0")
		}
		if p.MinConns < 0 || p.MinConns > p.MaxConns {
			errs = append(errs, name+".min_conns must be between 0 and max_conns")
		}
	}
	return joinErrors(errs)
}

// ValidateAPI checks `serve api`.
func (c *Root) ValidateAPI() error {
	errs := c.validateCommon()
	errs = append(errs, validateListen("api.listen_addr", c.API.ListenAddr)...)
	if e := validateAbsoluteURL(c.API.BaseURL); e != "" {
		errs = append(errs, "api.base_url "+e)
	}
	if e := validateAbsoluteURL(c.API.PublicBaseURL); e != "" {
		errs = append(errs, "api.public_base_url "+e)
	}
	if c.API.MaxBodyBytes <= 0 {
		errs = append(errs, "api.max_body_bytes must be > 0")
	}
	errs = append(errs, validateRate("api.rate_limit", c.API.RateLimit)...)
	errs = append(errs, c.Auth.validate()...)
	if r := c.API.Web.OIDCResource; r != "" {
		if e := validateAbsoluteURL(r); e != "" {
			errs = append(errs, "api.web.oidc_resource "+e)
		}
	}
	if c.API.Web.Enabled && c.Auth.Has(AuthMethodOIDC) && c.API.Web.OIDCClientID == "" {
		errs = append(errs, "api.web.oidc_client_id must be set when the web UI and oidc are enabled")
	}
	for _, o := range c.API.CORSOrigins {
		if o == "*" {
			errs = append(errs, "api.cors_allowed_origins must not contain \"*\"")
		}
	}
	return joinErrors(errs)
}

// ValidatePublic checks `serve public`.
func (c *Root) ValidatePublic() error {
	var errs []string
	errs = append(errs, validateListen("public.listen_addr", c.Public.ListenAddr)...)
	if e := validateAbsoluteURL(c.Public.BaseURL); e != "" {
		errs = append(errs, "public.base_url "+e)
	}
	errs = append(errs, validateRate("public.rate_limit", c.Public.RateLimit)...)
	if c.Public.BadgeCacheTTL < 0 {
		errs = append(errs, "public.badge_cache_ttl must be >= 0")
	}
	for _, p := range c.Public.TrustedProxies {
		if _, _, err := net.ParseCIDR(p); err != nil {
			errs = append(errs, fmt.Sprintf("public.trusted_proxies entry %q must be a CIDR", p))
		}
	}
	errs = append(errs, c.Public.Telemetry.validate()...)
	return joinErrors(errs)
}

func (t TelemetryConfig) validate() []string {
	var errs []string
	if t.MinBreakdownCount < 1 {
		errs = append(errs, "public.telemetry.min_breakdown_count must be >= 1")
	}
	if t.FlushInterval < time.Second || t.FlushInterval > time.Hour {
		errs = append(errs, "public.telemetry.flush_interval must be between 1s and 1h")
	}
	return append(errs, validateRate("public.telemetry.rate_limit", t.RateLimit)...)
}

// ValidatePyPIBigQuery checks what `liftoss pypi-backfill` needs.
func (c *Root) ValidatePyPIBigQuery() error {
	b := c.Collectors.PyPIBigQuery
	var errs []string
	if !b.Enabled {
		errs = append(errs, "collectors.pypi_bigquery.enabled is false: the BigQuery backfill is off by default (it bills your Google Cloud project)")
	}
	if b.ProjectID == "" {
		errs = append(errs, "collectors.pypi_bigquery.project_id is required: the Google Cloud project that is billed")
	}
	if b.CredentialsFile == "" {
		errs = append(errs, "collectors.pypi_bigquery.credentials_file is required: a service account key with roles/bigquery.jobUser")
	}
	if b.MaxBytesBilled <= 0 {
		errs = append(errs, "collectors.pypi_bigquery.max_bytes_billed must be positive")
	}
	if b.PricePerTiBUSD < 0 {
		errs = append(errs, "collectors.pypi_bigquery.price_per_tib_usd must not be negative")
	}
	return joinErrors(errs)
}

// ValidateWorker checks `liftoss worker`.
func (c *Root) ValidateWorker() error {
	errs := c.validateCommon()
	if c.Worker.Concurrency <= 0 {
		errs = append(errs, "worker.concurrency must be > 0")
	}
	if c.Worker.PollInterval <= 0 || c.Worker.SchedulerTick <= 0 || c.Worker.LockTTL <= 0 {
		errs = append(errs, "worker.poll_interval, worker.scheduler_tick and worker.lock_ttl must be > 0")
	}
	if c.Worker.CollectInterval < time.Hour {
		errs = append(errs, "worker.collect_interval must be >= 1h (be polite to registries)")
	}
	if c.Worker.MaxAttempts <= 0 {
		errs = append(errs, "worker.max_attempts must be > 0")
	}
	if c.Worker.BackfillDays < 0 || c.Worker.BackfillDays > 3650 {
		errs = append(errs, "worker.backfill_days must be between 0 and 3650")
	}
	return joinErrors(errs)
}

func (c *Root) validateCommon() []string {
	var errs []string
	if c.Collectors.UserAgent == "" {
		errs = append(errs, "collectors.user_agent must not be empty")
	}
	if c.Collectors.Timeout <= 0 {
		errs = append(errs, "collectors.timeout must be > 0")
	}
	if c.Collectors.MaxResponseBytes <= 0 {
		errs = append(errs, "collectors.max_response_bytes must be > 0")
	}
	if c.Collectors.MaxRetries < 0 {
		errs = append(errs, "collectors.max_retries must be >= 0")
	}
	for _, h := range c.Collectors.ExtraAllowedHosts {
		if h == "" || strings.ContainsAny(h, "/:*") {
			errs = append(errs, fmt.Sprintf("collectors.extra_allowed_hosts entry %q must be a bare hostname", h))
		}
	}
	if e := validateAbsoluteURL(c.Collectors.GitHub.APIURL); e != "" {
		errs = append(errs, "collectors.github.api_url "+e)
	}
	if c.Collectors.Ecosystems.Enabled && c.Collectors.Ecosystems.RequestsPerHour <= 0 {
		errs = append(errs, "collectors.ecosystems.requests_per_hour must be > 0")
	}
	for _, l := range c.Collectors.Agent.ExtraLists {
		if _, err := ParseAgentList(l); err != nil {
			errs = append(errs, fmt.Sprintf("collectors.agent.extra_lists entry %q: %v", l, err))
		}
	}
	errs = append(errs, c.Secrets.validate()...)
	if c.Notifications.Timeout <= 0 {
		errs = append(errs, "notifications.timeout must be > 0")
	}
	errs = append(errs, c.Notifications.SMTP.validate()...)
	for _, h := range c.Notifications.AllowedHosts {
		if h == "" || strings.ContainsAny(h, "/:*") {
			errs = append(errs, fmt.Sprintf("notifications.allowed_hosts entry %q must be a bare hostname", h))
		}
	}
	return errs
}

func (a AuthConfig) validate() []string {
	var errs []string
	if len(a.Methods) == 0 {
		errs = append(errs, "auth.methods must not be empty")
	}
	for _, m := range a.Methods {
		switch m {
		case AuthMethodAPIKey:
		case AuthMethodOIDC:
			if a.OIDC.IssuerURL == "" {
				errs = append(errs, "auth.oidc.issuer_url must be set when auth.methods includes oidc")
			} else if e := validateAbsoluteURL(a.OIDC.IssuerURL); e != "" {
				errs = append(errs, "auth.oidc.issuer_url "+e)
			}
			if a.OIDC.InternalIssuerURL != "" {
				if e := validateAbsoluteURL(a.OIDC.InternalIssuerURL); e != "" {
					errs = append(errs, "auth.oidc.internal_issuer_url "+e)
				}
			}
			if a.OIDC.Audience == "" {
				errs = append(errs, "auth.oidc.audience must be set when auth.methods includes oidc")
			}
			if a.OIDC.JWKSCacheTTL <= 0 {
				errs = append(errs, "auth.oidc.jwks_cache_ttl must be > 0")
			}
			i := a.OIDC.Introspection
			if i.Enabled {
				if i.Endpoint != "" {
					if e := validateAbsoluteURL(i.Endpoint); e != "" {
						errs = append(errs, "auth.oidc.introspection.endpoint "+e)
					}
				}
				if i.ClientID == "" || i.ClientSecret == "" {
					errs = append(errs, "auth.oidc.introspection.client_id and client_secret must be set when introspection is enabled")
				}
				if i.CacheTTL <= 0 || i.NegativeCacheTTL <= 0 {
					errs = append(errs, "auth.oidc.introspection cache TTLs must be > 0")
				}
			}
		default:
			errs = append(errs, fmt.Sprintf("auth.methods entries must each be one of: api_key, oidc (got %q)", m))
		}
	}
	if a.APIKeyCache < 0 {
		errs = append(errs, "auth.api_key_cache_ttl must be >= 0")
	}
	return errs
}

func (s SecretsConfig) validate() []string {
	switch s.Backend {
	case "local":
	default:
		return []string{fmt.Sprintf("secrets.backend must be \"local\" (got %q)", s.Backend)}
	}
	if s.MasterKey == "" {
		return []string{"secrets.master_key must be set (32 random bytes, base64; generate with `liftoss secrets genkey`)"}
	}
	k, err := base64.StdEncoding.DecodeString(s.MasterKey)
	if err != nil || len(k) != 32 {
		return []string{"secrets.master_key must be 32 bytes, base64-encoded"}
	}
	return nil
}

func validateListen(key, addr string) []string {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return []string{key + " must be host:port"}
	}
	return nil
}

func validateRate(key string, r RateLimitConfig) []string {
	if r.RequestsPerSec <= 0 || r.Burst <= 0 {
		return []string{key + ".requests_per_sec and burst must be > 0"}
	}
	return nil
}

// validateAbsoluteURL returns "" when raw is an absolute http(s) URL without
// query or fragment, else a message fragment.
func validateAbsoluteURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "must be an absolute http(s) URL"
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "must not contain query or fragment"
	}
	return ""
}
