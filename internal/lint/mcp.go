// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/oci"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/version"
)

// MCP Registry rules. The registry verifies that a package belongs to a
// server entry by reading a marker the package carries (npm: "mcpName" in
// package.json; PyPI: an "mcp-name: <server>" line in the README; images:
// the io.modelcontextprotocol.server.name label). A package without its
// marker cannot be published to the registry again, and an entry whose
// versions drifted from the packages points users at old releases.

const (
	// ociType is the MCP registry's package type for container images.
	ociType = "oci"
	// versionPlaceholder stands for the version in the generated server.json.
	versionPlaceholder = "<version>"
	languageJSON       = "json"
)

// mcpPackage is a package an MCP Registry entry points to.
type mcpPackage struct {
	Type, Identifier, Version string
}

func mcpPackages(x map[string]any) []mcpPackage {
	list, _ := x["packages"].([]any)
	if list == nil {
		// As collected (typed), before it is stored as JSON.
		if typed, ok := x["packages"].([]map[string]any); ok {
			for _, m := range typed {
				list = append(list, m)
			}
		}
	}
	var out []mcpPackage
	for _, v := range list {
		m, _ := v.(map[string]any)
		s := func(k string) string { t, _ := m[k].(string); return t }
		if m != nil {
			out = append(out, mcpPackage{Type: s("registry_type"), Identifier: s("identifier"), Version: s("version")})
		}
	}
	return out
}

// imageRegistry maps an image reference of a server entry (with or without
// a tag) to the tracked registry and identifier it would be stored under.
func imageRegistry(ref string) (registry, id string) {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	ref = strings.ToLower(ref)
	if rest, ok := strings.CutPrefix(ref, "ghcr.io/"); ok {
		return string(connectors.GHCR), rest
	}
	for _, p := range []string{"docker.io/", "index.docker.io/", "registry-1.docker.io/"} {
		ref = strings.TrimPrefix(ref, p)
	}
	if !strings.Contains(ref, "/") {
		ref = "library/" + ref
	}
	return string(connectors.DockerHub), ref
}

func (p project) find(registry, id string) (RegistryListing, bool) {
	for _, l := range p.listings {
		if l.Registry == registry && strings.EqualFold(l.Identifier, id) {
			return l, true
		}
	}
	return RegistryListing{}, false
}

func mcpRules(rl RegistryListing, p project, add adder) {
	x := rl.Listing.Extra
	name := rl.Identifier
	if st, _ := x["status"].(string); st != "" && st != "active" {
		add(rl, "mcp/status", SeverityWarning, "status", "the registry marks this server "+st, "active", st,
			"publish a new version of server.json to make it active again")
	}
	for _, pkg := range mcpPackages(x) {
		switch pkg.Type {
		case "npm":
			l, ok := p.find(string(connectors.NPM), pkg.Identifier)
			if !ok {
				continue
			}
			mcpVersionRule(rl, pkg, l, add)
			if _, collected := l.Listing.Extra["readme"]; !collected {
				continue
			}
			got, _ := l.Listing.Extra["mcp_name"].(string)
			mcpOwnershipRule(rl, "npm", pkg, got, name, `set "mcpName": "`+name+`" in package.json and publish a new version`, add)
		case "pypi":
			l, ok := p.find(string(connectors.PyPI), pkg.Identifier)
			if !ok {
				continue
			}
			mcpVersionRule(rl, pkg, l, add)
			if readme, known := boolExtra(l.Listing.Extra, "readme"); !known || !readme {
				continue
			}
			got, _ := l.Listing.Extra["mcp_name"].(string)
			mcpOwnershipRule(rl, "pypi", pkg, got, name, "add the line `mcp-name: "+name+"` to the README (an HTML comment works) and publish a new version", add)
		case ociType:
			reg, id := imageRegistry(pkg.Identifier)
			l, ok := p.find(reg, id)
			if !ok {
				continue
			}
			labels, known := stringMap(l.Listing.Extra["oci_labels"])
			if !known {
				continue
			}
			mcpOwnershipRule(rl, "oci", pkg, labels[oci.LabelMCPServerName], name,
				"add LABEL "+oci.LabelMCPServerName+"=\""+name+"\" to the Dockerfile and push a new image", add)
		}
	}
	// The registry entry against the project's latest GitHub release.
	if gh, ok := p.githubVersion(); ok && rl.Listing.LatestVersion != "" && !version.Same(gh, rl.Listing.LatestVersion) {
		add(rl, "mcp/version-lag", SeverityInfo, "version",
			fmt.Sprintf("the registry entry is at %s but the latest GitHub release is %s", rl.Listing.LatestVersion, gh), gh, rl.Listing.LatestVersion,
			"publish a new server.json version (mcp-publisher publish)")
	}
}

