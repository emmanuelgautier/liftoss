// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/connectors/oci"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
)

// SeverityInfo is advice, never a failure.
const SeverityInfo Severity = "info"

// RegistryListing is one distribution's latest normalized listing.
type RegistryListing struct {
	Registry   string
	Identifier string
	Listing    connectors.Listing
}

// Input is everything the listing rules read. Rules never fetch anything:
// they run on stored (or just fetched) listings and are deterministic.
type Input struct {
	// Repo is owner/name of the project's GitHub repository.
	Repo string
	// Manifest is the listing section of .liftoss.yaml, nil when absent.
	Manifest *manifest.Listing
	// MCP is the manifest's mcp section (arguments, environment variables
	// and packages of the server), nil when absent.
	MCP *manifest.MCP
	// Reach is the manifest's reach section (project types and skipped
	// checklist items), nil when absent.
	Reach    *manifest.Reach
	Listings []RegistryListing
}

// ListingFinding is a listing problem on one distribution.
type ListingFinding struct {
	Finding
	Registry   string `json:"registry"`
	Identifier string `json:"identifier"`
	Field      string `json:"field"`
	Expected   string `json:"expected,omitempty"`
	Actual     string `json:"actual,omitempty"`
	Fix        string `json:"fix,omitempty"`
}

// Fingerprint identifies "the same problem" across runs.
func (f ListingFinding) Fingerprint() string {
	return "lint:" + f.Rule + ":" + f.Registry + ":" + f.Identifier
}

// Reference is what listings are compared with: the manifest's listing
// section, or the GitHub repository when there is none.
type Reference struct {
	Source      string // ".liftoss.yaml" or "GitHub"
	Description string
	Tags        []string
	Homepage    string
	License     string
	// Icon is the manifest's icon path (empty without a manifest).
	Icon string
}

// limits on the short description, per registry (characters).
var descriptionLimits = map[string]int{
	string(connectors.DockerHub): 100, // Docker Hub rejects longer ones
	string(connectors.Snapcraft): 79,  // snapcraft.yaml summary
	string(connectors.Homebrew):  80,  // `brew audit` desc length
}

// registries whose listing has a short description liftoss can compare.
var hasDescription = map[string]bool{
	string(connectors.NPM): true, string(connectors.PyPI): true, string(connectors.Crates): true,
	string(connectors.DockerHub): true, string(connectors.Snapcraft): true, string(connectors.Chocolatey): true, string(connectors.NuGet): true,
	string(connectors.Winget): true, string(connectors.Scoop): true, string(connectors.Homebrew): true,
	string(connectors.MCP): true, string(connectors.GitHubMCP): true, string(connectors.Smithery): true,
}

// registries whose package declares its own source repository.
var declaresRepository = map[string]bool{
	string(connectors.NPM): true, string(connectors.PyPI): true, string(connectors.Crates): true, string(connectors.GHCR): true,
	string(connectors.MCP): true, string(connectors.GitHubMCP): true,
}

// registries with keywords that can carry the manifest's tags, and their
// own limit (0: none).
var keywordLimits = map[string]int{string(connectors.NPM): 0, string(connectors.PyPI): 0, string(connectors.Crates): 5}

// KeywordLimit reports whether a registry has keywords that can carry a
// project's tags, and how many it allows (0: no limit).
func KeywordLimit(registry string) (limit int, ok bool) {
	limit, ok = keywordLimits[registry]
	return limit, ok
}

// ReferenceFor picks the reference values.
func ReferenceFor(in Input) Reference {
	if m := in.Manifest; m != nil {
		return Reference{Source: manifest.FileName, Description: m.OneLiner, Tags: m.Tags, Homepage: m.Homepage, License: m.License, Icon: m.Icon}
	}
	for _, l := range in.Listings {
		if l.Registry == string(connectors.GitHub) {
			return Reference{Source: "GitHub", Description: l.Listing.Description, Tags: l.Listing.Keywords,
				Homepage: l.Listing.Homepage, License: l.Listing.License}
		}
	}
	return Reference{Source: "GitHub"}
}

