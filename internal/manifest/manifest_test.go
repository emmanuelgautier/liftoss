// SPDX-License-Identifier: AGPL-3.0-only

package manifest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	m, issues, err := Parse([]byte(`
version: 1
verification: liftoss-verify=abcdefghijklmnop1234
distributions:
  - registry: dockerhub
    name: acme/widget
  - registry: homebrew
    name: widget
ignore: ["npm:internal-tool"]
listing:
  one_liner: API Security Vulnerability Scanner
  tags: [api-security, dast]
  homepage: https://acme.example/widget/
`))
	if err != nil || len(issues) != 0 {
		t.Fatalf("%v %v", issues, err)
	}
	if m.Token() != "abcdefghijklmnop1234" || !m.Ignored("npm", "internal-tool") || len(m.Distributions) != 2 {
		t.Fatalf("%+v", m)
	}
}

func TestParseIssues(t *testing.T) {
	for doc, want := range map[string]string{
		"version: 2":                    "version: must be 1",
		"version: 1\nverification: abc": "verification:",
		"version: 1\nfoo: bar":          `unknown key "foo"`,
		"":                              "empty",
		"version: 1\ndistributions: [{registry: x, name: y}]":                "distributions[0].registry",
		"version: 1\nlisting: {tags: [Upper]}":                               "listing.tags[0]",
		"version: 1\nlisting: {one_liner: " + strings.Repeat("x", 101) + "}": "listing.one_liner",
		"version: 1\nlisting: {homepage: 'javascript:alert(1)'}":             "listing.homepage",
		"version: 1\nignore: [nope]":                                         "ignore[0]",
	} {
		_, issues, err := Parse([]byte(doc))
		if err != nil {
			t.Errorf("%q: unexpected error %v", doc, err)
			continue
		}
		var all []string
		for _, i := range issues {
			all = append(all, i.String())
		}
		if !strings.Contains(strings.Join(all, "\n"), want) {
			t.Errorf("%q: want issue containing %q, got %v", doc, want, all)
		}
	}
	if _, _, err := Parse([]byte("version: [")); err == nil {
		t.Error("YAML syntax errors are errors")
	}
	if _, _, err := Parse(make([]byte, MaxSize+1)); err == nil {
		t.Error("oversized manifests are rejected")
	}
}

func TestNewTokenMatchesSchema(t *testing.T) {
	tok, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	_, issues, _ := Parse([]byte(Snippet(tok)))
	if len(issues) != 0 {
		t.Fatalf("generated token must validate: %v", issues)
	}
}

// The Go validation and the published JSON Schema must agree on the enum.
func TestSchemaRegistriesInSync(t *testing.T) {
	b, err := os.ReadFile("../../schema/liftoss/v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties struct {
			Distributions struct {
				Items struct {
					Properties struct {
						Registry struct {
							Enum []string `json:"enum"`
						} `json:"registry"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"distributions"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(s.Properties.Distributions.Items.Properties.Registry.Enum, ",")
	if got != strings.Join(Registries, ",") {
		t.Fatalf("schema enum %s != Registries %s", got, strings.Join(Registries, ","))
	}
}

func TestMCPSection(t *testing.T) {
	m, issues, err := Parse([]byte(`
version: 1
mcp:
  tools_file: docs/tools.json
  args: ["--stdio"]
  environment:
    - {name: WIDGET_API_KEY, description: API key, required: true, secret: true}
  packages:
    - {type: nuget, identifier: Acme.Widget.Mcp}
    - {type: mcpb, identifier: "https://example.com/widget.mcpb", file_sha256: "` + strings.Repeat("a", 64) + `"}
`))
	if err != nil || len(issues) != 0 {
		t.Fatalf("%v %v", issues, err)
	}
	if m.MCP == nil || m.MCP.ToolsFile != "docs/tools.json" || !m.MCP.Environment[0].Secret || len(m.MCP.Packages) != 2 {
		t.Fatalf("%+v", m.MCP)
	}
}

func TestMCPSectionIssues(t *testing.T) {
	for doc, want := range map[string]string{
		"mcp: {tools_file: ../secret.json}":              "mcp.tools_file",
		"mcp: {tools_file: /etc/passwd}":                 "mcp.tools_file",
		"mcp: {environment: [{name: 1BAD}]}":             "mcp.environment[0].name",
		"mcp: {environment: [{name: A}, {name: A}]}":     "duplicate variable",
		"mcp: {packages: [{type: rpm, identifier: x}]}":  "mcp.packages[0].type",
		"mcp: {packages: [{type: mcpb, identifier: x}]}": "mcp.packages[0].file_sha256",
		"mcp: {unknown: 1}":                              `unknown key "unknown"`,
	} {
		_, issues, err := Parse([]byte("version: 1\n" + doc))
		var msgs []string
		for _, i := range issues {
			msgs = append(msgs, i.String())
		}
		if err != nil || !strings.Contains(strings.Join(msgs, "\n"), want) {
			t.Errorf("%s: want %q, got %v %v", doc, want, msgs, err)
		}
	}
}

func TestReachSection(t *testing.T) {
	m, issues, err := Parse([]byte("version: 1\nreach:\n  types: [cli, library]\n  skip: [catalog:launch-post, coverage:scoop]\n"))
	if err != nil || len(issues) != 0 {
		t.Fatalf("%v %v", issues, err)
	}
	if m.Reach == nil || strings.Join(m.Reach.Types, ",") != "cli,library" || len(m.Reach.Skip) != 2 {
		t.Fatalf("%+v", m.Reach)
	}
}

func TestReachSectionIssues(t *testing.T) {
	for doc, want := range map[string]string{
		"reach: {types: [robot]}":       `reach.types[0]`,
		"reach: {types: [cli, cli]}":    "duplicate",
		"reach: {skip: [launch-post]}":  "reach.skip[0]",
		"reach: {skip: [nosuch:thing]}": "reach.skip[0]",
		"reach: {skip: [\"catalog:\"]}": "reach.skip[0]",
		"reach: {unknown: 1}":           `unknown key "unknown"`,
	} {
		_, issues, err := Parse([]byte("version: 1\n" + doc))
		var msgs []string
		for _, i := range issues {
			msgs = append(msgs, i.String())
		}
		if err != nil || !strings.Contains(strings.Join(msgs, "\n"), want) {
			t.Errorf("%s: want %q, got %v %v", doc, want, msgs, err)
		}
	}
}

// The Go validation and the published JSON Schema must agree.
func TestSchemaReachInSync(t *testing.T) {
	b, err := os.ReadFile("../../schema/liftoss/v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Defs struct {
			Reach struct {
				Properties struct {
					Types struct {
						Items struct {
							Enum []string `json:"enum"`
						} `json:"items"`
					} `json:"types"`
					Skip struct {
						Items struct {
							Pattern string `json:"pattern"`
						} `json:"items"`
					} `json:"skip"`
				} `json:"properties"`
			} `json:"reach"`
		} `json:"$defs"`
		Properties struct {
			Reach json.RawMessage `json:"reach"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.Defs.Reach.Properties.Types.Items.Enum, ","); got != strings.Join(ReachTypes, ",") {
		t.Fatalf("schema types %s != ReachTypes %s", got, strings.Join(ReachTypes, ","))
	}
	if got := s.Defs.Reach.Properties.Skip.Items.Pattern; got != reachSkipPattern {
		t.Fatalf("schema skip pattern %q != %q", got, reachSkipPattern)
	}
	if len(s.Properties.Reach) == 0 {
		t.Fatal("the schema does not offer a reach section")
	}
}
