// SPDX-License-Identifier: AGPL-3.0-only

package verify

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if r, ok := f[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

const token = "abcdefghijklmnopqrstuvwxyz012345"

func newVerifier(t *testing.T, routes map[string]connectortest.Route, dns fakeResolver) *Verifier {
	srv, hc := connectortest.New(t, routes)
	return &Verifier{GitHub: github.New(hc, srv.URL, ""), Resolver: dns}
}

func TestRepoFile(t *testing.T) {
	v := newVerifier(t, map[string]connectortest.Route{
		"/repos/o/good/contents/.liftoss.yaml":  {Body: "version: 1\nverification: liftoss-verify=" + token + "\n"},
		"/repos/o/wrong/contents/.liftoss.yaml": {Body: "version: 1\nverification: liftoss-verify=zzzzzzzzzzzzzzzzzzzzzzzz\n"},
	}, nil)
	for repo, want := range map[string]bool{"o/good": true, "o/wrong": false, "o/missing": false} {
		r, err := v.RepoFile(context.Background(), repo, token)
		if err != nil || r.Verified != want || r.Message == "" {
			t.Errorf("%s: %+v %v", repo, r, err)
		}
	}
}

func TestDNS(t *testing.T) {
	v := newVerifier(t, map[string]connectortest.Route{
		"/repos/o/r":      {Body: `{"homepage":"https://www.docs.example.com/tool"}`},
		"/repos/o/nohome": {Body: `{"homepage":""}`},
	}, fakeResolver{
		"_liftoss-challenge.example.com": {"v=spf1 -all", "liftoss-verify=" + token},
		"_liftoss-challenge.evil.com":    {"liftoss-verify=" + token},
	})
	ctx := context.Background()
	if r, err := v.DNS(ctx, "o/r", "Example.com.", token); err != nil || !r.Verified || r.Domain != "example.com" {
		t.Fatalf("parent domain of the homepage: %+v %v", r, err)
	}
	if r, _ := v.DNS(ctx, "o/r", "evil.com", token); r.Verified || !strings.Contains(r.Message, "not the repository's website") {
		t.Fatalf("a domain unrelated to the project must not verify it: %+v", r)
	}
	if r, _ := v.DNS(ctx, "o/nohome", "example.com", token); r.Verified {
		t.Fatal("no homepage, no DNS verification")
	}
	if r, _ := v.DNS(ctx, "o/r", "docs.example.com", "other-token-other-token-123456"); r.Verified {
		t.Fatal("wrong token")
	}
	for _, bad := range []string{"localhost", "1.2.3.4", "exa mple.com", ""} {
		if r, _ := v.DNS(ctx, "o/r", bad, token); r.Verified || !strings.Contains(r.Message, "hostname") {
			t.Errorf("%q: %+v", bad, r)
		}
	}
}
