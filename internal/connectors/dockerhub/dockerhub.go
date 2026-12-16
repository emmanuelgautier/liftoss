// SPDX-License-Identifier: AGPL-3.0-only

// Package dockerhub reads image repositories from the Docker Hub API v2.
// Docker Hub only publishes a cumulative pull count, so daily pulls are
// derived from daily snapshots. See docs/connectors/dockerhub.md.
package dockerhub

import (
	"context"
	"encoding/json"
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

// Default endpoints: the Docker Hub API, and the registry with its token
// service (signatures through the OCI referrers API, and the OCI labels of
// the latest release image).
const (
	DefaultURL         = "https://hub.docker.com"
	DefaultRegistryURL = "https://registry-1.docker.io"
	DefaultAuthURL     = "https://auth.docker.io"
)

// ShortDescriptionLimit is Docker Hub's limit on the short description.
const ShortDescriptionLimit = 100

// MCPCatalogNamespace is the Docker Hub namespace of the Docker MCP
// catalog's images.
const MCPCatalogNamespace = "mcp"

// Client is the Docker Hub connector.
type Client struct {
	http     *httpx.Client
	base     string
	registry string
	auth     string
}

// New builds a Client; an empty URL uses the default.
func New(c *httpx.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = DefaultURL
	}
	return &Client{http: c, base: strings.TrimRight(baseURL, "/"), registry: DefaultRegistryURL, auth: DefaultAuthURL}
}

// WithRegistry overrides the registry and token service URLs (tests).
func (c *Client) WithRegistry(registryURL, authURL string) *Client {
	c.registry, c.auth = strings.TrimRight(registryURL, "/"), strings.TrimRight(authURL, "/")
	return c
}

// Hosts lists the hosts the connector calls. Image config blobs redirect
// to one of Docker's two documented blob CDNs.
func Hosts() []string {
	return []string{"hub.docker.com", "registry-1.docker.io", "auth.docker.io", "production.cloudfront.docker.com", "production.cloudflare.docker.com"}
}

// Registry implements connectors.Connector.
func (c *Client) Registry() connectors.Registry { return connectors.DockerHub }

// Capabilities implements connectors.Connector.
func (c *Client) Capabilities() connectors.Capabilities {
	return connectors.Capabilities{Downloads: true, Stars: true, Metadata: true, Versions: true}
}

// Repository is the subset of the repository endpoint liftoss uses.
type Repository struct {
	Name            string    `json:"name"`
	Namespace       string    `json:"namespace"`
	Description     string    `json:"description"`
	FullDescription string    `json:"full_description"`
	PullCount       int64     `json:"pull_count"`
	StarCount       int64     `json:"star_count"`
	LastUpdated     time.Time `json:"last_updated"`
	IsPrivate       bool      `json:"is_private"`
}

type tags struct {
	Count   int `json:"count"`
	Results []struct {
		Name          string    `json:"name"`
		Digest        string    `json:"digest"`
		LastUpdated   time.Time `json:"last_updated"`
		TagLastPushed time.Time `json:"tag_last_pushed"`
	} `json:"results"`
}

func (c *Client) repoURL(id string) (string, error) {
	id, err := connectors.NormalizeIdentifier(connectors.DockerHub, id)
	if err != nil {
		return "", err
	}
	ns, name, _ := strings.Cut(id, "/")
	return c.base + "/v2/namespaces/" + url.PathEscape(ns) + "/repositories/" + url.PathEscape(name), nil
}

// GetRepository fetches a repository (used by discovery to probe).
func (c *Client) GetRepository(ctx context.Context, id string) (Repository, error) {
	u, err := c.repoURL(id)
	if err != nil {
		return Repository{}, err
	}
	var r Repository
	err = connectors.GetJSON(ctx, c.http, u, nil, &r)
	return r, err
}

// pullToken gets an anonymous pull token for repo (namespace/name) from
// the registry's token service.
func (c *Client) pullToken(ctx context.Context, repo string) (string, error) {
	var tok struct {
		Token string `json:"token"`
	}
	u := c.auth + "/token?service=registry.docker.io&scope=" + url.QueryEscape("repository:"+repo+":pull")
	if err := connectors.GetJSON(ctx, c.http, u, nil, &tok); err != nil {
		return "", err
	}
	return tok.Token, nil
}

// getter reads repo on the registry with token. Blobs redirect to
// Docker's blob CDN (Authorization is not forwarded there).
func (c *Client) getter(repo, token string) oci.Getter {
	return func(ctx context.Context, path, accept string) (*httpx.Response, error) {
		h := http.Header{"Authorization": {"Bearer " + token}}
		if accept != "" {
			h.Set("Accept", accept)
		}
		resp, err := c.http.Get(ctx, c.registry+"/v2/"+repo+path, h)
		if httpx.IsNotFound(err) {
			return nil, connectors.ErrNotFound
		}
		return resp, err
	}
}

// signedReferrer asks the registry's OCI referrers API whether a sigstore
// signature or attestation refers to digest (where cosign 3 and
// BuildKit store them).
func (c *Client) signedReferrer(ctx context.Context, get oci.Getter, digest string) (bool, error) {
	var idx struct {
		Manifests []struct {
			ArtifactType string            `json:"artifactType"`
			Annotations  map[string]string `json:"annotations"`
		} `json:"manifests"`
	}
	resp, err := get(ctx, "/referrers/"+digest, "application/vnd.oci.image.index.v1+json")
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(resp.Body, &idx); err != nil {
		return false, err
	}
	for _, m := range idx.Manifests {
		if IsSigstoreArtifact(m.ArtifactType) {
			return true, nil
		}
	}
	return false, nil
}

