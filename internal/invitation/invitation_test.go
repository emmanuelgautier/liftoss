// SPDX-License-Identifier: AGPL-3.0-only

package invitation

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
	if !Looks(a.Raw) || a.Raw == b.Raw {
		t.Fatalf("bad tokens %q %q", a.Raw, b.Raw)
	}
	if !bytes.Equal(a.Hash, Hash(a.Raw)) || len(a.Hash) != 32 {
		t.Fatal("hash does not match the token")
	}
	if Looks("lft_"+a.Raw[len(Prefix):]) || Looks("") {
		t.Fatal("Looks accepts a non-invitation")
	}
}