func (p project) githubVersion() (string, bool) {
	for _, l := range p.listings {
		if l.Registry == string(connectors.GitHub) && l.Listing.LatestVersion != "" {
			return l.Listing.LatestVersion, true
		}
	}
	return "", false
}

func mcpVersionRule(rl RegistryListing, pkg mcpPackage, l RegistryListing, add adder) {
	latest := l.Listing.LatestVersion
	if pkg.Version == "" || latest == "" || version.Same(pkg.Version, latest) {
		return
	}
	add(rl, "mcp/package-version-drift", SeverityWarning, "packages",
		fmt.Sprintf("the entry points to %s %s but the latest is %s", pkg.Identifier, pkg.Version, latest), latest, pkg.Version,
		"publish a new server.json version for "+latest)
}

func mcpOwnershipRule(rl RegistryListing, kind string, pkg mcpPackage, got, want, fix string, add adder) {
	switch {
	case got == "":
		add(rl, "mcp/ownership-missing", SeverityWarning, "packages",
			fmt.Sprintf("the %s package %s does not name this server: the registry cannot verify it owns the entry", kind, pkg.Identifier), want, "", fix)
	case got != want:
		add(rl, "mcp/ownership-mismatch", SeverityError, "packages",
			fmt.Sprintf("the %s package %s names another server", kind, pkg.Identifier), want, got, fix)
	}
}

// ---------------------------------------------------------------------
// Install kit

// mcpLaunch is how a client starts the server from a package.
type mcpLaunch struct {
	Command string
	Args    []string
	// Env are the environment variables the server reads (names only).
	Env    []string
	Source string // "npm @acme/x", for the headings
}

func (g generator) mcpLaunch() (mcpLaunch, bool) {
	var extra []string
	var env []string
	if m := g.mcp; m != nil {
		extra = m.Args
		for _, e := range m.Environment {
			env = append(env, e.Name)
		}
	}
	// Preference: the package managers developers already have, then the image.
	for _, l := range g.listings {
		if l.Registry == string(connectors.NPM) {
			return mcpLaunch{Command: "npx", Args: append([]string{"-y", l.Identifier}, extra...), Env: env, Source: "npm " + l.Identifier}, true
		}
	}
	for _, l := range g.listings {
		if l.Registry == string(connectors.PyPI) {
			return mcpLaunch{Command: "uvx", Args: append([]string{l.Identifier}, extra...), Env: env, Source: "PyPI " + l.Identifier}, true
		}
	}
	// An image only sees the variables it is handed.
	docker := func(image string) []string {
		args := []string{"run", "-i", "--rm"}
		for _, e := range env {
			args = append(args, "-e", e)
		}
		return append(append(args, image), extra...)
	}
	for _, l := range g.listings {
		switch l.Registry {
		case string(connectors.GHCR):
			return mcpLaunch{Command: "docker", Args: docker("ghcr.io/" + l.Identifier), Env: env, Source: "image ghcr.io/" + l.Identifier}, true
		case string(connectors.DockerHub):
			return mcpLaunch{Command: "docker", Args: docker(l.Identifier), Env: env, Source: "image " + l.Identifier}, true
		}
	}
	return mcpLaunch{}, false
}

// mcpServerName is the registry name, or the one the GitHub namespace
// authentication would give the repository.
func (g generator) mcpServerName() string {
	for _, l := range g.listings {
		if (l.Registry == string(connectors.MCP) || l.Registry == string(connectors.GitHubMCP)) && l.Identifier != "" {
			return l.Identifier
		}
	}
	if owner, name, ok := strings.Cut(g.repo, "/"); ok {
		return "io.github." + strings.ToLower(owner) + "/" + strings.ToLower(name)
	}
	return ""
}

