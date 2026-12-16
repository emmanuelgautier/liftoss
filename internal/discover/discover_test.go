// SPDX-License-Identifier: AGPL-3.0-only

package discover

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/connectors/chocolatey"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/crates"
	"github.com/emmanuelgautier/liftoss/internal/connectors/dockerhub"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ghcr"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/connectors/gomod"
	"github.com/emmanuelgautier/liftoss/internal/connectors/homebrew"
	"github.com/emmanuelgautier/liftoss/internal/connectors/npm"
	"github.com/emmanuelgautier/liftoss/internal/connectors/pypi"
	"github.com/emmanuelgautier/liftoss/internal/connectors/scoop"
	"github.com/emmanuelgautier/liftoss/internal/connectors/snapcraft"
	"github.com/emmanuelgautier/liftoss/internal/connectors/winget"
)

func fakeSet(t *testing.T, routes map[string]connectortest.Route) *all.Set {
	t.Helper()
	srv, hc := connectortest.New(t, routes)
	gh := github.New(hc, srv.URL, "")
	return &all.Set{
		GHCR: ghcr.New(hc, srv.URL), Homebrew: homebrew.New(hc, srv.URL, gh),
		Crates: crates.New(hc, srv.URL), Snapcraft: snapcraft.New(hc, srv.URL), Chocolatey: chocolatey.New(hc, srv.URL),
		Winget: winget.New(gh), Scoop: scoop.New(gh),
		HTTP: hc, GitHub: gh, NPM: npm.New(hc, srv.URL, srv.URL),
		PyPI: pypi.New(hc, srv.URL, srv.URL, false), DockerHub: dockerhub.New(hc, srv.URL),
		Go: gomod.New(hc, srv.URL), Ecosystems: ecosystems.New(hc, srv.URL),
	}
}

func find(r Result, registry, id string) *Candidate {
	for i, c := range r.Candidates {
		if c.Registry == registry && c.Identifier == id {
			return &r.Candidates[i]
		}
	}
	return nil
}

func TestWidget(t *testing.T) {
	set := fakeSet(t, map[string]connectortest.Route{
		"/github.com/acme/widget/@latest":                                                 {Body: `{"Version":"v0.10.0","Time":"2026-08-30T09:06:59Z"}`},
		"/v2/namespaces/acme/repositories/widget":                                         {Body: `{"name":"widget","namespace":"acme","pull_count":16301,"full_description":"See https://github.com/acme/widget"}`},
		"/api/v1/packages/lookup?repository_url=https%3A%2F%2Fgithub.com%2Facme%2Fwidget": {File: "../connectors/ecosystems/testdata/lookup.json"},
		"/token?service=ghcr.io&scope=repository%3Aacme%2Fwidget%3Apull":                  {Body: `{"token":"t"}`},
		"/v2/acme/widget/tags/list?n=1":                                                   {Body: `{"tags":["v0.10.0"]}`},
		"/repos/acme/homebrew-tap/contents/Casks/widget.rb":                               {File: "../connectors/homebrew/testdata/tap_widget.rb"},
		"/repos/acme/scoop-bucket/contents/widget.json":                                   {File: "../connectors/scoop/testdata/widget.json"},
		"/v2/snaps/info/widget":                                                                 {File: "../connectors/snapcraft/testdata/widget.json"},
	})
	r, err := (&Discoverer{Set: set}).Local(context.Background(), "testdata/widget", "https://github.com/acme/widget")
	if err != nil {
		t.Fatal(err)
	}
	g := find(r, "go", "github.com/acme/widget")
	if g == nil || g.Confidence < 0.95 || !g.Supported || !strings.Contains(g.Source, "go.mod") || !strings.Contains(g.Source, "ecosyste.ms") {
		t.Fatalf("go: %+v", g)
	}
	d := find(r, "dockerhub", "acme/widget")
	if d == nil || d.Confidence < 0.95 || d.Source != ".goreleaser.yaml" {
		t.Fatalf("dockerhub from dockers_v2: %+v (all: %+v)", d, r.Candidates)
	}
	for _, want := range [][2]string{{"ghcr", "acme/widget"}, {"homebrew", "acme/tap/widget"},
		{"scoop", "acme/scoop-bucket/widget"}, {"snapcraft", "widget"}} {
		c := find(r, want[0], want[1])
		if c == nil || !c.Supported || c.Confidence < 0.95 {
			t.Errorf("%s %s: %+v", want[0], want[1], c)
		}
	}
	// winget: the identifier comes from publisher + name; widget is not in
	// microsoft/winget-pkgs, so the candidate is kept with a low score.
	if c := find(r, "winget", "Acme.widget"); c == nil || !c.Supported || c.Confidence > 0.2 || !strings.Contains(c.Reason, "not found") {
		t.Errorf("winget: %+v", c)
	}
	for _, want := range [][2]string{{"aur", "widget-bin"}} {
		c := find(r, want[0], want[1])
		if c == nil || c.Supported {
			t.Errorf("%s %s: %+v", want[0], want[1], c)
		}
	}
	// scans.yml only *runs* ghcr.io images: they are not publications.
	for _, c := range r.Candidates {
		if strings.Contains(c.Identifier, "api-vulns-challenges") {
			t.Fatalf("image only run by a workflow reported as published: %+v", c)
		}
	}
	// Supported candidates come first.
	if !r.Candidates[0].Supported {
		t.Fatal("ordering")
	}
}

