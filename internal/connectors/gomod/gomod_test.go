// SPDX-License-Identifier: AGPL-3.0-only

package gomod

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
	"github.com/emmanuelgautier/liftoss/internal/metric"
)

func TestCollect(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/github.com/acme/widget/@v/list": {File: "testdata/list.txt"},
		"/github.com/acme/widget/@latest": {File: "testdata/latest.json"},
	})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "github.com/acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Snapshots {
		if s.Metric == metric.DownloadsTotal || s.Metric == metric.Downloads {
			t.Fatal("the Go proxy has no download counts: none may be recorded")
		}
		if s.Metric == metric.Versions && s.Value != 36 {
			t.Fatalf("versions: %d", s.Value)
		}
	}
	if res.Listing.LatestVersion != "v0.10.0" || len(res.Releases) != 1 || len(res.Notes) == 0 {
		t.Fatalf("%+v", res)
	}
}

func TestEscapePath(t *testing.T) {
	if got := EscapePath("github.com/BurntSushi/toml"); got != "github.com/!burnt!sushi/toml" {
		t.Fatal(got)
	}
}

func TestNotFound(t *testing.T) {
	srv, hc := connectortest.New(t, nil)
	_, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "example.com/x"}, nil)
	if !errors.Is(err, connectors.ErrNotFound) {
		t.Fatal(err)
	}
}

func moduleZip(t *testing.T, prefix string, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(prefix + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestCollectReadsModuleZip(t *testing.T) {
	z := moduleZip(t, "github.com/acme/widget@v0.10.0/", map[string]string{
		"main.go":            "// Copyright notice.\n\npackage main\n\nfunc main() {}\n",
		"LICENSE":            "MIT License",
		"internal/doc.go":    "// Package internal is not the root.\npackage internal\n",
		"main_test.go":       "// Package main tests.\npackage main\n",
		"scan/scan.go":       "package scan\n",
		"README.md":          "# widget",
		"_examples/x/doc.go": "// Package x.\npackage x\n",
	})
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/github.com/acme/widget/@v/list":        {File: "testdata/list.txt"},
		"/github.com/acme/widget/@latest":        {File: "testdata/latest.json"},
		"/github.com/acme/widget/@v/v0.10.0.zip": {Body: z},
	})
	res, err := New(hc, srv.URL).Collect(context.Background(), connectors.Target{Identifier: "github.com/acme/widget"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	x := res.Listing.Extra
	// The copyright comment is separated from the package clause by a
	// blank line: it is not a doc comment.
	if x["root_package"] != true || x["doc_comment"] != false || x["license_file"] != true {
		t.Fatalf("extra: %v", x)
	}
}

func TestInspectZip(t *testing.T) {
	z := moduleZip(t, "example.com/m@v1.0.0/", map[string]string{
		"doc.go":      "// Package m scans APIs. It does more.\npackage m\n",
		"COPYING.txt": "x",
	})
	f, err := InspectZip([]byte(z), "example.com/m", "v1.0.0")
	if err != nil || !f.RootPackage || !f.DocComment || f.Synopsis != "Package m scans APIs." || !f.LicenseFile {
		t.Fatalf("%+v %v", f, err)
	}
	f, err = InspectZip([]byte(moduleZip(t, "example.com/m@v1.0.0/", map[string]string{"cmd/m/main.go": "package main\n"})), "example.com/m", "v1.0.0")
	if err != nil || f.RootPackage || f.LicenseFile {
		t.Fatalf("%+v %v", f, err)
	}
}
