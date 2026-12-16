// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"strings"
	"testing"
	"time"
)

func TestPageEscapesAndShowsMissingData(t *testing.T) {
	body, err := render(pageData{
		Name: `<script>alert(1)</script>`, Description: `a "quoted" <b>description</b>`, RepoURL: "javascript:alert(1)",
		Totals: []pageMetric{{Label: "Installs", Value: "1,200"}, {Label: "Downloads", Quality: "unavailable", Note: "no counts"}},
		Cards: []pageCard{{Registry: "scoop", Name: "Scoop", URL: "https://scoop.sh", Metrics: []pageMetric{{Label: "Downloads", Quality: "unavailable"}}}},
		Generated: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if strings.Contains(s, "<script>alert") || strings.Contains(s, "<b>description") || strings.Contains(s, `href="javascript:`) {
		t.Fatalf("not escaped:\n%s", s)
	}
	// A number that does not exist is a dash, never a zero.
	if !strings.Contains(s, "—") || strings.Contains(s, ">0<") {
		t.Fatalf("missing data:\n%s", s)
	}
	if !strings.Contains(s, "1,200") || !strings.Contains(s, "2026-11-29") {
		t.Fatal(s)
	}
}

func TestNumber(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567"} {
		if got := number(in); got != want {
			t.Errorf("%d: %s", in, got)
		}
	}
}
