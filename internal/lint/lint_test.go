// SPDX-License-Identifier: AGPL-3.0-only

package lint

import "testing"

func TestManifest(t *testing.T) {
	if r := Manifest(".liftoss.yaml", []byte("version: 1\n")); r.Failed() || len(r.Findings) != 0 {
		t.Fatalf("%+v", r)
	}
	r := Manifest(".liftoss.yaml", []byte("version: 1\nlisting: {tags: [Bad Tag]}\n"))
	if !r.Failed() || r.Findings[0].Rule != "manifest/schema" || r.Findings[0].Path != "listing.tags[0]" {
		t.Fatalf("%+v", r)
	}
	if r := Manifest(".liftoss.yaml", []byte("version: [")); !r.Failed() || r.Findings[0].Rule != "manifest/syntax" {
		t.Fatalf("%+v", r)
	}
}
