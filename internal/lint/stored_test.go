// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"testing"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func TestFromStoredReadsReachSection(t *testing.T) {
	id := uuid.New()
	ds := []storage.Distribution{{ID: id, Registry: "github", Identifier: "acme/widget", Enabled: true}}
	ls := []storage.Listing{{DistributionID: id, Data: []byte(`{"name":"widget","extra":{"manifest_reach":{"types":["cli"],"skip":["catalog:launch-post"]}}}`)}}
	in, _ := FromStored("acme/widget", ds, ls)
	if in.Reach == nil || len(in.Reach.Types) != 1 || in.Reach.Types[0] != "cli" || in.Reach.Skip[0] != "catalog:launch-post" {
		t.Fatalf("reach section: %+v", in.Reach)
	}
	in, _ = FromStored("acme/widget", ds, []storage.Listing{{DistributionID: id, Data: []byte(`{"name":"widget"}`)}})
	if in.Reach != nil {
		t.Fatalf("no manifest, no reach section: %+v", in.Reach)
	}
}
