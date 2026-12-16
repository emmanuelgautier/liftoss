// SPDX-License-Identifier: AGPL-3.0-only

package ratelimit

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := New(1, 2, 100)
	now := time.Now()
	l.now = func() time.Time { return now }
	if !l.Allow("a") || !l.Allow("a") || l.Allow("a") {
		t.Fatal("burst of 2 expected")
	}
	if !l.Allow("b") {
		t.Fatal("keys are independent")
	}
	now = now.Add(time.Second)
	if !l.Allow("a") {
		t.Fatal("refill after 1s")
	}
}

func TestLimiterBoundsMemory(t *testing.T) {
	l := New(1, 1, 10)
	for i := range 1000 {
		l.Allow(string(rune(i)))
	}
	if len(l.buckets) > 10 {
		t.Fatalf("tracked %d keys", len(l.buckets))
	}
}
