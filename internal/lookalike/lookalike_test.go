// SPDX-License-Identifier: AGPL-3.0-only

package lookalike

import (
	"slices"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
)

func TestCandidates(t *testing.T) {
	got := Candidates(connectors.NPM, "widget-mcp")
	for _, want := range []string{"widget", "widget_mcp", "widgetmcp", "widget-mpc", "widget-mp", "mcp-widget-mcp"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q missing from %v", want, got)
		}
	}
	if slices.Contains(got, "widget-mcp") {
		t.Error("the name itself is not a lookalike")
	}
	if len(got) > MaxCandidates {
		t.Errorf("%d candidates", len(got))
	}
	seen := map[string]bool{}
	for _, c := range got {
		if seen[c] {
			t.Errorf("duplicate %q", c)
		}
		seen[c] = true
	}
}

func TestScopedNPMKeepsTheScope(t *testing.T) {
	for _, c := range Candidates(connectors.NPM, "@acme/widget") {
		if c[:6] != "@acme/" {
			t.Fatalf("%q lost the scope", c)
		}
	}
}

func TestPyPINamesThatNormalizeAlikeAreTheSameProject(t *testing.T) {
	got := Candidates(connectors.PyPI, "widget-mcp")
	for _, c := range got {
		if c == "widget_mcp" || c == "widget.mcp" || c == "Widget-MCP" {
			t.Errorf("%q is the same PyPI project as widget-mcp", c)
		}
	}
	if !slices.Contains(got, "widgetmcp") {
		t.Errorf("no separator is a different project: %v", got)
	}
}

func TestShortNamesHaveNoCandidates(t *testing.T) {
	if got := Candidates(connectors.NPM, "abc"); got != nil {
		t.Fatal(got)
	}
}

func TestLookalikeGlyphs(t *testing.T) {
	got := Candidates(connectors.NPM, "loom-tool")
	if !slices.Contains(got, "1oom-tool") && !slices.Contains(got, "l0om-tool") && !slices.Contains(got, "loom-t0ol") {
		t.Fatalf("%v", got)
	}
}
