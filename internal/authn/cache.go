// SPDX-License-Identifier: AGPL-3.0-only

package authn

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Cache is a TTL cache in front of a Resolver, so a burst of requests (or a
// retry storm with a bad key) does not reach Postgres every time. A revoked
// key or removed member stops working within the TTL.
type Cache struct {
	next Resolver
	ttl  time.Duration
	now  func() time.Time

	mu      sync.Mutex
	members map[string]cacheEntry[[]storage.Membership]
	keys    map[[sha256.Size]byte]cacheEntry[keyResult]
}

type cacheEntry[T any] struct {
	val T
	err error
	exp time.Time
}

type keyResult struct {
	key storage.APIKey
	ws  storage.Workspace
}

const maxCacheEntries = 10_000

// NewCache wraps next. A ttl of 0 disables caching.
func NewCache(next Resolver, ttl time.Duration) *Cache {
	return &Cache{
		next: next, ttl: ttl, now: time.Now,
		members: map[string]cacheEntry[[]storage.Membership]{},
		keys:    map[[sha256.Size]byte]cacheEntry[keyResult]{},
	}
}

// Memberships implements Resolver.
func (c *Cache) Memberships(ctx context.Context, issuer, subject string) ([]storage.Membership, error) {
	if c.ttl <= 0 {
		return c.next.Memberships(ctx, issuer, subject)
	}
	k := issuer + "\x00" + subject
	c.mu.Lock()
	e, ok := c.members[k]
	c.mu.Unlock()
	if ok && c.now().Before(e.exp) {
		return e.val, e.err
	}
	v, err := c.next.Memberships(ctx, issuer, subject)
	if err == nil {
		c.mu.Lock()
		if len(c.members) >= maxCacheEntries {
			clear(c.members)
		}
		c.members[k] = cacheEntry[[]storage.Membership]{val: v, exp: c.now().Add(c.ttl)}
		c.mu.Unlock()
	}
	return v, err
}

// ResolveAPIKey implements Resolver. Unknown keys are cached too (negative
// caching), keyed by the hash, never the key.
func (c *Cache) ResolveAPIKey(ctx context.Context, hash []byte) (storage.APIKey, storage.Workspace, error) {
	if c.ttl <= 0 {
		return c.next.ResolveAPIKey(ctx, hash)
	}
	var k [sha256.Size]byte
	copy(k[:], hash)
	c.mu.Lock()
	e, ok := c.keys[k]
	c.mu.Unlock()
	if ok && c.now().Before(e.exp) {
		return e.val.key, e.val.ws, e.err
	}
	key, ws, err := c.next.ResolveAPIKey(ctx, hash)
	if err == nil || err == storage.ErrNotFound {
		c.mu.Lock()
		if len(c.keys) >= maxCacheEntries {
			clear(c.keys)
		}
		c.keys[k] = cacheEntry[keyResult]{val: keyResult{key, ws}, err: err, exp: c.now().Add(c.ttl)}
		c.mu.Unlock()
	}
	return key, ws, err
}

// TouchAPIKey implements Resolver.
func (c *Cache) TouchAPIKey(ctx context.Context, id uuid.UUID) error {
	return c.next.TouchAPIKey(ctx, id)
}

// Forget drops the cached memberships of an identity, so a change made by
// this process (an accepted invitation) is visible immediately.
func (c *Cache) Forget(issuer, subject string) {
	c.mu.Lock()
	delete(c.members, issuer+"\x00"+subject)
	c.mu.Unlock()
}
