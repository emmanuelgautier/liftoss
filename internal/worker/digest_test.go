// SPDX-License-Identifier: AGPL-3.0-only

package worker

import (
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/notify"
)

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func keys(rs []Run) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Key)
	}
	return out
}

func TestDueRuns(t *testing.T) {
	for _, tc := range []struct {
		now  string
		want []string
	}{
		// Monday morning: the weekly digest is not due before 08:00.
		{"2026-11-30 07:59", []string{"failing:2026-11-30"}},
		// 2026-11-30 is a Monday and the last day of the month.
		{"2026-11-30 08:00", []string{"digest.weekly:2026-W49", "failing:2026-11-30"}},
		{"2026-12-01 09:00", []string{"digest.weekly:2026-W49", "digest.monthly:2026-12", "failing:2026-12-01"}},
		// Still within 48 hours of Monday 08:00 and of the 1st at 08:00.
		{"2026-12-02 07:00", []string{"digest.weekly:2026-W49", "digest.monthly:2026-12", "failing:2026-12-02"}},
		{"2026-12-02 08:00", []string{"digest.monthly:2026-12", "failing:2026-12-02"}},
		{"2026-12-03 08:00", []string{"failing:2026-12-03"}},
		{"2026-12-05 12:00", []string{"failing:2026-12-05"}},
		// Sunday belongs to the week that started the Monday before.
		{"2026-12-06 12:00", []string{"failing:2026-12-06"}},
	} {
		if got := keys(DueRuns(at(tc.now))); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: %v, want %v", tc.now, got, tc.want)
		}
	}
	// The monthly key and the ISO week of a year boundary.
	got := keys(DueRuns(at("2027-01-01 10:00")))
	if strings.Join(got, ",") != "digest.monthly:2027-01,failing:2027-01-01" {
		t.Errorf("%v", got)
	}
	if got := keys(DueRuns(at("2027-01-04 08:00"))); got[0] != "digest.weekly:2027-W01" {
		t.Errorf("%v", got)
	}
}

func TestDigestWindows(t *testing.T) {
	w := digestWindow(notify.EventDigestWeekly, at("2026-11-30 08:00"))
	if w.From.Format("2006-01-02") != "2026-11-23" || w.To.Format("2006-01-02") != "2026-11-29" || w.PrevFrom.Format("2006-01-02") != "2026-11-16" || w.Days != 7 || w.PrevDays != 7 {
		t.Fatalf("%+v", w)
	}
	m := digestWindow(notify.EventDigestMonthly, at("2026-12-01 08:00"))
	if m.From.Format("2006-01-02") != "2026-11-01" || m.To.Format("2006-01-02") != "2026-11-30" || m.PrevFrom.Format("2006-01-02") != "2026-10-01" || m.Days != 30 || m.PrevDays != 31 {
		t.Fatalf("%+v", m)
	}
}

func TestRenderDigest(t *testing.T) {
	w := digestWindow(notify.EventDigestWeekly, at("2026-11-30 08:00"))
	complete := digestChannel{Registry: "npm", Identifier: "@acme/widget", Current: 1100, Previous: 1000, CurDays: 7, PrevDays: 7}
	partial := digestChannel{Registry: "pypi", Identifier: "widget", Current: 50, Previous: 0, CurDays: 4, PrevDays: 7}
	fresh := digestChannel{Registry: "crates", Identifier: "widget", Current: 10, Previous: 0, CurDays: 7, PrevDays: 7}
	adoption := 112.4
	title, text, data := renderDigest(w, []digestProject{
		{Name: "Acme Widget", Channels: []digestChannel{complete}, Releases: []string{"1.2.0 (npm)"}, Security: map[string]int{"high": 1, "low": 2}, Listing: 3, Adoption: &adoption, AdoptionQuality: "estimated"},
		{Name: "Partial", Channels: []digestChannel{complete, partial}},
		{Name: "Fresh", Channels: []digestChannel{fresh}},
		{Name: "Quiet"},
	})
	if title != "Weekly digest: 2026-11-23 to 2026-11-29" {
		t.Fatal(title)
	}
	for _, want := range []string{
		"Downloads: 1,100 (+10% vs 1,000)",
		"Releases: 1.2.0 (npm)",
		"Adoption index: 112.4 (100 is the usual level of its own channels, estimated)",
		"Open findings: 1 high, 2 low (security); 3 listing",
		"PyPI widget: 50 (4 of 7 days tracked)", // a gap is not a zero
		"some channels are not fully tracked",
		"none the period before",
		"Downloads: —",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "+Inf") || strings.Contains(text, "NaN") {
		t.Fatal(text)
	}
	if data["projects"] == nil || data["period"] == nil {
		t.Fatal(data)
	}
}
