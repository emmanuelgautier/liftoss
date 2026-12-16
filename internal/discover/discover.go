// SPDX-License-Identifier: AGPL-3.0-only

// Package discover detects the distribution channels of a repository: it
// reads manifests and build files (package.json, pyproject.toml, setup.cfg,
// setup.py, go.mod, Dockerfiles, .goreleaser.yaml, GitHub Actions
// workflows, .liftoss.yaml), asks ecosyste.ms which packages point at the
// repository, then checks each candidate on its registry so a package with
// the same name but another owner is not mistaken for the project's.
//
// Discovery only proposes: a maintainer accepts candidates before anything
// is tracked.
package discover

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/all"
	"github.com/emmanuelgautier/liftoss/internal/connectors/ecosystems"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
)

// Candidate is a proposed distribution.
type Candidate struct {
	Registry   string  `json:"registry"`
	Identifier string  `json:"identifier"`
	Confidence float64 `json:"confidence"`
	// Source is the file (or service) the candidate was found in.
	Source string `json:"source"`
	// Supported is false for registries without a connector yet.
	Supported    bool   `json:"supported"`
	Reason       string `json:"reason"`
	AlreadyAdded bool   `json:"already_added"`
}

// Result is a discovery report.
type Result struct {
	RepoURL       string      `json:"repo_url"`
	DefaultBranch string      `json:"default_branch"`
	Candidates    []Candidate `json:"candidates"`
	FilesChecked  []string    `json:"files_checked"`
	Warnings      []string    `json:"warnings"`
}

// Discoverer runs discovery. Registry checks and ecosyste.ms are skipped
// when Set (or Set.Ecosystems) is nil, e.g. offline.
type Discoverer struct {
	Set *all.Set
}

// maxWorkflows bounds the workflow files read.
const maxWorkflows = 15

// Repo discovers a GitHub repository through the GitHub API.
func (d *Discoverer) Repo(ctx context.Context, repoURL string) (Result, error) {
	owner, name, err := github.ParseRepoURL(repoURL)
	if err != nil {
		return Result{}, err
	}
	repo, err := d.Set.GitHub.GetRepo(ctx, owner+"/"+name)
	if err != nil {
		if errors.Is(err, connectors.ErrNotFound) {
			return Result{}, fmt.Errorf("%w: github.com/%s/%s (private repositories are not supported)", connectors.ErrNotFound, owner, name)
		}
		return Result{}, err
	}
	r := d.scan(ctx, GitHubFiles{Client: d.Set.GitHub, Repo: owner + "/" + name}, owner, name)
	r.DefaultBranch = repo.DefaultBranch
	return r, nil
}

// Local discovers a checkout on disk. repoURL may be empty; it is then
// read from .git/config.
func (d *Discoverer) Local(ctx context.Context, root, repoURL string) (Result, error) {
	if repoURL == "" {
		repoURL = OriginURL(root)
	}
	owner, name, err := github.ParseRepoURL(repoURL)
	if err != nil {
		return Result{}, fmt.Errorf("cannot tell which GitHub repository %s is (no github.com origin remote); pass --repo: %w", root, err)
	}
	return d.scan(ctx, LocalFiles{Root: root}, owner, name), nil
}

type scanner struct {
	d                       *Discoverer
	files                   Files
	owner, repo             string
	res                     Result
	byKey                   map[string]int
	dockerHint, dockerLogin bool
	ignore                  manifest.Manifest
}

