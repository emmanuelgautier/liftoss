// SPDX-License-Identifier: AGPL-3.0-only

package discover

import (
	"bufio"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	"go.yaml.in/yaml/v3"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
)

// npmPackage reads package.json.
func npmPackage(b []byte) (name string, private bool, workspaces bool) {
	var p struct {
		Name       string          `json:"name"`
		Private    bool            `json:"private"`
		Workspaces json.RawMessage `json:"workspaces"`
	}
	if json.Unmarshal(b, &p) != nil {
		return "", false, false
	}
	return p.Name, p.Private, len(p.Workspaces) > 0 && string(p.Workspaces) != "null"
}

// cargoName reads [package].name from Cargo.toml, unless the crate is not
// published (publish = false) or the file is only a workspace root.
func cargoName(b []byte) string {
	var c struct {
		Package struct {
			Name    string `toml:"name"`
			Publish any    `toml:"publish"`
		} `toml:"package"`
	}
	if _, err := toml.Decode(string(b), &c); err != nil {
		return ""
	}
	if p, ok := c.Package.Publish.(bool); ok && !p {
		return ""
	}
	if l, ok := c.Package.Publish.([]any); ok && len(l) == 0 {
		return ""
	}
	return c.Package.Name
}

// snapName reads the top-level name of snapcraft.yaml.
func snapName(b []byte) string {
	var s struct {
		Name string `yaml:"name"`
	}
	if yaml.Unmarshal(b, &s) != nil {
		return ""
	}
	return s.Name
}

// pyprojectName reads [project].name, or [tool.poetry].name.
func pyprojectName(b []byte) string {
	var p struct {
		Project struct {
			Name string `toml:"name"`
		} `toml:"project"`
		Tool struct {
			Poetry struct {
				Name string `toml:"name"`
			} `toml:"poetry"`
		} `toml:"tool"`
	}
	if _, err := toml.Decode(string(b), &p); err != nil {
		return ""
	}
	if p.Project.Name != "" {
		return p.Project.Name
	}
	return p.Tool.Poetry.Name
}

// setupCfgName reads name from the [metadata] section of setup.cfg.
func setupCfgName(b []byte) string {
	section := ""
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.Trim(line, "[]"))
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && section == "metadata" && strings.TrimSpace(k) == "name" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

var setupPyNameRe = regexp.MustCompile(`(?m)\bname\s*=\s*["']([A-Za-z0-9][A-Za-z0-9._-]*)["']`)

// setupPyName finds a literal name="..." in setup.py (best effort).
func setupPyName(b []byte) string {
	if m := setupPyNameRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

var goModuleRe = regexp.MustCompile(`(?m)^\s*module\s+"?([^\s"]+)"?`)

// goModule reads the module path from go.mod.
func goModule(b []byte) string {
	if m := goModuleRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

// goreleaser is the subset of .goreleaser.yaml discovery reads.
type goreleaser struct {
	ProjectName string `yaml:"project_name"`
	Dockers     []struct {
		ImageTemplates []string `yaml:"image_templates"`
	} `yaml:"dockers"`
	DockersV2 []struct {
		Images []string `yaml:"images"`
	} `yaml:"dockers_v2"`
	DockerManifests []struct {
		NameTemplate string `yaml:"name_template"`
	} `yaml:"docker_manifests"`
	Kos []struct {
		Repositories []string `yaml:"repositories"`
		Repository   string   `yaml:"repository"`
	} `yaml:"kos"`
	Brews          []named `yaml:"brews"`
	HomebrewCasks  []named `yaml:"homebrew_casks"`
	Scoops         []named `yaml:"scoops"`
	Snapcrafts     []named `yaml:"snapcrafts"`
	Chocolateys    []named `yaml:"chocolateys"`
	Winget         []named `yaml:"winget"`
	Aurs           []named `yaml:"aurs"`
	Nfpms          []named `yaml:"nfpms"`
	NpmsPublishers []named `yaml:"npms"`
}

type named struct {
	Name        string `yaml:"name"`
	PackageName string `yaml:"package_name"`
	// winget
	Publisher         string `yaml:"publisher"`
	PackageIdentifier string `yaml:"package_identifier"`
	Repository        struct {
		Owner string `yaml:"owner"`
		Name  string `yaml:"name"`
	} `yaml:"repository"`
}

func parseGoreleaser(b []byte) (goreleaser, error) {
	var g goreleaser
	err := yaml.Unmarshal(b, &g)
	return g, err
}

// images lists the image references GoReleaser pushes.
func (g goreleaser) images() []string {
	var out []string
	for _, d := range g.Dockers {
		out = append(out, d.ImageTemplates...)
	}
	for _, d := range g.DockersV2 {
		out = append(out, d.Images...)
	}
	for _, m := range g.DockerManifests {
		out = append(out, m.NameTemplate)
	}
	for _, k := range g.Kos {
		out = append(out, k.Repositories...)
		if k.Repository != "" {
			out = append(out, k.Repository)
		}
	}
	return out
}

var (
	workflowKeyRe = regexp.MustCompile(`^(\s*)(?:-\s+)?(images|tags)\s*:\s*(.*)$`)
	dockerPushRe  = regexp.MustCompile(`docker\s+(?:image\s+)?push\s+(\S+)`)
	dockerHubHint = regexp.MustCompile(`(?i)DOCKERHUB|DOCKER_HUB|dockerhub-username|DOCKER_USERNAME|registry:\s*(docker\.io|index\.docker\.io)\b`)
	loginActionRe = regexp.MustCompile(`uses:\s*docker/login-action@`)
)

// workflowImages finds image references a GitHub Actions workflow pushes:
// values of `images:` (docker/metadata-action) and `tags:`
// (docker/build-push-action) and `docker push` commands. Images a workflow
// only runs (`docker run`) are not publications and are ignored.
// dockerHub reports a Docker Hub login (secrets or a login action without
// another registry).
func workflowImages(text string) (refs []string, dockerHub bool) {
	lines := strings.Split(text, "\n")
	blockIndent := -1
	for i, line := range lines {
		if dockerHubHint.MatchString(line) {
			dockerHub = true
		}
		if loginActionRe.MatchString(line) && !loginHasOtherRegistry(lines[i+1:]) {
			dockerHub = true
		}
		if m := dockerPushRe.FindStringSubmatch(line); m != nil {
			refs = append(refs, m[1])
		}
		if m := workflowKeyRe.FindStringSubmatch(line); m != nil {
			v := strings.TrimSpace(m[3])
			if v == "" || v == "|" || v == ">" || v == "|-" || v == ">-" {
				blockIndent = len(m[1])
				continue
			}
			blockIndent = -1
			refs = append(refs, splitRefs(v)...)
			continue
		}
		if blockIndent >= 0 {
			trimmed := strings.TrimSpace(line)
			indent := len(line) - len(strings.TrimLeft(line, " \t"))
			if trimmed == "" {
				continue
			}
			if indent <= blockIndent {
				blockIndent = -1
				continue
			}
			refs = append(refs, splitRefs(strings.TrimPrefix(trimmed, "- "))...)
		}
	}
	return refs, dockerHub
}

// loginHasOtherRegistry reports whether the login action's `with:` block
// names a registry other than Docker Hub.
func loginHasOtherRegistry(next []string) bool {
	for i, l := range next {
		if i > 6 || strings.Contains(l, "uses:") {
			return false
		}
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "registry:") {
			v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "registry:")), `"'`)
			return v != "" && v != "docker.io" && v != "index.docker.io"
		}
	}
	return false
}

