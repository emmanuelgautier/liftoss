// SPDX-License-Identifier: AGPL-3.0-only

// Package bigquery reads daily PyPI downloads from the public dataset
// bigquery-public-data.pypi.file_downloads, to fill the history pypistats.org
// no longer keeps (about 180 days). It is optional, off by default and run by
// the operator (`liftoss pypi-backfill`), with their own Google service
// account and their own billing project: querying the dataset costs money, so
// every query shows its estimate first and carries a hard byte cap. See
// docs/connectors/pypi.md.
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
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/storage"
)

// Default endpoints.
const (
	DefaultAPIURL   = "https://bigquery.googleapis.com"
	DefaultTokenURL = "https://oauth2.googleapis.com/token" //nolint:gosec // an endpoint, not a credential
	scope           = "https://www.googleapis.com/auth/bigquery"
)

// Hosts lists the hosts the backfill calls. They are only ever added to the
// allowlist of the backfill command's own client, never to the worker's.
func Hosts() []string { return []string{"bigquery.googleapis.com", "oauth2.googleapis.com"} }

// MirrorClients are the installers whose downloads are mirrors synchronizing
// PyPI, not people installing: they are left out, like pypistats.org's
// default "without mirrors" view.
var MirrorClients = []string{"bandersnatch", "z3c.pypimirror", "Artifactory", "devpi"}

// ServiceAccount is a Google service account key. Only the fields the
// token request needs are read; the key never leaves this package.
type ServiceAccount struct {
	Email string
	key   *rsa.PrivateKey
}

// LoadServiceAccount reads a service account JSON key file.
func LoadServiceAccount(path string) (ServiceAccount, error) {
	b, err := os.ReadFile(path) //nolint:gosec // an operator-configured path
	if err != nil {
		return ServiceAccount{}, fmt.Errorf("read service account key: %w", err)
	}
	return ParseServiceAccount(b)
}

// ParseServiceAccount parses a service account JSON key.
func ParseServiceAccount(b []byte) (ServiceAccount, error) {
	var f struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
	}
	if err := json.Unmarshal(b, &f); err != nil || f.Type != "service_account" || f.ClientEmail == "" || f.PrivateKey == "" {
		return ServiceAccount{}, errors.New("not a Google service account key (expected the JSON key file with type service_account)")
	}
	block, _ := pem.Decode([]byte(f.PrivateKey))
	if block == nil {
		return ServiceAccount{}, errors.New("the service account's private_key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return ServiceAccount{}, errors.New("the service account's private_key cannot be parsed")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return ServiceAccount{}, errors.New("the service account's private_key is not RSA")
	}
	return ServiceAccount{Email: f.ClientEmail, key: rk}, nil
}

// Client queries BigQuery.
type Client struct {
	http     *httpx.Client
	sa       ServiceAccount
	project  string
	api      string
	tokenURL string
	now      func() time.Time
	token    string
	tokenExp time.Time
	// poll is how long to wait between checks of a running query.
	poll time.Duration
}