func (d *Discoverer) scan(ctx context.Context, files Files, owner, repo string) Result {
	s := &scanner{d: d, files: files, owner: owner, repo: repo, byKey: map[string]int{},
		res: Result{RepoURL: "https://github.com/" + owner + "/" + repo, Candidates: []Candidate{}, FilesChecked: []string{}, Warnings: []string{}}}
	root, err := files.ListDir(ctx, "")
	if err != nil {
		s.warn("could not list the repository: %v", err)
		return s.res
	}
	has := map[string]bool{}
	for _, e := range root {
		has[e] = true
	}

	if has[manifest.FileName] {
		s.liftossManifest(ctx)
	}
	if has["package.json"] {
		if b := s.read(ctx, "package.json"); b != nil {
			name, private, workspaces := npmPackage(b)
			switch {
			case workspaces:
				s.warn("package.json declares workspaces: packages inside them are not scanned yet; list them in %s", manifest.FileName)
			case private:
			case name != "":
				s.add("npm", name, 0.8, "package.json", "name in package.json")
			}
		}
	}
	if has["pyproject.toml"] {
		if b := s.read(ctx, "pyproject.toml"); b != nil {
			if n := pyprojectName(b); n != "" {
				s.add("pypi", n, 0.8, "pyproject.toml", "project name in pyproject.toml")
			}
		}
	}
	if has["setup.cfg"] {
		if b := s.read(ctx, "setup.cfg"); b != nil {
			if n := setupCfgName(b); n != "" {
				s.add("pypi", n, 0.8, "setup.cfg", "metadata name in setup.cfg")
			}
		}
	}
	if has["setup.py"] {
		if b := s.read(ctx, "setup.py"); b != nil {
			if n := setupPyName(b); n != "" {
				s.add("pypi", n, 0.6, "setup.py", "name= in setup.py")
			}
		}
	}
	if has["Cargo.toml"] {
		if b := s.read(ctx, "Cargo.toml"); b != nil {
			if n := cargoName(b); n != "" {
				s.add(string(connectors.Crates), n, 0.8, "Cargo.toml", "package name in Cargo.toml")
			}
		}
	}
	for _, p := range []string{"snapcraft.yaml", ".snapcraft.yaml", "snap/snapcraft.yaml"} {
		dir, _, nested := strings.Cut(p, "/")
		if (nested && has[dir+"/"]) || (!nested && has[p]) {
			if b := s.read(ctx, p); b != nil {
				if n := snapName(b); n != "" {
					s.add(string(connectors.Snapcraft), n, 0.8, p, "snap name in "+p)
				}
				break
			}
		}
	}
	if has["server.json"] {
		if b := s.read(ctx, "server.json"); b != nil {
			if n := mcpServerName(b); n != "" {
				s.add(string(connectors.MCP), n, 0.9, "server.json", "server name in server.json")
			}
		}
	}
	if has["go.mod"] {
		if b := s.read(ctx, "go.mod"); b != nil {
			if m := goModule(b); m != "" {
				s.add("go", m, 0.8, "go.mod", "module path in go.mod")
			}
		}
	}
	for _, f := range []string{"Dockerfile", "Containerfile", ".docker/", "docker/"} {
		if has[f] {
			s.dockerHint = true
			s.res.FilesChecked = append(s.res.FilesChecked, strings.TrimSuffix(f, "/"))
		}
	}
	for _, f := range []string{".goreleaser.yaml", ".goreleaser.yml", "goreleaser.yaml", "goreleaser.yml"} {
		if has[f] {
			s.goreleaser(ctx, f)
			break
		}
	}
	s.packaging(ctx, has)
	if has[".github/"] {
		s.workflows(ctx)
	}
	s.ecosystems(ctx)
	s.probeDockerHub(ctx)
	s.verifyOnRegistries(ctx)
	s.finish()
	return s.res
}

func (s *scanner) warn(format string, a ...any) {
	s.res.Warnings = append(s.res.Warnings, fmt.Sprintf(format, a...))
}

func (s *scanner) read(ctx context.Context, path string) []byte {
	b, err := s.files.ReadFile(ctx, path)
	if err != nil {
		if !errors.Is(err, connectors.ErrNotFound) {
			s.warn("could not read %s: %v", path, err)
		}
		return nil
	}
	s.res.FilesChecked = append(s.res.FilesChecked, path)
	return b
}

