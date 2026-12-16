// SPDX-License-Identifier: AGPL-3.0-only

// Package connectors defines how liftoss reads a distribution channel
// (registry) and holds one sub-package per registry. Connectors are
// read-only: they never need, ask for or use write/publish permissions.
//
// Every connector talks to the outside world only through the shared
// internal/httpx client, and declares the hosts it needs (Hosts), which
// become the outbound allowlist.
package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Registry names a distribution channel.
type Registry string

// Registries with a connector.
const (
	GitHub     Registry = "github"
	NPM        Registry = "npm"
	PyPI       Registry = "pypi"
	DockerHub  Registry = "dockerhub"
	Go         Registry = "go"
	GHCR       Registry = "ghcr"
	Homebrew   Registry = "homebrew"
	Crates     Registry = "crates"
	Snapcraft  Registry = "snapcraft"
	Chocolatey Registry = "chocolatey"
	Winget     Registry = "winget"
	Scoop      Registry = "scoop"
	NuGet      Registry = "nuget"
	// MCP is the official MCP Registry (registry.modelcontextprotocol.io).
	MCP Registry = "mcp"
	// GitHubMCP is the GitHub MCP Registry (api.mcp.github.com), which
	// serves the same entries with the same API.
	GitHubMCP Registry = "githubmcp"
	// Smithery is the Smithery server directory (registry.smithery.ai).
	Smithery Registry = "smithery"
)

// Supported lists the registries liftoss can collect, in display order.
func Supported() []Registry {
	return []Registry{GitHub, NPM, PyPI, Crates, DockerHub, GHCR, Go, Homebrew, Snapcraft, Chocolatey, NuGet, Winget, Scoop, MCP, GitHubMCP, Smithery}
}

var labels = map[Registry]string{
	GitHub: "GitHub", NPM: "npm", PyPI: "PyPI", Crates: "crates.io", DockerHub: "Docker Hub", GHCR: "GHCR",
	Go: "Go modules", Homebrew: "Homebrew", Snapcraft: "Snapcraft", Chocolatey: "Chocolatey", NuGet: "NuGet", Winget: "winget",
	Scoop: "Scoop", MCP: "MCP Registry", GitHubMCP: "GitHub MCP Registry", Smithery: "Smithery",
}

// Label is the name of a registry as people write it ("Docker Hub"). An
// unknown registry is returned as is.
func Label(r string) string {
	if l, ok := labels[Registry(r)]; ok {
		return l
	}
	return r
}

// IsSupported reports whether r has a connector.
func IsSupported(r string) bool {
	for _, s := range Supported() {
		if string(s) == r {
			return true
		}
	}
	return false
}

// Capabilities says what a connector can collect.
type Capabilities struct {
	// Downloads: some download/pull/install count exists.
	Downloads bool `json:"downloads"`
	// DailyDownloads: the source publishes per-day values (otherwise daily
	// values are derived from cumulative snapshots).
	DailyDownloads bool `json:"daily_downloads"`
	Stars          bool `json:"stars"`
	Metadata       bool `json:"metadata"`
	Versions       bool `json:"versions"`
	// Provenance: publish attestations can be checked.
	Provenance bool `json:"provenance"`
	// OwnerOnly: some metrics need a credential from a verified owner.
	OwnerOnly bool `json:"owner_only"`
	// Backfill: history older than the first collection can be fetched.
	Backfill bool `json:"backfill"`
}

// Target is what to collect.
type Target struct {
	// Identifier is the package name, image (namespace/name), module path
	// or owner/repo.
	Identifier string
	// Verified is true when the project's ownership was proven; owner-only
	// metrics are only collected then.
	Verified bool
	// HasCredential is true when a credential is attached, even if it was
	// not decrypted (unverified project), so the connector can say why
	// owner-only data is missing.
	HasCredential bool
}

// Credential is a decrypted credential. It only exists in the worker, for
// the duration of one collection. String never prints the token.
type Credential struct {
	Kind  string
	Token string
}

func (c Credential) String() string { return "Credential{" + c.Kind + ", [redacted]}" }

// GoString keeps %#v from printing the token.
func (c Credential) GoString() string { return c.String() }