func TestPolyglot(t *testing.T) {
	set := fakeSet(t, map[string]connectortest.Route{
		"/@acme%2Fwidget":        {Body: `{"name":"@acme/widget","repository":{"url":"git+https://github.com/someone-else/widget.git"}}`},
		"/pypi/acme-widget/json": {Body: `{"info":{"name":"acme-widget","project_urls":{"Source":"https://github.com/acme/polyglot"}}}`},
	})
	r, err := (&Discoverer{Set: set}).Local(context.Background(), "testdata/polyglot", "https://github.com/acme/polyglot")
	if err != nil {
		t.Fatal(err)
	}
	if c := find(r, "npm", "@acme/widget"); c == nil || c.Confidence > 0.3 || !strings.Contains(c.Reason, "another repository") {
		t.Fatalf("an npm package pointing elsewhere must not look like ours: %+v", c)
	}
	if c := find(r, "pypi", "acme-widget"); c == nil || c.Confidence < 0.95 || !strings.Contains(c.Source, "setup.cfg") {
		t.Fatalf("pypi: %+v", c)
	}
	if c := find(r, "dockerhub", "acme/widget"); c == nil {
		t.Fatalf("metadata-action images: %+v", r.Candidates)
	}
	if c := find(r, "ghcr", "acme/polyglot"); c == nil {
		t.Fatalf("templated ghcr image: %+v", r.Candidates)
	}
	if c := find(r, "quay", "acme/widget"); c == nil {
		t.Fatalf("docker push: %+v", r.Candidates)
	}
	if c := find(r, "crates", "acme-widget"); c == nil || c.Source != "Cargo.toml" {
		t.Fatalf("Cargo.toml: %+v", r.Candidates)
	}
	if c := find(r, "snapcraft", "acme-widget"); c == nil || c.Source != "snap/snapcraft.yaml" {
		t.Fatalf("snapcraft.yaml: %+v", r.Candidates)
	}
	if c := find(r, "homebrew", "acme/tap/widget"); c == nil || c.Confidence != 1 {
		t.Fatalf(".liftoss.yaml: %+v", c)
	}
	for _, c := range r.Candidates {
		if c.Registry == "dockerhub" && strings.HasPrefix(c.Identifier, "postgres") {
			t.Fatal("docker run images are not publications")
		}
		if strings.Contains(c.Identifier, "type=") {
			t.Fatal("metadata-action rules are not images")
		}
	}
}

// A Docker Hub image no file names (pushed by a shared release action with
// a name built from secrets) is found by probing <owner>/<repo>.
func TestDockerHubProbe(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"Dockerfile":               "FROM scratch\n",
		".github/workflows/ci.yml": "steps:\n  - uses: org/releaser@v1\n    with:\n      dockerhub-username: ${{ secrets.DOCKERHUB_USERNAME }}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set := fakeSet(t, map[string]connectortest.Route{
		"/v2/namespaces/acme/repositories/tool": {Body: `{"name":"tool","namespace":"acme","full_description":"https://github.com/acme/tool"}`},
	})
	r, err := (&Discoverer{Set: set}).Local(context.Background(), dir, "https://github.com/Acme/Tool")
	if err != nil {
		t.Fatal(err)
	}
	c := find(r, "dockerhub", "acme/tool")
	if c == nil || c.Confidence < 0.95 || c.Source != "hub.docker.com" ||
		!strings.Contains(c.Reason, "Dockerfile") || !strings.Contains(c.Reason, "logs in to Docker Hub") {
		t.Fatalf("%+v", c)
	}
	// Without any Docker evidence the probe alone is a weak signal.
	empty := t.TempDir()
	r, err = (&Discoverer{Set: set}).Local(context.Background(), empty, "https://github.com/acme/tool")
	if err != nil {
		t.Fatal(err)
	}
	if c := find(r, "dockerhub", "acme/tool"); c == nil || c.Confidence > 0.7 {
		t.Fatalf("%+v", c)
	}
}

