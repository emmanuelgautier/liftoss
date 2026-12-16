// SPDX-License-Identifier: AGPL-3.0-only

package scorecard

import (
	"context"
	"errors"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
)

func TestGet(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/projects/github.com/sigstore/cosign": {File: "testdata/cosign.json"},
	})
	c := New(hc, srv.URL)
	sc, err := c.Get(context.Background(), "sigstore/cosign")
	if err != nil {
		t.Fatal(err)
	}
	if sc.Score != 8.5 || sc.Date.IsZero() || len(sc.Checks) < 10 {
		t.Fatalf("%+v", sc)
	}
	found := false
	for _, ch := range sc.Checks {
		if ch.Name == "Token-Permissions" {
			found = ch.Score == 0 && ch.URL != "" && ch.Reason != ""
		}
	}
	if !found {
		t.Fatal("Token-Permissions check")
	}
	// Not scanned by Scorecard: not found, which callers show as unavailable.
	if _, err := c.Get(context.Background(), "acme/widget"); !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}