// New builds a Client for a service account and a billing project; empty
// URLs use Google's.
func New(c *httpx.Client, sa ServiceAccount, project, apiURL, tokenURL string) *Client {
	if apiURL == "" {
		apiURL = DefaultAPIURL
	}
	if tokenURL == "" {
		tokenURL = DefaultTokenURL
	}
	return &Client{http: c, sa: sa, project: project, api: strings.TrimRight(apiURL, "/"), tokenURL: tokenURL, now: time.Now, poll: 2 * time.Second}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// accessToken signs a JWT with the service account's key and exchanges it
// for a short-lived access token limited to the BigQuery scope.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	if c.token != "" && c.now().Before(c.tokenExp.Add(-time.Minute)) {
		return c.token, nil
	}
	now := c.now()
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": c.sa.Email, "scope": scope, "aud": c.tokenURL, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	signing := b64(hdr) + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.sa.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {signing + "." + b64(sig)}}
	h := http.Header{}
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(ctx, http.MethodPost, c.tokenURL, h, []byte(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("bigquery: token request failed: %w", explain(err))
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if json.Unmarshal(resp.Body, &tok) != nil || tok.AccessToken == "" {
		return "", errors.New("bigquery: the token endpoint returned no access token")
	}
	c.token, c.tokenExp = tok.AccessToken, now.Add(time.Duration(tok.ExpiresIn)*time.Second)
	return c.token, nil
}

// explain adds Google's own message to an HTTP error.
func explain(err error) error {
	var se *httpx.StatusError
	if !errors.As(err, &se) {
		return err
	}
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(se.Body, &e)
	msg := e.Error.Message
	if msg == "" {
		msg = e.Description
	}
	if msg == "" {
		return err
	}
	return fmt.Errorf("HTTP %d: %s", se.Code, msg)
}

var pypiNameSep = regexp.MustCompile(`[-_.]+`)

// Normalize applies PEP 503 name normalization, the form of the dataset's
// project column.
func Normalize(name string) string { return strings.ToLower(pypiNameSep.ReplaceAllString(name, "-")) }

const downloadsSQL = "SELECT FORMAT_DATE('%F', DATE(timestamp)) AS day, COUNT(*) AS downloads\n" +
	"FROM `bigquery-public-data.pypi.file_downloads`\n" +
	"WHERE project = @project AND timestamp >= TIMESTAMP(@from) AND timestamp < TIMESTAMP(@until)\n" +
	"  AND (details.installer.name IS NULL OR details.installer.name NOT IN UNNEST(@mirrors))\n" +
	"GROUP BY day ORDER BY day"

// Estimate is what a query would process, from a dry run (which is free).
type Estimate struct {
	Bytes int64
}

// Downloads is the daily download counts of a package between from and to
// (inclusive, UTC days), or, when dryRun is set, only the estimate. maxBytes
// is a hard cap: BigQuery refuses the query rather than bill more.
func (c *Client) Downloads(ctx context.Context, pkg string, from, to time.Time, dryRun bool, maxBytes int64) ([]storage.DailyPoint, Estimate, error) {
	body := map[string]any{
		"query": downloadsSQL, "useLegacySql": false, "dryRun": dryRun, "parameterMode": "NAMED", "timeoutMs": 60000,
		"maximumBytesBilled": strconv.FormatInt(maxBytes, 10),
		"queryParameters": []any{
			param("project", "STRING", Normalize(pkg)),
			param("from", "STRING", from.UTC().Format(time.DateOnly)),
			param("until", "STRING", to.UTC().AddDate(0, 0, 1).Format(time.DateOnly)),
			mirrorsParam(),
		},
	}
	var qr queryResponse
	if err := c.post(ctx, "/bigquery/v2/projects/"+url.PathEscape(c.project)+"/queries", body, &qr); err != nil {
		return nil, Estimate{}, err
	}
	est := Estimate{Bytes: atoi(qr.TotalBytesProcessed)}
	if dryRun {
		return nil, est, nil
	}
	for tries := 0; !qr.JobComplete; tries++ {
		if tries >= 60 {
			return nil, est, errors.New("bigquery: the query did not finish in time")
		}
		select {
		case <-ctx.Done():
			return nil, est, ctx.Err()
		case <-time.After(c.poll):
		}
		q := "/bigquery/v2/projects/" + url.PathEscape(c.project) + "/queries/" + url.PathEscape(qr.JobReference.JobID) + "?timeoutMs=30000"
		if qr.JobReference.Location != "" {
			q += "&location=" + url.QueryEscape(qr.JobReference.Location)
		}
		qr = queryResponse{}
		if err := c.get(ctx, q, &qr); err != nil {
			return nil, est, err
		}
	}
	est.Bytes = atoi(qr.TotalBytesProcessed)
	var out []storage.DailyPoint
	for _, r := range qr.Rows {
		if len(r.F) != 2 {
			continue
		}
		day, err := time.Parse(time.DateOnly, r.F[0].V)
		n := atoi(r.F[1].V)
		if err != nil || n < 0 {
			continue
		}
		// The dataset is not identical to what pypistats.org publishes (its
		// mirror filter is its own), so these are estimates.
		out = append(out, storage.DailyPoint{Day: day, Value: n, Quality: storage.QualityEstimated})
	}
	return out, est, nil
}

type queryResponse struct {
	JobComplete         bool   `json:"jobComplete"`
	TotalBytesProcessed string `json:"totalBytesProcessed"`
	JobReference        struct {
		JobID    string `json:"jobId"`
		Location string `json:"location"`
	} `json:"jobReference"`
	Rows []struct {
		F []struct {
			V string `json:"v"`
		} `json:"f"`
	} `json:"rows"`
}

func param(name, typ, value string) map[string]any {
	return map[string]any{"name": name, "parameterType": paramType{Type: typ}, "parameterValue": map[string]string{"value": value}}
}

// mirrorsParam is the ARRAY<STRING> parameter of the mirror installers.
func mirrorsParam() map[string]any {
	return map[string]any{
		"name":           "mirrors",
		"parameterType":  paramType{Type: "ARRAY", ArrayType: &paramType{Type: "STRING"}},
		"parameterValue": map[string]any{"arrayValues": stringValues(MirrorClients)},
	}
}

type paramType struct {
	Type      string     `json:"type"`
	ArrayType *paramType `json:"arrayType,omitempty"`
}

func stringValues(in []string) []map[string]string {
	out := make([]map[string]string, 0, len(in))
	for _, s := range in {
		out = append(out, map[string]string{"value": s})
	}
	return out
}

func atoi(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return -1
	}
	return n
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPost, path, b, out)
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.call(ctx, http.MethodGet, path, nil, out)
}

func (c *Client) call(ctx context.Context, method, path string, body []byte, out any) error {
	tok, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+tok)
	h.Set("Content-Type", "application/json")
	resp, err := c.http.Do(ctx, method, c.api+path, h, body)
	if err != nil {
		return fmt.Errorf("bigquery: %w", explain(err))
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("bigquery: decode response: %w", err)
	}
	return nil
}
