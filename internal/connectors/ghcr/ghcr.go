// SPDX-License-Identifier: AGPL-3.0-only

// Package ghcr reads container images from the GitHub Container Registry
// through the OCI distribution API with anonymous pull tokens (public
// images only).
//
// GHCR publishes no download counts through any API (the package page's
// count is not exposed), so this connector records versions, the latest
// release tag with its build time, and whether that image has a cosign
// signature. See docs/connectors/ghcr.md.
package ghcr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/oci"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/metric"
	"github.com/emmanuelgautier/liftoss/internal/storage"
	"github.com/emmanuelgautier/liftoss/internal/version"
)

// DefaultURL is the registry.
const DefaultURL = "https://ghcr.io"

// NoDownloadsNote explains the missing number wherever it is shown.
const NoDownloadsNote = "GHCR publishes no download counts through its API"

// maxTagPages bounds tag pagination (1000 tags per page).
const maxTagPages = 5

// Client is the GHCR connector.
type Client struct {
	http *httpx.Client
	base string
}

// New builds a Client; an empty URL uses the default.
func New(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultURL
	}
	return &Client{http: c, base: strings.TrimRight(baseURL, "/")}
}

// Hosts lists the hosts the connector calls. Blobs are served through a
// redirect to pkg-containers.githubusercontent.com.
func Hosts() []string { return []string{"ghcr.io", "pkg-containers.githubusercontent.com"} }

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.GHCR }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Metadata: true, Versions: true, Provenance: true}
}

type session struct {
	c     *Client
	repo  string
	token string
}

func (s *session) header(accept string) http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+s.token)
	if accept != "" {
		h.Set("Accept", accept)
	}
	return h
}

// open gets an anonymous pull token for repo.
func (c *Client) open(ctx context.Context, repo string) (*session, error) {
	var tok struct {
		Token string `json:"token"`
	}
	u := c.base + "/token?service=ghcr.io&scope=" + url.QueryEscape("repository:"+repo+":pull")
	if err := connectors.GetJSON(ctx, c.http, u, nil, &tok); err != nil {
		return nil, err
	}
	if tok.Token == "" {
		return nil, errors.New("ghcr: empty pull token")
	}
	return &session{c: c, repo: repo, token: tok.Token}, nil
}

// get fetches a registry path. A private or missing repository answers
// 401/403/404 to anonymous pulls; all three mean "not found" here.
func (s *session) get(ctx context.Context, path, accept string) (*httpx.Response, error) {
	resp, err := s.c.http.Get(ctx, s.c.base+"/v2/"+s.repo+path, s.header(accept))
	var se *httpx.StatusError
	if errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden || se.Code == http.StatusNotFound) {
		return nil, connectors.ErrNotFound
	}
	return resp, err
}

// tags lists every tag, following the registry's pagination.
func (s *session) tags(ctx context.Context) ([]string, error) {
	var all []string
	last := ""
	for range maxTagPages {
		path := "/tags/list?n=1000"
		if last != "" {
			path += "&last=" + url.QueryEscape(last)
		}
		resp, err := s.get(ctx, path, "")
		if err != nil {
			return nil, err
		}
		var page struct {
			Tags []string `json:"tags"`
		}
		if err := json.Unmarshal(resp.Body, &page); err != nil {
			return nil, fmt.Errorf("ghcr: decode tags: %w", err)
		}
		all = append(all, page.Tags...)
		if len(page.Tags) < 1000 || !strings.Contains(resp.Header.Get("Link"), "rel=\"next\"") {
			return all, nil
		}
		last = page.Tags[len(page.Tags)-1]
	}
	return all, nil
}

// Exists reports whether a public image exists (used by discovery).
func (c *Client) Exists(ctx context.Context, id string) error {
	repo, err := connectors.NormalizeIdentifier(connectors.GHCR, id)
	if err != nil {
		return err
	}
	s, err := c.open(ctx, repo)
	if err != nil {
		return err
	}
	_, err = s.get(ctx, "/tags/list?n=1", "")
	return err
}

// isArtifactTag reports tags that are not images people pull: cosign
// signatures/attestations/SBOMs (sha256-<hex>.sig|.att|.sbom) and OCI
// referrers fallback tags (sha256-<hex>).
func isArtifactTag(t string) bool { return strings.HasPrefix(t, "sha256-") }

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	repo, err := connectors.NormalizeIdentifier(connectors.GHCR, t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	s, err := c.open(ctx, repo)
	if err != nil {
		return connectors.Result{}, err
	}
	all, err := s.tags(ctx)
	if err != nil {
		return connectors.Result{}, err
	}
	var images []string
	artifacts := map[string]bool{}
	sigs := 0
	for _, tag := range all {
		if isArtifactTag(tag) {
			artifacts[tag] = true
			if strings.HasSuffix(tag, ".sig") {
				sigs++
			}
			continue
		}
		images = append(images, tag)
	}
	now := time.Now().UTC()
	res := connectors.Result{Notes: []string{NoDownloadsNote}}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.Versions, Value: int64(len(images)), FetchedAt: now, Quality: storage.QualityComplete})
	l := &connectors.Listing{Name: "ghcr.io/" + repo, Extra: map[string]any{"cosign_signature_tags": sigs}}
	if latest := version.Latest(images); latest != "" {
		l.LatestVersion = latest
		img, err := oci.Inspect(ctx, s.get, latest)
		if err != nil {
			return connectors.Result{}, err
		}
		digest, created, labels := img.Digest, img.Created, img.Labels
		l.LatestVersionAt = created
		if digest != "" {
			// Facts for the security rules, not a verdict: a legacy cosign signature
			// tag, and an OCI referrers fallback tag (where newer cosign and
			// BuildKit store signatures and attestations).
			tag := strings.Replace(digest, ":", "-", 1)
			l.Extra["latest_digest"] = digest
			l.Extra["latest_cosign_sig_tag"] = artifacts[tag+".sig"]
			l.Extra["latest_referrers_tag"] = artifacts[tag]
			// GHCR has no OCI referrers API: the fallback tag is where
			// referrers (sigstore bundles, attestations) are stored.
			l.Security = &connectors.Security{LatestDigest: digest, LatestSigned: connectors.Bool(artifacts[tag+".sig"] || artifacts[tag])}
		}
		l.Description = labels[oci.LabelDescription]
		l.RepositoryURL = labels[oci.LabelSource]
		l.License = labels[oci.LabelLicenses]
		if labels != nil {
			l.Extra["oci_labels"] = oci.ListingLabelValues(labels)
		}
		if created != nil {
			res.Releases = append(res.Releases, connectors.Release{
				Version: latest, Title: l.Name + ":" + latest, PublishedAt: *created, URL: connectors.PackageURL(connectors.GHCR, repo),
			})
		}
	}
	res.Listing = l
	return res, nil
}
