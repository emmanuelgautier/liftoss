// SPDX-License-Identifier: AGPL-3.0-only

package discover

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
)

// Packaging files a repository can carry for channels without a release
// tool: a .nuspec (Chocolatey, NuGet), winget and Scoop manifests, and a
// Helm Chart.yaml. They name what the project publishes; whether it is
// published is what the registry check decides.

// maxPackagingEntries bounds how many manifests are read per place, so a
// repository that is itself a catalogue (a Scoop bucket, a chart
// collection) does not cost hundreds of API calls.
const maxPackagingEntries = 5

// registryHelm has no connector yet: it is proposed as unsupported.
const registryHelm = "helm"

// registryNuGet is where a .nuspec at the root points.
const registryNuGet = string(connectors.NuGet)

// chocolateyDirs are the directories where a repository keeps its
// Chocolatey package; a .nuspec at the root is more likely a NuGet library.
var chocolateyDirs = []string{"chocolatey/", "choco/", ".chocolatey/"}

// wingetDirs hold the repository's own winget manifests.
var wingetDirs = []string{"winget/", ".winget/"}

// helmDirs hold one chart directly (chart/) or several (charts/<name>/).
var (
	helmSingleDirs = []string{"chart/"}
	helmMultiDirs  = []string{"charts/", "helm/"}
)

func (s *scanner) packaging(ctx context.Context, has map[string]bool) {
	s.nuspecs(ctx, has)
	s.wingetManifests(ctx, has)
	s.scoopManifests(ctx, has)
	s.helmCharts(ctx, has)
}

// entries lists a directory, and the entries that have one of the suffixes.
func (s *scanner) entries(ctx context.Context, dir string, suffixes ...string) []string {
	list, err := s.files.ListDir(ctx, strings.TrimSuffix(dir, "/"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range list {
		for _, suf := range suffixes {
			if strings.HasSuffix(e, suf) {
				out = append(out, e)
				break
			}
		}
	}
	return out
}

func (s *scanner) nuspecs(ctx context.Context, has map[string]bool) {
	for e := range has {
		if strings.HasSuffix(e, ".nuspec") {
			if id := nuspecID(s.read(ctx, e)); id != "" {
				s.add(registryNuGet, id, 0.7, e, "package id in "+e)
			}
		}
	}
	for _, dir := range chocolateyDirs {
		if !has[dir] {
			continue
		}
		for i, e := range s.entries(ctx, dir, ".nuspec") {
			if i >= maxPackagingEntries {
				break
			}
			if id := nuspecID(s.read(ctx, dir+e)); id != "" {
				s.add(string(connectors.Chocolatey), id, 0.8, dir+e, "package id in "+dir+e)
			}
		}
	}
}

func (s *scanner) wingetManifests(ctx context.Context, has map[string]bool) {
	for _, dir := range wingetDirs {
		if !has[dir] {
			continue
		}
		for i, e := range s.entries(ctx, dir, ".yaml", ".yml") {
			if i >= maxPackagingEntries {
				break
			}
			if id := wingetIdentifier(s.read(ctx, dir+e)); id != "" {
				s.add(string(connectors.Winget), id, 0.85, dir+e, "PackageIdentifier in "+dir+e)
				break // the files of one manifest share the identifier
			}
		}
	}
}

func (s *scanner) scoopManifests(ctx context.Context, has map[string]bool) {
	prefix := s.owner + "/" + s.repo + "/"
	if has["bucket/"] {
		apps := s.entries(ctx, "bucket/", ".json")
		if len(apps) > maxPackagingEntries {
			s.warn("bucket/ holds %d Scoop manifests, so this repository is a bucket, not one app: list the apps you publish in %s", len(apps), "the .liftoss.yaml distributions")
		} else {
			for _, e := range apps {
				if scoopManifest(s.read(ctx, "bucket/"+e)) {
					s.add(string(connectors.Scoop), prefix+strings.TrimSuffix(e, ".json"), 0.85, "bucket/"+e, "Scoop manifest in bucket/")
				}
			}
		}
	}
	// A manifest named after the repository at its root.
	root := s.repo + ".json"
	if has[root] && scoopManifest(s.read(ctx, root)) {
		s.add(string(connectors.Scoop), prefix+s.repo, 0.8, root, "Scoop manifest at the repository root")
	}
}

func (s *scanner) helmCharts(ctx context.Context, has map[string]bool) {
	chart := func(dir string) {
		if name := helmChartName(s.read(ctx, dir+"Chart.yaml")); name != "" {
			s.add(registryHelm, name, 0.7, dir+"Chart.yaml", "chart name in "+dir+"Chart.yaml")
		}
	}
	if has["Chart.yaml"] {
		chart("")
	}
	for _, d := range helmSingleDirs {
		if has[d] {
			chart(d)
		}
	}
	for _, d := range helmMultiDirs {
		if !has[d] {
			continue
		}
		sub := s.entries(ctx, d, "/")
		if len(sub) > maxPackagingEntries {
			s.warn("%s holds %d directories: charts in it are not all scanned; list them in the .liftoss.yaml distributions", d, len(sub))
			sub = sub[:maxPackagingEntries]
		}
		for _, e := range sub {
			chart(d + e)
		}
	}
}

// nuspecID reads <metadata><id> from a .nuspec.
func nuspecID(b []byte) string {
	var n struct {
		ID string `xml:"metadata>id"`
	}
	if b == nil || xml.Unmarshal(b, &n) != nil {
		return ""
	}
	return strings.TrimSpace(n.ID)
}

var wingetIDRe = regexp.MustCompile(`(?m)^PackageIdentifier:\s*['"]?([A-Za-z0-9][A-Za-z0-9._+-]*)`)

// wingetIdentifier reads PackageIdentifier from a winget manifest file.
func wingetIdentifier(b []byte) string {
	if m := wingetIDRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

// scoopManifest reports whether b is a Scoop app manifest: a version and
// something to install (a url, per-architecture urls or a bin).
func scoopManifest(b []byte) bool {
	var m struct {
		Version      string          `json:"version"`
		URL          json.RawMessage `json:"url"`
		Architecture json.RawMessage `json:"architecture"`
		Bin          json.RawMessage `json:"bin"`
	}
	if b == nil || json.Unmarshal(b, &m) != nil || m.Version == "" {
		return false
	}
	return len(m.URL) > 0 || len(m.Architecture) > 0 || len(m.Bin) > 0
}

// helmChartName reads the chart name from a Chart.yaml. Templates in the
// name ({{ ... }}) are skipped.
func helmChartName(b []byte) string {
	var c struct {
		APIVersion string `yaml:"apiVersion"`
		Name       string `yaml:"name"`
		Version    string `yaml:"version"`
	}
	if b == nil || yaml.Unmarshal(b, &c) != nil || c.APIVersion == "" || c.Version == "" || strings.Contains(c.Name, "{{") {
		return ""
	}
	return c.Name
}
