// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/httpx"
)

func TestValidateTarget(t *testing.T) {
	allowed := config.NotificationsConfig{AllowedHosts: []string{"hooks.slack.com", "hooks.example.org", "matrix.example.org"},
		SMTP: config.SMTPConfig{Host: "smtp.example.org", Port: 587, From: "liftoss@example.org", Security: config.SMTPStartTLS}}
	for _, tc := range []struct {
		kind string
		t    Target
		ok   bool
	}{
		{KindSlack, Target{URL: "https://hooks.slack.com/services/T/B/x"}, true},
		{KindWebhook, Target{URL: "https://HOOKS.example.org/in", Secret: "s3cret"}, true},
		{KindSlack, Target{URL: "http://hooks.slack.com/services/T/B/x"}, false},
		{KindSlack, Target{URL: "https://evil.example.com/x"}, false},
		{KindSlack, Target{URL: "https://user:pw@hooks.slack.com/x"}, false},
		{KindSlack, Target{URL: "https://hooks.slack.com:8443/x"}, false},
		{KindSlack, Target{URL: "https://hooks.slack.com/x", Secret: "nope"}, false},
		{"email", Target{URL: "https://hooks.slack.com/x"}, false},
		{KindWebhook, Target{URL: "not a url"}, false},
		{KindMatrix, Target{URL: "https://matrix.example.org", Room: "!abc:example.org", Secret: "syt_token"}, true},
		{KindMatrix, Target{URL: "https://matrix.example.org", Room: "#alias:example.org", Secret: "syt_token"}, false},
		{KindMatrix, Target{URL: "https://matrix.example.org", Room: "!abc:example.org"}, false},
		{KindSlack, Target{URL: "https://hooks.slack.com/x", Room: "!abc:example.org"}, false},
		{KindEmail, Target{To: "maintainer@example.com"}, true},
		{KindEmail, Target{To: "Evil <a@example.com>"}, false},
		{KindEmail, Target{To: "a@example.com\r\nBcc: b@example.com"}, false},
		{KindEmail, Target{To: "a@example.com", URL: "https://hooks.slack.com/x"}, false},
		{KindWebhook, Target{URL: "https://hooks.example.org/in", To: "a@example.com"}, false},
	} {
		host, err := ValidateTarget(tc.kind, tc.t, allowed)
		if (err == nil) != tc.ok {
			t.Errorf("%s %s: err %v", tc.kind, tc.t.URL, err)
		}
		if err == nil && strings.ToUpper(host) == host {
			t.Errorf("host not lowercased: %s", host)
		}
	}
}

func testSender(t *testing.T, h http.HandlerFunc) (*Sender, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	host := strings.Split(strings.TrimPrefix(srv.URL, "http://"), ":")[0]
	c := httpx.New(httpx.Options{UserAgent: "test", Timeout: 5 * time.Second, AllowedHosts: []string{host}, AllowPrivateIPs: true})
	return New(c), srv.URL
}

func TestWebhookIsSigned(t *testing.T) {
	var gotSig, gotEvent string
	var body []byte
	s, url := testSender(t, func(w http.ResponseWriter, r *http.Request) {
		gotSig, gotEvent = r.Header.Get(SignatureHeader), r.Header.Get("X-Liftoss-Event")
		body, _ = io.ReadAll(r.Body)
	})
	ev := Event{Type: EventMilestone, Project: "Acme Widget", ProjectSlug: "widget", Title: "1,000 installs", OccurredAt: time.Now(),
		Data: map[string]any{"threshold": 1000}}
	if err := s.Send(context.Background(), KindWebhook, Target{URL: url, Secret: "s3cret"}, ev); err != nil {
		t.Fatal(err)
	}
	m := hmac.New(sha256.New, []byte("s3cret"))
	m.Write(body)
	if gotSig != "sha256="+hex.EncodeToString(m.Sum(nil)) || gotEvent != EventMilestone {
		t.Fatalf("signature %q event %q", gotSig, gotEvent)
	}
	var back Event
	if err := json.Unmarshal(body, &back); err != nil || back.ProjectSlug != "widget" {
		t.Fatalf("%v %s", err, body)
	}
}

func TestChatPayloads(t *testing.T) {
	var body map[string]any
	s, url := testSender(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		if r.Header.Get(SignatureHeader) != "" {
			t.Error("only generic webhooks are signed")
		}
	})
	ev := Event{Type: EventSecurityAlert, Project: "<!channel> widget", Title: "alice can now publish <@U1>", Text: "check it", URL: "https://example.com/p"}
	if err := s.Send(context.Background(), KindSlack, Target{URL: url}, ev); err != nil {
		t.Fatal(err)
	}
	text, _ := body["text"].(string)
	if strings.Contains(text, "<@U1>") || !strings.Contains(text, "&lt;@U1&gt;") || !strings.Contains(text, "https://example.com/p") {
		t.Fatalf("slack text must not mention anyone: %q", text)
	}
	if err := s.Send(context.Background(), KindDiscord, Target{URL: url}, ev); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["content"]; !ok || body["allowed_mentions"] == nil {
		t.Fatalf("discord payload: %v", body)
	}
}

