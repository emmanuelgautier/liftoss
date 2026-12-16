// SPDX-License-Identifier: AGPL-3.0-only

// Package manifest reads `.liftoss.yaml`, the per-repository manifest a
// maintainer keeps at the root of the default branch. Its JSON Schema is
// schema/liftoss/v1.schema.json; Validate enforces the same rules so the
// server, `liftoss lint` and editors agree.
package manifest

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FileName is the manifest's name at the repository root.
const FileName = ".liftoss.yaml"

// VerificationPrefix starts the verification value, in the manifest and in
// the DNS TXT record.
const VerificationPrefix = "liftoss-verify="

// DNSLabel is prepended to the domain for DNS TXT verification.
const DNSLabel = "_liftoss-challenge"

// MaxSize is the largest manifest liftoss reads.
const MaxSize = 64 << 10

// Manifest is `.liftoss.yaml`.
type Manifest struct {
	Version       int            `yaml:"version" json:"version"`
	Verification  string         `yaml:"verification,omitempty" json:"verification,omitempty"`
	Distributions []Distribution `yaml:"distributions,omitempty" json:"distributions,omitempty"`
	Ignore        []string       `yaml:"ignore,omitempty" json:"ignore,omitempty"`
	Listing       *Listing       `yaml:"listing,omitempty" json:"listing,omitempty"`
	MCP           *MCP           `yaml:"mcp,omitempty" json:"mcp,omitempty"`
	Reach         *Reach         `yaml:"reach,omitempty" json:"reach,omitempty"`
}

// Reach tells the reach checklist what the project ships and which
// suggestions never apply to it.
type Reach struct {
	// Types is what the project is. Declared types replace the ones liftoss
	// infers from the channels it tracks.
	Types []string `yaml:"types,omitempty" json:"types,omitempty"`
	// Skip lists checklist item keys that never apply, such as
	// catalog:launch-post.
	Skip []string `yaml:"skip,omitempty" json:"skip,omitempty"`
}

// ReachTypes are the project types the checklist knows (schema enum).
var ReachTypes = []string{"library", "cli", "desktop-app", "container", "mcp-server", "service"}

// reachSkipPattern is the shape of a checklist item key (schema pattern).
const reachSkipPattern = `^(finding|coverage|kit|catalog):.+$`

var reachSkipRe = regexp.MustCompile(reachSkipPattern)

// MCP describes the project's MCP server for the checks on its tools and
// for the generated server.json and install section.
type MCP struct {
	// ToolsFile is a repository path to a saved tools/list result (JSON).
	// liftoss never starts the server: this file is what the tool rules read.
	ToolsFile string `yaml:"tools_file,omitempty" json:"tools_file,omitempty"`
	// Args are the arguments the server needs after the package name
	// (for example ["--stdio"]).
	Args []string `yaml:"args,omitempty" json:"args,omitempty"`
	// Environment lists the environment variables the server reads.
	Environment []EnvVar `yaml:"environment,omitempty" json:"environment,omitempty"`
	// Packages are packages the tracked registries do not cover: NuGet
	// packages and MCP bundles (.mcpb).
	Packages []MCPPackage `yaml:"packages,omitempty" json:"packages,omitempty"`
}

// EnvVar is an environment variable of the server.
type EnvVar struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Required    bool   `yaml:"required,omitempty" json:"required,omitempty"`
	// Secret marks values that must not be shown (API keys).
	Secret bool `yaml:"secret,omitempty" json:"secret,omitempty"`
}

// MCPPackage is a package of the server outside the tracked registries.
type MCPPackage struct {
	// Type is nuget or mcpb.
	Type       string `yaml:"type" json:"type"`
	Identifier string `yaml:"identifier" json:"identifier"`
	Version    string `yaml:"version,omitempty" json:"version,omitempty"`
	// FileSHA256 is the checksum of an mcpb bundle.
	FileSHA256 string `yaml:"file_sha256,omitempty" json:"file_sha256,omitempty"`
}

// Distribution declares a channel.
type Distribution struct {
	Registry string `yaml:"registry" json:"registry"`
	Name     string `yaml:"name" json:"name"`
}