// Listings runs every listing rule.
func Listings(in Input) []ListingFinding {
	ref := ReferenceFor(in)
	p := project{repo: in.Repo, ref: ref, listings: in.Listings}
	for _, l := range in.Listings {
		if l.Registry == string(connectors.GitHub) {
			p.githubTools = len(mcptools.FromAny(l.Listing.Extra["mcp_tools"])) > 0
			if v, ok := l.Listing.Extra["funding_links"]; ok {
				p.githubFunding = stringList(v)
				if p.githubFunding == nil {
					p.githubFunding = []string{}
				}
			}
		}
	}
	var out []ListingFinding
	add := func(rl RegistryListing, rule string, sev Severity, field, msg, expected, actual, fix string) {
		out = append(out, ListingFinding{Finding: Finding{Rule: rule, Severity: sev, Message: msg},
			Registry: rl.Registry, Identifier: rl.Identifier, Field: field, Expected: expected, Actual: actual, Fix: fix})
	}
	for _, rl := range in.Listings {
		l := rl.Listing
		if rl.Registry == string(connectors.GitHub) {
			githubRules(rl, ref, add)
			agentRules(rl, p, add)
			continue
		}
		desc := strings.TrimSpace(l.Description)
		if hasDescription[rl.Registry] {
			switch {
			case desc == "":
				add(rl, rl.Registry+"/description-missing", SeverityWarning, "description", "no short description", ref.Description, "",
					"set it to the project's one-liner")
			case ref.Description != "" && !sameText(desc, ref.Description):
				add(rl, rl.Registry+"/description-drift", SeverityWarning, "description",
					"the short description differs from "+ref.Source, ref.Description, desc, "use the same one-liner everywhere")
			}
			if max := descriptionLimits[rl.Registry]; max > 0 && len([]rune(desc)) > max {
				add(rl, rl.Registry+"/description-length", SeverityError, "description",
					fmt.Sprintf("the short description is %d characters; the limit is %d", len([]rune(desc)), max), "", desc,
					fmt.Sprintf("shorten it to %d characters", max))
			}
		}
		if declaresRepository[rl.Registry] {
			repositoryRule(rl, in.Repo, add)
		}
		if lic := strings.TrimSpace(l.License); lic != "" && ref.License != "" && !sameLicense(lic, ref.License) {
			add(rl, rl.Registry+"/license-mismatch", SeverityError, "license", "the license differs from "+ref.Source, ref.License, lic,
				"publish with the same SPDX license expression")
		}
		if max, ok := keywordLimits[rl.Registry]; ok && len(ref.Tags) > 0 {
			missing := missingTags(ref.Tags, l.Keywords)
			if want := wantedTags(len(ref.Tags), max); len(ref.Tags)-len(missing) < want {
				add(rl, rl.Registry+"/keywords-missing", SeverityInfo, "keywords",
					fmt.Sprintf("%d of the project's tags are not keywords here", len(missing)), strings.Join(ref.Tags, ", "),
					strings.Join(l.Keywords, ", "), keywordFix(rl.Registry, missing, max))
			}
		}
		if ref.Homepage != "" && l.Homepage != "" && !sameURL(ref.Homepage, l.Homepage) && !isRepoURL(l.Homepage, in.Repo) {
			add(rl, rl.Registry+"/homepage-mismatch", SeverityInfo, "homepage", "the homepage differs from "+ref.Source, ref.Homepage, l.Homepage, "")
		}
		registrySpecific(rl, p, add)
		if rl.Registry == string(connectors.Smithery) && !p.githubTools {
			toolRules(rl, mcptools.FromAny(l.Extra["tools"]), "Smithery's scan of the server", add)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return severityRank(out[i].Severity) < severityRank(out[j].Severity) })
	return out
}

type adder func(rl RegistryListing, rule string, sev Severity, field, msg, expected, actual, fix string)

var topicRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)

