// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
)

func rules(fs []ListingFinding) map[string]ListingFinding {
	m := map[string]ListingFinding{}
	for _, f := range fs {
		m[f.Rule] = f
	}
	return m
}

func widget() Input {
	return Input{Repo: "acme/widget", Listings: []RegistryListing{
		{Registry: "github", Identifier: "acme/widget", Listing: connectors.Listing{
			Description: "API Security Vulnerability Scanner designed to help you secure your APIs.",
			Keywords:    []string{"api-security", "dast", "owasp-top-10"}, Homepage: "https://acme.example/widget/", License: "MIT"}},
		{Registry: "dockerhub", Identifier: "acme/widget", Listing: connectors.Listing{
			Description: "API Security Vulnerability Scanner designed to help you secure your APIs.",
			Extra:       map[string]any{"full_description_length": float64(0)}}},
		{Registry: "snapcraft", Identifier: "widget", Listing: connectors.Listing{
			Description: "Widget: An API Security Vulnerability Scanner", License: "MIT"}},
		{Registry: "scoop", Identifier: "acme/scoop-bucket/widget", Listing: connectors.Listing{
			Description: "Scan your APIs for security vulnerabilities and weaknesses.", License: "MIT",
			Homepage: "https://github.com/acme/widget", RepositoryURL: "https://github.com/acme/scoop-bucket"}},
		{Registry: "go", Identifier: "github.com/acme/widget"},
	}}
}

func TestGitHubIsTheReferenceWithoutManifest(t *testing.T) {
	got := rules(Listings(widget()))
	if _, ok := got["dockerhub/description-drift"]; ok {
		t.Fatal("same text as GitHub: no drift")
	}
	if f := got["snapcraft/description-drift"]; f.Expected == "" || !strings.Contains(f.Message, "GitHub") {
		t.Fatalf("snap summary differs from GitHub: %+v", f)
	}
	if _, ok := got["dockerhub/full-description-missing"]; !ok {
		t.Fatal("empty Docker Hub overview")
	}
	if _, ok := got["scoop/repository-mismatch"]; ok {
		t.Fatal("a bucket's repository is not the package's source: no repository rule for Scoop")
	}
	if _, ok := got["scoop/homepage-mismatch"]; ok {
		t.Fatal("the project repository is an acceptable homepage")
	}
	for r := range got {
		if strings.HasPrefix(r, "go/") {
			t.Fatalf("the Go proxy has no listing metadata: %s", r)
		}
	}
}

func TestManifestIsTheReference(t *testing.T) {
	in := widget()
	in.Manifest = &manifest.Listing{OneLiner: "Scan your APIs for security vulnerabilities and weaknesses.",
		Tags: []string{"api-security", "dast", "graphql"}, License: "Apache-2.0"}
	got := rules(Listings(in))
	if f, ok := got["github/description-drift"]; !ok || f.Expected != in.Manifest.OneLiner {
		t.Fatalf("%+v", f)
	}
	if f := got["github/topics-missing-tags"]; !strings.Contains(f.Fix, "graphql") {
		t.Fatalf("%+v", f)
	}
	if _, ok := got["scoop/description-drift"]; ok {
		t.Fatal("scoop matches the one-liner")
	}
	if f := got["snapcraft/license-mismatch"]; f.Severity != SeverityError || f.Actual != "MIT" {
		t.Fatalf("%+v", f)
	}
	// Errors first.
	if fs := Listings(in); fs[0].Severity != SeverityError {
		t.Fatal("ordering")
	}
}

func TestLimitsAndRepository(t *testing.T) {
	in := Input{Repo: "o/r", Listings: []RegistryListing{
		{Registry: "dockerhub", Identifier: "o/r", Listing: connectors.Listing{Description: strings.Repeat("x", 101)}},
		{Registry: "npm", Identifier: "r", Listing: connectors.Listing{Description: "d", RepositoryURL: "git+https://github.com/someone/else.git"}},
		{Registry: "pypi", Identifier: "r", Listing: connectors.Listing{Description: "d", Extra: map[string]any{"classifiers": []any{"License :: OSI Approved :: MIT License"}}}},
		{Registry: "crates", Identifier: "r", Listing: connectors.Listing{Description: "d", RepositoryURL: "https://github.com/O/R"}},
		{Registry: "github", Identifier: "o/r", Listing: connectors.Listing{Description: "d", Keywords: []string{"Bad_Topic"}}},
	}}
	got := rules(Listings(in))
	for _, want := range []string{"dockerhub/description-length", "npm/repository-mismatch", "pypi/repository-missing",
		"pypi/classifiers-python", "github/topics-format"} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	if _, ok := got["crates/repository-mismatch"]; ok {
		t.Fatal("repository URLs compare case-insensitively")
	}
	if _, ok := got["pypi/license-missing"]; ok {
		t.Fatal("a license classifier is a license")
	}
}

