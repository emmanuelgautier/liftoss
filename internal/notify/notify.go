// SPDX-License-Identifier: AGPL-3.0-only

// Package notify sends alerts (a security alert, a milestone crossed) to a
// workspace's channels: a generic signed webhook, Slack or Discord.
//
// Only the worker sends, through its own internal/httpx client whose
// allowlist is the operator's notifications.allowed_hosts: a channel can
// never make liftoss call a host the operator did not list, and the
// dial-time guard still refuses private addresses. A channel's URL is a
// secret (a Slack or Discord webhook URL grants posting rights), so it is
// stored sealed and never logged, returned by the API or put in an error.
package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
	"github.com/emmanuelgautier/liftoss/internal/secrets"
)

// AAD is the additional data a channel's target is sealed with, binding it
// to its workspace.
func AAD(workspaceID uuid.UUID) []byte {
	return secrets.CredentialAAD(workspaceID.String(), "notification_channel")
}

// Event types a channel can subscribe to.
const (
	EventSecurityAlert = "security.alert"
	EventMilestone     = "milestone.crossed"
	// EventCollectionFailing: a distribution could not be collected for
	// three days.
	EventCollectionFailing = "collection.failing"
	// EventRelease: a new release was published on a channel.
	EventRelease = "release.detected"
	// EventListingRemoved: an entry that was listed in a directory (an MCP
	// registry) is no longer found there.
	EventListingRemoved = "listing.removed"
	// EventDigestWeekly and EventDigestMonthly: a summary of the period.
	EventDigestWeekly  = "digest.weekly"
	EventDigestMonthly = "digest.monthly"
	// EventCollectionCompleted, EventFindingOpened and EventFindingResolved
	// are for automation: they are frequent, so only generic webhooks can
	// subscribe to them (see WebhookOnly).
	EventCollectionCompleted = "collection.completed"
	EventFindingOpened       = "finding.opened"
	EventFindingResolved     = "finding.resolved"
	// EventTest is only ever sent by "send a test".
	EventTest = "test"
)

// Events lists the subscribable event types.
func Events() []string {
	return []string{EventSecurityAlert, EventMilestone, EventRelease, EventListingRemoved, EventCollectionFailing, EventDigestWeekly, EventDigestMonthly,
		EventCollectionCompleted, EventFindingOpened, EventFindingResolved}
}

// WebhookOnly reports whether an event is only sent to generic webhooks:
// a chat channel or an inbox would drown in it.
func WebhookOnly(event string) bool {
	switch event {
	case EventCollectionCompleted, EventFindingOpened, EventFindingResolved:
		return true
	}
	return false
}

// Channel kinds.
const (
	KindWebhook = "webhook"
	KindSlack   = "slack"
	KindDiscord = "discord"
	KindMatrix  = "matrix"
	KindEmail   = "email"
)

// Kinds lists the channel kinds.
func Kinds() []string { return []string{KindWebhook, KindSlack, KindDiscord, KindMatrix, KindEmail} }

// SignatureHeader carries "sha256=<hex HMAC of the body>" on a generic
// webhook with a secret.
const SignatureHeader = "X-Liftoss-Signature"