func githubRules(rl RegistryListing, ref Reference, add adder) {
	l := rl.Listing
	if strings.TrimSpace(l.Description) == "" {
		add(rl, "github/description-missing", SeverityWarning, "description", "the repository has no description", ref.Description, "",
			"set it in the repository's About settings")
	} else if ref.Source == manifest.FileName && ref.Description != "" && !sameText(l.Description, ref.Description) {
		add(rl, "github/description-drift", SeverityWarning, "description", "the repository description differs from "+manifest.FileName,
			ref.Description, l.Description, "")
	}
	if len(l.Keywords) > 20 {
		add(rl, "github/topics-count", SeverityError, "topics", fmt.Sprintf("%d topics; GitHub allows 20", len(l.Keywords)), "", "", "")
	}
	for _, t := range l.Keywords {
		if !topicRe.MatchString(t) {
			add(rl, "github/topics-format", SeverityError, "topics", fmt.Sprintf("topic %q is not lowercase letters, digits and hyphens", t), "", t, "")
		}
	}
	if len(l.Keywords) == 0 {
		add(rl, "github/topics-missing", SeverityWarning, "topics", "the repository has no topics: they are how people find it on GitHub",
			strings.Join(ref.Tags, ", "), "", "add up to 20 topics")
	} else if ref.Source == manifest.FileName {
		if missing := missingTags(ref.Tags, l.Keywords); len(missing) > 0 {
			add(rl, "github/topics-missing-tags", SeverityInfo, "topics", "tags from "+manifest.FileName+" are not topics",
				strings.Join(ref.Tags, ", "), strings.Join(l.Keywords, ", "), "add: "+strings.Join(missing, ", "))
		}
	}
	if custom, ok := boolExtra(l.Extra, "custom_social_preview"); ok && !custom {
		add(rl, "github/social-preview-missing", SeverityInfo, "social_preview",
			"no social preview image: links to the repository show a generated card", ref.Icon, "",
			"upload a 1280×640 image in the repository settings (Social preview)")
	}
	if ref.Source == manifest.FileName && ref.Homepage != "" && !sameURL(ref.Homepage, l.Homepage) {
		add(rl, "github/homepage-mismatch", SeverityInfo, "homepage", "the repository website differs from "+manifest.FileName,
			ref.Homepage, l.Homepage, "")
	}
}

func repositoryRule(rl RegistryListing, repo string, add adder) {
	u := strings.TrimSpace(rl.Listing.RepositoryURL)
	if u == "" {
		add(rl, rl.Registry+"/repository-missing", SeverityWarning, "repository", "the package does not link to its source repository",
			"https://github.com/"+repo, "", repositoryFix(rl.Registry))
		return
	}
	if o, n, err := github.ParseRepoURL(u); err == nil && strings.EqualFold(o+"/"+n, repo) {
		return
	}
	add(rl, rl.Registry+"/repository-mismatch", SeverityError, "repository", "the package links to another repository",
		"https://github.com/"+repo, u, repositoryFix(rl.Registry))
}

func repositoryFix(registry string) string {
	switch registry {
	case string(connectors.NPM):
		return `set "repository" in package.json`
	case string(connectors.PyPI):
		return "add a Source entry to [project.urls] in pyproject.toml"
	case string(connectors.Crates):
		return "set package.repository in Cargo.toml"
	case string(connectors.GHCR):
		return "set the org.opencontainers.image.source label"
	case string(connectors.MCP), string(connectors.GitHubMCP):
		return `set "repository" in server.json and publish a new version`
	}
	return ""
}

// project holds what rules need from other listings of the project.
type project struct {
	repo string
	ref  Reference
	// githubTools: the manifest points to a tools file, which then takes
	// precedence over the tools a directory scanned.
	githubTools bool
	// githubFunding: the repository's funding links (nil: unknown).
	githubFunding []string
	// listings are the project's other listings, for rules that compare
	// a listing with the packages it points to.
	listings []RegistryListing
}