// serverJSONPackage is a package of server.json.
type serverJSONPackage struct {
	RegistryType         string           `json:"registryType"`
	Identifier           string           `json:"identifier"`
	Version              string           `json:"version,omitempty"`
	FileSHA256           string           `json:"fileSha256,omitempty"`
	Transport            serverTransport  `json:"transport"`
	PackageArguments     []serverArgument `json:"packageArguments,omitempty"`
	EnvironmentVariables []serverEnvVar   `json:"environmentVariables,omitempty"`
}

type serverTransport struct {
	Type string `json:"type"`
}

type serverArgument struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type serverEnvVar struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	IsRequired  bool   `json:"isRequired,omitempty"`
	IsSecret    bool   `json:"isSecret,omitempty"`
}

// serverJSONPackages lists the packages of server.json: those the project is
// tracked on, then the ones the manifest declares (NuGet, MCP bundles).
func (g generator) serverJSONPackages() []serverJSONPackage {
	var args []serverArgument
	var env []serverEnvVar
	var declared []manifest.MCPPackage
	if m := g.mcp; m != nil {
		for _, a := range m.Args {
			args = append(args, serverArgument{Type: "positional", Value: a})
		}
		for _, e := range m.Environment {
			env = append(env, serverEnvVar{Name: e.Name, Description: e.Description, IsRequired: e.Required, IsSecret: e.Secret})
		}
		declared = m.Packages
	}
	stdio := serverTransport{Type: "stdio"}
	mk := func(t, id, v string) serverJSONPackage {
		return serverJSONPackage{RegistryType: t, Identifier: id, Version: v, Transport: stdio, PackageArguments: args, EnvironmentVariables: env}
	}
	var out []serverJSONPackage
	for _, l := range g.listings {
		switch l.Registry {
		case string(connectors.NPM):
			out = append(out, mk("npm", l.Identifier, versionPlaceholder))
		case string(connectors.PyPI):
			out = append(out, mk("pypi", l.Identifier, versionPlaceholder))
		case string(connectors.GHCR):
			out = append(out, mk(ociType, "ghcr.io/"+l.Identifier+":<version>", ""))
		case string(connectors.DockerHub):
			out = append(out, mk(ociType, "docker.io/"+l.Identifier+":<version>", ""))
		}
	}
	for _, p := range declared {
		pk := mk(p.Type, p.Identifier, firstNonEmpty(p.Version, versionPlaceholder))
		if p.Type == "mcpb" {
			pk.FileSHA256 = p.FileSHA256
			if p.Version == "" {
				pk.Version = ""
			}
		}
		out = append(out, pk)
	}
	return out
}

// Install links go through https redirects: GitHub removes links with other
// schemes (cursor:, vscode:) from a README.
const (
	cursorInstall = "https://cursor.com/en/install-mcp"
	vscodeInstall = "https://insiders.vscode.dev/redirect/mcp/install"
)

