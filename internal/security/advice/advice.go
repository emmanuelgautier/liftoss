// SPDX-License-Identifier: AGPL-3.0-only

// Package advice holds the remediation text of each security rule, with a
// ready-to-paste snippet where one exists. Texts are text/template
// templates rendered with the finding's data; tests render every entry.
//
// Snippets reference GitHub Actions as "<commit-sha> # vN": pin them to a
// commit SHA, as liftoss does for its own workflows.
package advice

import (
	"bytes"
	"strings"
	"text/template"
)

// Advice is a rendered remediation.
type Advice struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Text    string `json:"text,omitempty"`
	Snippet string `json:"snippet,omitempty"`
	// Lang is the snippet's language, for highlighting (yaml, sh, markdown).
	Lang string `json:"lang,omitempty"`
	Docs string `json:"docs,omitempty"`
}

// Data fills the templates.
type Data struct {
	Name     string // package, image or repository identifier
	Repo     string // owner/name
	Registry string
	Version  string
	Key      string // maintainer, tag or check
	URL      string // the finding's reference link
}

// Owner returns the repository owner.
func (d Data) Owner() string {
	o, _, _ := strings.Cut(d.Repo, "/")
	return o
}

const langYAML = "yaml"

type entry struct {
	title, text, snippet, lang, docs string
}

