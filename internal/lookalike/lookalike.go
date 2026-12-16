// SPDX-License-Identifier: AGPL-3.0-only

// Package lookalike generates the package names an attacker would register
// to catch mistyped installs (typosquatting): a dropped, doubled or swapped
// letter, another separator, a look-alike character, a common affix. The
// names are only candidates: whether one exists, and whose it is, is for the
// registry connectors and the security rules to say.
package lookalike

import (
	"regexp"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
)

// MaxCandidates bounds the lookups one check makes.
const MaxCandidates = 40

// Names shorter than this give mostly unrelated candidates.
const minLength = 4

var (
	separators = regexp.MustCompile(`[-_.]+`)
	// glyphs are letters and digits that look alike.
	glyphs = [][2]string{{"l", "1"}, {"o", "0"}, {"i", "1"}, {"rn", "m"}, {"vv", "w"}, {"i", "l"}}
	// suffixes and prefixes are the affixes people add or forget.
	suffixes = []string{"-mcp", "-mcp-server", "-server", "-cli", "-js", "-py", "-sdk", "-official"}
	prefixes = []string{"mcp-", "node-", "python-", "py-"}
)

// normalize is how a registry compares names.
func normalize(r connectors.Registry, s string) string {
	s = strings.ToLower(s)
	if r == connectors.PyPI {
		s = separators.ReplaceAllString(s, "-")
	}
	return s
}

// Candidates returns up to MaxCandidates look-alike names of name on a
// registry (npm or PyPI), most likely first, without the name itself.
func Candidates(r connectors.Registry, name string) []string {
	scope, base := "", name
	if r == connectors.NPM {
		if s, rest, ok := strings.Cut(name, "/"); ok && strings.HasPrefix(s, "@") {
			scope, base = s+"/", rest
		}
	}
	if len(base) < minLength {
		return nil
	}
	seen := map[string]bool{normalize(r, name): true}
	var classes [][]string
	add := func(class int, v string) {
		for len(classes) <= class {
			classes = append(classes, nil)
		}
		if v == "" || v == base {
			return
		}
		full := scope + v
		if k := normalize(r, full); !seen[k] {
			seen[k] = true
			classes[class] = append(classes[class], full)
		}
	}

	// 0: affixes added or removed.
	for _, s := range suffixes {
		if t, ok := strings.CutSuffix(base, s); ok {
			add(0, t)
		} else {
			add(0, base+s)
		}
	}
	for _, p := range prefixes {
		if t, ok := strings.CutPrefix(base, p); ok {
			add(0, t)
		} else {
			add(0, p+base)
		}
	}
	// 1: another separator, or none.
	for _, sep := range []string{"-", "_", "."} {
		for _, from := range []string{"-", "_", "."} {
			if from != sep && strings.Contains(base, from) {
				add(1, strings.ReplaceAll(base, from, sep))
			}
		}
	}
	add(1, separators.ReplaceAllString(base, ""))
	// 2: look-alike characters.
	for _, g := range glyphs {
		for _, pair := range [][2]string{{g[0], g[1]}, {g[1], g[0]}} {
			if i := strings.Index(base, pair[0]); i >= 0 {
				add(2, base[:i]+pair[1]+base[i+len(pair[0]):])
			}
		}
	}
	// 3: two letters swapped.
	for i := 0; i+1 < len(base); i++ {
		if base[i] != base[i+1] && isLetter(base[i]) && isLetter(base[i+1]) {
			add(3, base[:i]+string(base[i+1])+string(base[i])+base[i+2:])
		}
	}
	// 4: a letter dropped, 5: a letter doubled.
	for i := 0; i < len(base); i++ {
		if isLetter(base[i]) {
			add(4, base[:i]+base[i+1:])
			add(5, base[:i+1]+base[i:])
		}
	}

	var out []string
	for _, class := range classes {
		for _, c := range class {
			if len(out) == MaxCandidates {
				return out
			}
			// A name the registry would not accept cannot exist.
			if _, err := connectors.NormalizeIdentifier(r, c); err != nil {
				continue
			}
			out = append(out, c)
		}
	}
	return out
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }
