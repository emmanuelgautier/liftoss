// SPDX-License-Identifier: AGPL-3.0-only

package connectors

import "testing"

func TestNormalizeIdentifier(t *testing.T) {
	ok := map[Registry]map[string]string{
		NPM:        {"is-number": "is-number", "@tanstack/react-query": "@tanstack/react-query"},
		PyPI:       {"attrs": "attrs", "zope.interface": "zope.interface"},
		DockerHub:  {"acme/widget": "acme/widget", "postgres": "library/postgres", "docker.io/Foo/bar": "foo/bar"},
		Go:         {"github.com/acme/widget": "github.com/acme/widget", "golang.org/x/time": "golang.org/x/time"},
		GitHub:     {"Acme/Widget": "acme/widget"},
		Crates:     {"serde_yaml": "serde_yaml"},
		Snapcraft:  {"Widget": "widget"},
		Chocolatey: {"Widget": "widget", "git.install": "git.install"},
		NuGet:      {"Acme.Widget": "acme.widget", "_x-y.z": "_x-y.z"},
		Winget:     {"Acme.widget": "Acme.widget", "Microsoft.VisualStudio.Code": "Microsoft.VisualStudio.Code"},
		Scoop:      {"jq": "jq", "acme/scoop-bucket/widget": "acme/scoop-bucket/widget"},
	}
	for r, cases := range ok {
		for in, want := range cases {
			got, err := NormalizeIdentifier(r, in)
			if err != nil || got != want {
				t.Errorf("%s %q: got %q %v", r, in, got, err)
			}
		}
	}
	bad := map[Registry][]string{
		NPM:        {"", "Upper", "../etc", "a b"},
		PyPI:       {"-x", "a/b"},
		DockerHub:  {"a/b/c", "UPPER/../x"},
		Go:         {"widget", "github.com/../x", "http://x.com/y"},
		GitHub:     {"o", "o/r/x", "o/r?x"},
		"quay":     {"o/r"},
		Crates:     {"1abc", "a/b"},
		Snapcraft:  {"a--b", "-a", "a_b"},
		Chocolatey: {"a'b", "../x"},
		NuGet:      {"a..b", "a/b", "-x", "a b", ""},
		Winget:     {"nodot", "A..B", "A/B"},
		Scoop:      {"a/b", "o/r/../x"},
	}
	for r, cases := range bad {
		for _, in := range cases {
			if _, err := NormalizeIdentifier(r, in); err == nil {
				t.Errorf("%s %q should be rejected", r, in)
			}
		}
	}
}

func TestEverySupportedRegistryHasALabel(t *testing.T) {
	for _, r := range Supported() {
		if _, ok := labels[r]; !ok {
			t.Errorf("%s: add it to labels in connector.go", r)
		}
	}
	if Label("nope") != "nope" {
		t.Error("an unknown registry is returned as is")
	}
}