var entries = map[string]entry{
	"npm-provenance": {
		title: "Publish with npm trusted publishing",
		text: "On npmjs.com, open {{.Name}} → Settings → Trusted publishing and add the GitHub Actions workflow of {{.Repo}} that publishes it. " +
			"npm then attaches a provenance attestation to every version (npm CLI 11.5.1 or later). " +
			"Still publishing with a token? Run `npm publish --provenance` from that workflow, with `id-token: write`.",
		lang: langYAML,
		snippet: `permissions:
  contents: read
  id-token: write # OIDC: trusted publishing and provenance
jobs:
  publish:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@<commit-sha> # v5
      - uses: actions/setup-node@<commit-sha> # v5
        with:
          node-version: 24
          registry-url: https://registry.npmjs.org
      - run: npm ci
      - run: npm publish
`,
		docs: "https://docs.npmjs.com/trusted-publishers",
	},
	"pypi-trusted-publishing": {
		title: "Publish with PyPI trusted publishing",
		text: "On pypi.org, add a trusted publisher to {{.Name}} (Manage → Publishing) for the workflow of {{.Repo}} that releases it, " +
			"and upload with pypa/gh-action-pypi-publish: it signs PEP 740 attestations by default.",
		lang: langYAML,
		snippet: `jobs:
  publish:
    runs-on: ubuntu-latest
    environment: pypi
    permissions:
      id-token: write # OIDC: trusted publishing and attestations
    steps:
      - uses: actions/download-artifact@<commit-sha> # v5, dist/ built by an earlier job
        with:
          name: dist
          path: dist/
      - uses: pypa/gh-action-pypi-publish@<commit-sha> # release/v1
`,
		docs: "https://docs.pypi.org/trusted-publishers/",
	},
	"image-signing": {
		title: "Sign images with cosign (keyless)",
		text: "Sign each pushed image by digest from the release workflow; keyless signing uses the workflow's OIDC identity, so there is no key to leak. " +
			"With GoReleaser, add the docker_signs section instead.",
		lang: langYAML,
		snippet: `# GitHub Actions (permissions: id-token: write)
- uses: sigstore/cosign-installer@<commit-sha> # v4
- run: cosign sign --yes "${IMAGE}@${DIGEST}"

# or .goreleaser.yaml
docker_signs:
  - cmd: cosign
    artifacts: manifests
    args: ["sign", "${artifact}@${digest}", "--yes"]
`,
		docs: "https://docs.sigstore.dev/cosign/signing/signing_with_containers/",
	},
	"release-attestations": {
		title: "Attest release artifacts",
		text: "Generate a build provenance attestation for the release assets in the workflow that builds them. " +
			"Users then verify a download with `gh attestation verify <file> --repo {{.Repo}}`.",
		lang: langYAML,
		snippet: `permissions:
  contents: write
  id-token: write
  attestations: write
steps:
  # after the build (GoReleaser writes dist/checksums.txt)
  - uses: actions/attest-build-provenance@<commit-sha> # v3
    with:
      subject-checksums: ./dist/checksums.txt
`,
		docs: "https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations",
	},
	"provenance-regression": {
		title: "Check how this version was published",
		text: "Earlier versions came from a CI workflow with provenance; {{.Version}} did not. If it was not a deliberate manual release, treat it as a possible account takeover: " +
			"revoke the registry tokens, check the maintainers' 2FA, deprecate or yank {{.Version}} and publish an advisory. " +
			"If it was deliberate, publish the next version from CI again.",
	},
	"image-regression": {
		title: "Check how this image was pushed",
		text: "Earlier images were signed; the latest is not. If the push did not come from your release workflow, rotate the registry access tokens, " +
			"review recent pushes and re-push a signed image. Otherwise, restore the signing step.",
	},
	"osv-vulnerable-latest": {
		title: "Release a fix and warn users",
		text: "OSV lists known vulnerabilities in {{.Name}} {{.Version}} ({{.URL}}). Publish a release with the fix, then mark the affected versions " +
			"and publish a GitHub security advisory so dependents are alerted.",
		lang: "sh",
		snippet: `{{if eq .Registry "npm"}}npm deprecate "{{.Name}}@<=${VULNERABLE}" "Known vulnerability: upgrade to ${FIXED}"{{else if eq .Registry "crates"}}cargo yank --version {{.Version}} {{.Name}}{{else if eq .Registry "pypi"}}# PyPI: yank {{.Version}} from the project's release page (Options → Yank){{else}}# Go: add a retract directive to go.mod and tag a new version
retract {{.Version}} // known vulnerability{{end}}
`,
		docs: "https://docs.github.com/code-security/security-advisories/working-with-repository-security-advisories/creating-a-repository-security-advisory",
	},
	"osv-vulnerable-downloads": {
		title: "Move users off vulnerable versions",
		text: "Many installs still resolve to versions with known vulnerabilities. Deprecate them so the package manager warns on install, " +
			"publish an advisory, and mention the upgrade in the release notes.",
		lang: "sh",
		snippet: `npm deprecate "{{.Name}}@<${FIXED}" "Known vulnerability: upgrade to ${FIXED} or later"
`,
		docs: "https://docs.npmjs.com/deprecating-and-undeprecating-packages-or-package-versions",
	},
	"scorecard": {
		title: "Raise this Scorecard check",
		text:  "See what the check measures and how to fix it: {{.URL}}. Run ossf/scorecard-action in {{.Repo}} to follow the score on every change.",
		docs:  "https://github.com/ossf/scorecard-action",
	},
	"security-policy": {
		title: "Add a security policy",
		text:  "Tell reporters how to reach you privately. GitHub shows SECURITY.md (at the root, in .github/ or in docs/) in the repository's Security tab.",
		lang:  "markdown",
		snippet: `# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through
[GitHub private vulnerability reporting](https://github.com/{{.Repo}}/security/advisories/new),
not in public issues. We answer within 5 working days.

## Supported versions

Only the latest release receives security fixes.
`,
		docs: "https://docs.github.com/code-security/getting-started/adding-a-security-policy-to-your-repository",
	},
	"private-vulnerability-reporting": {
		title: "Enable private vulnerability reporting",
		text:  "Let researchers report privately from the repository's Security tab (Settings → Code security), or with the GitHub CLI:",
		lang:  "sh",
		snippet: `gh api -X PUT repos/{{.Repo}}/private-vulnerability-reporting
`,
		docs: "https://docs.github.com/code-security/security-advisories/working-with-repository-security-advisories/configuring-private-vulnerability-reporting-for-a-repository",
	},
	"branch-protection": {
		title: "Protect the default branch",
		text:  "Add a ruleset (Settings → Rules → Rulesets) on the default branch that requires pull requests and blocks force pushes and deletions.",
		docs:  "https://docs.github.com/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/about-rulesets",
	},
	"codeowners": {
		title: "Add a CODEOWNERS file",
		text:  "Name who reviews which paths (release workflows especially); with a ruleset requiring code owner review, nobody changes them alone.",
		lang:  "text",
		snippet: `# .github/CODEOWNERS
*                 @{{.Owner}}
/.github/workflows/ @{{.Owner}}
`,
		docs: "https://docs.github.com/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners",
	},
	"maintainer-added": {
		title: "Confirm the new maintainer",
		text: "{{.Key}} can now publish {{.Name}}. If that was not intended, remove the account, rotate the publish tokens, require 2FA for every maintainer " +
			"and review the versions published since. Dismiss this finding once confirmed.",
	},
	"lookalike-package": {
		title: "Check the look-alike package",
		text: "{{.Key}} is a package with a name close to {{.Name}} that is not yours. Read its code and its repository: if it copies {{.Name}} " +
			"or runs anything at install time, report it to the registry as malware (npm: `npm report` or the package page; PyPI: \"Report project as malware\"). " +
			"If it is unrelated, dismiss this finding. Either way, tell users the exact name to install, in the README and on every listing.",
		lang:    "markdown",
		snippet: "> Install **{{.Name}}** only. Packages with similar names are not published by this project.\n",
	},
	"publisher-accounts": {
		title: "Review who can publish",
		text: "Every account that can publish {{.Name}} is a way to take it over. Remove the accounts that no longer need the right, " +
			"require 2FA on the rest, and prefer publishing from CI with trusted publishing or provenance so that fewer people hold publish credentials at all.",
	},
	"tag-repointed": {
		title: "Check the re-pushed tag",
		text: "Release tags are expected to be immutable. If {{.Key}} was re-pushed on purpose (a rebuild), consider publishing a new tag instead; " +
			"if not, rotate the Docker Hub access tokens and review recent pushes. Signing images lets users verify what they pull.",
	},
}

// Render returns the advice for id with the templates filled in. An
// unknown id returns an Advice with only the id (tests make sure every
// rule's advice exists).
func Render(id string, d Data) Advice {
	e, ok := entries[id]
	if !ok {
		return Advice{ID: id}
	}
	return Advice{ID: id, Title: e.title, Text: render(e.text, d), Snippet: render(e.snippet, d), Lang: e.lang, Docs: e.docs}
}

// IDs lists every advice id.
func IDs() []string {
	out := make([]string, 0, len(entries))
	for id := range entries {
		out = append(out, id)
	}
	return out
}

func render(text string, d Data) string {
	out, err := execute(text, d)
	if err != nil {
		return text // tests make sure every template executes
	}
	return out
}

func execute(text string, d Data) (string, error) {
	if text == "" {
		return "", nil
	}
	t, err := template.New("advice").Option("missingkey=error").Parse(text)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, d); err != nil {
		return "", err
	}
	return b.String(), nil
}