// Listing is the canonical listing metadata (used by the lint rules).
type Listing struct {
	OneLiner      string   `yaml:"one_liner,omitempty" json:"one_liner,omitempty"`
	Pitch         string   `yaml:"pitch,omitempty" json:"pitch,omitempty"`
	Tags          []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Homepage      string   `yaml:"homepage,omitempty" json:"homepage,omitempty"`
	Documentation string   `yaml:"documentation,omitempty" json:"documentation,omitempty"`
	License       string   `yaml:"license,omitempty" json:"license,omitempty"`
	Icon          string   `yaml:"icon,omitempty" json:"icon,omitempty"`
}

// Registries accepted in `distributions` (schema enum). Those without a
// connector are reported as unsupported, not rejected.
var Registries = []string{"npm", "pypi", "dockerhub", "go", "ghcr", "homebrew", "crates", "snapcraft", "chocolatey", "nuget", "winget", "scoop", "mcp", "githubmcp", "smithery"}

// Issue is a validation problem.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (i Issue) String() string {
	if i.Path == "" {
		return i.Message
	}
	return i.Path + ": " + i.Message
}

// ErrTooLarge means the manifest exceeds MaxSize.
var ErrTooLarge = errors.New("manifest: larger than 64 KiB")

// Parse decodes a manifest strictly (unknown keys are errors) and validates
// it. A YAML syntax error is returned as err; schema problems as issues.
func Parse(b []byte) (Manifest, []Issue, error) {
	if len(b) > MaxSize {
		return Manifest{}, nil, ErrTooLarge
	}
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		if strings.Contains(err.Error(), "not found in type") {
			return m, []Issue{{Message: unknownField(err.Error())}}, nil
		}
		if errors.Is(err, io.EOF) {
			return m, []Issue{{Message: "the file is empty"}}, nil
		}
		return Manifest{}, nil, fmt.Errorf("manifest: %w", err)
	}
	return m, m.Validate(), nil
}

func unknownField(msg string) string {
	// yaml: "line 3: field foo not found in type manifest.Manifest"
	if i := strings.Index(msg, "field "); i >= 0 {
		rest := msg[i+len("field "):]
		if j := strings.Index(rest, " not found"); j >= 0 {
			line := ""
			if k := strings.Index(msg, "line "); k >= 0 {
				line = strings.TrimSuffix(strings.Fields(msg[k:])[1], ":")
				line = " (line " + line + ")"
			}
			return fmt.Sprintf("unknown key %q%s", rest[:j], line)
		}
	}
	return "unknown key"
}

var (
	verificationRe = regexp.MustCompile(`^liftoss-verify=[A-Za-z0-9_-]{16,128}$`)
	ignoreRe       = regexp.MustCompile(`^[a-z]+:.+$`)
	tagRe          = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)
)

// Validate checks m against the v1 schema rules.
func (m Manifest) Validate() []Issue {
	var out []Issue
	add := func(path, format string, a ...any) {
		out = append(out, Issue{Path: path, Message: fmt.Sprintf(format, a...)})
	}
	if m.Version != 1 {
		add("version", "must be 1")
	}
	if m.Verification != "" && !verificationRe.MatchString(m.Verification) {
		add("verification", "must look like %s<token>, copied from the project's verification page", VerificationPrefix)
	}
	seen := map[string]bool{}
	for i, d := range m.Distributions {
		p := fmt.Sprintf("distributions[%d]", i)
		if !contains(Registries, d.Registry) {
			add(p+".registry", "must be one of %s", strings.Join(Registries, ", "))
		}
		if l := len(d.Name); l < 1 || l > 300 {
			add(p+".name", "must be 1 to 300 characters")
		}
		key := d.Registry + ":" + d.Name
		if seen[key] {
			add(p, "duplicate of an earlier entry (%s)", key)
		}
		seen[key] = true
	}
	for i, s := range m.Ignore {
		if !ignoreRe.MatchString(s) {
			add(fmt.Sprintf("ignore[%d]", i), "must be registry:name, e.g. npm:my-internal-tool")
		}
	}
	if l := m.Listing; l != nil {
		if len([]rune(l.OneLiner)) > 100 {
			add("listing.one_liner", "must be at most 100 characters (Docker Hub's limit)")
		}
		if len([]rune(l.Pitch)) > 5000 {
			add("listing.pitch", "must be at most 5000 characters")
		}
		if len(l.Tags) > 20 {
			add("listing.tags", "at most 20 tags (GitHub's topic limit)")
		}
		tags := map[string]bool{}
		for i, t := range l.Tags {
			if !tagRe.MatchString(t) {
				add(fmt.Sprintf("listing.tags[%d]", i), "must be lowercase letters, digits and hyphens, at most 50 characters")
			}
			if tags[t] {
				add(fmt.Sprintf("listing.tags[%d]", i), "duplicate tag %q", t)
			}
			tags[t] = true
		}
		for path, v := range map[string]string{"listing.homepage": l.Homepage, "listing.documentation": l.Documentation} {
			if v == "" {
				continue
			}
			if u, err := url.Parse(v); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				add(path, "must be an absolute http(s) URL")
			}
		}
	}
	if k := m.MCP; k != nil {
		out = append(out, k.validate()...)
	}
	if r := m.Reach; r != nil {
		out = append(out, r.validate()...)
	}
	return out
}

