// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/oci"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
)

// The listing kit turns the reference listing into what a maintainer
// pastes: snippets for the files that feed each registry (package.json,
// pyproject.toml, Dockerfile labels…) and a checklist of the fields no file
// or API can set, with the page where they are edited. liftoss never
// writes anything: it renders text.

// Snippet is a ready-to-paste fragment of a file the maintainer controls.
type Snippet struct {
	Registry string `json:"registry"`
	File     string `json:"file"`
	Language string `json:"language"`
	Content  string `json:"content"`
	Note     string `json:"note,omitempty"`
}

// Checklist statuses.
const (
	StatusDone    = "done"
	StatusTodo    = "todo"
	StatusUnknown = "unknown"
)

// ChecklistItem is a field set by hand on a registry's web page.
type ChecklistItem struct {
	Registry    string `json:"registry"`
	Identifier  string `json:"identifier"`
	Field       string `json:"field"`
	Label       string `json:"label"`
	Value       string `json:"value,omitempty"`
	SettingsURL string `json:"settings_url"`
	// Status is done (the listing matches), todo or unknown (not collected
	// or nothing to compare with).
	Status string `json:"status"`
}

// Kit is the listing kit of a project.
type Kit struct {
	ReferenceSource string          `json:"reference_source"`
	Snippets        []Snippet       `json:"snippets"`
	Checklist       []ChecklistItem `json:"checklist"`
}

// Generators lists the registries with a snippet generator.
func Generators() []string {
	out := []string{}
	for _, r := range []connectors.Registry{connectors.NPM, connectors.PyPI, connectors.Crates, connectors.DockerHub, connectors.GHCR,
		connectors.Go, connectors.Homebrew, connectors.Snapcraft, connectors.Chocolatey, connectors.Winget, connectors.Scoop, connectors.MCP} {
		out = append(out, string(r))
	}
	return out
}

// BuildKit renders snippets for the registries of in.Listings (or those
// named in registries, when given) and the checklist of hand-set fields
// with their status.
func BuildKit(in Input, registries ...string) Kit {
	ref := ReferenceFor(in)
	k := Kit{ReferenceSource: ref.Source, Snippets: []Snippet{}, Checklist: []ChecklistItem{}}
	g := generator{ref: ref, repo: in.Repo, listings: in.Listings, mcp: in.MCP}
	if m := in.Manifest; m != nil {
		g.pitch, g.docs = m.Pitch, m.Documentation
	}
	for _, l := range in.Listings {
		if l.Registry == string(connectors.GitHub) {
			g.funding = stringList(l.Listing.Extra["funding_links"])
		}
	}
	want := registries
	if len(want) == 0 {
		seen := map[string]bool{}
		for _, l := range in.Listings {
			if !seen[l.Registry] {
				seen[l.Registry] = true
				want = append(want, l.Registry)
			}
		}
	}
	for _, r := range want {
		if r == string(connectors.MCP) {
			k.Snippets = append(k.Snippets, g.mcpSnippets()...)
			continue
		}
		if s, ok := g.snippet(r, identifierOf(in, r)); ok {
			k.Snippets = append(k.Snippets, s)
		}
	}
	listings := in.Listings
	if len(registries) > 0 {
		listings = nil
		for _, r := range registries {
			listings = append(listings, RegistryListing{Registry: r, Identifier: identifierOf(in, r)})
		}
	}
	for _, l := range listings {
		k.Checklist = append(k.Checklist, checklist(l, ref, in.Repo)...)
	}
	return k
}

func identifierOf(in Input, registry string) string {
	for _, l := range in.Listings {
		if l.Registry == registry {
			return l.Identifier
		}
	}
	if registry == string(connectors.GitHub) {
		return in.Repo
	}
	return ""
}

type generator struct {
	ref     Reference
	repo    string
	pitch   string
	docs    string
	funding []string
	// listings are the project's registries, for the MCP kit.
	listings []RegistryListing
	// mcp is the manifest's mcp section.
	mcp *manifest.MCP
}

func (g generator) repoURL() string {
	if g.repo == "" {
		return ""
	}
	return "https://github.com/" + g.repo
}

// iconURL: the manifest's icon is a path in the repository; registries
// want a URL.
func (g generator) iconURL() string {
	if g.ref.Icon == "" || g.repo == "" {
		return ""
	}
	if strings.HasPrefix(g.ref.Icon, "https://") {
		return g.ref.Icon
	}
	return "https://raw.githubusercontent.com/" + g.repo + "/HEAD/" + strings.TrimPrefix(path.Clean("/"+g.ref.Icon), "/")
}