func registrySpecific(rl RegistryListing, p project, add adder) {
	x := rl.Listing.Extra
	switch rl.Registry {
	case string(connectors.PyPI):
		classifiers, _ := rl.Listing.Extra["classifiers"].([]any)
		var hasLicense, hasPython bool
		for _, c := range classifiers {
			s, _ := c.(string)
			hasLicense = hasLicense || strings.HasPrefix(s, "License ::")
			hasPython = hasPython || strings.HasPrefix(s, "Programming Language :: Python ::")
		}
		if !hasPython {
			add(rl, "pypi/classifiers-python", SeverityWarning, "classifiers", "no Python version classifier",
				"Programming Language :: Python :: 3.x", "", "list the supported Python versions as Trove classifiers")
		}
		if !hasLicense && rl.Listing.License == "" {
			add(rl, "pypi/license-missing", SeverityWarning, "license", "no license (license expression or classifier)", "", "",
				`set project.license = "<SPDX>" in pyproject.toml`)
		}
		if readme, ok := boolExtra(x, "readme"); ok {
			ct, _ := x["readme_content_type"].(string)
			switch {
			case !readme:
				add(rl, "pypi/readme-missing", SeverityWarning, "readme", "the project page has no description (README)", "", "",
					`set project.readme = "README.md" in pyproject.toml`)
			case ct == "":
				add(rl, "pypi/readme-content-type", SeverityInfo, "readme",
					"the README has no content type: PyPI renders it as reStructuredText", "text/markdown", "",
					`use project.readme = "README.md" (the content type follows the extension)`)
			}
		}
	case string(connectors.NPM):
		if readme, ok := boolExtra(x, "readme"); ok && !readme {
			add(rl, "npm/readme-missing", SeverityWarning, "readme", "the package page has no README", "", "",
				"publish with a README.md next to package.json")
		}
		if bugs, ok := x["bugs"].(string); ok && bugs == "" {
			add(rl, "npm/bugs-missing", SeverityInfo, "bugs", "the package does not link to its issue tracker",
				"https://github.com/"+p.repo+"/issues", "", `set "bugs" in package.json`)
		}
		if funding, ok := boolExtra(x, "funding"); ok && !funding && len(p.githubFunding) > 0 {
			add(rl, "npm/funding-missing", SeverityInfo, "funding",
				"the repository has funding links but the package has none (`npm fund` shows them)", p.githubFunding[0], "",
				`set "funding" in package.json`)
		}
	case string(connectors.Go):
		if root, ok := boolExtra(x, "root_package"); ok && root {
			if doc, ok := boolExtra(x, "doc_comment"); ok && !doc {
				add(rl, "go/doc-comment", SeverityInfo, "doc_comment",
					"the root package has no doc comment: pkg.go.dev shows no synopsis", p.ref.Description, "",
					`add a "// Package <name> ..." comment right above the package clause`)
			}
		}
		if lic, ok := boolExtra(x, "license_file"); ok && !lic {
			add(rl, "go/license-missing", SeverityWarning, "license",
				"no license file at the module root: pkg.go.dev hides the documentation", p.ref.License, "",
				"add a LICENSE file at the module root")
		}
	case string(connectors.Snapcraft):
		if icon, ok := boolExtra(x, "icon"); ok && !icon {
			add(rl, "snapcraft/icon-missing", SeverityWarning, "icon", "the store listing has no icon", p.ref.Icon, "",
				"set icon: in snapcraft.yaml or upload one on the listing page")
		}
		if n, ok := number(x["screenshots"]); ok && n == 0 {
			add(rl, "snapcraft/screenshots-missing", SeverityInfo, "screenshots", "the store listing has no screenshots", "", "",
				"add screenshots on the listing page")
		}
		if cats, ok := listLen(x["categories"]); ok && cats == 0 {
			add(rl, "snapcraft/categories-missing", SeverityInfo, "categories", "the snap has no store category", "", "",
				"pick up to two categories on the listing page")
		}
	case string(connectors.Chocolatey):
		if icon, ok := boolExtra(x, "icon"); ok && !icon {
			add(rl, "chocolatey/icon-missing", SeverityInfo, "icon", "the package has no icon", p.ref.Icon, "",
				"set <iconUrl> in the .nuspec")
		}
	case string(connectors.DockerHub):
		if n, ok := number(rl.Listing.Extra["full_description_length"]); ok && n == 0 {
			add(rl, "dockerhub/full-description-missing", SeverityWarning, "full_description", "the repository overview is empty", "", "",
				"publish the README as the Docker Hub overview")
		}
		if labels, ok := stringMap(x["oci_labels"]); ok {
			if rl.Listing.RepositoryURL != "" {
				repositoryRule(rl, p.repo, add)
			}
			ociLabelsRule(rl, labels, nil, add)
		}
	case string(connectors.MCP), string(connectors.GitHubMCP):
		mcpRules(rl, p, add)
	case string(connectors.GHCR):
		// The source label is already checked (ghcr/repository-*).
		if labels, ok := stringMap(x["oci_labels"]); ok {
			ociLabelsRule(rl, labels, map[string]bool{oci.LabelSource: true}, add)
		}
	}
}

