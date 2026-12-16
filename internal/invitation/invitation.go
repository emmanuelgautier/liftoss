// SPDX-License-Identifier: AGPL-3.0-only

// Package invitation generates workspace invitation tokens.
//
// A token looks like lfi_<43 base64url chars> (32 random bytes). Only its
// SHA-256 is stored; the token is shown once, in the invitation link.
package invitation

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// Prefix starts every invitation token.
const Prefix = "lfi_"

// Generated is a new token. Raw is shown once and never stored.
type Generated struct {
	Raw  string
	Hash []byte
}

// New generates a token.
func New() (Generated, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Generated{}, err
	}
	raw := Prefix + base64.RawURLEncoding.EncodeToString(b)
	return Generated{Raw: raw, Hash: Hash(raw)}, nil
}

// Hash is how a token is looked up.
func Hash(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// Looks reports whether s has the shape of an invitation token.
func Looks(s string) bool {
	return strings.HasPrefix(s, Prefix) && len(s) == len(Prefix)+43
}