func (r *Reach) validate() []Issue {
	var out []Issue
	add := func(path, format string, a ...any) {
		out = append(out, Issue{Path: path, Message: fmt.Sprintf(format, a...)})
	}
	seen := map[string]bool{}
	for i, t := range r.Types {
		p := fmt.Sprintf("reach.types[%d]", i)
		if !contains(ReachTypes, t) {
			add(p, "must be one of %s", strings.Join(ReachTypes, ", "))
		}
		if seen[t] {
			add(p, "duplicate type %q", t)
		}
		seen[t] = true
	}
	if len(r.Skip) > 100 {
		add("reach.skip", "at most 100 entries")
	}
	for i, k := range r.Skip {
		if !reachSkipRe.MatchString(k) || len(k) > 200 {
			add(fmt.Sprintf("reach.skip[%d]", i), "must be an item key such as catalog:launch-post (finding:, coverage:, kit: or catalog: followed by a name)")
		}
	}
	return out
}

var (
	envNameRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
	sha256Re    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	toolsPathRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

func (k *MCP) validate() []Issue {
	var out []Issue
	add := func(path, format string, a ...any) {
		out = append(out, Issue{Path: path, Message: fmt.Sprintf(format, a...)})
	}
	if k.ToolsFile != "" && (!toolsPathRe.MatchString(k.ToolsFile) || strings.Contains(k.ToolsFile, "..") || strings.HasPrefix(k.ToolsFile, "/")) {
		add("mcp.tools_file", "must be a path inside the repository, such as docs/tools.json")
	}
	if len(k.Args) > 20 {
		add("mcp.args", "at most 20 arguments")
	}
	seen := map[string]bool{}
	for i, e := range k.Environment {
		p := fmt.Sprintf("mcp.environment[%d]", i)
		if !envNameRe.MatchString(e.Name) {
			add(p+".name", "must be a variable name such as ACME_API_KEY")
		}
		if seen[e.Name] {
			add(p+".name", "duplicate variable %q", e.Name)
		}
		seen[e.Name] = true
		if len([]rune(e.Description)) > 300 {
			add(p+".description", "must be at most 300 characters")
		}
	}
	if len(k.Environment) > 50 {
		add("mcp.environment", "at most 50 variables")
	}
	for i, pk := range k.Packages {
		p := fmt.Sprintf("mcp.packages[%d]", i)
		if pk.Type != "nuget" && pk.Type != "mcpb" {
			add(p+".type", "must be nuget or mcpb")
		}
		if l := len(pk.Identifier); l < 1 || l > 300 {
			add(p+".identifier", "must be 1 to 300 characters (a NuGet id, or the URL of the .mcpb file)")
		}
		if pk.Type == "mcpb" && !sha256Re.MatchString(pk.FileSHA256) {
			add(p+".file_sha256", "an mcpb package needs the lowercase hex SHA-256 of the file")
		}
	}
	return out
}

// Ignored reports whether registry:name is in the ignore list.
func (m Manifest) Ignored(registry, name string) bool {
	return contains(m.Ignore, registry+":"+name)
}

// Token reports the verification token (without the prefix).
func (m Manifest) Token() string { return strings.TrimPrefix(m.Verification, VerificationPrefix) }

// NewToken returns a random verification token (32 base64url characters).
func NewToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Snippet is the manifest line a maintainer adds to prove ownership.
func Snippet(token string) string {
	return "version: 1\nverification: " + VerificationPrefix + token + "\n"
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}