func TestCratesKeywordLimit(t *testing.T) {
	tags := []string{"a", "b", "c", "d", "e", "f", "g"}
	in := Input{Repo: "o/r", Manifest: &manifest.Listing{Tags: tags}, Listings: []RegistryListing{
		{Registry: "crates", Identifier: "r", Listing: connectors.Listing{Description: "d", RepositoryURL: "https://github.com/o/r", Keywords: []string{"a", "b", "c", "d", "e"}}},
		{Registry: "npm", Identifier: "r", Listing: connectors.Listing{Description: "d", RepositoryURL: "https://github.com/o/r", Keywords: []string{"A", "b"}}},
	}}
	got := rules(Listings(in))
	if _, ok := got["crates/keywords-missing"]; ok {
		t.Fatal("crates.io allows 5 keywords: 5 of the tags is enough")
	}
	if f := got["npm/keywords-missing"]; f.Severity != SeverityInfo || !strings.Contains(f.Fix, "c, d") {
		t.Fatalf("%+v", f)
	}
}

func TestCollectedFactsRules(t *testing.T) {
	in := Input{Repo: "o/r", Manifest: &manifest.Listing{OneLiner: "Scan APIs", License: "MIT", Icon: "docs/logo.png"}, Listings: []RegistryListing{
		{Registry: "github", Identifier: "o/r", Listing: connectors.Listing{Keywords: []string{"x"}, Description: "Scan APIs",
			// as stored: decoded from JSON
			Extra: map[string]any{"custom_social_preview": false, "funding_links": []any{"https://github.com/sponsors/o"}}}},
		{Registry: "npm", Identifier: "r", Listing: connectors.Listing{Description: "Scan APIs", RepositoryURL: "https://github.com/o/r",
			Extra: map[string]any{"readme": false, "bugs": "", "funding": false}}},
		{Registry: "pypi", Identifier: "r", Listing: connectors.Listing{Description: "Scan APIs", RepositoryURL: "https://github.com/o/r", License: "MIT",
			Extra: map[string]any{"classifiers": []any{"Programming Language :: Python :: 3"}, "readme": true, "readme_content_type": ""}}},
		{Registry: "go", Identifier: "github.com/o/r", Listing: connectors.Listing{
			Extra: map[string]any{"root_package": true, "doc_comment": false, "license_file": false}}},
		// as collected: typed values
		{Registry: "dockerhub", Identifier: "o/r", Listing: connectors.Listing{Description: "Scan APIs", RepositoryURL: "https://github.com/x/y", License: "MIT",
			Extra: map[string]any{"oci_labels": map[string]string{"org.opencontainers.image.source": "https://github.com/x/y", "org.opencontainers.image.licenses": "MIT"}}}},
		{Registry: "ghcr", Identifier: "o/r", Listing: connectors.Listing{RepositoryURL: "https://github.com/o/r",
			Extra: map[string]any{"oci_labels": map[string]any{"org.opencontainers.image.source": "https://github.com/o/r"}}}},
		{Registry: "snapcraft", Identifier: "r", Listing: connectors.Listing{Description: "Scan APIs",
			Extra: map[string]any{"icon": false, "screenshots": 0, "categories": []string{}}}},
		{Registry: "chocolatey", Identifier: "r", Listing: connectors.Listing{Description: "Scan APIs", Extra: map[string]any{"icon": true}}},
	}}
	got := rules(Listings(in))
	for _, r := range []string{"github/social-preview-missing", "npm/readme-missing", "npm/bugs-missing", "npm/funding-missing",
		"pypi/readme-content-type", "go/doc-comment", "go/license-missing", "dockerhub/repository-mismatch", "dockerhub/oci-labels",
		"ghcr/oci-labels", "snapcraft/icon-missing", "snapcraft/screenshots-missing", "snapcraft/categories-missing"} {
		if _, ok := got[r]; !ok {
			t.Errorf("missing %s", r)
		}
	}
	for _, r := range []string{"chocolatey/icon-missing", "pypi/readme-missing", "dockerhub/license-mismatch"} {
		if _, ok := got[r]; ok {
			t.Errorf("unexpected %s", r)
		}
	}
	if f := got["ghcr/oci-labels"]; strings.Contains(f.Message, "source") || !strings.Contains(f.Message, "description") {
		t.Errorf("ghcr labels: %s", f.Message)
	}
	if got["snapcraft/icon-missing"].Expected != "docs/logo.png" {
		t.Error("the manifest icon is the expected value")
	}
}

