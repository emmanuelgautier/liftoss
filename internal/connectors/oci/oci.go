// SPDX-License-Identifier: AGPL-3.0-only

// Package oci reads image manifests and configs through the OCI
// distribution API, for the container registry connectors (GHCR, Docker
// Hub). It never fetches anything itself: the caller passes a Getter bound
// to its registry, repository and pull token.
package oci

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

// AcceptManifests asks for an image index or a single image manifest, in
// their OCI and Docker media types.
const AcceptManifests = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

// Getter fetches path ("/manifests/<ref>", "/blobs/<digest>") of one
// repository on a registry, with accept as the Accept header when set.
type Getter func(ctx context.Context, path, accept string) (*httpx.Response, error)

// Image is what liftoss reads from an image: its digest (the tag's, an
// index for a multi-platform image), when it was built and its labels
// (from the config of its first real platform).
type Image struct {
	Digest  string
	Created *time.Time
	Labels  map[string]string
}

// Well-known OCI annotation / label keys.
const (
	LabelSource      = "org.opencontainers.image.source"
	LabelDescription = "org.opencontainers.image.description"
	LabelLicenses    = "org.opencontainers.image.licenses"
	LabelURL         = "org.opencontainers.image.url"
	LabelTitle       = "org.opencontainers.image.title"
	// LabelMCPServerName is how an image proves it belongs to an MCP
	// registry server entry.
	LabelMCPServerName = "io.modelcontextprotocol.server.name"
)

// ListingLabels are the labels the listing rules look for, in display
// order.
var ListingLabels = []string{LabelSource, LabelDescription, LabelLicenses}

type manifest struct {
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			OS string `json:"os"`
		} `json:"platform"`
	} `json:"manifests"`
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
}

// Inspect reads ref (a tag or a digest). Digest is set as soon as the
// first manifest is read, even when a later step fails.
func Inspect(ctx context.Context, get Getter, ref string) (Image, error) {
	var img Image
	resp, err := get(ctx, "/manifests/"+url.PathEscape(ref), AcceptManifests)
	if err != nil {
		return img, err
	}
	img.Digest = resp.Header.Get("Docker-Content-Digest")
	var m manifest
	if err := json.Unmarshal(resp.Body, &m); err != nil {
		return img, fmt.Errorf("oci: decode manifest: %w", err)
	}
	if len(m.Manifests) > 0 { // multi-platform index
		child := ""
		for _, sub := range m.Manifests {
			if sub.Platform.OS != "" && sub.Platform.OS != "unknown" { // skip attestation manifests
				child = sub.Digest
				break
			}
		}
		if child == "" {
			return img, nil
		}
		if resp, err = get(ctx, "/manifests/"+child, AcceptManifests); err != nil {
			return img, err
		}
		m = manifest{}
		if err := json.Unmarshal(resp.Body, &m); err != nil {
			return img, fmt.Errorf("oci: decode manifest: %w", err)
		}
	}
	if m.Config.Digest == "" {
		return img, nil
	}
	resp, err = get(ctx, "/blobs/"+m.Config.Digest, "")
	if err != nil {
		return img, err
	}
	var cfg struct {
		Created *time.Time `json:"created"`
		Config  struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if err := json.Unmarshal(resp.Body, &cfg); err != nil {
		return img, fmt.Errorf("oci: decode image config: %w", err)
	}
	img.Created, img.Labels = cfg.Created, cfg.Config.Labels
	if img.Labels == nil {
		img.Labels = map[string]string{}
	}
	return img, nil
}

// ListingLabelValues keeps the labels of ListingLabels (empty when unset)
// and the MCP server name label when the image has one, for the listing's
// extra data.
func ListingLabelValues(labels map[string]string) map[string]string {
	out := make(map[string]string, len(ListingLabels)+1)
	for _, k := range ListingLabels {
		out[k] = labels[k]
	}
	if v := labels[LabelMCPServerName]; v != "" {
		out[LabelMCPServerName] = v
	}
	return out
}