// Release is a published version, used as a timeline marker.
type Release struct {
	Version     string    `json:"version"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
}

// Listing is a distribution's normalized metadata.
type Listing struct {
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	Keywords        []string   `json:"keywords"`
	Homepage        string     `json:"homepage"`
	RepositoryURL   string     `json:"repository_url"`
	License         string     `json:"license"`
	LatestVersion   string     `json:"latest_version"`
	LatestVersionAt *time.Time `json:"latest_version_at,omitempty"`
	// HasProvenance is set when the source says whether the latest version
	// carries a publish attestation; nil means unknown.
	HasProvenance *bool          `json:"has_provenance,omitempty"`
	Extra         map[string]any `json:"extra,omitempty"`
	// Security holds the facts the security rules use.
	Security *Security `json:"security,omitempty"`
	// Notes are the collection's caveats (Result.Notes), shown on the
	// distribution's card.
	Notes []string `json:"notes,omitempty"`
}

// Result is what one collection produced.
type Result struct {
	Snapshots []storage.Snapshot
	// Daily holds native per-day values by metric.
	Daily map[string][]storage.DailyPoint
	// Breakdowns holds a daily metric split by a dimension (country,
	// version…), by metric. Owner-only like the metric it splits.
	Breakdowns map[string][]storage.BreakdownPoint
	Listing    *Listing
	Releases   []Release
	// Notes are human-readable caveats (e.g. "traffic needs a verified
	// project and a credential"). Never secrets.
	Notes []string
}

// Connector reads one registry.
type Connector interface {
	Registry() Registry
	Capabilities() Capabilities
	// Collect fetches current values. cred is nil unless the distribution
	// has a credential attached (owner-only data).
	Collect(ctx context.Context, t Target, cred *Credential) (Result, error)
}

// Backfiller fetches native daily history.
type Backfiller interface {
	Backfill(ctx context.Context, t Target, from, to time.Time) (map[string][]storage.DailyPoint, error)
}

// ErrNotFound means the package does not exist on the registry. Retrying
// does not help.
var ErrNotFound = errors.New("not found on the registry")

// ErrInvalidIdentifier means the identifier is not valid for the registry.
var ErrInvalidIdentifier = errors.New("invalid identifier")

var (
	githubRepoRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)
	npmNameRe    = regexp.MustCompile(`^(@[a-z0-9-~][a-z0-9-._~]*/)?[a-z0-9-~][a-z0-9-._~]*$`)
	pypiNameRe   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	dockerRepoRe = regexp.MustCompile(`^([a-z0-9]{2,255}/)?[a-z0-9]+(?:[._-][a-z0-9]+)*$`)
	goModuleRe   = regexp.MustCompile(`^[A-Za-z0-9.-]+\.[A-Za-z]{2,}(/[A-Za-z0-9._~+-]+)*$`)
	ghcrRepoRe   = regexp.MustCompile(`^[a-z0-9-]{1,39}(/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)+$`)
	// Homebrew: a homebrew-core/cask name, or owner/tap/name for a tap
	// (github.com/<owner>/homebrew-<tap>).
	brewNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9@._+-]{0,99}$`)
	brewTapRe  = regexp.MustCompile(`^[a-z0-9-]{1,39}/[a-z0-9._-]{1,90}/[a-z0-9][a-z0-9@._+-]{0,99}$`)
	crateRe    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
	snapRe     = regexp.MustCompile(`^[a-z0-9](?:-?[a-z0-9]){0,39}$`)
	chocoRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
	nugetRe    = regexp.MustCompile(`^[a-z0-9_][a-z0-9._-]{0,99}$`)
	// winget: Publisher.Package[.Sub…], case kept (it is a path in
	// microsoft/winget-pkgs).
	wingetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+-]*(\.[A-Za-z0-9][A-Za-z0-9_+-]*)+$`)
	// Scoop: a name in ScoopInstaller/Main or Extras, or owner/repo/name
	// for another bucket repository.
	scoopNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,99}$`)
	scoopRepoRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}/[A-Za-z0-9][A-Za-z0-9._+-]{0,99}$`)
	// MCP Registry server name: reverse-DNS namespace, a slash, a name.
	mcpNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// Smithery qualified name: "name" or "namespace/name", optionally with
	// a leading "@" on the namespace.
	smitheryRe = regexp.MustCompile(`^@?[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)?$`)
)

// NormalizeIdentifier validates id for registry r and returns its canonical
// form (e.g. Docker Hub official images get the "library/" namespace).
func NormalizeIdentifier(r Registry, id string) (string, error) {
	id = strings.TrimSpace(id)
	bad := fmt.Errorf("%w for %s: %q", ErrInvalidIdentifier, r, id)
	if id == "" || len(id) > 300 {
		return "", bad
	}
	switch r {
	case GitHub:
		if !githubRepoRe.MatchString(id) {
			return "", bad
		}
		return strings.ToLower(id), nil
	case NPM:
		if len(id) > 214 || !npmNameRe.MatchString(id) {
			return "", bad
		}
	case PyPI:
		if !pypiNameRe.MatchString(id) {
			return "", bad
		}
	case DockerHub:
		id = strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(id, "docker.io/"), "index.docker.io/"))
		if !dockerRepoRe.MatchString(id) {
			return "", bad
		}
		if !strings.Contains(id, "/") {
			id = "library/" + id
		}
	case Go:
		if !goModuleRe.MatchString(id) || strings.Contains(id, "..") {
			return "", bad
		}
	case GHCR:
		id = strings.ToLower(strings.TrimPrefix(id, "ghcr.io/"))
		if !ghcrRepoRe.MatchString(id) || strings.Count(id, "/") > 4 {
			return "", bad
		}
	case Homebrew:
		id = strings.ToLower(id)
		for _, core := range []string{"homebrew/core/", "homebrew/cask/"} {
			id = strings.TrimPrefix(id, core)
		}
		if !brewNameRe.MatchString(id) && !brewTapRe.MatchString(id) {
			return "", bad
		}
		if strings.Contains(id, "..") {
			return "", bad
		}
	case Crates:
		if !crateRe.MatchString(id) {
			return "", bad
		}
	case Snapcraft:
		if id = strings.ToLower(id); !snapRe.MatchString(id) {
			return "", bad
		}
	case Chocolatey:
		if id = strings.ToLower(id); !chocoRe.MatchString(id) || strings.Contains(id, "..") {
			return "", bad
		}
	case NuGet:
		// Package ids are case-insensitive: the canonical form is lower case.
		if id = strings.ToLower(id); !nugetRe.MatchString(id) || strings.Contains(id, "..") {
			return "", bad
		}
	case Winget:
		if !wingetRe.MatchString(id) || len(id) > 128 {
			return "", bad
		}
	case Scoop:
		if (!scoopNameRe.MatchString(id) && !scoopRepoRe.MatchString(id)) || strings.Contains(id, "..") {
			return "", bad
		}
	case MCP, GitHubMCP:
		if !mcpNameRe.MatchString(id) || len(id) > 200 || strings.Contains(id, "..") {
			return "", bad
		}
	case Smithery:
		if !smitheryRe.MatchString(id) || len(id) > 120 || strings.Contains(id, "..") {
			return "", bad
		}
	default:
		return "", fmt.Errorf("%w: unsupported registry %q", ErrInvalidIdentifier, r)
	}
	return id, nil
}

// PackageURL is the public page of a distribution on its registry.
func PackageURL(r Registry, id string) string {
	switch r {
	case GitHub:
		return "https://github.com/" + id
	case NPM:
		return "https://www.npmjs.com/package/" + id
	case PyPI:
		return "https://pypi.org/project/" + id + "/"
	case DockerHub:
		if ns, name, ok := strings.Cut(id, "/"); ok && ns == "library" {
			return "https://hub.docker.com/_/" + name
		}
		return "https://hub.docker.com/r/" + id
	case Go:
		// A link, not an API call: pkg.go.dev is never fetched.
		return "https://pkg.go.dev/" + id
	case GHCR:
		owner, name, _ := strings.Cut(id, "/")
		return "https://github.com/" + owner + "/" + name + "/pkgs/container/" + name
	case Homebrew:
		if owner, rest, ok := strings.Cut(id, "/"); ok {
			tap, _, _ := strings.Cut(rest, "/")
			return "https://github.com/" + owner + "/homebrew-" + tap
		}
		return "https://formulae.brew.sh/formula/" + id
	case Crates:
		return "https://crates.io/crates/" + id
	case Snapcraft:
		return "https://snapcraft.io/" + id
	case Chocolatey:
		return "https://community.chocolatey.org/packages/" + id
	case NuGet:
		return "https://www.nuget.org/packages/" + id
	case Winget:
		return "https://github.com/microsoft/winget-pkgs/tree/master/" + WingetPath(id)
	case Scoop:
		if owner, rest, ok := strings.Cut(id, "/"); ok {
			repo, _, _ := strings.Cut(rest, "/")
			return "https://github.com/" + owner + "/" + repo
		}
		return "https://scoop.sh/#/apps?q=" + id
	case MCP:
		return "https://registry.modelcontextprotocol.io/v0/servers/" + url.PathEscape(id) + "/versions/latest"
	case GitHubMCP:
		return "https://api.mcp.github.com/v0.1/servers/" + url.PathEscape(id) + "/versions/latest"
	case Smithery:
		return "https://smithery.ai/server/" + id
	}
	return ""
}

// WingetPath is a package's directory in microsoft/winget-pkgs:
// manifests/<first letter, lowercase>/<Publisher>/<Package>[/<Sub>…].
func WingetPath(id string) string {
	return "manifests/" + strings.ToLower(id[:1]) + "/" + strings.ReplaceAll(id, ".", "/")
}

// GetJSON fetches url through c and decodes the JSON body into out. A 404
// or 410 becomes ErrNotFound.
func GetJSON(ctx context.Context, c *httpx.Client, url string, header http.Header, out any) error {
	resp, err := c.Get(ctx, url, header)
	if err != nil {
		if httpx.IsNotFound(err) {
			return ErrNotFound
		}
		return err
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("decode response from %s: %w", hostOf(url), err)
	}
	return nil
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	h, _, _ := strings.Cut(u, "/")
	return h
}

// Day truncates t to its UTC day.
func Day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
