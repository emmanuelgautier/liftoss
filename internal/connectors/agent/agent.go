// SPDX-License-Identifier: AGPL-3.0-only

// Package agent reads what makes a project findable and installable by AI
// agents: the files it ships for them (AGENTS.md, llms.txt, SKILL.md, a
// plugin marketplace), whether curated lists and Context7 mention it, and
// how many repositories reference it in the configuration files agents
// read. Everything comes from public data: the GitHub API (code search
// needs a token), the lists' own files and Context7's search. Nothing here
// runs a server or scrapes a page. See docs/connectors/agent.md.
package agent

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// Kinds of agent project.
const (
	KindMCP    = "mcp"
	KindSkill  = "skill"
	KindPlugin = "plugin"
)

// Context7URL is Context7's public site, whose search API tells whether a
// repository is indexed.
const Context7URL = "https://context7.com"

// List is a curated, GitHub-hosted index (an "awesome" list or a plugin
// marketplace) whose file is read to see whether a project is mentioned.
type List struct {
	Name string `json:"name"`
	Repo string `json:"repo"`
	Path string `json:"path"`
	// Kinds are the project kinds the list is for.
	Kinds []string `json:"kinds"`
}

// URL is the list's page on GitHub.
func (l List) URL() string { return "https://github.com/" + l.Repo }

// readme is the file most lists are written in.
const readme = "README.md"

// DefaultLists are the lists checked unless the operator sets others.
func DefaultLists() []List {
	return []List{
		{Name: "awesome-mcp-servers (punkpeye)", Repo: "punkpeye/awesome-mcp-servers", Path: readme, Kinds: []string{KindMCP}},
		{Name: "awesome-mcp-servers (wong2)", Repo: "wong2/awesome-mcp-servers", Path: readme, Kinds: []string{KindMCP}},
		{Name: "awesome-mcp-servers (appcypher)", Repo: "appcypher/awesome-mcp-servers", Path: readme, Kinds: []string{KindMCP}},
		{Name: "awesome-claude-skills (travisvn)", Repo: "travisvn/awesome-claude-skills", Path: readme, Kinds: []string{KindSkill}},
		{Name: "awesome-agent-skills (VoltAgent)", Repo: "VoltAgent/awesome-agent-skills", Path: readme, Kinds: []string{KindSkill}},
		{Name: "awesome-claude-code (hesreallyhim)", Repo: "hesreallyhim/awesome-claude-code", Path: readme, Kinds: []string{KindSkill, KindPlugin}},
		{Name: "Claude Code official plugin marketplace", Repo: "anthropics/claude-plugins-official", Path: ".claude-plugin/marketplace.json", Kinds: []string{KindPlugin}},
	}
}

// Config configures the client.
type Config struct {
	Lists       []List
	Context7URL string
	// Usage turns the code search on (it also needs a GitHub token).
	Usage bool
}

// Client reads agent-related facts.
type Client struct {
	gh   *github.Client
	http *httpx.Client
	cfg  Config

	mu    sync.Mutex
	cache map[string]cachedText
}

type cachedText struct {
	text    string
	at      time.Time
	missing bool
}

// listTTL is how long a downloaded list is reused by other projects.
const listTTL = 6 * time.Hour

// New builds a Client. A zero Config uses the default lists and Context7.
func New(gh *github.Client, c *httpx.Client, cfg Config) *Client {
	if cfg.Context7URL == "" {
		cfg.Context7URL = Context7URL
	}
	cfg.Context7URL = strings.TrimRight(cfg.Context7URL, "/")
	return &Client{gh: gh, http: c, cfg: cfg, cache: map[string]cachedText{}}
}

// Hosts lists the hosts the client calls besides GitHub's.
func Hosts(context7URL string) []string {
	if context7URL == "" {
		context7URL = Context7URL
	}
	u, err := url.Parse(context7URL)
	if err != nil {
		return nil
	}
	return []string{u.Hostname()}
}

// UsageEnabled reports whether code search will run.
func (c *Client) UsageEnabled() bool { return c.cfg.Usage && c.gh.HasToken() }