// Event is what happened.
type Event struct {
	Type string `json:"type"`
	// Project is the project's name and slug.
	Project     string `json:"project"`
	ProjectSlug string `json:"project_slug"`
	// ProjectID routes the event to the channels that follow the project
	// (zero for a digest, which covers several).
	ProjectID  uuid.UUID `json:"project_id"`
	Title      string    `json:"title"`
	Text       string    `json:"text"`
	URL        string    `json:"url,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
	// Data is the event's machine-readable details (severity, metric,
	// threshold…). Never secrets.
	Data map[string]any `json:"data,omitempty"`
}

// Target is where a channel sends; it is what gets sealed.
type Target struct {
	// URL is the webhook URL, or a Matrix homeserver's base URL.
	URL string `json:"url,omitempty"`
	// Secret signs a generic webhook (optional) or is a Matrix access
	// token (required).
	Secret string `json:"secret,omitempty"`
	// Room is a Matrix room ID ("!abc:example.org").
	Room string `json:"room,omitempty"`
	// To is the recipient of an email channel.
	To string `json:"to,omitempty"`
}

// ErrInvalid wraps problems with a channel's definition; the message is
// safe to show.
var ErrInvalid = errors.New("invalid notification channel")

var matrixRoomRe = regexp.MustCompile(`^![A-Za-z0-9._=/+-]{1,200}:[A-Za-z0-9.:-]{1,200}$`)

// ValidateTarget checks a target against the configuration and returns the
// host shown for the channel (the receiver's host, or the recipient's
// domain for email).
func ValidateTarget(kind string, t Target, cfg config.NotificationsConfig) (string, error) {
	if !slices.Contains(Kinds(), kind) {
		return "", fmt.Errorf("%w: kind must be one of %s", ErrInvalid, strings.Join(Kinds(), ", "))
	}
	if kind == KindEmail {
		if cfg.SMTP.Host == "" {
			return "", fmt.Errorf("%w: email is not available: the operator has not configured notifications.smtp", ErrInvalid)
		}
		if t.URL != "" || t.Secret != "" || t.Room != "" {
			return "", fmt.Errorf("%w: an email channel only has a recipient", ErrInvalid)
		}
		a, err := mail.ParseAddress(strings.TrimSpace(t.To))
		if err != nil || a.Name != "" || len(a.Address) > 254 || strings.ContainsAny(a.Address, "\r\n") {
			return "", fmt.Errorf("%w: to must be an email address", ErrInvalid)
		}
		_, domain, _ := strings.Cut(a.Address, "@")
		return strings.ToLower(domain), nil
	}
	if t.To != "" {
		return "", fmt.Errorf("%w: only an email channel has a recipient", ErrInvalid)
	}
	u, err := url.Parse(strings.TrimSpace(t.URL))
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("%w: url must be an https URL without credentials", ErrInvalid)
	}
	if u.Scheme != "https" {
		return "", fmt.Errorf("%w: url must use https", ErrInvalid)
	}
	host := strings.ToLower(u.Hostname())
	if u.Port() != "" && u.Port() != "443" {
		return "", fmt.Errorf("%w: only the default https port is allowed", ErrInvalid)
	}
	if !slices.ContainsFunc(cfg.AllowedHosts, func(h string) bool { return strings.EqualFold(h, host) }) {
		return "", fmt.Errorf("%w: %s is not in notifications.allowed_hosts (ask the operator to add it)", ErrInvalid, host)
	}
	switch kind {
	case KindMatrix:
		if !matrixRoomRe.MatchString(t.Room) {
			return "", fmt.Errorf("%w: room must be a Matrix room ID such as !abc:example.org (not an alias)", ErrInvalid)
		}
		if t.Secret == "" || len(t.Secret) > 500 {
			return "", fmt.Errorf("%w: an access token is required (at most 500 characters)", ErrInvalid)
		}
		return host, nil
	case KindWebhook:
		if len(t.Secret) > 200 {
			return "", fmt.Errorf("%w: secret is too long", ErrInvalid)
		}
	default:
		if t.Secret != "" {
			return "", fmt.Errorf("%w: only a generic webhook has a signing secret", ErrInvalid)
		}
	}
	if t.Room != "" && kind != KindMatrix {
		return "", fmt.Errorf("%w: only a Matrix channel has a room", ErrInvalid)
	}
	return host, nil
}

// NewClient builds the outbound client for notifications.
func NewClient(cfg config.NotificationsConfig, userAgent string, log *slog.Logger) *httpx.Client {
	return httpx.New(httpx.Options{
		UserAgent: userAgent, Timeout: cfg.Timeout, MaxBodyBytes: 64 << 10, MaxRetries: 2, AllowedHosts: cfg.AllowedHosts, Logger: log,
	})
}

// Sender delivers events: over HTTP through the shared client, and by email
// through the operator's SMTP server.
type Sender struct {
	http    *httpx.Client
	smtp    config.SMTPConfig
	timeout time.Duration
}

// Option configures a Sender.
type Option func(*Sender)

// WithSMTP enables email channels.
func WithSMTP(c config.SMTPConfig, timeout time.Duration) Option {
	return func(s *Sender) { s.smtp, s.timeout = c, timeout }
}

// New builds a Sender on c.
func New(c *httpx.Client, opts ...Option) *Sender {
	s := &Sender{http: c, timeout: 10 * time.Second}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Send posts the event to the target. The returned error never contains
// the URL: it is a short, safe status (also what a channel shows as its
// last status).
func (s *Sender) Send(ctx context.Context, kind string, t Target, ev Event) error {
	if kind == KindEmail {
		return safeError(s.sendMail(ctx, t.To, ev))
	}
	body, err := payload(kind, ev)
	if err != nil {
		return err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	method, target := http.MethodPost, t.URL
	if kind == KindMatrix {
		method = http.MethodPut
		target = matrixURL(t, ev)
		h.Set("Authorization", "Bearer "+t.Secret)
	}
	if kind == KindWebhook {
		h.Set("X-Liftoss-Event", ev.Type)
		if t.Secret != "" {
			m := hmac.New(sha256.New, []byte(t.Secret))
			m.Write(body)
			h.Set(SignatureHeader, "sha256="+hex.EncodeToString(m.Sum(nil)))
		}
	}
	_, err = s.http.Do(ctx, method, target, h, body)
	return safeError(err)
}

func safeError(err error) error {
	if err == nil {
		return nil
	}
	var se *httpx.StatusError
	var sm safeMsg
	switch {
	case errors.As(err, &sm):
		return sm
	case errors.As(err, &se):
		return fmt.Errorf("HTTP %d", se.Code)
	case errors.Is(err, httpx.ErrHostNotAllowed):
		return errors.New("host not allowed")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return errors.New("timed out")
	}
	return errors.New("request failed")
}

func payload(kind string, ev Event) ([]byte, error) {
	switch kind {
	case KindSlack:
		return json.Marshal(map[string]any{"text": markdown(ev, true)})
	case KindDiscord:
		// Discord rejects more than 2000 characters.
		return json.Marshal(map[string]any{"content": truncate(markdown(ev, false), 1900), "allowed_mentions": map[string]any{"parse": []string{}}})
	case KindWebhook:
		return json.Marshal(ev)
	case KindMatrix:
		return json.Marshal(map[string]any{
			"msgtype": "m.text", "body": plain(ev),
			"format": "org.matrix.custom.html", "formatted_body": html(ev),
		})
	}
	return nil, fmt.Errorf("%w: unknown kind %q", ErrInvalid, kind)
}

// markdown is the chat message: a bold title, the text, a link. Slack
// mentions and links are not interpreted: user-controlled text (a project
// or package name) must not ping anyone.
func markdown(ev Event, slack bool) string {
	title := ev.Title
	text := ev.Text
	if slack {
		title, text = slackEscape(title), slackEscape(text)
	}
	var b strings.Builder
	if slack {
		b.WriteString("*" + title + "*")
	} else {
		b.WriteString("**" + title + "**")
	}
	if ev.Project != "" {
		b.WriteString(" (" + ev.Project + ")")
	}
	if text != "" {
		b.WriteString("\n" + text)
	}
	if ev.URL != "" {
		b.WriteString("\n" + ev.URL)
	}
	return b.String()
}

// plain is the message as text (Matrix body, email body).
func plain(ev Event) string {
	var b strings.Builder
	b.WriteString(ev.Title)
	if ev.Project != "" {
		b.WriteString(" (" + ev.Project + ")")
	}
	if ev.Text != "" {
		b.WriteString("\n\n" + ev.Text)
	}
	if ev.URL != "" {
		b.WriteString("\n\n" + ev.URL)
	}
	return b.String()
}

// html is the same message with the title in bold; user-controlled text is
// escaped.
func html(ev Event) string {
	esc := stdhtml.EscapeString
	var b strings.Builder
	b.WriteString("<strong>" + esc(ev.Title) + "</strong>")
	if ev.Project != "" {
		b.WriteString(" (" + esc(ev.Project) + ")")
	}
	if ev.Text != "" {
		b.WriteString("<br>" + strings.ReplaceAll(esc(ev.Text), "\n", "<br>"))
	}
	if ev.URL != "" {
		b.WriteString("<br>" + esc(ev.URL))
	}
	return b.String()
}

// matrixURL is the send-event endpoint. The transaction ID derives from the
// event, so a retried request is not posted twice.
func matrixURL(t Target, ev Event) string {
	sum := sha256.Sum256([]byte(ev.Type + "|" + ev.ProjectSlug + "|" + ev.Title + "|" + ev.OccurredAt.UTC().Format(time.RFC3339Nano)))
	return strings.TrimRight(t.URL, "/") + "/_matrix/client/v3/rooms/" + url.PathEscape(t.Room) + "/send/m.room.message/" + hex.EncodeToString(sum[:16])
}

func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
