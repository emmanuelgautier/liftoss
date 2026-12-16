// SPDX-License-Identifier: AGPL-3.0-only

package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, srv *httptest.Server, private bool) *Client {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	c := New(Options{UserAgent: "liftoss-test", Timeout: 5 * time.Second, MaxBodyBytes: 1024, MaxRetries: 2,
		AllowedHosts: []string{u.Hostname()}, AllowPrivateIPs: private})
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestAllowlist(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil.example.com/", http.StatusFound)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, true)
	if _, err := c.Get(context.Background(), "https://not-allowed.example.com/x", nil); !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Get(context.Background(), "file:///etc/passwd", nil); !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("non-http scheme: %v", err)
	}
	if _, err := c.Get(context.Background(), srv.URL, nil); !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("redirect to a host outside the allowlist must fail: %v", err)
	}
}

func TestPrivateAddressBlocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c := newTestClient(t, srv, false)
	if _, err := c.Get(context.Background(), srv.URL, nil); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("loopback must be blocked at dial time: %v", err)
	}
}

func TestPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "169.254.169.254": false, "100.64.0.1": false,
		"::1": false, "fe80::1": false, "fc00::1": false, "::ffff:127.0.0.1": false, "0.0.0.0": false,
	} {
		if got := PublicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: got %v", addr, got)
		}
	}
}

func TestSizeCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
	}))
	defer srv.Close()
	if _, err := newTestClient(t, srv, true).Get(context.Background(), srv.URL, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestRetryOn5xxAnd429ButNot404(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/flaky":
			if n.Add(1) < 3 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write([]byte(`{}`))
		default:
			n.Add(1)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv, true)
	if _, err := c.Get(context.Background(), srv.URL+"/flaky", nil); err != nil {
		t.Fatalf("should succeed after retries: %v", err)
	}
	n.Store(0)
	_, err := c.Get(context.Background(), srv.URL+"/missing", nil)
	if !IsNotFound(err) || n.Load() != 1 {
		t.Fatalf("404 must not be retried: err=%v calls=%d", err, n.Load())
	}
}

func TestConditionalRequests(t *testing.T) {
	var full atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "liftoss-test" {
			t.Errorf("user agent = %q", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full.Add(1)
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`{"a":1}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, true)
	r1, err := c.Get(context.Background(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := c.Get(context.Background(), srv.URL, nil)
	if err != nil || !r2.FromCache || string(r2.Body) != string(r1.Body) || full.Load() != 1 {
		t.Fatalf("second request should be a 304 served from cache: %+v %v", r2, err)
	}
	// Authenticated requests are never cached.
	h := http.Header{"Authorization": {"Bearer x"}}
	_, _ = c.Get(context.Background(), srv.URL+"/auth", h)
	_, _ = c.Get(context.Background(), srv.URL+"/auth", h)
	if full.Load() != 3 {
		t.Fatalf("authenticated responses must not be cached, full=%d", full.Load())
	}
}

func TestStatusErrorDoesNotLeakQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	_, err := newTestClient(t, srv, true).Get(context.Background(), srv.URL+"/x?token=secret", nil)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("error must not contain the query string: %v", err)
	}
}

func TestBackoffBounds(t *testing.T) {
	for i := 1; i < 20; i++ {
		if d := backoff(i); d <= 0 || d > 30*time.Second+time.Nanosecond {
			t.Fatalf("attempt %d: %s", i, d)
		}
	}
}
