// SPDX-License-Identifier: AGPL-3.0-only

// Package apikey generates and recognizes liftoss API keys.
//
// A key looks like lft_<43 base64url chars> (32 random bytes). The prefix
// makes leaked keys recognizable by secret scanners. Only the SHA-256 of the
// whole key is stored; Prefix (the first 12 characters) is kept to tell keys
// apart in listings and is not enough to use the key.
package apikey

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
)

// Prefix starts every liftoss API key.
const Prefix = "lft_"

const displayLen = 12

// Scopes an API key can carry.
const (
	ScopeRead  = "read"  // read projects and metrics (acts as viewer)
	ScopeWrite = "write" // manage projects and distributions (acts as maintainer)
	ScopeMCP   = "mcp"   // use the MCP server
)

// AllScopes lists every valid scope.
var AllScopes = []string{ScopeRead, ScopeWrite, ScopeMCP}

// Generated is a new key. Raw is shown once and never stored.
type Generated struct {
	Raw     string
	Display string
	Hash    []byte
}

// New generates a key.
func New() (Generated, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Generated{}, err
	}
	raw := Prefix + base64.RawURLEncoding.EncodeToString(b)
	return Generated{Raw: raw, Display: raw[:displayLen], Hash: Hash(raw)}, nil
}

// Hash is how a key is looked up.
func Hash(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// Looks reports whether s has the shape of a liftoss key.
func Looks(s string) bool {
	return strings.HasPrefix(s, Prefix) && len(s) == len(Prefix)+43
}

// ValidateScopes checks a requested scope list.
func ValidateScopes(scopes []string) error {
	if len(scopes) == 0 {
		return fmt.Errorf("apikey: at least one scope is required (%s)", strings.Join(AllScopes, ", "))
	}
	for _, s := range scopes {
		if !slices.Contains(AllScopes, s) {
			return fmt.Errorf("apikey: unknown scope %q (want %s)", s, strings.Join(AllScopes, ", "))
		}
	}
	return nil
}