func (g generator) snippet(registry, id string) (Snippet, bool) {
	ref := g.ref
	s := Snippet{Registry: registry}
	switch registry {
	case string(connectors.NPM):
		obj := orderedJSON{}
		obj.add("description", ref.Description)
		obj.add("keywords", ref.Tags)
		obj.add("homepage", ref.Homepage)
		obj.add("license", ref.License)
		if u := g.repoURL(); u != "" {
			obj.add("repository", map[string]string{"type": "git", "url": "git+" + u + ".git"})
			obj.add("bugs", map[string]string{"url": u + "/issues"})
		}
		if len(g.funding) > 0 {
			obj.add("funding", g.funding[0])
		}
		s.File, s.Language, s.Content = "package.json", languageJSON, obj.String()
	case string(connectors.PyPI):
		var b strings.Builder
		b.WriteString("[project]\n")
		tomlKV(&b, "description", ref.Description)
		b.WriteString("readme = \"README.md\"\n")
		tomlKV(&b, "license", ref.License)
		tomlList(&b, "keywords", ref.Tags)
		b.WriteString("\n[project.urls]\n")
		tomlKV(&b, "Homepage", ref.Homepage)
		tomlKV(&b, "Documentation", g.docs)
		if u := g.repoURL(); u != "" {
			tomlKV(&b, "Source", u)
			tomlKV(&b, "Issues", u+"/issues")
		}
		s.File, s.Language, s.Content = "pyproject.toml", "toml", b.String()
		s.Note = "add Trove classifiers for the supported Python versions"
	case string(connectors.Crates):
		var b strings.Builder
		b.WriteString("[package]\n")
		tomlKV(&b, "description", ref.Description)
		tomlKV(&b, "license", ref.License)
		tomlKV(&b, "homepage", ref.Homepage)
		tomlKV(&b, "documentation", g.docs)
		tomlKV(&b, "repository", g.repoURL())
		b.WriteString("readme = \"README.md\"\n")
		tags := ref.Tags
		if len(tags) > 5 {
			tags = tags[:5]
			s.Note = "crates.io allows 5 keywords: the first 5 tags are used"
		}
		tomlList(&b, "keywords", tags)
		s.File, s.Language, s.Content = "Cargo.toml", "toml", b.String()
	case string(connectors.DockerHub), string(connectors.GHCR):
		labels := [][2]string{
			{oci.LabelTitle, path.Base(firstNonEmpty(id, g.repo))},
			{oci.LabelDescription, ref.Description},
			{oci.LabelSource, g.repoURL()},
			{oci.LabelLicenses, ref.License},
			{oci.LabelURL, ref.Homepage},
			{"org.opencontainers.image.documentation", g.docs},
		}
		var lines []string
		for _, l := range labels {
			if l[1] != "" {
				lines = append(lines, fmt.Sprintf("      %s=%s", l[0], strconvQuote(l[1])))
			}
		}
		if len(lines) == 0 {
			return s, false
		}
		s.File, s.Language = "Dockerfile", "dockerfile"
		s.Content = "LABEL " + strings.TrimLeft(strings.Join(lines, " \\\n"), " ") + "\n"
		if registry == string(connectors.DockerHub) {
			s.Note = "Docker Hub's short description and overview are set on its website (see the checklist)"
		}
	case string(connectors.Go):
		if ref.Description == "" {
			return s, false
		}
		name := path.Base(firstNonEmpty(id, g.repo))
		s.File, s.Language = "doc.go", "go"
		s.Content = fmt.Sprintf("// Package %s: %s\npackage %s\n", name, strings.TrimSuffix(ref.Description, "."), goIdent(name))
		s.Note = "pkg.go.dev shows the first sentence of the root package's doc comment; for a command, start with \"// Command " + name + "\" in main.go"
	case string(connectors.Homebrew):
		var b strings.Builder
		desc := strings.TrimSuffix(ref.Description, ".")
		rubyKV(&b, "desc", desc)
		rubyKV(&b, "homepage", firstNonEmpty(ref.Homepage, g.repoURL()))
		rubyKV(&b, "license", ref.License)
		s.File, s.Language, s.Content = "Formula/<name>.rb", "ruby", b.String()
		s.Note = "brew audit: desc at most 80 characters, no leading article, no trailing period"
		if n := len([]rune(desc)); n > 80 {
			s.Note = fmt.Sprintf("the one-liner is %d characters: brew audit allows 80 for desc", n)
		}
	case string(connectors.Snapcraft):
		var b strings.Builder
		yamlKV(&b, "summary", ref.Description)
		if g.pitch != "" {
			b.WriteString("description: |\n")
			for _, line := range strings.Split(strings.TrimRight(g.pitch, "\n"), "\n") {
				b.WriteString("  " + line + "\n")
			}
		}
		yamlKV(&b, "license", ref.License)
		yamlKV(&b, "website", ref.Homepage)
		yamlKV(&b, "source-code", g.repoURL())
		if g.repoURL() != "" {
			yamlKV(&b, "issues", g.repoURL()+"/issues")
		}
		if ref.Icon != "" && !strings.HasPrefix(ref.Icon, "https://") {
			yamlKV(&b, "icon", ref.Icon)
		}
		s.File, s.Language, s.Content = "snap/snapcraft.yaml", "yaml", b.String()
		if n := len([]rune(ref.Description)); n > descriptionLimits[string(connectors.Snapcraft)] {
			s.Note = fmt.Sprintf("the one-liner is %d characters: the snap summary allows 79", n)
		}
	case string(connectors.Chocolatey):
		var b strings.Builder
		xmlEl(&b, "summary", ref.Description)
		xmlEl(&b, "description", firstNonEmpty(g.pitch, ref.Description))
		xmlEl(&b, "tags", strings.Join(ref.Tags, " "))
		xmlEl(&b, "projectUrl", firstNonEmpty(ref.Homepage, g.repoURL()))
		xmlEl(&b, "projectSourceUrl", g.repoURL())
		if g.repoURL() != "" {
			xmlEl(&b, "bugTrackerUrl", g.repoURL()+"/issues")
		}
		xmlEl(&b, "docsUrl", g.docs)
		xmlEl(&b, "iconUrl", g.iconURL())
		s.File, s.Language, s.Content = "<name>.nuspec (inside <metadata>)", "xml", b.String()
	case string(connectors.Winget):
		var b strings.Builder
		yamlKV(&b, "License", ref.License)
		yamlKV(&b, "ShortDescription", ref.Description)
		if g.pitch != "" {
			b.WriteString("Description: |-\n")
			for _, line := range strings.Split(strings.TrimRight(g.pitch, "\n"), "\n") {
				b.WriteString("  " + line + "\n")
			}
		}
		yamlKV(&b, "PackageUrl", firstNonEmpty(ref.Homepage, g.repoURL()))
		if len(ref.Tags) > 0 {
			b.WriteString("Tags:\n")
			for _, t := range ref.Tags {
				b.WriteString("- " + t + "\n")
			}
		}
		s.File, s.Language, s.Content = "<Publisher>.<Package>.locale.en-US.yaml", "yaml", b.String()
	case string(connectors.Scoop):
		obj := orderedJSON{}
		obj.add("description", ref.Description)
		obj.add("homepage", firstNonEmpty(ref.Homepage, g.repoURL()))
		obj.add("license", ref.License)
		s.File, s.Language, s.Content = "bucket/<name>.json", languageJSON, obj.String()
	default:
		return s, false
	}
	return s, strings.TrimSpace(s.Content) != "" && s.Content != "{}\n"
}

