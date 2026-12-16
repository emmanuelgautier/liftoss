// SPDX-License-Identifier: AGPL-3.0-only

package gomod

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"path"
	"strings"
)

// Facts are what pkg.go.dev shows about a module that liftoss can read
// from the module zip on the proxy (pkg.go.dev itself is never fetched).
type Facts struct {
	// RootPackage: the module root holds a Go package.
	RootPackage bool
	// DocComment: that package has a doc comment ("// Package x ...").
	DocComment bool
	// Synopsis is the doc comment's first sentence (pkg.go.dev's summary).
	Synopsis string
	// LicenseFile: a license file at the module root. pkg.go.dev hides the
	// documentation of modules without a redistributable license.
	LicenseFile bool
}

// maxGoFile bounds how much of one source file is read (only its package
// clause and the comment above it are parsed).
const maxGoFile = 1 << 20

// Inspect downloads the module zip of version from the proxy and reads
// its root package. The download is bounded by the shared client's size
// cap.
func (c *Client) Inspect(ctx context.Context, module, version string) (Facts, error) {
	u := c.proxy + "/" + EscapePath(module) + "/@v/" + EscapePath(version) + ".zip"
	resp, err := c.http.Get(ctx, u, nil)
	if err != nil {
		return Facts{}, err
	}
	return InspectZip(resp.Body, module, version)
}

// InspectZip reads a module zip (files under "<module>@<version>/").
func InspectZip(b []byte, module, version string) (Facts, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return Facts{}, fmt.Errorf("gomod: read module zip: %w", err)
	}
	prefix := module + "@" + version + "/"
	var f Facts
	fset := token.NewFileSet()
	for _, zf := range zr.File {
		name, ok := strings.CutPrefix(zf.Name, prefix)
		if !ok || strings.Contains(name, "/") {
			continue // not at the module root
		}
		if isLicenseFile(name) {
			f.LicenseFile = true
			continue
		}
		if path.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return Facts{}, fmt.Errorf("gomod: open %s: %w", name, err)
		}
		src, err := io.ReadAll(io.LimitReader(rc, maxGoFile))
		_ = rc.Close()
		if err != nil {
			return Facts{}, fmt.Errorf("gomod: read %s: %w", name, err)
		}
		file, err := parser.ParseFile(fset, name, src, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil {
			continue // not valid Go (or a truncated giant file): ignore it
		}
		f.RootPackage = true
		if file.Doc != nil && !f.DocComment {
			if text := strings.TrimSpace(file.Doc.Text()); text != "" {
				f.DocComment = true
				f.Synopsis = new(doc.Package).Synopsis(text)
			}
		}
	}
	return f, nil
}

// isLicenseFile matches the names pkg.go.dev's license detector reads.
func isLicenseFile(name string) bool {
	n := strings.ToUpper(name)
	for _, ext := range []string{".MD", ".TXT", ".MARKDOWN"} {
		n = strings.TrimSuffix(n, ext)
	}
	switch n {
	case "LICENSE", "LICENCE", "COPYING", "UNLICENSE", "LICENSE-MIT", "LICENSE-APACHE", "COPYING-MIT", "MIT-LICENSE":
		return true
	}
	return false
}