func TestUnknownFactsRaiseNothing(t *testing.T) {
	// Facts not collected (no key) are unknown: no finding.
	in := Input{Repo: "o/r", Listings: []RegistryListing{
		{Registry: "github", Identifier: "o/r", Listing: connectors.Listing{Description: "d", Keywords: []string{"x"}}},
		{Registry: "npm", Identifier: "r", Listing: connectors.Listing{Description: "d", RepositoryURL: "https://github.com/o/r", Keywords: []string{"x"}}},
		{Registry: "go", Identifier: "github.com/o/r"},
		{Registry: "dockerhub", Identifier: "o/r", Listing: connectors.Listing{Description: "d"}},
		{Registry: "snapcraft", Identifier: "r", Listing: connectors.Listing{Description: "d"}},
	}}
	for _, f := range Listings(in) {
		t.Errorf("unexpected %s", f.Rule)
	}
}

func mcpInput() Input {
	return Input{Repo: "acme/widget", Listings: []RegistryListing{
		{Registry: "github", Identifier: "acme/widget", Listing: connectors.Listing{Description: "Widget tools.", LatestVersion: "v1.5.0"}},
		{Registry: "mcp", Identifier: "io.github.acme/widget-mcp", Listing: connectors.Listing{
			Description: "Widget tools.", LatestVersion: "1.4.0", RepositoryURL: "https://github.com/acme/widget",
			Extra: map[string]any{"status": "active", "packages": []any{
				map[string]any{"registry_type": "npm", "identifier": "@acme/widget-mcp", "version": "1.4.0"},
				map[string]any{"registry_type": "pypi", "identifier": "widget-mcp", "version": "1.5.0"},
				map[string]any{"registry_type": "oci", "identifier": "ghcr.io/acme/widget-mcp:1.5.0"},
			}}}},
		{Registry: "npm", Identifier: "@acme/widget-mcp", Listing: connectors.Listing{
			Description: "Widget tools.", LatestVersion: "1.5.0", RepositoryURL: "https://github.com/acme/widget",
			Extra: map[string]any{"readme": true, "mcp_name": "io.github.acme/widget-mcp"}}},
		{Registry: "pypi", Identifier: "widget-mcp", Listing: connectors.Listing{
			Description: "Widget tools.", LatestVersion: "1.5.0", RepositoryURL: "https://github.com/acme/widget",
			Extra: map[string]any{"readme": true}}},
		{Registry: "ghcr", Identifier: "acme/widget-mcp", Listing: connectors.Listing{
			RepositoryURL: "https://github.com/acme/widget",
			Extra:         map[string]any{"oci_labels": map[string]any{"io.modelcontextprotocol.server.name": "io.github.acme/other"}}}},
	}}
}

func TestMCPRules(t *testing.T) {
	got := rules(Listings(mcpInput()))
	if f, ok := got["mcp/package-version-drift"]; !ok || f.Expected != "1.5.0" || f.Actual != "1.4.0" {
		t.Fatalf("the entry still points to npm 1.4.0: %+v", f)
	}
	if f, ok := got["mcp/ownership-missing"]; !ok || !strings.Contains(f.Fix, "mcp-name: io.github.acme/widget-mcp") {
		t.Fatalf("the PyPI README has no marker: %+v", f)
	}
	if f, ok := got["mcp/ownership-mismatch"]; !ok || f.Severity != SeverityError || f.Actual != "io.github.acme/other" {
		t.Fatalf("the image names another server: %+v", f)
	}
	if f, ok := got["mcp/version-lag"]; !ok || f.Severity != SeverityInfo {
		t.Fatalf("the latest GitHub release is 1.5.0: %+v", f)
	}
	if _, ok := got["mcp/status"]; ok {
		t.Fatal("active entry")
	}
	for _, r := range []string{"mcp/repository-missing", "mcp/repository-mismatch", "mcp/description-drift"} {
		if _, ok := got[r]; ok {
			t.Fatalf("%s", r)
		}
	}
}

func TestMCPRulesIgnoreUntrackedPackages(t *testing.T) {
	in := mcpInput()
	in.Listings = in.Listings[:2]
	got := rules(Listings(in))
	for r := range got {
		if strings.HasPrefix(r, "mcp/ownership") || r == "mcp/package-version-drift" {
			t.Fatalf("packages are not tracked: nothing to compare (%s)", r)
		}
	}
}

