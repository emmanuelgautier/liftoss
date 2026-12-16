// SPDX-License-Identifier: AGPL-3.0-only

package lint

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
)

func kitInput() Input {
	return Input{Repo: "acme/widget", Manifest: &manifest.Listing{
		OneLiner: "Scan your APIs for security vulnerabilities.", Tags: []string{"api-security", "dast"}, License: "MIT",
		Homepage: "https://acme.example/widget/", Icon: "docs/logo.png", Pitch: "Line one.\nLine two.",
	}, Listings: []RegistryListing{
		{Registry: "github", Identifier: "acme/widget", Listing: connectors.Listing{Name: "acme/widget",
			Description: "Scan your APIs for security vulnerabilities", Keywords: []string{"api-security"},
			Extra: map[string]any{"custom_social_preview": true}}},
		{Registry: "dockerhub", Identifier: "acme/widget", Listing: connectors.Listing{Name: "acme/widget", Description: "Old",
			Extra: map[string]any{"full_description_length": float64(120)}}},
		{Registry: "npm", Identifier: "widget"},
		{Registry: "go", Identifier: "github.com/acme/widget"},
		{Registry: "snapcraft", Identifier: "widget", Listing: connectors.Listing{Name: "widget"}},
	}}
}

func TestKitSnippets(t *testing.T) {
	k := BuildKit(kitInput())
	by := map[string]Snippet{}
	for _, s := range k.Snippets {
		by[s.Registry] = s
	}
	if len(by) != 4 || k.ReferenceSource != manifest.FileName {
		t.Fatalf("%+v", k.Snippets)
	}
	var pkg map[string]any
	if err := json.Unmarshal([]byte(by["npm"].Content), &pkg); err != nil {
		t.Fatalf("package.json snippet is not JSON: %v\n%s", err, by["npm"].Content)
	}
	if pkg["description"] != "Scan your APIs for security vulnerabilities." || pkg["license"] != "MIT" ||
		pkg["repository"].(map[string]any)["url"] != "git+https://github.com/acme/widget.git" {
		t.Fatalf("%v", pkg)
	}
	for _, want := range []string{`org.opencontainers.image.source="https://github.com/acme/widget"`, `org.opencontainers.image.licenses="MIT"`} {
		if !strings.Contains(by["dockerhub"].Content, want) {
			t.Fatalf("Dockerfile labels lack %s:\n%s", want, by["dockerhub"].Content)
		}
	}
	if !strings.Contains(by["snapcraft"].Content, "description: |\n  Line one.\n  Line two.\n") || !strings.Contains(by["snapcraft"].Content, `icon: "docs/logo.png"`) {
		t.Fatalf("snapcraft:\n%s", by["snapcraft"].Content)
	}
	if !strings.HasPrefix(by["go"].Content, "// Package widget: Scan your APIs") {
		t.Fatalf("go:\n%s", by["go"].Content)
	}
}

func TestKitChecklist(t *testing.T) {
	k := BuildKit(kitInput())
	st := map[string]string{}
	for _, c := range k.Checklist {
		st[c.Registry+"/"+c.Field] = c.Status
	}
	want := map[string]string{
		"github/description":         StatusDone, // a final period is ignored
		"github/topics":              StatusTodo, // "dast" is missing
		"github/homepage":            StatusTodo,
		"github/social_preview":      StatusDone,
		"dockerhub/description":      StatusTodo,
		"dockerhub/full_description": StatusDone,
		"snapcraft/icon":             StatusUnknown,
	}
	for k, v := range want {
		if st[k] != v {
			t.Errorf("%s: %s, want %s", k, st[k], v)
		}
	}
}

func TestKitForNamedRegistries(t *testing.T) {
	in := Input{Repo: "o/r", Manifest: &manifest.Listing{OneLiner: "Tool", Tags: []string{"a", "b", "c", "d", "e", "f"}}}
	k := BuildKit(in, "crates", "github", "nope")
	if len(k.Snippets) != 1 || !strings.Contains(k.Snippets[0].Content, `keywords = ["a", "b", "c", "d", "e"]`) || k.Snippets[0].Note == "" {
		t.Fatalf("%+v", k.Snippets)
	}
	for _, c := range k.Checklist {
		if c.Status != StatusUnknown || !strings.HasPrefix(c.SettingsURL, "https://github.com/o/r") {
			t.Fatalf("%+v", c)
		}
	}
}