// IsSigstoreArtifact reports the artifact types of sigstore bundles,
// cosign signatures and in-toto attestations.
func IsSigstoreArtifact(t string) bool {
	return strings.HasPrefix(t, "application/vnd.dev.sigstore.") || strings.HasPrefix(t, "application/vnd.dev.cosign.") ||
		strings.HasPrefix(t, "application/vnd.in-toto")
}

// maxTagDigests bounds the release tags whose digest is recorded (to
// notice a tag re-pointed to another image).
const maxTagDigests = 20

// Collect implements connectors.Connector.
func (c *Client) Collect(ctx context.Context, t connectors.Target, _ *connectors.Credential) (connectors.Result, error) {
	u, err := c.repoURL(t.Identifier)
	if err != nil {
		return connectors.Result{}, err
	}
	var r Repository
	if err := connectors.GetJSON(ctx, c.http, u, nil, &r); err != nil {
		return connectors.Result{}, err
	}
	now := time.Now().UTC()
	res := connectors.Result{}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.DownloadsTotal, Value: r.PullCount, FetchedAt: now, Quality: storage.QualityComplete},
		storage.Snapshot{Metric: metric.Stars, Value: r.StarCount, FetchedAt: now, Quality: storage.QualityComplete},
	)
	l := &connectors.Listing{
		Name: r.Namespace + "/" + r.Name, Description: r.Description,
		Extra: map[string]any{"full_description_length": len(r.FullDescription), "last_updated": r.LastUpdated},
	}
	// Images of the Docker MCP catalog live in the "mcp" namespace: the pulls
	// are the catalog's own count, so they are tagged as such.
	if r.Namespace == MCPCatalogNamespace {
		l.Extra["mcp_catalog"] = true
		res.Notes = append(res.Notes, "image of the Docker MCP catalog (mcp/<name>): pulls count installs through the catalog and Docker Desktop")
	}

	// The most recently pushed tags are enough to find the latest release
	// tag; tags such as "latest" or "edge" are ignored.
	var tg tags
	if err := connectors.GetJSON(ctx, c.http, u+"/tags?page_size=100&ordering=last_updated", nil, &tg); err != nil {
		return connectors.Result{}, err
	}
	names := make([]string, 0, len(tg.Results))
	pushed := map[string]time.Time{}
	signatures := 0
	sigTags := map[string]bool{}
	digests := map[string]string{}
	for _, t := range tg.Results {
		// cosign stores signatures as sha256-<digest>.sig tags.
		if strings.HasPrefix(t.Name, "sha256-") && strings.HasSuffix(t.Name, ".sig") {
			signatures++
			sigTags[t.Name] = true
			continue
		}
		if t.Digest != "" && version.IsRelease(t.Name) && len(digests) < maxTagDigests {
			digests[t.Name] = t.Digest
		}
		names = append(names, t.Name)
		at := t.TagLastPushed
		if at.IsZero() {
			at = t.LastUpdated
		}
		pushed[t.Name] = at
		if version.IsRelease(t.Name) {
			res.Releases = append(res.Releases, connectors.Release{
				Version: t.Name, Title: l.Name + ":" + t.Name, PublishedAt: at,
				URL: connectors.PackageURL(connectors.DockerHub, l.Name) + "/tags?name=" + url.QueryEscape(t.Name),
			})
		}
	}
	l.Extra["cosign_signature_tags"] = signatures
	sec := &connectors.Security{}
	if len(digests) > 0 {
		sec.TagDigests = digests
	}
	if latest := version.Latest(names); latest != "" {
		l.LatestVersion = latest
		if d := digests[latest]; d != "" {
			// cosign names the signature of sha256:<hex> "sha256-<hex>.sig".
			// Signatures stored as OCI referrers are not listed as tags:
			// "unsigned" here only means no legacy signature tag.
			sec.LatestDigest = d
			var get oci.Getter
			if tok, err := c.pullToken(ctx, l.Name); err == nil {
				get = c.getter(l.Name, tok)
			} // else: signature and labels stay unknown
			switch {
			case sigTags[strings.Replace(d, ":", "-", 1)+".sig"]:
				sec.LatestSigned = connectors.Bool(true)
			case get != nil:
				if signed, err := c.signedReferrer(ctx, get, d); err == nil {
					sec.LatestSigned = &signed
				} // else unknown: the lookup failed, which says nothing
			}
			// OCI labels of the latest release image (one manifest pull,
			// two for a multi-platform image).
			if get != nil {
				if img, err := oci.Inspect(ctx, get, d); err == nil && img.Labels != nil {
					l.Extra["oci_labels"] = oci.ListingLabelValues(img.Labels)
					l.RepositoryURL = img.Labels[oci.LabelSource]
					l.License = img.Labels[oci.LabelLicenses]
				}
			}
		}
		if at := pushed[latest]; !at.IsZero() {
			l.LatestVersionAt = &at
		}
	}
	res.Snapshots = append(res.Snapshots,
		storage.Snapshot{Metric: metric.Versions, Value: int64(tg.Count), FetchedAt: now, Quality: storage.QualityComplete})
	if len(r.Description) > ShortDescriptionLimit {
		res.Notes = append(res.Notes, "the short description is longer than Docker Hub's 100-character limit")
	}
	l.Security = sec
	res.Listing = l
	return res, nil
}
