// SPDX-License-Identifier: AGPL-3.0-only

// Package telemetry counts README views, docs page views and downloads for
// `serve public` without tracking people (docs/telemetry.md). Hits are
// aggregated in memory into daily counters and flushed periodically; no
// raw event is ever written. The client IP is only used in memory, for an
// optional country lookup and a same-day de-duplication hash whose salt is
// random, never persisted and replaced at UTC midnight.
package telemetry

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Dimension keys stored in telemetry_daily.dim_key. The total has none.
const (
	DimCountry      = "country"
	DimReferrerHost = "referrer_host"
	DimPath         = "path"
	DimSource       = "source"
	DimAsset        = "asset"
	DimVersion      = "version"
	// DimClient is an MCP client's name, DimProtocol the MCP protocol
	// version it speaks.
	DimClient   = "client"
	DimProtocol = "protocol"
	// DimUnique counts distinct visitors of the day (dim_value is empty).
	DimUnique = "unique"
	// DimUniqueCapped counts hits that could not be de-duplicated because
	// the in-memory set was full: unique counts of that day are partial.
	DimUniqueCapped = "unique_capped"
)

// SourceGitHubReadme marks hits fetched by GitHub's image proxy (Camo).
const SourceGitHubReadme = "github_readme"

// OtherValue replaces dimension values past the per-day cap.
const OtherValue = "other"

const (
	// maxSeen bounds the de-duplication set (16-byte hashes: ~40 MB).
	maxSeen = 1_000_000
	// maxValuesPerDim bounds distinct values of one dimension of one
	// project, kind and day, so forged paths or referrers cannot grow the
	// table without bound; later values count as "other".
	maxValuesPerDim = 500
	// maxPending bounds the counters waiting for a flush; past it, hits
	// only count in totals.
	maxPending = 200_000
)

// Dim is one dimension of a hit.
type Dim struct{ Key, Value string }

// Hit is one counted request.
type Hit struct {
	Scope storage.TelemetryScope
	// Kind is storage.TelemetryPixel, TelemetryBeacon or TelemetryRedirect.
	Kind string
	// ID is the project's telemetry ID, part of the de-duplication hash.
	ID   string
	Dims []Dim
	// IP and UA feed the de-duplication hash; a zero IP means the hit is
	// not de-duplicated (Camo, DNT, Sec-GPC).
	IP netip.Addr
	UA string
}

// Sink stores counters (storage.PublicStore).
type Sink interface {
	AddTelemetry(ctx context.Context, counts []storage.TelemetryCount) error
}

type key struct {
	scope         storage.TelemetryScope
	kind          string
	day           time.Time
	dimKey, value string
}

type slot struct {
	scope  storage.TelemetryScope
	kind   string
	dimKey string
}

// Counter aggregates hits in memory.
type Counter struct {
	sink Sink
	log  *slog.Logger
	now  func() time.Time

	mu      sync.Mutex
	pending map[key]int64
	day     time.Time
	salt    []byte
	seen    map[[16]byte]struct{}
	values  map[slot]map[string]struct{}
}

// NewCounter builds a Counter writing to sink.
func NewCounter(sink Sink, log *slog.Logger) *Counter {
	return &Counter{sink: sink, log: log, now: time.Now, pending: map[key]int64{}}
}

// rotate starts a new UTC day: a fresh random salt and empty sets, so
// hashes of different days cannot be linked. Caller holds mu.
func (c *Counter) rotate(day time.Time) {
	c.day = day
	c.salt = make([]byte, 32)
	if _, err := rand.Read(c.salt); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	c.seen = map[[16]byte]struct{}{}
	c.values = map[slot]map[string]struct{}{}
}

// Record counts a hit. Hits with an invalid scope (telemetry off) are
// dropped by the sink.
func (c *Counter) Record(h Hit) {
	now := c.now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !day.Equal(c.day) {
		c.rotate(day)
	}
	c.add(key{scope: h.Scope, kind: h.Kind, day: day}, 1)
	if len(c.pending) >= maxPending {
		return
	}
	for _, d := range h.Dims {
		if d.Value == "" {
			continue
		}
		c.add(key{scope: h.Scope, kind: h.Kind, day: day, dimKey: d.Key, value: c.bounded(h, d)}, 1)
	}
	if !h.IP.IsValid() {
		return
	}
	mac := hmac.New(sha256.New, c.salt)
	mac.Write([]byte(h.Kind))
	mac.Write([]byte{0})
	mac.Write([]byte(h.ID))
	mac.Write([]byte{0})
	mac.Write(h.IP.AsSlice())
	mac.Write([]byte{0})
	mac.Write([]byte(h.UA))
	var sum [16]byte
	copy(sum[:], mac.Sum(nil))
	if _, ok := c.seen[sum]; ok {
		return
	}
	if len(c.seen) >= maxSeen {
		c.add(key{scope: h.Scope, kind: h.Kind, day: day, dimKey: DimUniqueCapped}, 1)
		return
	}
	c.seen[sum] = struct{}{}
	c.add(key{scope: h.Scope, kind: h.Kind, day: day, dimKey: DimUnique}, 1)
}

func (c *Counter) add(k key, n int64) { c.pending[k] += n }

// bounded returns d.Value, or OtherValue once the dimension already has
// maxValuesPerDim distinct values today. Caller holds mu.
func (c *Counter) bounded(h Hit, d Dim) string {
	s := slot{scope: h.Scope, kind: h.Kind, dimKey: d.Key}
	vals := c.values[s]
	if vals == nil {
		vals = map[string]struct{}{}
		c.values[s] = vals
	}
	if _, ok := vals[d.Value]; ok {
		return d.Value
	}
	if len(vals) >= maxValuesPerDim {
		return OtherValue
	}
	vals[d.Value] = struct{}{}
	return d.Value
}

// Flush writes pending counters. On failure they are kept for the next
// flush (bounded by maxPending).
func (c *Counter) Flush(ctx context.Context) error {
	c.mu.Lock()
	batch := c.pending
	c.pending = map[key]int64{}
	c.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	counts := make([]storage.TelemetryCount, 0, len(batch))
	for k, n := range batch {
		counts = append(counts, storage.TelemetryCount{Scope: k.scope, Kind: k.kind, Day: k.day, DimKey: k.dimKey, DimValue: k.value, Count: n})
	}
	err := c.sink.AddTelemetry(ctx, counts)
	if err != nil {
		c.mu.Lock()
		for k, n := range batch {
			if len(c.pending) < maxPending || k.dimKey == "" {
				c.pending[k] += n
			}
		}
		c.mu.Unlock()
	}
	return err
}

// Run flushes every interval until ctx is cancelled, then flushes once more.
func (c *Counter) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := c.Flush(fctx); err != nil {
				c.log.Error("telemetry final flush failed", "error", err)
			}
			cancel()
			return
		case <-t.C:
			fctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := c.Flush(fctx); err != nil {
				c.log.Error("telemetry flush failed", "error", err)
			}
			cancel()
		}
	}
}
