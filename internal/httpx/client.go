// SPDX-License-Identifier: AGPL-3.0-only

// Package httpx is the only way liftoss talks to the outside world. Every
// outbound request goes through a Client, which enforces:
//
//   - a host allowlist (each connector declares its hosts; nothing else is
//     reachable), checked on the first request and on every redirect,
//   - SSRF protection: connections to private, loopback, link-local and
//     other special addresses are refused after DNS resolution, at dial
//     time, so DNS rebinding cannot get around it,
//   - a per-request timeout and a response size cap,
//   - per-host rate limiting,
//   - retries with exponential backoff and full jitter on network errors,
//     429 and 5xx (honouring Retry-After),
//   - conditional requests (ETag / Last-Modified) with an in-memory cache.
package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/time/rate"
)

// Errors.
var (
	ErrHostNotAllowed = errors.New("httpx: host not in the outbound allowlist")
	ErrBlockedAddress = errors.New("httpx: destination address is not allowed")
	ErrTooLarge       = errors.New("httpx: response exceeds the size cap")
)

// StatusError is a non-2xx response that was not retried (or ran out of
// retries).
type StatusError struct {
	Code int
	URL  string
	// RetryAfter is set on 429/503 when the server said when to come back.
	RetryAfter time.Duration
	// Body is the start of the error response (at most MaxErrorBody
	// bytes), for callers that read the service's explanation. It is not
	// part of Error(), so it never reaches a log by accident.
	Body []byte
}

// MaxErrorBody bounds StatusError.Body.
const MaxErrorBody = 2048

func (e *StatusError) Error() string { return fmt.Sprintf("httpx: %s returned HTTP %d", e.URL, e.Code) }

// IsNotFound reports whether err is a 404 or 410.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && (se.Code == http.StatusNotFound || se.Code == http.StatusGone)
}

// Options configures a Client.
type Options struct {
	UserAgent       string
	Timeout         time.Duration
	MaxBodyBytes    int64
	MaxRetries      int
	AllowedHosts    []string
	AllowPrivateIPs bool
	Logger          *slog.Logger
	// Transport replaces the base transport (tests). The dial-time address
	// check only applies to the default transport.
	Transport http.RoundTripper
}

// Client is the shared outbound client.
type Client struct {
	opts  Options
	http  *http.Client
	log   *slog.Logger
	sleep func(context.Context, time.Duration) error

	mu       sync.RWMutex
	allowed  map[string]bool
	limiters map[string]*rate.Limiter
	cache    *condCache
}

// New builds a Client.
func New(o Options) *Client {
	if o.Timeout <= 0 {
		o.Timeout = 20 * time.Second
	}
	if o.MaxBodyBytes <= 0 {
		o.MaxBodyBytes = 16 << 20
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	c := &Client{
		opts:     o,
		log:      o.Logger,
		sleep:    sleepCtx,
		allowed:  map[string]bool{},
		limiters: map[string]*rate.Limiter{},
		cache:    newCondCache(2048, 4<<20),
	}
	c.AllowHosts(o.AllowedHosts...)
	base := o.Transport
	if base == nil {
		base = c.defaultTransport()
	}
	c.http = &http.Client{
		Transport: base,
		Timeout:   o.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("httpx: too many redirects")
			}
			if !c.hostAllowed(req.URL) {
				return fmt.Errorf("%w: redirect to %s", ErrHostNotAllowed, req.URL.Hostname())
			}
			return nil
		},
	}
	return c
}

// AllowHosts adds hosts (exact names, lowercase) to the allowlist.
func (c *Client) AllowHosts(hosts ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, h := range hosts {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			c.allowed[h] = true
		}
	}
}

// SetHostLimit rate-limits requests to host.
func (c *Client) SetHostLimit(host string, perSecond float64, burst int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limiters[strings.ToLower(host)] = rate.NewLimiter(rate.Limit(perSecond), burst)
}

// AllowedHosts lists the allowlist (for docs and diagnostics).
func (c *Client) AllowedHosts() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.allowed))
	for h := range c.allowed {
		out = append(out, h)
	}
	return out
}

func (c *Client) hostAllowed(u *url.URL) bool {
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.allowed[strings.ToLower(u.Hostname())]
}

// Response is a fully read response.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
	// FromCache is true when the server answered 304 and Body is the cached
	// copy.
	FromCache bool
}

// Get performs a GET with optional extra headers (e.g. Authorization).
// Responses to requests carrying Authorization are never cached.
func (c *Client) Get(ctx context.Context, rawURL string, header http.Header) (*Response, error) {
	return c.Do(ctx, http.MethodGet, rawURL, header, nil)
}

// Do performs a request with retries. body may be nil.
func (c *Client) Do(ctx context.Context, method, rawURL string, header http.Header, body []byte) (*Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("httpx: bad url: %w", err)
	}
	if !c.hostAllowed(u) {
		return nil, fmt.Errorf("%w: %s", ErrHostNotAllowed, u.Hostname())
	}
	cacheable := method == http.MethodGet && header.Get("Authorization") == ""
	var lastErr error
	for attempt := 0; attempt <= c.opts.MaxRetries; attempt++ {
		if attempt > 0 {
			wait := backoff(attempt)
			var se *StatusError
			if errors.As(lastErr, &se) && se.RetryAfter > wait {
				wait = se.RetryAfter
			}
			if wait > 2*time.Minute {
				return nil, lastErr
			}
			if err := c.sleep(ctx, wait); err != nil {
				return nil, err
			}
		}
		resp, err := c.once(ctx, method, u, header, body, cacheable)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !retryable(err) {
			return nil, err
		}
		c.log.DebugContext(ctx, "outbound request retry", "host", u.Hostname(), "attempt", attempt+1, "error", err)
	}
	return nil, lastErr
}

