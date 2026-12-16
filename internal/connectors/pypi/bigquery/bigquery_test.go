// SPDX-License-Identifier: AGPL-3.0-only

package bigquery

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// fake is a Google that records what it was asked and answers with canned
// results.
type fake struct {
	mu      sync.Mutex
	key     *rsa.PrivateKey
	queries []map[string]any
	tokens  int
	// running makes the first query answer "not complete".
	running bool
}

func newFake(t *testing.T) (*fake, *Client) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{key: key}
	srv := httptest.NewServer(http.HandlerFunc(f.serve(t)))
	t.Cleanup(srv.Close)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	sa, err := ParseServiceAccount(mustJSON(map[string]string{
		"type": "service_account", "client_email": "backfill@acme.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	}))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(srv.URL)
	hc := httpx.New(httpx.Options{UserAgent: "test", Timeout: 5 * time.Second, MaxBodyBytes: 1 << 20, AllowedHosts: []string{u.Hostname()}, AllowPrivateIPs: true})
	c := New(hc, sa, "acme-billing", srv.URL, srv.URL+"/token")
	c.poll = time.Millisecond
	return f, c
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func (f *fake) serve(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/token":
			f.tokens++
			form, _ := url.ParseQuery(string(b))
			if !f.validAssertion(form.Get("assertion")) || form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
				http.Error(w, `{"error_description":"bad assertion"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"tok-1","expires_in":3600}`))
		case r.Header.Get("Authorization") != "Bearer tok-1":
			http.Error(w, "{}", http.StatusUnauthorized)
		case r.Method == http.MethodPost && r.URL.Path == "/bigquery/v2/projects/acme-billing/queries":
			var q map[string]any
			_ = json.Unmarshal(b, &q)
			f.queries = append(f.queries, q)
			if q["dryRun"] == true {
				_, _ = w.Write([]byte(`{"jobComplete":true,"totalBytesProcessed":"5000000000"}`))
				return
			}
			if q["maximumBytesBilled"] == "4000000000" {
				http.Error(w, `{"error":{"message":"Query exceeded limit for bytes billed: 4000000000. 5000000000 or higher required."}}`, http.StatusBadRequest)
				return
			}
			if f.running {
				f.running = false
				_, _ = w.Write([]byte(`{"jobComplete":false,"jobReference":{"jobId":"job1","location":"US"}}`))
				return
			}
			_, _ = w.Write([]byte(rows))
		case r.Method == http.MethodGet && r.URL.Path == "/bigquery/v2/projects/acme-billing/queries/job1":
			if r.URL.Query().Get("location") != "US" {
				t.Errorf("the job's location is needed to poll it: %s", r.URL)
			}
			_, _ = w.Write([]byte(rows))
		default:
			http.NotFound(w, r)
		}
	}
}

const rows = `{"jobComplete":true,"totalBytesProcessed":"1234","rows":[
 {"f":[{"v":"2026-01-01"},{"v":"120"}]},{"f":[{"v":"2026-01-02"},{"v":"95"}]},{"f":[{"v":"nonsense"},{"v":"1"}]}]}`

// validAssertion checks the JWT's signature with the public key and its claims.
func (f *fake) validAssertion(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct {
		Iss, Scope, Aud string
	}
	_ = json.Unmarshal(cb, &c)
	return c.Iss == "backfill@acme.iam.gserviceaccount.com" && c.Scope == scope && strings.HasSuffix(c.Aud, "/token")
}

func day(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }

func TestDryRunIsFreeAndRealRunReturnsDays(t *testing.T) {
	f, c := newFake(t)
	_, est, err := c.Downloads(context.Background(), "My_Pkg", day("2026-01-01"), day("2026-01-31"), true, 10e9)
	if err != nil || est.Bytes != 5_000_000_000 {
		t.Fatalf("dry run: %+v %v", est, err)
	}
	pts, est, err := c.Downloads(context.Background(), "My_Pkg", day("2026-01-01"), day("2026-01-31"), false, 10e9)
	if err != nil || est.Bytes != 1234 {
		t.Fatalf("%+v %v", est, err)
	}
	// The malformed row is skipped; counts are estimates, not pypistats' numbers.
	if len(pts) != 2 || pts[0].Value != 120 || !pts[0].Day.Equal(day("2026-01-01")) || pts[0].Quality != storage.QualityEstimated {
		t.Fatalf("%+v", pts)
	}
	q := f.queries[1]
	if q["dryRun"] != false || q["useLegacySql"] != false || q["maximumBytesBilled"] != "10000000000" {
		t.Fatalf("the cap and standard SQL must always be sent: %v", q)
	}
	// The package name is a parameter, normalized, never part of the SQL.
	if strings.Contains(q["query"].(string), "my-pkg") || !strings.Contains(string(mustJSON(q["queryParameters"])), `"my-pkg"`) {
		t.Fatalf("parameters: %v", q)
	}
	if f.tokens != 1 {
		t.Fatalf("the access token must be reused: %d token requests", f.tokens)
	}
}

func TestByteCapIsEnforcedAndExplained(t *testing.T) {
	_, c := newFake(t)
	_, _, err := c.Downloads(context.Background(), "x", day("2026-01-01"), day("2026-01-31"), false, 4_000_000_000)
	if err == nil || !strings.Contains(err.Error(), "exceeded limit for bytes billed") {
		t.Fatalf("Google's explanation must reach the operator: %v", err)
	}
}

func TestSlowQueriesArePolled(t *testing.T) {
	f, c := newFake(t)
	f.running = true
	pts, _, err := c.Downloads(context.Background(), "x", day("2026-01-01"), day("2026-01-31"), false, 10e9)
	if err != nil || len(pts) != 2 {
		t.Fatalf("%v %v", pts, err)
	}
}

func TestServiceAccountParsing(t *testing.T) {
	for name, in := range map[string]string{
		"not json":      "nope",
		"wrong type":    `{"type":"authorized_user","client_email":"a","private_key":"k"}`,
		"no key":        `{"type":"service_account","client_email":"a"}`,
		"key not PEM":   `{"type":"service_account","client_email":"a","private_key":"abc"}`,
		"key not valid": `{"type":"service_account","client_email":"a","private_key":"-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"}`,
	} {
		if _, err := ParseServiceAccount([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "AAAA") {
			t.Errorf("%s: the key leaked into the error", name)
		}
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{"My_Pkg": "my-pkg", "zope.interface": "zope-interface", "a--b": "a-b", "attrs": "attrs"} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}
