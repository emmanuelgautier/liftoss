// SPDX-License-Identifier: AGPL-3.0-only

package telemetry

import (
	"fmt"
	"net/netip"
	"regexp"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Geo maps an IP address to an ISO 3166-1 alpha-2 country code ("" when
// unknown).
type Geo interface {
	Country(ip netip.Addr) string
}

// MMDB looks countries up in a local MaxMind DB file (DB-IP Lite Country,
// GeoLite2 Country or any database with country.iso_code). No lookup
// service is ever called.
type MMDB struct{ r *maxminddb.Reader }

// OpenMMDB opens and verifies a MaxMind DB file.
func OpenMMDB(path string) (*MMDB, error) {
	r, err := maxminddb.Open(path)
	if err != nil {
		return nil, fmt.Errorf("telemetry: open GeoIP database: %w", err)
	}
	if err := r.Verify(); err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("telemetry: invalid GeoIP database: %w", err)
	}
	return &MMDB{r: r}, nil
}

var countryRe = regexp.MustCompile(`^[A-Z]{2}$`)

// Country implements Geo.
func (m *MMDB) Country(ip netip.Addr) string {
	if m == nil || !ip.IsValid() {
		return ""
	}
	var rec struct {
		Country struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := m.r.Lookup(ip.Unmap()).Decode(&rec); err != nil || !countryRe.MatchString(rec.Country.ISOCode) {
		return ""
	}
	return rec.Country.ISOCode
}

// Close releases the database.
func (m *MMDB) Close() error { return m.r.Close() }
