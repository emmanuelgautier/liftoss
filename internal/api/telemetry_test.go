// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

func TestTelemetryRange(t *testing.T) {
	today := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	from, to, err := telemetryRange(httptest.NewRequest("GET", "/x", nil), today)
	if err != nil || !to.Equal(today) || to.Sub(from) != 29*24*time.Hour {
		t.Fatal(from, to, err)
	}
	for _, q := range []string{"?from=2026-11-10&to=2026-11-01", "?from=2024-01-01&to=2026-01-01", "?to=nope"} {
		if _, _, err := telemetryRange(httptest.NewRequest("GET", "/x"+q, nil), today); err == nil {
			t.Errorf("%s accepted", q)
		}
	}
}

func TestTelemetrySnippets(t *testing.T) {
	e := telemetryURLs("https://badges.example.com/", "abc")
	if e.Pixel != "https://badges.example.com/p/abc.svg" || e.Redirect != "https://badges.example.com/r/abc/" {
		t.Fatalf("%+v", e)
	}
	sn := telemetrySnippets(*e, []storage.TelemetryLink{{Name: "install.sh", TargetURL: "https://example.com/install.sh"}})
	var beacon, install string
	for _, s := range sn {
		switch s.ID {
		case "docs_beacon":
			beacon = s.Content
		case "install_install.sh":
			install = s.Content
		}
	}
	if !strings.Contains(beacon, `navigator.sendBeacon("https://badges.example.com/b/abc"`) || !strings.Contains(beacon, "/b/abc.gif") {
		t.Fatal(beacon)
	}
	if install != "curl -fsSL https://badges.example.com/r/abc/install.sh | sh" {
		t.Fatal(install)
	}
}
