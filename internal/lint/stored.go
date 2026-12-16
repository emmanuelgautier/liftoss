// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"encoding/json"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// FromStored builds the rules' Input from a project's enabled
// distributions and their latest stored listings. The manifest's listing
// section is read from the GitHub listing (extra.manifest_listing, stored
// by the worker). ids maps registry + "\x00" + identifier to the
// distribution.
func FromStored(repo string, ds []storage.Distribution, ls []storage.Listing) (in Input, ids map[string]uuid.UUID) {
	byID := map[uuid.UUID]storage.Listing{}
	for _, l := range ls {
		byID[l.DistributionID] = l
	}
	in = Input{Repo: repo}
	ids = map[string]uuid.UUID{}
	for _, d := range ds {
		stored, ok := byID[d.ID]
		if !d.Enabled || !ok {
			continue
		}
		var l connectors.Listing
		if err := json.Unmarshal(stored.Data, &l); err != nil {
			continue
		}
		if d.Registry == string(connectors.GitHub) {
			if raw, ok := l.Extra["manifest_mcp"]; ok {
				b, _ := json.Marshal(raw)
				var mm manifest.MCP
				if json.Unmarshal(b, &mm) == nil {
					in.MCP = &mm
				}
			}
			if raw, ok := l.Extra["manifest_reach"]; ok {
				b, _ := json.Marshal(raw)
				var mr manifest.Reach
				if json.Unmarshal(b, &mr) == nil {
					in.Reach = &mr
				}
			}
			if raw, ok := l.Extra["manifest_listing"]; ok {
				b, _ := json.Marshal(raw)
				var ml manifest.Listing
				if json.Unmarshal(b, &ml) == nil {
					in.Manifest = &ml
				}
			}
		}
		in.Listings = append(in.Listings, RegistryListing{Registry: d.Registry, Identifier: d.Identifier, Listing: l})
		ids[d.Registry+"\x00"+d.Identifier] = d.ID
	}
	return in, ids
}
