// SPDX-License-Identifier: AGPL-3.0-only

package osv

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/connectortest"
)

func TestCVSS3BaseScore(t *testing.T) {
	for vector, want := range map[string]float64{
		"CVSS:3.1/AV:N/AC:H/PR:N/UI:N/S:U/C:H/I:H/A:H": 8.1,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:L/A:L": 6.5,
		"CVSS:3.1/AV:N/AC:L/PR:H/UI:N/S:U/C:H/I:H/A:H": 7.2,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N": 6.1,
		"CVSS:3.0/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H": 10,
		"CVSS:3.1/AV:L/AC:L/PR:L/UI:N/S:U/C:N/I:N/A:N": 0,
	} {
		got, err := CVSS3BaseScore(vector)
		if err != nil || got != want {
			t.Errorf("%s: got %v %v, want %v", vector, got, err, want)
		}
	}
	for _, bad := range []string{"", "CVSS:4.0/AV:N", "CVSS:3.1/AV:X/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", "CVSS:3.1/AV:N"} {
		if _, err := CVSS3BaseScore(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
	if Rating(9.8) != "critical" || Rating(7) != "high" || Rating(6.9) != "medium" || Rating(0.1) != "low" {
		t.Fatal("ratings")
	}
}

func TestCheck(t *testing.T) {
	srv, hc := connectortest.New(t, map[string]connectortest.Route{
		"/v1/querybatch":                {File: "testdata/querybatch.json"},
		"/v1/vulns/GHSA-r5fr-rjxr-66jc": {File: "testdata/GHSA-r5fr-rjxr-66jc.json"},
		"/v1/vulns/GHSA-xxjr-mmjv-4gpg": {File: "testdata/GHSA-xxjr-mmjv-4gpg.json"},
	})
	res, err := New(hc, srv.URL).Check(context.Background(), connectors.NPM, "lodash", "4.17.21", []string{"4.17.15", "4.17.21", "4.17.20"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != "4.17.21" || len(res.Vulnerabilities) != 2 {
		t.Fatalf("%+v", res)
	}
	v := res.Vulnerabilities[0]
	if v.ID != "GHSA-r5fr-rjxr-66jc" || v.Severity != "high" || len(v.Fixed) != 1 || v.Fixed[0] != "4.18.0" ||
		v.URL != "https://osv.dev/vulnerability/GHSA-r5fr-rjxr-66jc" {
		t.Fatalf("%+v", v)
	}
	if res.Vulnerabilities[1].Severity != "medium" {
		t.Fatalf("MODERATE maps to medium: %+v", res.Vulnerabilities[1])
	}
	if len(res.VulnerableVersions["4.17.15"]) != 5 || len(res.VulnerableVersions["4.17.20"]) != 4 || len(res.VulnerableVersions["4.17.21"]) != 2 {
		t.Fatalf("%v", res.VulnerableVersions)
	}
	if h := srv.Hits()[0]; h.Method != "POST" || h.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%s %s", h.Method, h.Header.Get("Content-Type"))
	}
}

func TestSeverityFallsBackToCVSS(t *testing.T) {
	var e entry
	_ = json.Unmarshal([]byte(`{"severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H"}]}`), &e)
	if severity(e) != "critical" {
		t.Fatal(severity(e))
	}
	if severity(entry{}) != "unknown" {
		t.Fatal("no rating at all is unknown")
	}
}

func TestEcosystem(t *testing.T) {
	if e, ok := Ecosystem(connectors.Crates); !ok || e != "crates.io" {
		t.Fatal(e)
	}
	if _, ok := Ecosystem(connectors.DockerHub); ok {
		t.Fatal("images have no OSV ecosystem")
	}
}
