// SPDX-License-Identifier: AGPL-3.0-only

package insights

import "strings"

// Groups of the reach checklist, in display order.
const (
	GroupListing      = "listing"      // fix what registries show
	GroupDistribution = "distribution" // be where users look
	GroupDiscovery    = "discovery"    // agents, directories, lists
	GroupCommunity    = "community"    // launch, docs, contribution
)

// Impact and effort labels. They are editorial judgements, reviewed in
// code review, not measurements.
const (
	ImpactHigh   = "high"
	ImpactMedium = "medium"
	ImpactLow    = "low"

	EffortMinutes = "minutes"
	EffortHour    = "hour"
	EffortDay     = "day"
)

type ruleInfo struct {
	group, impact, effort string
	// why is one line on what the finding costs the project.
	why string
}

func info(group, impact, effort, why string) ruleInfo {
	return ruleInfo{group: group, impact: impact, effort: effort, why: why}
}

// reachRules maps a lint rule to its place in the checklist. An entry named
// "*/suffix" applies to every registry; an exact "registry/suffix" entry
// wins over it. TestRuleImpactCoversEveryRule fails when a rule in
// internal/lint has no entry here.
var reachRules = map[string]ruleInfo{
	"*/description-missing": info(GroupListing, ImpactHigh, EffortMinutes, "the one-line description is what people read in search results"),
	"*/description-drift":   info(GroupListing, ImpactLow, EffortMinutes, "different descriptions on each registry make one project look like several"),
	"*/description-length":  info(GroupListing, ImpactMedium, EffortMinutes, "a description over the registry's limit is rejected or cut off"),
	"*/repository-missing":  info(GroupListing, ImpactHigh, EffortMinutes, "without a declared repository the registry cannot link the package to its source"),
	"*/repository-mismatch": info(GroupListing, ImpactHigh, EffortMinutes, "the package points people to another project's source"),
	"*/license-mismatch":    info(GroupListing, ImpactHigh, EffortMinutes, "a license that differs between channels stops cautious users from adopting the project"),
	"*/keywords-missing":    info(GroupListing, ImpactMedium, EffortMinutes, "keywords are how registry search finds the package"),
	"*/homepage-mismatch":   info(GroupListing, ImpactLow, EffortMinutes, "a different homepage splits the traffic between two places"),
	"*/oci-labels":          info(GroupListing, ImpactMedium, EffortMinutes, "image labels feed the source link, description and license shown on the image page"),

	"github/description-missing":         info(GroupListing, ImpactHigh, EffortMinutes, "the repository description is the first line search engines and GitHub search show"),
	"github/topics-missing":              info(GroupListing, ImpactHigh, EffortMinutes, "topics are how GitHub search and topic pages find the repository"),
	"github/topics-missing-tags":         info(GroupListing, ImpactMedium, EffortMinutes, "topics that differ from the project's tags make it harder to find by those words"),
	"github/topics-format":               info(GroupListing, ImpactMedium, EffortMinutes, "GitHub drops topics that are not lowercase letters, digits and hyphens"),
	"github/topics-count":                info(GroupListing, ImpactMedium, EffortMinutes, "GitHub keeps at most 20 topics"),
	"github/social-preview-missing":      info(GroupListing, ImpactMedium, EffortMinutes, "the image shown when the repository is shared in chats and social posts"),
	"github/homepage-mismatch":           info(GroupListing, ImpactLow, EffortMinutes, "the repository links to a different homepage than the manifest"),
	"github/description-drift":           info(GroupListing, ImpactLow, EffortMinutes, "the repository describes the project differently than the manifest"),
	"npm/readme-missing":                 info(GroupListing, ImpactHigh, EffortMinutes, "an empty package page gives no reason to install"),
	"npm/bugs-missing":                   info(GroupListing, ImpactLow, EffortMinutes, "users look for the issue tracker on the package page"),
	"npm/funding-missing":                info(GroupListing, ImpactLow, EffortMinutes, "the package page can show how to sponsor the project"),
	"pypi/readme-missing":                info(GroupListing, ImpactHigh, EffortMinutes, "an empty package page gives no reason to install"),
	"pypi/readme-content-type":           info(GroupListing, ImpactLow, EffortMinutes, "without a content type PyPI renders a Markdown README as plain text"),
	"pypi/license-missing":               info(GroupListing, ImpactMedium, EffortMinutes, "users and tools filter packages by license"),
	"pypi/classifiers-python":            info(GroupListing, ImpactLow, EffortMinutes, "classifiers tell users which Python versions are supported"),
	"dockerhub/full-description-missing": info(GroupListing, ImpactHigh, EffortHour, "the Docker Hub overview is the page people read before pulling an image"),
	"go/license-missing":                 info(GroupListing, ImpactHigh, EffortMinutes, "pkg.go.dev hides the documentation of a module without a license file"),
	"go/doc-comment":                     info(GroupListing, ImpactMedium, EffortMinutes, "pkg.go.dev shows no synopsis without a package doc comment"),
	"snapcraft/icon-missing":             info(GroupListing, ImpactMedium, EffortHour, "store listings with an icon are easier to spot and trust"),
	"snapcraft/screenshots-missing":      info(GroupListing, ImpactMedium, EffortHour, "screenshots show what the application does before installing it"),
	"snapcraft/categories-missing":       info(GroupListing, ImpactMedium, EffortMinutes, "categories put the snap in the store's browse pages"),
	"chocolatey/icon-missing":            info(GroupListing, ImpactLow, EffortMinutes, "a package icon makes the listing recognisable"),

	"mcp/ownership-missing":               info(GroupDiscovery, ImpactHigh, EffortMinutes, "the registry cannot verify the server without the ownership marker in the package"),
	"mcp/ownership-mismatch":              info(GroupDiscovery, ImpactHigh, EffortMinutes, "the package names another server, so the registry rejects the listing"),
	"mcp/status":                          info(GroupDiscovery, ImpactMedium, EffortMinutes, "a deprecated or deleted registry entry disappears from client directories"),
	"mcp/version-lag":                     info(GroupDiscovery, ImpactMedium, EffortMinutes, "clients installing from the registry get an older version than the latest release"),
	"mcp/package-version-drift":           info(GroupDiscovery, ImpactMedium, EffortMinutes, "the registry entry points at package versions that differ from what is published"),
	"mcp-tools/description-missing":       info(GroupDiscovery, ImpactHigh, EffortHour, "agents choose tools from their descriptions"),
	"mcp-tools/description-short":         info(GroupDiscovery, ImpactMedium, EffortHour, "a one-word description does not tell an agent when to call the tool"),
	"mcp-tools/param-description-missing": info(GroupDiscovery, ImpactMedium, EffortHour, "agents fill in parameters from their descriptions"),
	"mcp-tools/name-invalid":              info(GroupDiscovery, ImpactMedium, EffortMinutes, "clients reject tool names outside the allowed characters"),
	"mcp-tools/vague-name":                info(GroupDiscovery, ImpactMedium, EffortMinutes, "generic tool names are mixed up with other servers' tools"),
	"mcp-tools/duplicate-name":            info(GroupDiscovery, ImpactMedium, EffortMinutes, "two tools with one name make one of them unreachable"),
	"mcp-tools/too-many":                  info(GroupDiscovery, ImpactMedium, EffortHour, "clients cap the tools they load, so extra tools are never offered"),
	"mcp-tools/many":                      info(GroupDiscovery, ImpactMedium, EffortHour, "a long tool list makes agents pick the wrong tool"),
	"mcp-tools/readonly-hint-missing":     info(GroupDiscovery, ImpactLow, EffortMinutes, "clients auto-approve tools that declare themselves read-only"),
	"mcp-tools/file-error":                info(GroupDiscovery, ImpactMedium, EffortMinutes, "the saved tool list cannot be read, so its tools are not checked"),
	"agent/instructions-missing":          info(GroupDiscovery, ImpactMedium, EffortMinutes, "coding agents read AGENTS.md to learn how to work with the repository"),
	"agent/llms-txt-missing":              info(GroupDiscovery, ImpactMedium, EffortMinutes, "llms.txt gives language models a map of the documentation"),
	"agent/skill-missing":                 info(GroupDiscovery, ImpactLow, EffortHour, "a skill file lets agents use the project without reading its whole documentation"),
	"agent/lists-missing":                 info(GroupDiscovery, ImpactMedium, EffortHour, "curated lists are where people browse for servers and skills"),
	"agent/context7-missing":              info(GroupDiscovery, ImpactMedium, EffortMinutes, "documentation indexes feed the answers agents give about a library"),
}

// lookupRule finds the entry of a rule: the exact "registry/suffix" entry,
// else the "*/suffix" one.
func lookupRule(rule string) (ruleInfo, bool) {
	if r, ok := reachRules[rule]; ok {
		return r, true
	}
	if i := strings.Index(rule, "/"); i >= 0 {
		if r, ok := reachRules["*"+rule[i:]]; ok {
			return r, true
		}
	}
	return ruleInfo{}, false
}

// hasRuleImpact reports whether a rule has an explicit entry.
func hasRuleImpact(rule string) bool {
	_, ok := lookupRule(rule)
	return ok
}

// ruleImpact returns where a lint rule belongs in the checklist. A rule
// without an entry is listed anyway, as a low-impact listing fix.
func ruleImpact(rule string) (group, impact, effort string) {
	if r, ok := lookupRule(rule); ok {
		return r.group, r.impact, r.effort
	}
	return GroupListing, ImpactLow, EffortHour
}

func ruleWhy(rule string) string {
	r, _ := lookupRule(rule)
	return r.why
}
