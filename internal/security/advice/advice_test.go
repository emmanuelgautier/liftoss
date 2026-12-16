// SPDX-License-Identifier: AGPL-3.0-only

package advice

import (
	"strings"
	"testing"
)

func TestEveryEntryRenders(t *testing.T) {
	for _, reg := range []string{"npm", "pypi", "crates", "go", "github", "dockerhub"} {
		d := Data{Name: "widget", Repo: "acme/widget", Registry: reg, Version: "1.2.3", Key: "someone", URL: "https://osv.dev/vulnerability/X"}
		for id, e := range entries {
			for _, text := range []string{e.text, e.snippet} {
				out, err := execute(text, d)
				if err != nil {
					t.Fatalf("%s (%s): %v", id, reg, err)
				}
				if strings.Contains(out, "{{") || strings.Contains(out, "<no value>") {
					t.Fatalf("%s: unrendered template: %s", id, out)
				}
			}
			if e.title == "" || e.text == "" {
				t.Fatalf("%s: title and text are required", id)
			}
			if e.snippet != "" && e.lang == "" {
				t.Fatalf("%s: a snippet needs a language", id)
			}
			if e.docs != "" && !strings.HasPrefix(e.docs, "https://") {
				t.Fatalf("%s: docs must be an https URL", id)
			}
		}
	}
}

func TestRender(t *testing.T) {
	a := Render("private-vulnerability-reporting", Data{Repo: "o/r"})
	if !strings.Contains(a.Snippet, "repos/o/r/private-vulnerability-reporting") || a.Title == "" {
		t.Fatalf("%+v", a)
	}
	if a := Render("codeowners", Data{Repo: "acme/widget"}); !strings.Contains(a.Snippet, "@acme") {
		t.Fatal(a.Snippet)
	}
	if a := Render("osv-vulnerable-latest", Data{Name: "x", Registry: "crates", Version: "0.1.0"}); !strings.Contains(a.Snippet, "cargo yank --version 0.1.0 x") {
		t.Fatal(a.Snippet)
	}
	if a := Render("nope", Data{}); a.ID != "nope" || a.Text != "" {
		t.Fatal(a)
	}
}
