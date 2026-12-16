// SPDX-License-Identifier: AGPL-3.0-only

package insights

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func gapRegistries(c Coverage) map[string]bool {
	m := map[string]bool{}
	for _, g := range c.Gaps {
		m[g.Registry] = true
	}
	return m
}

func TestCoverageBinaryAndContainer(t *testing.T) {
	v, _ := widgetView() // github with release downloads, docker hub, go, disabled npm
	c, err := BuildCoverage(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Kinds) != 2 || c.Kinds[0] != KindBinary || c.Kinds[1] != KindContainer {
		t.Fatalf("kinds = %v", c.Kinds)
	}
	g := gapRegistries(c)
	for _, want := range []string{"homebrew", "winget", "scoop", "chocolatey", "snapcraft", "ghcr"} {
		if !g[want] {
			t.Errorf("missing gap %s in %+v", want, c.Gaps)
		}
	}
	if g["dockerhub"] || g["npm"] {
		t.Errorf("unexpected gaps: %+v", c.Gaps)
	}
}

func TestCoverageNoGapForLibrary(t *testing.T) {
	id := uuid.New()
	c := coverageOf([]storage.Distribution{{ID: id, Registry: "npm", Identifier: "widget", Enabled: true}}, nil)
	if len(c.Kinds) != 0 || len(c.Gaps) != 0 || c.Note == "" {
		t.Fatalf("library must not get invented gaps: %+v", c)
	}
}

func TestCoverageIgnoresDisabledAndEmptyReleases(t *testing.T) {
	gh, win := uuid.New(), uuid.New()
	c := coverageOf(
		[]storage.Distribution{
			{ID: gh, Registry: "github", Enabled: true},
			{ID: win, Registry: "winget", Enabled: false},
		},
		map[uuid.UUID][]storage.Snapshot{gh: {{Metric: metric.DownloadsTotal, Value: 0}}},
	)
	if len(c.Kinds) != 0 {
		t.Fatalf("zero release downloads and a disabled channel are no evidence: %+v", c)
	}
}

func TestCoverageCompleteSet(t *testing.T) {
	var ds []storage.Distribution
	for _, r := range []string{"homebrew", "winget", "scoop", "chocolatey", "snapcraft", "dockerhub", "ghcr"} {
		ds = append(ds, storage.Distribution{ID: uuid.New(), Registry: r, Enabled: true})
	}
	c := coverageOf(ds, nil)
	if len(c.Gaps) != 0 || c.Note == "" {
		t.Fatalf("%+v", c)
	}
}

func TestCoverageMCPServer(t *testing.T) {
	d := func(reg string) storage.Distribution {
		return storage.Distribution{ID: uuid.New(), Registry: reg, Identifier: "io.github.acme/widget-mcp", Enabled: true}
	}
	c := coverageOf([]storage.Distribution{d("smithery")}, nil)
	g := gapRegistries(c)
	if len(c.Kinds) != 1 || c.Kinds[0] != KindMCPServer || !g["mcp"] || !g["githubmcp"] || g["smithery"] {
		t.Fatalf("%+v", c)
	}
	for _, gap := range c.Gaps {
		if gap.Registry == "mcp" && gap.Priority != PriorityRecommended {
			t.Fatalf("the official registry is the recommended one: %+v", gap)
		}
	}
	if c := coverageOf([]storage.Distribution{d("mcp"), d("githubmcp"), d("smithery")}, nil); len(c.Gaps) != 0 || len(c.Present) != 3 {
		t.Fatalf("%+v", c)
	}
}