// add records a candidate, or raises the confidence of an existing one
// found in another place.
func (s *scanner) add(registry, id string, confidence float64, source, reason string) {
	supported := connectors.IsSupported(registry)
	if supported {
		norm, err := connectors.NormalizeIdentifier(connectors.Registry(registry), id)
		if err != nil {
			s.warn("%s: %q is not a valid %s name", source, id, registry)
			return
		}
		id = norm
	}
	key := registry + ":" + strings.ToLower(id)
	if i, ok := s.byKey[key]; ok {
		c := &s.res.Candidates[i]
		c.Confidence = min(0.99, max(c.Confidence, confidence)+0.1)
		if !strings.Contains(c.Source, source) {
			c.Source += ", " + source
		}
		return
	}
	s.byKey[key] = len(s.res.Candidates)
	if !supported && reason != "" {
		reason += "; no connector for this registry yet"
	}
	s.res.Candidates = append(s.res.Candidates, Candidate{
		Registry: registry, Identifier: id, Confidence: confidence, Source: source, Supported: supported, Reason: reason,
	})
}

func (s *scanner) liftossManifest(ctx context.Context) {
	b := s.read(ctx, manifest.FileName)
	if b == nil {
		return
	}
	m, issues, err := manifest.Parse(b)
	if err != nil {
		s.warn("%s: %v", manifest.FileName, err)
		return
	}
	for _, i := range issues {
		s.warn("%s: %s", manifest.FileName, i)
	}
	s.ignore = m
	for _, d := range m.Distributions {
		s.add(d.Registry, d.Name, 1, manifest.FileName, "declared in "+manifest.FileName)
	}
}

func (s *scanner) goreleaser(ctx context.Context, path string) {
	b := s.read(ctx, path)
	if b == nil {
		return
	}
	g, err := parseGoreleaser(b)
	if err != nil {
		s.warn("%s: %v", path, err)
		return
	}
	project := g.ProjectName
	if project == "" {
		project = s.repo
	}
	for _, raw := range g.images() {
		s.dockerHint = true
		s.addImage(raw, project, path, 0.9)
	}
	pick := func(n named) string {
		switch {
		case n.Name != "":
			return n.Name
		case n.PackageName != "":
			return n.PackageName
		}
		return project
	}
	for _, x := range []struct {
		registry string
		entries  []named
	}{
		{"homebrew", append(g.Brews, g.HomebrewCasks...)}, {"scoop", g.Scoops}, {"snapcraft", g.Snapcrafts},
		{"chocolatey", g.Chocolateys}, {"winget", g.Winget}, {"aur", g.Aurs},
	} {
		for _, n := range x.entries {
			id := pick(n)
			switch {
			case x.registry == "homebrew" && n.Repository.Owner != "" && n.Repository.Name != "":
				id = n.Repository.Owner + "/" + strings.TrimPrefix(n.Repository.Name, "homebrew-") + "/" + id
			case x.registry == "scoop" && n.Repository.Owner != "" && n.Repository.Name != "":
				id = n.Repository.Owner + "/" + n.Repository.Name + "/" + id
			case x.registry == "winget":
				// The identifier in microsoft/winget-pkgs; `repository` is only
				// the fork the pull request comes from.
				switch {
				case n.PackageIdentifier != "":
					id = n.PackageIdentifier
				case n.Publisher != "":
					id = n.Publisher + "." + id
				}
			}
			if strings.Contains(id, "{{") {
				continue
			}
			s.add(x.registry, id, 0.85, path, "published by GoReleaser")
		}
	}
}

func (s *scanner) addImage(raw, project, source string, confidence float64) {
	ref, ok := resolveRef(raw, s.owner, s.repo, project)
	if !ok {
		return
	}
	switch ref.Host {
	case "":
		s.add(string(connectors.DockerHub), ref.Path, confidence, source, "image pushed to Docker Hub")
	case "ghcr.io":
		s.add("ghcr", ref.Path, confidence, source, "image pushed to GitHub Container Registry")
	case "quay.io":
		s.add("quay", ref.Path, confidence, source, "image pushed to Quay")
	}
}