func TestOfflineDiscovery(t *testing.T) {
	r, err := (&Discoverer{}).Local(context.Background(), "testdata/widget", "https://github.com/acme/widget")
	if err != nil {
		t.Fatal(err)
	}
	if c := find(r, "go", "github.com/acme/widget"); c == nil || c.Confidence != 0.8 {
		t.Fatalf("without network, file evidence alone: %+v", c)
	}
}

func TestLocalFilesConfinement(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "go.mod")); err != nil {
		t.Skip("symlinks unsupported")
	}
	l := LocalFiles{Root: dir}
	if _, err := l.ReadFile(context.Background(), "go.mod"); err == nil {
		t.Fatal("a symlink out of the checkout must not be followed")
	}
	if _, err := l.ReadFile(context.Background(), "../secret"); err == nil {
		t.Fatal("paths with .. must be rejected")
	}
}

func TestResolveRef(t *testing.T) {
	for raw, want := range map[string]string{
		"acme/widget:{{ .Version }}":         "/acme/widget",
		"docker.io/acme/x:latest":                   "/acme/x",
		"ghcr.io/{{ .ProjectName }}/x:v1":           "ghcr.io/proj/x",
		"ghcr.io/${{ github.repository }}":          "ghcr.io/o/r",
		"${{ secrets.DOCKERHUB_USERNAME }}/widget": "",
		"type=semver,pattern={{version}}":           "",
		"postgres":                                  "",
	} {
		ref, ok := resolveRef(raw, "o", "r", "proj")
		got := ""
		if ok {
			got = ref.Host + "/" + ref.Path
		}
		if got != want {
			t.Errorf("%q: got %q want %q", raw, got, want)
		}
	}
}

func TestCargoName(t *testing.T) {
	for doc, want := range map[string]string{
		"[package]\nname = \"a\"":                  "a",
		"[package]\nname = \"a\"\npublish = false": "",
		"[package]\nname = \"a\"\npublish = []":    "",
		"[workspace]\nmembers = [\"x\"]":           "",
	} {
		if got := cargoName([]byte(doc)); got != want {
			t.Errorf("%q: %q", doc, got)
		}
	}
}

// ecosyste.ms lists every package that claims a repository, and the Go
// proxy serves any GitHub repository as a module: without a file of the
// repository naming them, such candidates are not boosted.
func TestEcosystemsOnlyCandidatesAreNotBoosted(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]\nname = \"serde_yaml\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	set := fakeSet(t, map[string]connectortest.Route{
		"/api/v1/packages/lookup?repository_url=https%3A%2F%2Fgithub.com%2Fdtolnay%2Fserde-yaml": {Body: `[
			{"name":"serde_yaml","registry":{"name":"crates.io"}},
			{"name":"mk_ext_serde_yaml","registry":{"name":"crates.io"}},
			{"name":"github.com/dtolnay/serde-yaml","registry":{"name":"proxy.golang.org"}}]`},
		"/api/v1/crates/serde_yaml":                  {Body: `{"crate":{"name":"serde_yaml","repository":"https://github.com/dtolnay/serde-yaml"},"versions":[]}`},
		"/api/v1/crates/serde_yaml/downloads":        {Body: `{}`},
		"/api/v1/crates/mk_ext_serde_yaml":           {Body: `{"crate":{"name":"mk_ext_serde_yaml","repository":"https://github.com/dtolnay/serde-yaml"},"versions":[]}`},
		"/api/v1/crates/mk_ext_serde_yaml/downloads": {Body: `{}`},
		"/github.com/dtolnay/serde-yaml/@latest":     {Body: `{"Version":"v0.0.0-20240101000000-abcdef123456"}`},
	})
	r, err := (&Discoverer{Set: set}).Local(context.Background(), dir, "https://github.com/dtolnay/serde-yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c := find(r, "crates", "serde_yaml"); c == nil || c.Confidence < 0.95 {
		t.Fatalf("named in Cargo.toml and pointing back: %+v", c)
	}
	if c := find(r, "crates", "mk_ext_serde_yaml"); c == nil || c.Confidence > 0.75 || !strings.Contains(c.Reason, "republish") {
		t.Fatalf("republished crate: %+v", c)
	}
	if c := find(r, "go", "github.com/dtolnay/serde-yaml"); c == nil || c.Confidence > 0.75 {
		t.Fatalf("no go.mod: %+v", c)
	}
}

