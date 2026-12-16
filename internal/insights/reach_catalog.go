// SPDX-License-Identifier: AGPL-3.0-only

package insights

// catalogEntry is a curated action that no registry or API exposes, so
// liftoss cannot check it: the maintainer ticks it off. The catalog ships in
// the binary and is the same for every workspace.
type catalogEntry struct {
	ID, Group, Impact, Effort string
	Title, Why, How, Link     string
	// Types are the project types the entry applies to; empty means all.
	Types []string
}

// reachCatalog is the curated list. An entry must be something a maintainer
// can do this week; impact and effort are editorial labels.
var reachCatalog = []catalogEntry{
	{ID: "readme-quickstart", Group: GroupCommunity, Impact: ImpactHigh, Effort: EffortHour,
		Title: "Put the install command and a first example at the top of the README",
		Why:   "most visitors decide in the first screen of the README whether the project solves their problem",
		How:   "show what the project does in one sentence, then the install command and the shortest working example, then a screenshot or a short recording"},
	{ID: "launch-post", Group: GroupCommunity, Impact: ImpactMedium, Effort: EffortDay,
		Title: "Write a launch post with a short demo",
		Why:   "a post that shows the project solving one concrete problem is what people share; a changelog line is not",
		How:   "describe the problem, show a demo of under a minute, link the repository, and post it where your users read: a project blog, a news aggregator or a community forum"},
	{ID: "awesome-lists", Group: GroupDiscovery, Impact: ImpactMedium, Effort: EffortHour,
		Title: "Submit the project to curated awesome lists",
		Why:   "people browse these lists to compare tools, and each accepted entry is a link from a page they trust",
		How:   "search for the awesome lists of your topic, read each list's contribution guide, and open one pull request per list with a one-line entry",
		Link:  "https://github.com/topics/awesome-list"},
	{ID: "docs-site", Group: GroupCommunity, Impact: ImpactMedium, Effort: EffortDay,
		Title: "Publish a documentation site",
		Why:   "search engines and users look for a documentation site before they trust a project with their work",
		How:   "publish the documentation with a static site generator on your repository host, and link it from the repository homepage and every registry listing",
		Types: []string{"library", "service", "mcp-server"}},
	{ID: "changelog", Group: GroupCommunity, Impact: ImpactLow, Effort: EffortMinutes,
		Title: "Keep a changelog and write release notes",
		Why:   "users decide whether to upgrade from the release notes, and several registries show them on the package page",
		How:   "write a CHANGELOG.md entry for each release and paste it into the release description",
		Link:  "https://keepachangelog.com"},
	{ID: "good-first-issues", Group: GroupCommunity, Impact: ImpactMedium, Effort: EffortHour,
		Title: "Label a few issues as good first issues",
		Why:   "newcomers search for that label, and contributors are how a project outlives its first maintainer",
		How:   "pick three small, well-described issues and label them \"good first issue\"; say in each what a fix should touch",
		Link:  "https://github.com/topics/good-first-issue"},
	{ID: "contributing-guide", Group: GroupCommunity, Impact: ImpactMedium, Effort: EffortHour,
		Title: "Add a contributing guide",
		Why:   "a clear way to build, test and propose a change turns visitors into contributors",
		How:   "add a CONTRIBUTING.md with the setup commands, the test command and what a good pull request looks like",
		Link:  "https://docs.github.com/en/communities/setting-up-your-project-for-healthy-contributions/setting-guidelines-for-repository-contributors"},
	{ID: "release-binaries", Group: GroupDistribution, Impact: ImpactHigh, Effort: EffortHour,
		Title: "Publish release binaries for each operating system and architecture, with checksums",
		Why:   "package managers and users download release assets, and they need to tell which file is theirs",
		How:   "name each asset after the operating system and architecture (widget_1.2.0_linux_amd64.tar.gz) and attach a checksums file to every release",
		Types: []string{"cli", "desktop-app"}},
	{ID: "ecosystem-presence", Group: GroupDistribution, Impact: ImpactMedium, Effort: EffortDay,
		Title: "Offer the library to the language ecosystems your users write",
		Why:   "developers search the registry of their own language first",
		How:   "publish a thin client or bindings to the registry of each language users ask for, and link them from the main README",
		Types: []string{"library"}},
	{ID: "tag-hygiene", Group: GroupDistribution, Impact: ImpactMedium, Effort: EffortMinutes,
		Title: "Keep the latest tag on the newest release and publish a multi-architecture image",
		Why:   "an image whose latest tag lags behind, or that has no build for the user's architecture, fails on first use",
		How:   "tag every release image as latest, and build the image for amd64 and arm64",
		Types: []string{"container"}},
}

// catalogTypes returns the project types the catalog is filtered with: the
// declared ones, else the ones inferred from the channels tracked.
func catalogTypes(declared, kinds []string) []string {
	if len(declared) > 0 {
		return declared
	}
	var out []string
	for _, k := range kinds {
		switch k {
		case KindBinary:
			out = append(out, "cli", "desktop-app")
		case KindContainer:
			out = append(out, "container")
		case KindMCPServer:
			out = append(out, "mcp-server")
		}
	}
	return out
}

func (e catalogEntry) applies(types []string) bool {
	if len(e.Types) == 0 {
		return true
	}
	for _, want := range e.Types {
		for _, have := range types {
			if want == have {
				return true
			}
		}
	}
	return false
}
