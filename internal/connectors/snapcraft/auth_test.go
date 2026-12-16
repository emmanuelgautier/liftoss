// SPDX-License-Identifier: AGPL-3.0-only

package snapcraft

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// testdata/auth_vector.json was produced by pymacaroons, the library
// snapcraft uses, from made-up test keys: an exported credential and the
// Authorization header craft-store builds from it.
func TestAuthorizationHeaderMatchesCraftStore(t *testing.T) {
	b, err := os.ReadFile("testdata/auth_vector.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Credential, Header string }
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	got, err := AuthorizationHeader(v.Credential + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if got != v.Header {
		t.Fatalf("header differs from craft-store's:\n got %s\nwant %s", got, v.Header)
	}
}

func TestBadCredential(t *testing.T) {
	for _, c := range []string{"", "not base64!", "eyJ0IjoiZm9vIn0=", `{"t":"u1-macaroon","v":{"r":"x","d":"y"}}`} {
		if _, err := AuthorizationHeader(c); !errors.Is(err, ErrBadCredential) {
			t.Errorf("%q: %v", c, err)
		}
	}
}

func TestNormalizeCredentialFromPastedOutput(t *testing.T) {
	b, _ := os.ReadFile("testdata/auth_vector.json")
	var v struct{ Credential, Header string }
	_ = json.Unmarshal(b, &v)
	decoded, _ := base64.StdEncoding.DecodeString(v.Credential)
	for name, pasted := range map[string]string{
		"file content":               v.Credential,
		"stdout of `export-login -`": "Exported login credentials:\n" + v.Credential + "\n\nThese credentials must be used on Snapcraft 7.2 or greater.\n",
		"decoded JSON":               string(decoded),
	} {
		got, err := NormalizeCredential(pasted)
		if err != nil || got != v.Credential {
			t.Errorf("%s: %v", name, err)
		}
		if h, err := AuthorizationHeader(pasted); err != nil || h != v.Header {
			t.Errorf("%s: header %v", name, err)
		}
	}
	if _, err := NormalizeCredential("Exported login credentials:\nnot-a-login\n"); !errors.Is(err, ErrBadCredential) {
		t.Fatal(err)
	}
}
