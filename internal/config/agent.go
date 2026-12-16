// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"errors"
	"regexp"
	"strings"
)

// AgentList is a curated list parsed from collectors.agent.extra_lists.
type AgentList struct {
	Repo, Path string
	Kinds      []string
}

var (
	agentRepoRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)
	agentPathRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

// ParseAgentList reads "owner/repo[:path][=kind,kind]".
func ParseAgentList(s string) (AgentList, error) {
	l := AgentList{Path: "README.md", Kinds: []string{"mcp", "skill", "plugin"}}
	rest, kinds, hasKinds := strings.Cut(strings.TrimSpace(s), "=")
	repo, path, hasPath := strings.Cut(rest, ":")
	if !agentRepoRe.MatchString(repo) {
		return l, errors.New("the repository must be owner/name")
	}
	l.Repo = repo
	if hasPath {
		if !agentPathRe.MatchString(path) || strings.Contains(path, "..") || strings.HasPrefix(path, "/") {
			return l, errors.New("the path is not valid")
		}
		l.Path = path
	}
	if hasKinds {
		l.Kinds = nil
		for _, k := range strings.Split(kinds, ",") {
			switch k = strings.TrimSpace(k); k {
			case "mcp", "skill", "plugin":
				l.Kinds = append(l.Kinds, k)
			default:
				return l, errors.New("kinds are mcp, skill and plugin")
			}
		}
	}
	return l, nil
}
