// SPDX-License-Identifier: AGPL-3.0-only

package telemetry

import (
	"crypto/rand"
	"encoding/base32"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// botTokens are lowercase substrings of crawler, preview, monitoring and
// link-checker user agents. curl and wget are not in the list: they are
// how install scripts and binaries are downloaded.
var botTokens = []string{
	"bot", "crawl", "spider", "slurp", "archiver", "facebookexternalhit", "embedly", "preview",
	"headlesschrome", "lighthouse", "pingdom", "uptimerobot", "statuscake", "monitor", "lychee",
	"linkcheck", "check_link", "validator",
}

// IsBot reports whether a user agent is empty or looks automated. GitHub's
// image proxy (see IsCamo) is not a bot: it fetches on behalf of readers.
func IsBot(ua string) bool {
	if strings.TrimSpace(ua) == "" {
		return true
	}
	if IsCamo(ua) {
		return false
	}
	l := strings.ToLower(ua)
	for _, t := range botTokens {
		if strings.Contains(l, t) {
			return true
		}
	}
	return false
}

// IsCamo reports whether the request comes from GitHub's image proxy
// (README images on github.com), whose IP and UA are GitHub's, not the
// reader's.
func IsCamo(ua string) bool { return strings.HasPrefix(strings.ToLower(ua), "github-camo") }

// OptOut reports whether the client asked not to be tracked (DNT: 1 or
// Sec-GPC: 1): the hit is still counted in the total, without any
// visitor-derived dimension and without de-duplication.
func OptOut(h http.Header) bool {
	return strings.TrimSpace(h.Get("DNT")) == "1" || strings.TrimSpace(h.Get("Sec-GPC")) == "1"
}

var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// ReferrerHost reduces a referrer (a URL or a bare host) to its lowercase
// host name, without port, path or query. Anything else is "".
func ReferrerHost(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 2048 {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if len(h) > 253 || !hostRe.MatchString(h) {
		return ""
	}
	return h
}

// maxPathRunes bounds a stored page path.
const maxPathRunes = 200

// NormalizePath reduces a page path or URL to its path: no scheme, host,
// query or fragment (which may carry personal data), at most 200
// characters, printable only. Anything else is "".
func NormalizePath(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 4096 || !utf8.ValidString(s) {
		return ""
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		s = u.Path
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	for _, r := range s {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) {
			return ""
		}
	}
	if utf8.RuneCountInString(s) > maxPathRunes {
		s = string([]rune(s)[:maxPathRunes])
	}
	return s
}

var idEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

var idRe = regexp.MustCompile(`^[a-z2-7]{24}$`)

// NewID returns a random public telemetry ID (24 base32 characters, 120
// bits).
func NewID() string {
	b := make([]byte, 15)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return strings.ToLower(idEncoding.EncodeToString(b))
}

// ValidID reports whether s has the shape of a telemetry ID.
func ValidID(s string) bool { return idRe.MatchString(s) }

var (
	tagRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
	fileRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,254}$`)
	// LinkNameRe is the shape of a named download link.
	LinkNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// ReleaseAssetURL builds the URL of a release asset of a GitHub repository.
// tag "latest" means the latest release. Tag and file are matched against
// strict patterns (no "/", no "..", no "%"), never concatenated unchecked:
// the redirect can only lead to that repository's release downloads.
func ReleaseAssetURL(owner, repo, tag, file string) (string, bool) {
	if !tagRe.MatchString(tag) || !fileRe.MatchString(file) || strings.Contains(tag, "..") || strings.Contains(file, "..") {
		return "", false
	}
	base := "https://github.com/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/releases/"
	if tag == "latest" {
		return base + "latest/download/" + file, true
	}
	return base + "download/" + tag + "/" + file, true
}

// ValidLinkTarget reports whether a named link may redirect to target: an
// absolute https URL with a host, without credentials, at most 2000 bytes.
func ValidLinkTarget(target string) bool {
	if len(target) > 2000 || strings.ContainsAny(target, " \t\r\n\\") {
		return false
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	return ReferrerHost(u.Hostname()) != ""
}

// maxClientRunes bounds a stored client name.
const maxClientRunes = 40

var (
	clientRe   = regexp.MustCompile(`[^a-z0-9._-]+`)
	protocolRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// NormalizeClient reduces the name an MCP client sent in its initialize
// request (clientInfo.name) to a short lowercase token such as "claude-code"
// or "cursor". Versions are not kept: a name is shared by every user of the
// client, a version string can single out a build. Anything unusable is "".
func NormalizeClient(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > 256 || !utf8.ValidString(s) {
		return ""
	}
	s = strings.Trim(clientRe.ReplaceAllString(s, "-"), "-._")
	if utf8.RuneCountInString(s) > maxClientRunes {
		s = string([]rune(s)[:maxClientRunes])
	}
	return s
}

// NormalizeProtocol keeps an MCP protocol version (a date), or "".
func NormalizeProtocol(s string) string {
	s = strings.TrimSpace(s)
	if protocolRe.MatchString(s) {
		return s
	}
	return ""
}
