// SPDX-License-Identifier: AGPL-3.0-only

package version

import "testing"

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "1.2.3", 0},
		{"1.2", "1.2.0", 0},
		{"1.10.0", "1.9.9", 1},
		{"v0.9.0", "v0.10.0", -1},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0+build", "1.0.0", 0},
	} {
		a, _ := Parse(c.a)
		b, _ := Parse(c.b)
		if got := Compare(a, b); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, s := range []string{"latest", "", "main", "1.x", "sha-abc"} {
		if _, ok := Parse(s); ok {
			t.Errorf("Parse(%q) should fail", s)
		}
	}
}

func TestLatest(t *testing.T) {
	if got := Latest([]string{"latest", "v0.9.0", "v0.10.0", "v0.11.0-rc.1", "edge"}); got != "v0.10.0" {
		t.Fatalf("got %q", got)
	}
	if got := Latest([]string{"latest"}); got != "" {
		t.Fatalf("got %q", got)
	}
	if !Same("v0.10.0", "0.10.0") || Same("0.10.0", "0.9.0") {
		t.Fatal("Same")
	}
}

func TestLatestPrefersFullSpelling(t *testing.T) {
	if got := Latest([]string{"v0.10", "v0", "v0.10.0", "latest"}); got != "v0.10.0" {
		t.Fatalf("got %q", got)
	}
	if IsRelease("v0.10") || !IsRelease("v0.10.0") || IsRelease("1.0.0-rc.1") {
		t.Fatal("IsRelease")
	}
}