// ListResult is one curated list's answer.
type ListResult struct {
	Name  string   `json:"name"`
	URL   string   `json:"url"`
	Kinds []string `json:"kinds"`
	// Found: the project is mentioned. Error is set when the list could
	// not be read: it says nothing about the project.
	Found bool   `json:"found"`
	Error string `json:"error,omitempty"`
}

// Context7 is whether Context7's search finds the repository.
type Context7 struct {
	// Checked is false when the lookup failed (unknown, not "not indexed").
	Checked    bool    `json:"checked"`
	Indexed    bool    `json:"indexed"`
	ID         string  `json:"id,omitempty"`
	Snippets   int     `json:"snippets,omitempty"`
	TrustScore float64 `json:"trust_score,omitempty"`
}

// Facts is what Probe found; it is stored in the GitHub listing
// (extra.agent) and read by the listing rules.
type Facts struct {
	// Kinds the project is: mcp, skill, plugin.
	Kinds []string `json:"kinds"`
	// Files that exist (by canonical name): AGENTS.md, CLAUDE.md, llms.txt,
	// SKILL.md, server.json, plugin.json, marketplace.json.
	Files      map[string]bool `json:"files"`
	SkillNames []string        `json:"skill_names,omitempty"`
	// TreeTruncated: GitHub cut the file tree, so a missing file is unknown.
	TreeTruncated bool         `json:"tree_truncated,omitempty"`
	Lists         []ListResult `json:"lists,omitempty"`
	Context7      *Context7    `json:"context7,omitempty"`
}

// Input is what a probe needs about the project.
type Input struct {
	// Repo is "owner/name".
	Repo string
	// MCPListed: the project is tracked on an MCP registry or directory.
	MCPListed bool
}

// Probe reads the repository's tree, checks the curated lists for its kinds
// and Context7. ok is false when the project is not an agent project (no
// MCP listing, server.json, SKILL.md or plugin file): then nothing else is
// fetched.
func (c *Client) Probe(ctx context.Context, in Input) (Facts, bool, error) {
	paths, truncated, err := c.gh.Tree(ctx, in.Repo)
	if err != nil {
		return Facts{}, false, err
	}
	f := Classify(paths, in.MCPListed)
	f.TreeTruncated = truncated
	if len(f.Kinds) == 0 {
		return f, false, nil
	}
	for _, l := range c.cfg.Lists {
		if !overlaps(l.Kinds, f.Kinds) {
			continue
		}
		f.Lists = append(f.Lists, c.checkList(ctx, l, in.Repo))
	}
	f.Context7 = c.context7(ctx, in.Repo)
	return f, true, nil
}