// A relative root such as "." (the usual `liftoss discover .`) must work.
func TestLocalFilesRelativeRoot(t *testing.T) {
	t.Chdir("testdata/widget")
	b, err := LocalFiles{Root: "."}.ReadFile(context.Background(), "go.mod")
	if err != nil || len(b) == 0 {
		t.Fatalf("%v", err)
	}
	if _, err := (LocalFiles{Root: "."}).ReadFile(context.Background(), "../polyglot/package.json"); err == nil {
		t.Fatal("still confined")
	}
}

func TestPackagingFiles(t *testing.T) {
	r, err := (&Discoverer{}).Local(context.Background(), "testdata/packaging", "https://github.com/acme/widget")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct {
		registry, id, source string
		supported            bool
	}{
		{"chocolatey", "widget", "chocolatey/widget.nuspec", true},
		{"winget", "Acme.Widget", "winget/Acme.Widget.installer.yaml", true},
		{"scoop", "acme/widget/widget", "bucket/widget.json", true},
		// A .nuspec at the root is more likely a NuGet library.
		{"nuget", "acme.widget.lib", "widget.nuspec", true},
		{"helm", "widget", "Chart.yaml", false},
		{"helm", "widget-agent", "charts/widget-agent/Chart.yaml", false},
	} {
		c := find(r, w.registry, w.id)
		if c == nil || c.Supported != w.supported || c.Source != w.source {
			t.Errorf("%s %s: %+v", w.registry, w.id, c)
		}
	}
	// A dependency of the chart is not a chart of the project.
	if find(r, "helm", "postgresql") != nil {
		t.Error("a chart dependency was proposed")
	}
	if c := find(r, "helm", "widget"); c != nil && !strings.Contains(c.Reason, "no connector") {
		t.Errorf("an unsupported registry must say so: %q", c.Reason)
	}
}

func TestPackagingParsers(t *testing.T) {
	if nuspecID([]byte(`<package><metadata><id> Spaced </id></metadata></package>`)) != "Spaced" || nuspecID([]byte("not xml")) != "" || nuspecID(nil) != "" {
		t.Error("nuspecID")
	}
	if wingetIdentifier([]byte("PackageIdentifier: \"Acme.Widget\"\n")) != "Acme.Widget" || wingetIdentifier([]byte("PackageName: x")) != "" {
		t.Error("wingetIdentifier")
	}
	for in, want := range map[string]bool{
		`{"version":"1","url":"u"}`: true, `{"version":"1","architecture":{"64bit":{}}}`: true,
		`{"version":"1"}`: false, `{"name":"pkg","version":"1.0.0"}`: false, `nope`: false,
	} {
		if scoopManifest([]byte(in)) != want {
			t.Errorf("scoopManifest(%s) != %v", in, want)
		}
	}
	if helmChartName([]byte("apiVersion: v2\nname: a\nversion: 1\n")) != "a" ||
		helmChartName([]byte("apiVersion: v2\nname: '{{ .x }}'\nversion: 1\n")) != "" ||
		helmChartName([]byte("name: a\n")) != "" {
		t.Error("helmChartName")
	}
}

func TestAScoopBucketIsNotOneApp(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bucket"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"a", "b", "c", "d", "e", "f"} {
		if err := os.WriteFile(filepath.Join(dir, "bucket", app+".json"), []byte(`{"version":"1","url":"u"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := (&Discoverer{}).Local(context.Background(), dir, "https://github.com/acme/bucket")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Candidates) != 0 || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "is a bucket") {
		t.Fatalf("a bucket must warn and propose nothing: %+v", r)
	}
}