// ociLabelsRule lists the listing labels the latest release image lacks.
func ociLabelsRule(rl RegistryListing, labels map[string]string, skip map[string]bool, add adder) {
	var missing []string
	for _, k := range oci.ListingLabels {
		if !skip[k] && strings.TrimSpace(labels[k]) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		add(rl, rl.Registry+"/oci-labels", SeverityInfo, "oci_labels",
			"the latest image lacks OCI labels: "+strings.Join(missing, ", "), "", "",
			"add them with LABEL in the Dockerfile (or the build action's labels input)")
	}
}

// The helpers below read Extra values both as collected (typed) and as
// stored (decoded from JSON).

func boolExtra(x map[string]any, key string) (bool, bool) {
	b, ok := x[key].(bool)
	return b, ok
}

func listLen(v any) (int, bool) {
	switch l := v.(type) {
	case []string:
		return len(l), true
	case []any:
		return len(l), true
	}
	return 0, false
}

func stringList(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		out := make([]string, 0, len(l))
		for _, e := range l {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func stringMap(v any) (map[string]string, bool) {
	switch m := v.(type) {
	case map[string]string:
		return m, true
	case map[string]any:
		out := make(map[string]string, len(m))
		for k, e := range m {
			s, _ := e.(string)
			out[k] = s
		}
		return out, true
	}
	return nil, false
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	}
	return 0, false
}

func wantedTags(n, limit int) int {
	if limit > 0 && n > limit {
		return limit
	}
	return n
}

func keywordFix(registry string, missing []string, limit int) string {
	if limit > 0 {
		return fmt.Sprintf("%s allows %d keywords: pick from %s", registry, limit, strings.Join(missing, ", "))
	}
	return "add: " + strings.Join(missing, ", ")
}

// missingTags lists tags not among keywords (case and separators ignored).
func missingTags(tags, keywords []string) []string {
	have := map[string]bool{}
	for _, k := range keywords {
		have[normTag(k)] = true
	}
	var out []string
	for _, t := range tags {
		if !have[normTag(t)] {
			out = append(out, t)
		}
	}
	return out
}

func normTag(s string) string {
	return strings.NewReplacer("_", "-", " ", "-").Replace(strings.ToLower(strings.TrimSpace(s)))
}

var spaceRe = regexp.MustCompile(`\s+`)

// sameText compares descriptions ignoring case, whitespace and a final
// period.
func sameText(a, b string) bool {
	n := func(s string) string {
		return strings.TrimSuffix(spaceRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), " "), ".")
	}
	return n(a) == n(b)
}

func sameLicense(a, b string) bool {
	n := func(s string) string { return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", "")) }
	return n(a) == n(b)
}

func sameURL(a, b string) bool {
	n := func(s string) string {
		u, err := url.Parse(strings.TrimSpace(s))
		if err != nil {
			return s
		}
		return strings.TrimPrefix(strings.ToLower(u.Host), "www.") + strings.TrimRight(u.Path, "/")
	}
	return n(a) == n(b)
}

// isRepoURL: many packages use the repository as their homepage, which is
// fine.
func isRepoURL(u, repo string) bool {
	o, n, err := github.ParseRepoURL(u)
	return err == nil && strings.EqualFold(o+"/"+n, repo)
}

func severityRank(s Severity) int {
	switch s {
	case SeverityError:
		return 0
	case SeverityWarning:
		return 1
	}
	return 2
}
