// SPDX-License-Identifier: AGPL-3.0-only

package apikey

import (
	"bytes"
	"testing"
)

func TestNew(t *testing.T) {
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := New()
	if a.Raw == b.Raw || !Looks(a.Raw) || len(a.Display) != 12 || !bytes.Equal(a.Hash, Hash(a.Raw)) {
		t.Fatalf("bad key %+v", a)
	}
	if Looks("lft_short") || Looks("ghp_"+a.Raw[4:]) {
		t.Fatal("Looks too permissive")
	}
}

func TestValidateScopes(t *testing.T) {
	if ValidateScopes(nil) == nil || ValidateScopes([]string{"admin"}) == nil {
		t.Fatal("invalid scopes accepted")
	}
	if err := ValidateScopes([]string{"read", "mcp"}); err != nil {
		t.Fatal(err)
	}
}