// splitRefs splits a list of references on commas and blanks, keeping
// template expressions such as ${{ github.repository }} in one piece.
func splitRefs(v string) []string {
	v = strings.Trim(v, `"'`)
	var out []string
	var cur strings.Builder
	depth := 0
	for i := 0; i < len(v); i++ {
		switch {
		case strings.HasPrefix(v[i:], "{{"):
			depth++
			cur.WriteString("{{")
			i++
			continue
		case strings.HasPrefix(v[i:], "}}") && depth > 0:
			depth--
			cur.WriteString("}}")
			i++
			continue
		case depth == 0 && (v[i] == ',' || v[i] == ' ' || v[i] == '\t'):
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(v[i])
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// imageRef is a resolved image reference.
type imageRef struct {
	Host string // "" for Docker Hub
	Path string // namespace/name[/more]
}

var (
	templateRe = regexp.MustCompile(`\{\{[^}]*\}\}|\$\{\{[^}]*\}\}|\$\{?[A-Za-z_][A-Za-z0-9_]*\}?`)
	refRe      = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)+$`)
)

// resolveRef substitutes the templates discovery can resolve (project and
// repository names) and parses an image reference. Anything still
// templated, or not a namespace/name reference, is rejected.
func resolveRef(raw, owner, repo, project string) (imageRef, bool) {
	s := strings.Trim(strings.TrimSpace(raw), `"'`)
	if strings.Contains(s, "=") || s == "" {
		return imageRef{}, false // metadata-action rules such as type=semver
	}
	for _, r := range []struct{ from, to string }{
		{"${{ github.repository }}", owner + "/" + repo},
		{"${{github.repository}}", owner + "/" + repo},
		{"${{ github.repository_owner }}", owner},
		{"${{github.repository_owner}}", owner},
		{"${{ github.event.repository.name }}", repo},
		{"{{ .ProjectName }}", project},
		{"{{.ProjectName}}", project},
		{"$GITHUB_REPOSITORY", owner + "/" + repo},
		{"${GITHUB_REPOSITORY}", owner + "/" + repo},
	} {
		s = strings.ReplaceAll(s, r.from, r.to)
	}
	if at := strings.IndexByte(s, '@'); at >= 0 {
		s = s[:at]
	}
	// Drop a tag: a ":" after the last "/".
	if c := strings.LastIndexByte(s, ':'); c > strings.LastIndexByte(s, '/') {
		s = s[:c]
	}
	if templateRe.MatchString(s) {
		return imageRef{}, false
	}
	s = strings.ToLower(s)
	host := ""
	if first, rest, ok := strings.Cut(s, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		host, s = first, rest
	}
	switch host {
	case "docker.io", "index.docker.io", "registry-1.docker.io":
		host = ""
	}
	if !refRe.MatchString(s) {
		return imageRef{}, false
	}
	if host == "" && strings.Count(s, "/") != 1 {
		return imageRef{}, false
	}
	return imageRef{Host: host, Path: s}, true
}

// mcpServerName reads the name of an MCP Registry server.json
// ("io.github.owner/name"). Other files called server.json are ignored.
func mcpServerName(b []byte) string {
	var v struct {
		Schema string `json:"$schema"`
		Name   string `json:"name"`
	}
	if json.Unmarshal(b, &v) != nil || !strings.Contains(v.Name, "/") {
		return ""
	}
	if _, err := connectors.NormalizeIdentifier(connectors.MCP, v.Name); err != nil {
		return ""
	}
	return v.Name
}
