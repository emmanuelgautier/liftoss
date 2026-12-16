// SPDX-License-Identifier: AGPL-3.0-only

// Package verify proves that whoever manages a liftoss project controls its
// repository, before owner-only data (traffic) is collected:
//
//   - repo_file: `.liftoss.yaml` on the default branch contains
//     `verification: liftoss-verify=<token>`. Only someone who can push to
//     the default branch can do that.
//   - dns_txt: `_liftoss-challenge.<domain>` has a TXT record
//     `liftoss-verify=<token>`, and <domain> is the repository's homepage
//     domain (or a parent of it) as set on GitHub. Without that link, a DNS
//     record would only prove control of some domain, not of the project.
package verify

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
)

// Methods.
const (
	MethodRepoFile = "repo_file"
	MethodDNSTXT   = "dns_txt"
)

// Resolver looks up TXT records (net.Resolver satisfies it).
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Verifier checks ownership.
type Verifier struct {
	GitHub   *github.Client
	Resolver Resolver
}

// Result says whether ownership was proven, and if not, why.
type Result struct {
	Verified bool
	Message  string
	Domain   string
}

// RepoFile checks `.liftoss.yaml` on the default branch of owner/repo.
func (v *Verifier) RepoFile(ctx context.Context, repo, token string) (Result, error) {
	b, err := v.GitHub.ReadFile(ctx, repo, manifest.FileName)
	if errors.Is(err, connectors.ErrNotFound) {
		return Result{Message: manifest.FileName + " was not found on the default branch"}, nil
	}
	if err != nil {
		return Result{}, err
	}
	m, _, err := manifest.Parse(b)
	if err != nil {
		return Result{Message: manifest.FileName + " is not valid YAML: " + err.Error()}, nil
	}
	if m.Verification == "" {
		return Result{Message: manifest.FileName + " has no verification key"}, nil
	}
	if !constantTimeEq(m.Token(), token) {
		return Result{Message: "the verification token in " + manifest.FileName + " does not match this project's token"}, nil
	}
	return Result{Verified: true, Message: "verified with " + manifest.FileName}, nil
}

var hostnameRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// DNS checks the TXT record of domain, which must be the repository's
// homepage domain or a parent of it.
func (v *Verifier) DNS(ctx context.Context, repo, domain, token string) (Result, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if !hostnameRe.MatchString(domain) {
		return Result{Message: "domain must be a hostname such as example.com"}, nil
	}
	r, err := v.GitHub.GetRepo(ctx, repo)
	if err != nil {
		return Result{}, err
	}
	home := homepageHost(r.Homepage)
	if home == "" {
		return Result{Message: "set the repository's website on GitHub to a URL on " + domain + " first: DNS verification only proves ownership of the project's own domain"}, nil
	}
	if home != domain && !strings.HasSuffix(home, "."+domain) {
		return Result{Message: fmt.Sprintf("%s is not the repository's website domain (%s)", domain, home)}, nil
	}
	name := manifest.DNSLabel + "." + domain
	records, err := v.Resolver.LookupTXT(ctx, name)
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && (dnsErr.IsNotFound || dnsErr.IsTemporary) {
		return Result{Message: "no TXT record found at " + name + " (DNS changes can take a while to propagate)", Domain: domain}, nil
	}
	if err != nil {
		return Result{}, err
	}
	want := manifest.VerificationPrefix + token
	for _, rec := range records {
		if constantTimeEq(strings.TrimSpace(rec), want) {
			return Result{Verified: true, Message: "verified with a DNS TXT record on " + domain, Domain: domain}, nil
		}
	}
	return Result{Message: "the TXT record at " + name + " does not contain this project's token", Domain: domain}, nil
}

func homepageHost(raw string) string {
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func constantTimeEq(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