// checklist lists the fields of l set on a web page, never through a file
// or an API liftoss could tell the maintainer to use.
func checklist(l RegistryListing, ref Reference, repo string) []ChecklistItem {
	x := l.Listing.Extra
	collected := l.Listing.Name != "" || l.Listing.Description != "" || len(x) > 0
	item := func(field, label, value, settings string, done, known bool) ChecklistItem {
		st := StatusTodo
		switch {
		case !known || !collected:
			st = StatusUnknown
		case done:
			st = StatusDone
		}
		return ChecklistItem{Registry: l.Registry, Identifier: l.Identifier, Field: field, Label: label, Value: value, SettingsURL: settings, Status: st}
	}
	switch l.Registry {
	case string(connectors.GitHub):
		id := firstNonEmpty(l.Identifier, repo)
		if id == "" {
			return nil
		}
		home := "https://github.com/" + id
		custom, known := boolExtra(x, "custom_social_preview")
		return []ChecklistItem{
			item("description", "Description (About)", ref.Description, home, sameText(l.Listing.Description, ref.Description), ref.Description != ""),
			item("homepage", "Website (About)", ref.Homepage, home, sameURL(l.Listing.Homepage, ref.Homepage), ref.Homepage != ""),
			item("topics", "Topics (About)", strings.Join(ref.Tags, ", "), home,
				len(l.Listing.Keywords) > 0 && len(missingTags(ref.Tags, l.Listing.Keywords)) == 0, len(ref.Tags) > 0 || collected),
			item("social_preview", "Social preview image (1280×640)", ref.Icon, home+"/settings", custom, known),
		}
	case string(connectors.DockerHub):
		if l.Identifier == "" {
			return nil
		}
		settings := "https://hub.docker.com/repository/docker/" + l.Identifier + "/general"
		n, known := number(x["full_description_length"])
		desc := strings.TrimSpace(l.Listing.Description)
		return []ChecklistItem{
			item("description", "Short description (100 characters)", ref.Description, settings,
				desc != "" && (ref.Description == "" || sameText(desc, ref.Description)), true),
			item("full_description", "Overview (paste the README)", "", settings, n > 0, known),
		}
	case string(connectors.MCP):
		if l.Identifier == "" {
			return nil
		}
		// Directories that take submissions by hand: liftoss cannot see
		// whether the server is there, so the status stays unknown.
		manual := func(field, label, value, page string) ChecklistItem {
			return item(field, label, value, page, false, false)
		}
		return []ChecklistItem{
			manual("cursor_directory", "List the server on the Cursor directory", l.Identifier, "https://cursor.directory"),
			manual("cline_marketplace", "Submit it to the Cline MCP marketplace (an issue on the marketplace repository)", l.Identifier,
				"https://github.com/cline/mcp-marketplace/issues/new?template=mcp-server-submission.yml"),
			manual("gemini_extension", "Gemini CLI extension: add a gemini-extension.json and the GitHub topic gemini-cli-extension", "gemini-cli-extension",
				"https://geminicli.com/extensions/"),
			manual("mcpb", "Claude Desktop bundle: build a .mcpb file with the mcpb tool and declare it in the mcp section of .liftoss.yaml", "",
				"https://github.com/modelcontextprotocol/mcpb"),
		}
	case string(connectors.Snapcraft):
		if l.Identifier == "" {
			return nil
		}
		settings := "https://snapcraft.io/" + l.Identifier + "/listing"
		icon, iconKnown := boolExtra(x, "icon")
		shots, shotsKnown := number(x["screenshots"])
		cats, catsKnown := listLen(x["categories"])
		return []ChecklistItem{
			item("icon", "Icon", ref.Icon, settings, icon, iconKnown),
			item("screenshots", "Screenshots", "", settings, shots > 0, shotsKnown),
			item("categories", "Categories (up to 2)", "", settings, cats > 0, catsKnown),
		}
	}
	return nil
}

