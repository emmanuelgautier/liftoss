// SPDX-License-Identifier: AGPL-3.0-only

package all

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// A registry is named in several places besides its package; forgetting one
// is a bug that only shows up at runtime (a CHECK constraint refusing the
// row, a label missing in the UI). These tests fail with the name of the
// registry and of the place, so docs/connectors/CONTRIBUTING.md's checklist
// is enforced rather than remembered.

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// enumAfter returns the words of the first `enum: [..]` that follows marker.
func enumAfter(t *testing.T, doc, marker string) []string {
	t.Helper()
	_, rest, ok := strings.Cut(doc, marker)
	if !ok {
		t.Fatalf("%q not found", marker)
	}
	m := regexp.MustCompile(`"?enum"?:\s*\[([^\]]*)\]`).FindStringSubmatch(rest)
	if m == nil {
		t.Fatalf("no enum after %q", marker)
	}
	var out []string
	for _, w := range strings.Split(m[1], ",") {
		out = append(out, strings.Trim(strings.TrimSpace(w), `"`))
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestEveryRegistryIsWiredEverywhere(t *testing.T) {
	openapi := enumAfter(t, read(t, "openapi/openapi.yaml"), "\n    Registry:\n")
	manifest := enumAfter(t, read(t, "schema/liftoss/v1.schema.json"), `"registry"`)
	labels := map[string]string{
		"web/src/lib/format.ts": "",
	}
	for f := range labels {
		labels[f] = read(t, f)
	}
	for _, r := range connectors.Supported() {
		name := string(r)
		if !contains(openapi, name) {
			t.Errorf("%s: missing from the Registry enum in openapi/openapi.yaml", name)
		}
		// The GitHub repository is added with the project, not as a distribution.
		if r != connectors.GitHub && !contains(manifest, name) {
			t.Errorf("%s: missing from the registry enum in schema/liftoss/v1.schema.json", name)
		}
		for f, src := range labels {
			if !strings.Contains(src, `"`+name+`":`) && !regexp.MustCompile(`(?m)^\s*`+name+`:`).MatchString(src) {
				t.Errorf("%s: no display label in %s", name, f)
			}
		}
		if connectors.PackageURL(r, "x/y") == "" && connectors.PackageURL(r, "xy") == "" {
			t.Errorf("%s: connectors.PackageURL returns nothing", name)
		}
	}
}

func TestDatabaseAcceptsEveryRegistry(t *testing.T) {
	dsn := os.Getenv("LIFTOSS_TEST_DSN")
	if dsn == "" {
		t.Skip("LIFTOSS_TEST_DSN not set")
	}
	if err := storage.MigrateUp(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := storage.NewPool(context.Background(), dsn, config.PoolConfig{MaxConns: 1}, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var def string
	if err := pool.QueryRow(context.Background(),
		`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'distributions_registry_check'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	for _, r := range connectors.Supported() {
		if !strings.Contains(def, "'"+string(r)+"'") {
			t.Errorf("%s: not accepted by distributions.registry (add a migration that extends the CHECK): %s", r, def)
		}
	}
}
