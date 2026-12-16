// SPDX-License-Identifier: AGPL-3.0-only

// Package version compares release versions across registries, which spell
// the same release differently ("v1.2.3" on GitHub and Go, "1.2.3" on npm,
// PyPI and Docker tags).
package version

import (
	"strconv"
	"strings"
)

// V is a parsed version. Only numeric dot-separated cores are understood;
// anything after "-" or "+" is the prerelease/build part.
type V struct {
	Parts []int
	Pre   string
	Raw   string
}

// Parse reads v. ok is false when v has no numeric core (e.g. "latest").
func Parse(v string) (V, bool) {
	raw := v
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	core, pre, _ := strings.Cut(v, "-")
	if core == "" {
		return V{}, false
	}
	var parts []int
	for _, p := range strings.Split(core, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return V{}, false
		}
		parts = append(parts, n)
	}
	if len(parts) > 4 {
		return V{}, false
	}
	return V{Parts: parts, Pre: pre, Raw: raw}, true
}

// IsStable reports whether v parses and has no prerelease part.
func IsStable(v string) bool {
	p, ok := Parse(v)
	return ok && p.Pre == ""
}

// Compare returns -1, 0 or 1. Missing parts count as 0 (1.2 == 1.2.0); a
// prerelease sorts before its release.
func Compare(a, b V) int {
	n := max(len(a.Parts), len(b.Parts))
	for i := range n {
		x, y := at(a.Parts, i), at(b.Parts, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case a.Pre == b.Pre:
		return 0
	case a.Pre == "":
		return 1
	case b.Pre == "":
		return -1
	case a.Pre < b.Pre:
		return -1
	default:
		return 1
	}
}

func at(p []int, i int) int {
	if i < len(p) {
		return p[i]
	}
	return 0
}

// Same reports whether a and b name the same release ("v1.2.3" == "1.2.3").
func Same(a, b string) bool {
	x, ok1 := Parse(a)
	y, ok2 := Parse(b)
	if !ok1 || !ok2 {
		return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
	}
	return Compare(x, y) == 0
}

// IsRelease reports whether v is a stable version with at least
// major.minor.patch, which leaves out floating tags such as "v1" or "1.2".
func IsRelease(v string) bool {
	p, ok := Parse(v)
	return ok && p.Pre == "" && len(p.Parts) >= 3
}

// Latest returns the highest stable version in vs ("" if none). Between
// equal versions it prefers the most specific spelling ("1.2.0" over "1.2").
func Latest(vs []string) string {
	var best V
	found := false
	for _, s := range vs {
		p, ok := Parse(s)
		if !ok || p.Pre != "" {
			continue
		}
		if c := Compare(p, best); !found || c > 0 || (c == 0 && len(p.Parts) > len(best.Parts)) {
			best, found = p, true
		}
	}
	return best.Raw
}