func overlaps(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// ignoredDirs hold files that are not the project's own deliverables: its
// development setup, fixtures and vendored code.
var ignoredDirs = map[string]bool{
	".claude": true, ".cursor": true, ".github": true, ".codex": true, ".gemini": true, ".agents": true,
	"node_modules": true, "vendor": true, "testdata": true, "test": true, "tests": true, "fixtures": true, "examples": true,
}

const maxSkillNames = 20

// Classify reads a repository's file list: the agent files it ships and the
// kinds of project it is. mcpListed adds the mcp kind for projects tracked
// on an MCP registry.
func Classify(paths []string, mcpListed bool) Facts {
	f := Facts{Files: map[string]bool{}}
	kinds := map[string]bool{}
	if mcpListed {
		kinds[KindMCP] = true
	}
	seenSkill := map[string]bool{}
	for _, p := range paths {
		base := path.Base(p)
		top := strings.SplitN(p, "/", 2)[0]
		switch {
		case p == "AGENTS.md" || p == "CLAUDE.md":
			f.Files[p] = true
		case base == "llms.txt" && !ignoredDirs[top]:
			f.Files["llms.txt"] = true
		case p == "server.json":
			f.Files["server.json"], kinds[KindMCP] = true, true
		case p == ".claude-plugin/plugin.json":
			f.Files["plugin.json"], kinds[KindPlugin] = true, true
		case p == ".claude-plugin/marketplace.json":
			f.Files["marketplace.json"], kinds[KindPlugin] = true, true
		case base == "SKILL.md" && !ignoredDirs[top]:
			f.Files["SKILL.md"], kinds[KindSkill] = true, true
			name := path.Base(path.Dir(p))
			if name == "." || name == "/" {
				name = ""
			}
			if name != "" && !seenSkill[name] && len(f.SkillNames) < maxSkillNames {
				seenSkill[name] = true
				f.SkillNames = append(f.SkillNames, name)
			}
		}
	}
	for _, k := range []string{KindMCP, KindSkill, KindPlugin} {
		if kinds[k] {
			f.Kinds = append(f.Kinds, k)
		}
	}
	return f
}

func (c *Client) checkList(ctx context.Context, l List, repo string) ListResult {
	r := ListResult{Name: l.Name, URL: l.URL(), Kinds: l.Kinds}
	text, err := c.listText(ctx, l)
	if err != nil {
		r.Error = "could not be read"
		return r
	}
	r.Found = Mentions(text, repo)
	return r
}

func (c *Client) listText(ctx context.Context, l List) (string, error) {
	key := strings.ToLower(l.Repo) + "\x00" + l.Path
	c.mu.Lock()
	if e, ok := c.cache[key]; ok && time.Since(e.at) < listTTL {
		c.mu.Unlock()
		if e.missing {
			return "", connectors.ErrNotFound
		}
		return e.text, nil
	}
	c.mu.Unlock()
	b, err := c.gh.ReadFile(ctx, l.Repo, l.Path)
	if err != nil && !errors.Is(err, connectors.ErrNotFound) {
		return "", err
	}
	e := cachedText{text: string(b), at: time.Now(), missing: err != nil}
	c.mu.Lock()
	c.cache[key] = e
	c.mu.Unlock()
	if e.missing {
		return "", connectors.ErrNotFound
	}
	return e.text, nil
}

// Mentions reports whether text names the repository ("owner/name"): as a
// github.com link or as a quoted or bracketed reference (a marketplace
// entry). The match is on whole names: "acme/widget" is not in
// "acme/widget-cli" or "acme/widget.js".
func Mentions(text, repo string) bool {
	text, repo = strings.ToLower(text), strings.ToLower(repo)
	if repo == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(text[from:], repo)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(repo)
		from = end
		if end < len(text) {
			next := text[end]
			if isNameChar(next) {
				continue
			}
			if next == '.' && end+1 < len(text) && isNameChar(text[end+1]) && !strings.HasPrefix(text[end:], ".git") {
				continue
			}
		}
		if i == 0 {
			return true
		}
		switch text[i-1] {
		case '/':
			if strings.HasSuffix(text[:i], "github.com/") {
				return true
			}
		case '"', '\'', ' ', '\t', '\n', '(', '[', '`', ':', '<', '=':
			return true
		}
	}
}

func isNameChar(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

type context7Result struct {
	ID       string  `json:"id"`
	Snippets int     `json:"totalSnippets"`
	Trust    float64 `json:"trustScore"`
}

// context7 asks Context7's public search for the repository, by its name
// and then by "owner name". An answer without the repository only means
// the search did not return it.
func (c *Client) context7(ctx context.Context, repo string) *Context7 {
	owner, name, ok := strings.Cut(strings.ToLower(repo), "/")
	if !ok {
		return nil
	}
	want := "/" + owner + "/" + name
	out := &Context7{}
	for _, q := range []string{name, owner + " " + name} {
		var res struct {
			Results []context7Result `json:"results"`
		}
		if err := connectors.GetJSON(ctx, c.http, c.cfg.Context7URL+"/api/v1/search?query="+url.QueryEscape(q), nil, &res); err != nil {
			continue // an error says nothing about the repository
		}
		out.Checked = true
		for _, r := range res.Results {
			if strings.ToLower(r.ID) == want {
				return &Context7{Checked: true, Indexed: true, ID: r.ID, Snippets: r.Snippets, TrustScore: r.Trust}
			}
		}
	}
	if !out.Checked {
		return &Context7{}
	}
	return out
}