func (c *Client) once(ctx context.Context, method string, u *url.URL, header http.Header, body []byte, cacheable bool) (*Response, error) {
	if err := c.wait(ctx, u.Hostname()); err != nil {
		return nil, err
	}
	var rb io.Reader
	if body != nil {
		rb = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rb)
	if err != nil {
		return nil, err
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("User-Agent", c.opts.UserAgent)
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	key := u.String()
	var cached *condEntry
	if cacheable {
		if e, ok := c.cache.get(key); ok {
			cached = &e
			if e.etag != "" {
				req.Header.Set("If-None-Match", e.etag)
			}
			if e.lastModified != "" {
				req.Header.Set("If-Modified-Since", e.lastModified)
			}
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && cached != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return &Response{StatusCode: http.StatusOK, Header: resp.Header, Body: cached.body, FromCache: true}, nil
	}
	if resp.ContentLength > c.opts.MaxBodyBytes {
		return nil, fmt.Errorf("%w (%d bytes from %s)", ErrTooLarge, resp.ContentLength, u.Hostname())
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.opts.MaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > c.opts.MaxBodyBytes {
		return nil, fmt.Errorf("%w (from %s)", ErrTooLarge, u.Hostname())
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &StatusError{Code: resp.StatusCode, URL: redactURL(u), RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			Body: data[:min(len(data), MaxErrorBody)]}
	}
	if cacheable && method == http.MethodGet {
		etag, lm := resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
		if etag != "" || lm != "" {
			c.cache.put(key, condEntry{etag: etag, lastModified: lm, body: data})
		}
	}
	return &Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

func (c *Client) wait(ctx context.Context, host string) error {
	c.mu.RLock()
	l := c.limiters[strings.ToLower(host)]
	c.mu.RUnlock()
	if l == nil {
		return nil
	}
	return l.Wait(ctx)
}

// StdClient returns an *http.Client sharing this client's allowlist,
// address checks, timeout and User-Agent, for libraries that need a plain
// http.Client (DNS-over-HTTPS, OIDC discovery). It does not retry or cache.
func (c *Client) StdClient() *http.Client {
	return &http.Client{
		Timeout:       c.opts.Timeout,
		CheckRedirect: c.http.CheckRedirect,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if !c.hostAllowed(r.URL) {
				return nil, fmt.Errorf("%w: %s", ErrHostNotAllowed, r.URL.Hostname())
			}
			r = r.Clone(r.Context())
			r.Header.Set("User-Agent", c.opts.UserAgent)
			resp, err := c.http.Transport.RoundTrip(r)
			if err != nil {
				return nil, err
			}
			resp.Body = &capReader{rc: resp.Body, left: c.opts.MaxBodyBytes}
			return resp, nil
		}),
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type capReader struct {
	rc   io.ReadCloser
	left int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.rc.Read(p)
	c.left -= int64(n)
	return n, err
}

func (c *capReader) Close() error { return c.rc.Close() }

func (c *Client) defaultTransport() http.RoundTripper {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if !c.opts.AllowPrivateIPs {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return err
			}
			if !PublicAddr(ip) {
				return fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
			}
			return nil
		}
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = dialer.DialContext
	t.Proxy = nil // a proxy would bypass the dial-time address check
	t.MaxIdleConnsPerHost = 4
	t.ResponseHeaderTimeout = c.opts.Timeout
	return t
}

// PublicAddr reports whether ip is a globally routable unicast address.
func PublicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func retryable(err error) bool {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code == http.StatusTooManyRequests || se.Code >= 500
	}
	if errors.Is(err, ErrHostNotAllowed) || errors.Is(err, ErrBlockedAddress) || errors.Is(err, ErrTooLarge) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF)
}

// backoff is exponential with full jitter: uniform in [0, min(30s, 500ms*2^n)].
func backoff(attempt int) time.Duration {
	ceil := 500 * time.Millisecond << min(attempt, 6)
	ceil = min(ceil, 30*time.Second)
	return time.Duration(rand.Int64N(int64(ceil)) + 1) //nolint:gosec // jitter, not security
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t)
	}
	return 0
}

func redactURL(u *url.URL) string {
	c := *u
	c.User = nil
	c.RawQuery = ""
	return c.String()
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// condCache keeps validators and bodies of recent GET responses.
type condCache struct {
	mu      sync.Mutex
	max     int
	maxBody int
	entries map[string]condEntry
	order   []string
}

type condEntry struct {
	etag, lastModified string
	body               []byte
}

func newCondCache(maxEntries, maxBody int) *condCache {
	return &condCache{max: maxEntries, maxBody: maxBody, entries: map[string]condEntry{}}
}

func (c *condCache) get(k string) (condEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	return e, ok
}

func (c *condCache) put(k string, e condEntry) {
	if len(e.body) > c.maxBody {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[k]; !ok {
		c.order = append(c.order, k)
	}
	c.entries[k] = e
	for len(c.order) > c.max {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
}