// mcpSnippets renders server.json (the entry to publish, with the
// packages the project is tracked on) and the install section for a
// README: a command or link for every common client.
func (g generator) mcpSnippets() []Snippet {
	name := g.mcpServerName()
	if name == "" {
		return nil
	}
	var out []Snippet
	short := name[strings.Index(name, "/")+1:]

	type repo struct {
		URL    string `json:"url"`
		Source string `json:"source"`
	}
	entry := struct {
		Schema      string              `json:"$schema"`
		Name        string              `json:"name"`
		Description string              `json:"description,omitempty"`
		Repository  *repo               `json:"repository,omitempty"`
		Version     string              `json:"version"`
		WebsiteURL  string              `json:"websiteUrl,omitempty"`
		Packages    []serverJSONPackage `json:"packages,omitempty"`
	}{Schema: "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json", Name: name,
		Description: g.ref.Description, Version: versionPlaceholder, WebsiteURL: g.ref.Homepage, Packages: g.serverJSONPackages()}
	if u := g.repoURL(); u != "" {
		entry.Repository = &repo{URL: u, Source: "github"}
	}
	out = append(out, Snippet{Registry: string(connectors.MCP), File: "server.json", Language: languageJSON, Content: indentJSON(entry),
		Note: "publish with mcp-publisher; each package must carry the marker that names the server (mcpName in package.json, `mcp-name: " + name +
			"` in the PyPI README, the io.modelcontextprotocol.server.name image label), see the lint rules mcp/ownership-*. " +
			"The GitHub MCP Registry follows the official one; declare arguments, environment variables and NuGet or .mcpb packages in the `mcp` section of .liftoss.yaml"})

	launch, ok := g.mcpLaunch()
	if !ok {
		return out
	}
	cmdline := strings.Join(append([]string{launch.Command}, launch.Args...), " ")
	cfg := map[string]any{"command": launch.Command, "args": launch.Args}
	flags := ""
	if len(launch.Env) > 0 {
		vars := map[string]string{}
		for _, e := range launch.Env {
			vars[e] = "<your " + e + ">"
			flags += " -e " + e + "=<your " + e + ">"
		}
		cfg["env"] = vars
	}
	cfgJSON := compactJSON(cfg)
	vscodeCfg := map[string]any{"name": short, "command": launch.Command, "args": launch.Args}
	if env, ok := cfg["env"]; ok {
		vscodeCfg["env"] = env
	}
	vscode := compactJSON(vscodeCfg)
	cursorURL := cursorInstall + "?name=" + url.QueryEscape(short) + "&config=" + url.QueryEscape(base64.StdEncoding.EncodeToString([]byte(cfgJSON)))
	vscodeURL := vscodeInstall + "?name=" + url.QueryEscape(short) + "&config=" + url.QueryEscape(cfgJSON)
	vscodeInsidersURL := vscodeURL + "&quality=insiders"

	var b strings.Builder
	fmt.Fprintf(&b, "## Install\n\nThe server runs from %s.\n\n", launch.Source)
	if len(launch.Env) > 0 {
		fmt.Fprintf(&b, "It reads %s from the environment.\n\n", strings.Join(launch.Env, ", "))
	}
	fmt.Fprintf(&b, "[![Install in VS Code](https://img.shields.io/badge/VS_Code-Install_Server-0098FF?style=flat-square&logo=visualstudiocode&logoColor=white)](%s) ", vscodeURL)
	fmt.Fprintf(&b, "[![Install in VS Code Insiders](https://img.shields.io/badge/VS_Code_Insiders-Install_Server-24bfa5?style=flat-square&logo=visualstudiocode&logoColor=white)](%s) ", vscodeInsidersURL)
	fmt.Fprintf(&b, "[![Install in Cursor](https://img.shields.io/badge/Cursor-Install_Server-000000?style=flat-square&logo=cursor&logoColor=white)](%s)\n\n", cursorURL)
	fmt.Fprintf(&b, "**Claude Code**\n\n```sh\nclaude mcp add%s %s -- %s\n```\n\n", flags, short, cmdline)
	fmt.Fprintf(&b, "**Codex**\n\n```sh\ncodex mcp add%s %s -- %s\n```\n\n", strings.ReplaceAll(flags, " -e ", " --env "), short, cmdline)
	fmt.Fprintf(&b, "**Gemini CLI**\n\n```sh\ngemini mcp add%s %s %s\n```\n\n", flags, short, cmdline)
	fmt.Fprintf(&b, "**VS Code** (command line)\n\n```sh\ncode --add-mcp '%s'\n```\n\n", vscode)
	b.WriteString("**Any other client** (`.mcp.json`, `.cursor/mcp.json`, `claude_desktop_config.json`)\n\n```json\n")
	b.WriteString(indentJSON(map[string]any{"mcpServers": map[string]any{short: cfg}}))
	b.WriteString("```\n")
	out = append(out, Snippet{Registry: string(connectors.MCP), File: "README.md (install section)", Language: "markdown", Content: b.String(),
		Note: "the install links go through cursor.com and insiders.vscode.dev because GitHub removes links with other schemes from a README; " +
			"check each client's current syntax before publishing: these commands change between releases"})
	return out
}

// compactJSON renders v on one line, keeping "<" and ">" as they are.
func compactJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSpace(b.String())
}

// indentJSON renders v as indented JSON, keeping "<" and ">" as they are
// (placeholders such as <version>).
func indentJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return b.String()
}