func TestMCPKit(t *testing.T) {
	k := BuildKit(mcpInput())
	var serverJSON, readme string
	for _, s := range k.Snippets {
		if s.Registry == "mcp" && s.File == "server.json" {
			serverJSON = s.Content
		}
		if s.Registry == "mcp" && strings.HasPrefix(s.File, "README.md") {
			readme = s.Content
		}
	}
	for _, want := range []string{`"name": "io.github.acme/widget-mcp"`, `"registryType": "npm"`, `"identifier": "@acme/widget-mcp"`,
		`"identifier": "ghcr.io/acme/widget-mcp:<version>"`} {
		if !strings.Contains(serverJSON, want) {
			t.Fatalf("server.json lacks %s:\n%s", want, serverJSON)
		}
	}
	for _, want := range []string{"claude mcp add widget-mcp -- npx -y @acme/widget-mcp", "codex mcp add widget-mcp -- npx -y @acme/widget-mcp",
		"gemini mcp add widget-mcp npx -y @acme/widget-mcp", "https://cursor.com/en/install-mcp?name=widget-mcp&config=", "https://insiders.vscode.dev/redirect/mcp/install?name=widget-mcp&config=",
		"&quality=insiders", "img.shields.io/badge/Cursor-Install_Server",
		`"mcpServers"`} {
		if !strings.Contains(readme, want) {
			t.Fatalf("install section lacks %s:\n%s", want, readme)
		}
	}
	// No MCP tracked: no MCP kit unless asked for.
	in := widget()
	for _, s := range BuildKit(in).Snippets {
		if s.Registry == "mcp" {
			t.Fatal("a project without an MCP server gets no MCP snippets")
		}
	}
	if s := BuildKit(in, "mcp").Snippets; len(s) == 0 || s[0].File != "server.json" {
		t.Fatalf("asked for explicitly: %v", s)
	}
}

func TestMCPKitFromTheManifest(t *testing.T) {
	in := mcpInput()
	in.MCP = &manifest.MCP{
		Args: []string{"--stdio"},
		Environment: []manifest.EnvVar{
			{Name: "WIDGET_API_KEY", Description: "API key", Required: true, Secret: true},
			{Name: "WIDGET_REGION"},
		},
		Packages: []manifest.MCPPackage{
			{Type: "nuget", Identifier: "Acme.Widget.Mcp"},
			{Type: "mcpb", Identifier: "https://github.com/acme/widget/releases/download/v1/widget.mcpb", FileSHA256: strings.Repeat("a", 64)},
		},
	}
	var serverJSON, readme string
	for _, s := range BuildKit(in).Snippets {
		if s.Registry == "mcp" && s.File == "server.json" {
			serverJSON = s.Content
		}
		if s.Registry == "mcp" && strings.HasPrefix(s.File, "README.md") {
			readme = s.Content
		}
	}
	for _, want := range []string{`"packageArguments"`, `"type": "positional"`, `"value": "--stdio"`, `"environmentVariables"`, `"name": "WIDGET_API_KEY"`,
		`"isRequired": true`, `"isSecret": true`, `"registryType": "nuget"`, `"identifier": "Acme.Widget.Mcp"`, `"registryType": "mcpb"`, `"fileSha256": "` + strings.Repeat("a", 64) + `"`} {
		if !strings.Contains(serverJSON, want) {
			t.Fatalf("server.json lacks %s:\n%s", want, serverJSON)
		}
	}
	for _, want := range []string{"npx -y @acme/widget-mcp --stdio", "WIDGET_API_KEY=<your WIDGET_API_KEY>", `"env"`, "reads WIDGET_API_KEY, WIDGET_REGION"} {
		if !strings.Contains(readme, want) {
			t.Fatalf("install section lacks %s:\n%s", want, readme)
		}
	}
	if strings.Contains(readme, `\u003c`) {
		t.Fatalf("placeholders must not be HTML-escaped:\n%s", readme)
	}
	// An image is only handed the variables it is told about.
	in.Listings = in.Listings[:1]
	in.Listings = append(in.Listings, RegistryListing{Registry: "ghcr", Identifier: "acme/widget-mcp"})
	for _, s := range BuildKit(in).Snippets {
		if strings.HasPrefix(s.File, "README.md") && !strings.Contains(s.Content, "docker run -i --rm -e WIDGET_API_KEY -e WIDGET_REGION ghcr.io/acme/widget-mcp --stdio") {
			t.Fatalf("docker needs -e for each variable:\n%s", s.Content)
		}
	}
}