func (s *scanner) workflows(ctx context.Context) {
	entries, err := s.files.ListDir(ctx, ".github/workflows")
	if err != nil {
		return
	}
	n := 0
	for _, e := range entries {
		if (!strings.HasSuffix(e, ".yml") && !strings.HasSuffix(e, ".yaml")) || n >= maxWorkflows {
			continue
		}
		n++
		path := ".github/workflows/" + e
		b := s.read(ctx, path)
		if b == nil {
			continue
		}
		refs, login := workflowImages(string(b))
		if login {
			s.dockerLogin = true
		}
		for _, r := range refs {
			s.addImage(r, s.repo, path, 0.75)
		}
	}
}

// ecosystems adds the packages ecosyste.ms knows were published from the
// repository.
func (s *scanner) ecosystems(ctx context.Context) {
	if s.d == nil || s.d.Set == nil || s.d.Set.Ecosystems == nil {
		return
	}
	pkgs, err := s.d.Set.Ecosystems.Lookup(ctx, s.res.RepoURL)
	if err != nil {
		s.warn("ecosyste.ms lookup failed: %v", err)
		return
	}
	for _, p := range pkgs {
		s.add(ecosystems.FromName(p.Registry.Name), p.Name, 0.75, "ecosyste.ms", "ecosyste.ms lists it as published from this repository")
	}
}

// probeDockerHub checks <owner>/<repo> on Docker Hub when nothing else
// named a Docker Hub image: release pipelines often push with a name built
// from secrets (e.g. a shared release action), which files cannot reveal.
func (s *scanner) probeDockerHub(ctx context.Context) {
	if s.d == nil || s.d.Set == nil {
		return
	}
	for _, c := range s.res.Candidates {
		if c.Registry == string(connectors.DockerHub) {
			return
		}
	}
	id := strings.ToLower(s.owner + "/" + s.repo)
	r, err := s.d.Set.DockerHub.GetRepository(ctx, id)
	if err != nil {
		if !errors.Is(err, connectors.ErrNotFound) && !errors.Is(err, connectors.ErrInvalidIdentifier) {
			s.warn("Docker Hub check failed: %v", err)
		}
		return
	}
	conf, reasons := 0.5, []string{"an image with the same name exists on Docker Hub"}
	if s.dockerHint {
		conf += 0.2
		reasons = append(reasons, "the repository has a Dockerfile")
	}
	if s.dockerLogin {
		conf += 0.15
		reasons = append(reasons, "a workflow logs in to Docker Hub")
	}
	if strings.Contains(strings.ToLower(r.FullDescription), "github.com/"+strings.ToLower(s.owner+"/"+s.repo)) {
		conf += 0.15
		reasons = append(reasons, "its description links to this repository")
	}
	s.add(string(connectors.DockerHub), id, min(conf, 0.95), "hub.docker.com", strings.Join(reasons, "; "))
}

// sourcesWithoutFiles are candidate sources that are not the repository's
// own files.
var sourcesWithoutFiles = map[string]bool{"ecosyste.ms": true, "hub.docker.com": true}

// fileEvidence reports whether a file of the repository names the candidate.
func fileEvidence(c *Candidate) bool {
	for _, src := range strings.Split(c.Source, ", ") {
		if !sourcesWithoutFiles[src] {
			return true
		}
	}
	return false
}

// pointsBack lists registries whose packages declare their source
// repository, so a package can be matched to this repository.
var pointsBack = map[string]bool{string(connectors.NPM): true, string(connectors.PyPI): true, string(connectors.Crates): true}