func TestErrorsNeverContainTheURL(t *testing.T) {
	s, url := testSender(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "nope", http.StatusNotFound) })
	err := s.Send(context.Background(), KindSlack, Target{URL: url + "/services/SECRET-PART"}, Event{Title: "x"})
	if err == nil || strings.Contains(err.Error(), "SECRET") || err.Error() != "HTTP 404" {
		t.Fatalf("%v", err)
	}
	// A host that is not allowed is refused by the client.
	err = s.Send(context.Background(), KindSlack, Target{URL: "https://other.example.com/SECRET"}, Event{Title: "x"})
	if err == nil || err.Error() != "host not allowed" {
		t.Fatalf("%v", err)
	}
}

func TestEmailNeedsOperatorSMTP(t *testing.T) {
	if _, err := ValidateTarget(KindEmail, Target{To: "a@example.com"}, config.NotificationsConfig{}); err == nil || !strings.Contains(err.Error(), "smtp") {
		t.Fatalf("%v", err)
	}
}

func TestMatrixMessage(t *testing.T) {
	var method, path, auth string
	var body map[string]any
	s, url := testSender(t, func(w http.ResponseWriter, r *http.Request) {
		method, path, auth = r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
	})
	ev := Event{Type: EventRelease, Project: "Widget", ProjectSlug: "widget", Title: "Released <b>1.0</b>", OccurredAt: time.Now()}
	if err := s.Send(context.Background(), KindMatrix, Target{URL: url, Room: "!abc:example.org", Secret: "syt_token"}, ev); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPut || auth != "Bearer syt_token" || !strings.HasPrefix(path, "/_matrix/client/v3/rooms/%21abc:example.org/send/m.room.message/") {
		t.Fatalf("%s %s %s", method, path, auth)
	}
	if body["msgtype"] != "m.text" || strings.Contains(body["formatted_body"].(string), "<b>1.0") {
		t.Fatalf("html must be escaped: %v", body)
	}
	// The same event always gets the same transaction ID.
	if matrixURL(Target{URL: url, Room: "!a:b"}, ev) != matrixURL(Target{URL: url, Room: "!a:b"}, ev) {
		t.Fatal("transaction ID must be stable")
	}
}

func TestBuildMailIsOneMessage(t *testing.T) {
	cfg := config.SMTPConfig{From: "liftoss@example.org"}
	ev := Event{Title: "Security alert\r\nBcc: attacker@example.com", Project: "Wid\nget", Text: "line 1\nline 2", URL: "https://liftoss.example.com/x"}
	b, err := buildMail(cfg, "me@example.com", ev, time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	head, body, _ := strings.Cut(string(b), "\r\n\r\n")
	if strings.Contains(head, "attacker@example.com") && strings.Contains(head, "\r\nBcc:") {
		t.Fatalf("header injection:\n%s", head)
	}
	for _, want := range []string{"From: <liftoss@example.org>", "To: <me@example.com>", "Subject: ", "Content-Transfer-Encoding: quoted-printable"} {
		if !strings.Contains(head, want) {
			t.Fatalf("missing %q:\n%s", want, head)
		}
	}
	if !strings.Contains(body, "line 1") {
		t.Fatal(body)
	}
}

// fakeSMTP accepts one message in plain text and returns what it saw.
func fakeSMTP(t *testing.T) (host string, port int, got chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 fake ESMTP")
		var data strings.Builder
		var rcpt string
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					got <- rcpt + "\n" + data.String()
					say("250 queued")
					continue
				}
				data.WriteString(line + "\n")
				continue
			}
			switch cmd := strings.ToUpper(line); {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250 fake")
			case strings.HasPrefix(cmd, "MAIL"):
				say("250 ok")
			case strings.HasPrefix(cmd, "RCPT"):
				rcpt = line
				say("250 ok")
			case cmd == "DATA":
				inData = true
				say("354 go")
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	a := l.Addr().(*net.TCPAddr)
	return "127.0.0.1", a.Port, got
}

func TestSendEmail(t *testing.T) {
	host, port, got := fakeSMTP(t)
	s := New(httpx.New(httpx.Options{UserAgent: "t"}), WithSMTP(config.SMTPConfig{Host: host, Port: port, From: "liftoss@example.org", Security: config.SMTPNone}, 5*time.Second))
	ev := Event{Type: EventDigestWeekly, Title: "Weekly digest", Text: "Downloads: 1,200", OccurredAt: time.Now()}
	if err := s.Send(context.Background(), KindEmail, Target{To: "me@example.com"}, ev); err != nil {
		t.Fatal(err)
	}
	msg := <-got
	if !strings.Contains(msg, "RCPT TO:<me@example.com>") || !strings.Contains(msg, "Downloads: 1,200") || !strings.Contains(msg, "Subject: [liftoss] Weekly digest") {
		t.Fatal(msg)
	}
	// An unreachable server is a short status, never an address.
	s2 := New(httpx.New(httpx.Options{UserAgent: "t"}), WithSMTP(config.SMTPConfig{Host: "127.0.0.1", Port: 1, From: "liftoss@example.org", Security: config.SMTPNone}, time.Second))
	if err := s2.Send(context.Background(), KindEmail, Target{To: "me@example.com"}, ev); err == nil || err.Error() != "smtp: could not connect" {
		t.Fatalf("%v", err)
	}
}