// orderedJSON renders a JSON object with keys in insertion order, empty
// values left out.
type orderedJSON struct {
	keys []string
	vals []any
}

func (o *orderedJSON) add(k string, v any) {
	switch t := v.(type) {
	case string:
		if t == "" {
			return
		}
	case []string:
		if len(t) == 0 {
			return
		}
	}
	o.keys, o.vals = append(o.keys, k), append(o.vals, v)
}

func (o orderedJSON) String() string {
	var b strings.Builder
	b.WriteString("{\n")
	for i, k := range o.keys {
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(o.vals[i])
		if m, ok := o.vals[i].(map[string]string); ok {
			// stable key order for nested objects
			keys := make([]string, 0, len(m))
			for mk := range m {
				keys = append(keys, mk)
			}
			sort.Strings(keys) // "type" before "url"
			parts := make([]string, 0, len(keys))
			for _, mk := range keys {
				a, _ := json.Marshal(mk)
				c, _ := json.Marshal(m[mk])
				parts = append(parts, string(a)+": "+string(c))
			}
			vb = []byte("{ " + strings.Join(parts, ", ") + " }")
		} else if l, ok := o.vals[i].([]string); ok {
			parts := make([]string, len(l))
			for j, e := range l {
				eb, _ := json.Marshal(e)
				parts[j] = string(eb)
			}
			vb = []byte("[" + strings.Join(parts, ", ") + "]")
		}
		b.WriteString("  " + string(kb) + ": " + string(vb))
		if i < len(o.keys)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// strconvQuote quotes for TOML, Ruby, YAML and Dockerfiles alike (a JSON
// string is valid in all four for the characters listings use).
func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func tomlKV(b *strings.Builder, k, v string) {
	if v != "" {
		fmt.Fprintf(b, "%s = %s\n", k, strconvQuote(v))
	}
}

func tomlList(b *strings.Builder, k string, l []string) {
	if len(l) == 0 {
		return
	}
	q := make([]string, len(l))
	for i, e := range l {
		q[i] = strconvQuote(e)
	}
	fmt.Fprintf(b, "%s = [%s]\n", k, strings.Join(q, ", "))
}

func rubyKV(b *strings.Builder, k, v string) {
	if v != "" {
		fmt.Fprintf(b, "  %s %s\n", k, strconvQuote(v))
	}
}

func yamlKV(b *strings.Builder, k, v string) {
	if v != "" {
		fmt.Fprintf(b, "%s: %s\n", k, strconvQuote(v))
	}
}

func xmlEl(b *strings.Builder, el, v string) {
	if v != "" {
		fmt.Fprintf(b, "<%s>%s</%s>\n", el, xmlEscape(v), el)
	}
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// goIdent turns a module's last path element into a package name.
func goIdent(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "main"
	}
	return b.String()
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
