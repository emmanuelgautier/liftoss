// SPDX-License-Identifier: AGPL-3.0-only

package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

type fakeSink struct {
	counts []storage.TelemetryCount
	fail   bool
}

func (f *fakeSink) AddTelemetry(_ context.Context, c []storage.TelemetryCount) error {
	if f.fail {
		return errors.New("db down")
	}
	f.counts = append(f.counts, c...)
	return nil
}

func (f *fakeSink) get(kind, dim, value string) int64 {
	var n int64
	for _, c := range f.counts {
		if c.Kind == kind && c.DimKey == dim && c.DimValue == value {
			n += c.Count
		}
	}
	return n
}

func TestCounterAggregatesAndDeduplicates(t *testing.T) {
	sink := &fakeSink{}
	c := NewCounter(sink, slog.New(slog.DiscardHandler))
	now := time.Date(2026, 11, 10, 23, 59, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	a, b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	hit := func(ip netip.Addr, dims ...Dim) {
		c.Record(Hit{Kind: storage.TelemetryBeacon, ID: "x", IP: ip, UA: "Firefox", Dims: dims})
	}
	hit(a, Dim{DimPath, "/docs"})
	hit(a, Dim{DimPath, "/docs"})
	hit(b, Dim{DimPath, "/"}, Dim{DimCountry, ""})
	hit(netip.Addr{}) // DNT: total only
	if err := c.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := sink.get(storage.TelemetryBeacon, "", ""); got != 4 {
		t.Errorf("total = %d", got)
	}
	if got := sink.get(storage.TelemetryBeacon, DimUnique, ""); got != 2 {
		t.Errorf("unique = %d", got)
	}
	if got := sink.get(storage.TelemetryBeacon, DimPath, "/docs"); got != 2 {
		t.Errorf("path = %d", got)
	}
	if got := sink.get(storage.TelemetryBeacon, DimCountry, ""); got != 0 {
		t.Error("empty dimension values must not be stored")
	}

	// A new UTC day: new salt, the same visitor is unique again.
	sink.counts = nil
	now = now.Add(2 * time.Minute)
	hit(a)
	_ = c.Flush(context.Background())
	if got := sink.get(storage.TelemetryBeacon, DimUnique, ""); got != 1 {
		t.Errorf("unique on the next day = %d", got)
	}
	for _, cnt := range sink.counts {
		if cnt.Day.Format(time.DateOnly) != "2026-11-11" {
			t.Errorf("day = %s", cnt.Day)
		}
	}
}

func TestCounterKeepsCountsWhenFlushFails(t *testing.T) {
	sink := &fakeSink{fail: true}
	c := NewCounter(sink, slog.New(slog.DiscardHandler))
	c.Record(Hit{Kind: storage.TelemetryPixel})
	if err := c.Flush(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	sink.fail = false
	c.Record(Hit{Kind: storage.TelemetryPixel})
	_ = c.Flush(context.Background())
	if got := sink.get(storage.TelemetryPixel, "", ""); got != 2 {
		t.Fatalf("total = %d", got)
	}
}

func TestCounterCapsDimensionValues(t *testing.T) {
	sink := &fakeSink{}
	c := NewCounter(sink, slog.New(slog.DiscardHandler))
	for i := range maxValuesPerDim + 5 {
		c.Record(Hit{Kind: storage.TelemetryBeacon, Dims: []Dim{{DimPath, "/p" + strings.Repeat("x", i)}}})
	}
	_ = c.Flush(context.Background())
	if got := sink.get(storage.TelemetryBeacon, DimPath, OtherValue); got != 5 {
		t.Fatalf("other = %d", got)
	}
}

func TestBotsAndCamo(t *testing.T) {
	for ua, bot := range map[string]bool{
		"": true,
		"Mozilla/5.0 (compatible; Googlebot/2.1)": true,
		"lychee/0.15":            true,
		"curl/8.5.0":             false,
		"Wget/1.21":              false,
		"github-camo (876de43e)": false,
		"Mozilla/5.0 (X11; Linux x86_64) Firefox/130.0": false,
	} {
		if IsBot(ua) != bot {
			t.Errorf("IsBot(%q) = %v", ua, !bot)
		}
	}
	if !IsCamo("github-camo (876de43e)") || IsCamo("curl/8") {
		t.Fatal("IsCamo")
	}
	h := http.Header{}
	if OptOut(h) {
		t.Fatal("no header is not an opt-out")
	}
	h.Set("Sec-GPC", "1")
	if !OptOut(h) {
		t.Fatal("Sec-GPC: 1 is an opt-out")
	}
}

func TestReferrerHostAndPath(t *testing.T) {
	for in, want := range map[string]string{
		"https://News.YCombinator.com:443/item?id=1": "news.ycombinator.com",
		"www.reddit.com":       "www.reddit.com",
		"javascript:alert(1)":  "",
		"https://exa mple.com": "",
		"":                     "",
	} {
		if got := ReferrerHost(in); got != want {
			t.Errorf("ReferrerHost(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"/docs/install?utm_source=x#top":     "/docs/install",
		"https://docs.example.com/guide?a=1": "/guide",
		"docs":                               "/docs",
		"/a b":                               "",
		"/" + strings.Repeat("é", 300):       "/" + strings.Repeat("é", maxPathRunes-1),
	} {
		if got := NormalizePath(in); got != want {
			t.Errorf("NormalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIDs(t *testing.T) {
	id := NewID()
	if !ValidID(id) || id == NewID() {
		t.Fatalf("NewID() = %q", id)
	}
	if ValidID("../../etc") || ValidID(strings.ToUpper(id)) {
		t.Fatal("ValidID accepts bad input")
	}
}

func TestReleaseAssetURL(t *testing.T) {
	u, ok := ReleaseAssetURL("acme", "widget", "v0.10.0", "widget_Linux_x86_64.tar.gz")
	if !ok || u != "https://github.com/acme/widget/releases/download/v0.10.0/widget_Linux_x86_64.tar.gz" {
		t.Fatal(u)
	}
	u, ok = ReleaseAssetURL("o", "r", "latest", "a.zip")
	if !ok || u != "https://github.com/o/r/releases/latest/download/a.zip" {
		t.Fatal(u)
	}
	for _, bad := range [][2]string{{"..", "a"}, {"v1", ".."}, {"v1", "a%2f..%2fb"}, {"v1", "a/b"}, {"", "a"}, {"v1", "//evil.com"}} {
		if _, ok := ReleaseAssetURL("o", "r", bad[0], bad[1]); ok {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestValidLinkTarget(t *testing.T) {
	for target, ok := range map[string]bool{
		"https://raw.githubusercontent.com/o/r/main/install.sh": true,
		"http://example.com/a":            false,
		"https://user:pass@example.com/a": false,
		"https:///nohost":                 false,
		"javascript:alert(1)":             false,
		"https://example.com/a b":         false,
	} {
		if ValidLinkTarget(target) != ok {
			t.Errorf("ValidLinkTarget(%q) = %v", target, !ok)
		}
	}
}

func TestNormalizeClient(t *testing.T) {
	for in, want := range map[string]string{
		"Claude Code":            "claude-code",
		"  Cursor ":              "cursor",
		"claude-ai":              "claude-ai",
		"Visual Studio Code":     "visual-studio-code",
		"my client/1.2.3 (x)":    "my-client-1.2.3-x",
		"":                       "",
		"///":                    "",
		"\xff\xfe":               "",
		strings.Repeat("a", 300): "",
	} {
		if got := NormalizeClient(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if got := NormalizeClient(strings.Repeat("a", 100)); len(got) != 40 {
		t.Errorf("bounded: %d", len(got))
	}
}

func TestNormalizeProtocol(t *testing.T) {
	if NormalizeProtocol("2025-06-18") != "2025-06-18" || NormalizeProtocol("latest") != "" || NormalizeProtocol("2025-06-18; drop") != "" {
		t.Fatal("only a date is a protocol version")
	}
}
