// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func day(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }

func TestBackfillRange(t *testing.T) {
	now := day("2026-12-05")
	// No history yet: up to yesterday, a year.
	lo, hi, err := backfillRange("", "", time.Time{}, false, now)
	if err != nil || hi != day("2026-12-04") || lo != day("2026-12-04").AddDate(0, 0, -364) {
		t.Fatalf("%v %v %v", lo, hi, err)
	}
	// pypistats already provides 2026-06-08 onwards: end the day before.
	first := day("2026-06-08")
	lo, hi, err = backfillRange("2025-01-01", "", first, true, now)
	if err != nil || lo != day("2025-01-01") || hi != day("2026-06-07") {
		t.Fatalf("%v %v %v", lo, hi, err)
	}
	// A --to that reaches into provided days is cut: asking for them only costs money.
	if _, hi, _ = backfillRange("2025-01-01", "2026-12-01", first, true, now); hi != day("2026-06-07") {
		t.Fatalf("hi = %v", hi)
	}
	// Nothing left to fill.
	if _, _, err = backfillRange("2026-07-01", "", first, true, now); err == nil || !strings.Contains(err.Error(), "nothing to fill") {
		t.Fatalf("%v", err)
	}
	for _, bad := range [][2]string{{"yesterday", ""}, {"", "2026/01/01"}} {
		if _, _, err = backfillRange(bad[0], bad[1], time.Time{}, false, now); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestPickDistribution(t *testing.T) {
	a, b := storage.Distribution{Identifier: "widget"}, storage.Distribution{Identifier: "widget-extra"}
	if _, err := pickDistribution(nil, ""); err == nil {
		t.Error("no distribution")
	}
	if d, err := pickDistribution([]storage.Distribution{a}, ""); err != nil || d.Identifier != "widget" {
		t.Errorf("only one: %v %v", d, err)
	}
	if _, err := pickDistribution([]storage.Distribution{a, b}, ""); err == nil {
		t.Error("several need --package")
	}
	if d, err := pickDistribution([]storage.Distribution{a, b}, "Widget-Extra"); err != nil || d.Identifier != "widget-extra" {
		t.Errorf("named: %v %v", d, err)
	}
	if _, err := pickDistribution([]storage.Distribution{a}, "other"); err == nil {
		t.Error("unknown package")
	}
}

func TestDescribeEstimate(t *testing.T) {
	got := describeEstimate(2<<40, 10<<30, 6.25)
	if !strings.Contains(got, "2048.00 GiB") || !strings.Contains(got, "12.50 USD") || !strings.Contains(got, "estimate") {
		t.Fatalf("%q", got)
	}
	if strings.Contains(describeEstimate(1<<30, 10<<30, 0), "USD") {
		t.Fatal("a price of 0 hides the cost")
	}
	if !strings.Contains(describeEstimate(-1, 1, 1), "did not say") {
		t.Fatal("an unknown size must be said, not shown as 0")
	}
}