// verifyOnRegistries checks that candidates exist on their registry, and
// that npm, PyPI and crates.io packages point back at this repository.
// Existence alone only raises confidence when a file of the repository
// also names the package: the Go proxy serves any GitHub repository as a
// module, and ecosyste.ms lists every package that claims a repository.
func (s *scanner) verifyOnRegistries(ctx context.Context) {
	if s.d == nil || s.d.Set == nil {
		return
	}
	for i := range s.res.Candidates {
		c := &s.res.Candidates[i]
		var repoURL string
		var err error
		switch c.Registry {
		case "npm":
			repoURL, err = s.d.Set.NPM.Repository(ctx, c.Identifier)
		case "pypi":
			repoURL, err = s.d.Set.PyPI.Repository(ctx, c.Identifier)
		case string(connectors.Crates):
			var res connectors.Result
			if res, err = s.d.Set.Crates.Collect(ctx, connectors.Target{Identifier: c.Identifier}, nil); err == nil && res.Listing != nil {
				repoURL = res.Listing.RepositoryURL
			}
		case "go":
			_, _, err = s.d.Set.Go.Latest(ctx, c.Identifier)
		case string(connectors.DockerHub):
			if c.Source == "hub.docker.com" {
				continue // found by probing: already known to exist
			}
			_, err = s.d.Set.DockerHub.GetRepository(ctx, c.Identifier)
		case string(connectors.GHCR):
			err = s.d.Set.GHCR.Exists(ctx, c.Identifier)
		case string(connectors.Homebrew):
			err = s.d.Set.Homebrew.Exists(ctx, c.Identifier)
		default:
			conn := s.d.Set.Get(connectors.Registry(c.Registry))
			if conn == nil || c.Registry == string(connectors.GitHub) {
				continue
			}
			_, err = conn.Collect(ctx, connectors.Target{Identifier: c.Identifier}, nil)
		}
		switch {
		case errors.Is(err, connectors.ErrNotFound):
			// A distribution the maintainer declared keeps its confidence:
			// it may simply not be published yet.
			if !strings.Contains(c.Source, manifest.FileName) {
				c.Confidence = min(c.Confidence, 0.2)
			}
			c.Reason += "; not found on the registry (not published yet?)"
		case err != nil:
			s.warn("could not check %s %s: %v", c.Registry, c.Identifier, err)
		case !pointsBack[c.Registry] && !fileEvidence(c):
			c.Reason += "; exists on the registry, but no file of the repository names it"
		case c.Registry == "go":
			c.Confidence = max(c.Confidence, 0.95)
			c.Reason += "; available on proxy.golang.org"
		case !pointsBack[c.Registry]:
			c.Confidence = max(c.Confidence, 0.95)
			c.Reason += "; exists on the registry"
		default:
			o, n, perr := github.ParseRepoURL(repoURL)
			switch {
			case perr == nil && o == s.owner && n == s.repo && !fileEvidence(c):
				c.Confidence = min(c.Confidence, 0.75)
				c.Reason += "; it points back to this repository, but no file of the repository names it (a fork or a republish?)"
			case perr == nil && o == s.owner && n == s.repo:
				c.Confidence = max(c.Confidence, 0.95)
				c.Reason += "; the registry points back to this repository"
			case repoURL == "":
				c.Confidence = min(c.Confidence, 0.6)
				c.Reason += "; the package does not declare its repository"
			default:
				c.Confidence = min(c.Confidence, 0.3)
				c.Reason += "; the package on the registry points to another repository: " + repoURL
			}
		}
	}
}

func (s *scanner) finish() {
	kept := s.res.Candidates[:0]
	for _, c := range s.res.Candidates {
		if s.ignore.Ignored(c.Registry, c.Identifier) {
			continue
		}
		c.Confidence = float64(int(c.Confidence*100+0.5)) / 100
		kept = append(kept, c)
	}
	s.res.Candidates = kept
	sort.SliceStable(s.res.Candidates, func(i, j int) bool {
		a, b := s.res.Candidates[i], s.res.Candidates[j]
		if a.Supported != b.Supported {
			return a.Supported
		}
		return a.Confidence > b.Confidence
	})
}
