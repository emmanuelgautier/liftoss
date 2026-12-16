// SPDX-License-Identifier: AGPL-3.0-only

package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// graphQLURL is the GraphQL endpoint next to the REST API:
// api.github.com/graphql, or <host>/api/graphql on GitHub Enterprise Server
// (whose REST API is <host>/api/v3).
func (c *Client) graphQLURL() string {
	if base, ok := strings.CutSuffix(c.api, "/api/v3"); ok {
		return base + "/api/graphql"
	}
	return c.api + "/graphql"
}

// ListingFacts are repository settings only GraphQL exposes.
type ListingFacts struct {
	// CustomSocialPreview: a social preview image is uploaded (otherwise
	// links to the repository show a generated card).
	CustomSocialPreview bool
	// FundingLinks: the URLs of .github/FUNDING.yml ("Sponsor" button).
	FundingLinks []string
}

const listingQuery = `query($owner:String!,$name:String!){repository(owner:$owner,name:$name){usesCustomOpenGraphImage fundingLinks{url}}}`

// listingFacts runs one read-only GraphQL query. GraphQL needs a token
// (anonymous calls are refused), so without one the facts stay unknown.
func (c *Client) listingFacts(ctx context.Context, repo, token string) (ListingFacts, error) {
	if token == "" {
		return ListingFacts{}, errors.New("github: GraphQL needs a token")
	}
	owner, name, _ := strings.Cut(repo, "/")
	body, err := json.Marshal(map[string]any{"query": listingQuery, "variables": map[string]string{"owner": owner, "name": name}})
	if err != nil {
		return ListingFacts{}, err
	}
	h := c.header(token)
	h.Set("Content-Type", "application/json")
	resp, err := c.http.Do(ctx, http.MethodPost, c.graphQLURL(), h, body)
	if err != nil {
		return ListingFacts{}, err
	}
	var out struct {
		Data struct {
			Repository *struct {
				UsesCustomOpenGraphImage bool `json:"usesCustomOpenGraphImage"`
				FundingLinks             []struct {
					URL string `json:"url"`
				} `json:"fundingLinks"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return ListingFacts{}, err
	}
	if len(out.Errors) > 0 || out.Data.Repository == nil {
		return ListingFacts{}, errors.New("github: GraphQL query failed")
	}
	f := ListingFacts{CustomSocialPreview: out.Data.Repository.UsesCustomOpenGraphImage, FundingLinks: []string{}}
	for _, l := range out.Data.Repository.FundingLinks {
		f.FundingLinks = append(f.FundingLinks, l.URL)
	}
	return f, nil
}
