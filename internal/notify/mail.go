// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/emmanuelgautier/liftoss/internal/config"
)

// Email goes through the SMTP server the operator configured
// (notifications.smtp), not through internal/httpx: it is HTTP-only and the
// server is fixed by the operator, never chosen by a channel. The recipient
// is the only part a channel controls, and it is validated as one address.

// safeMsg is an error whose text is safe to show and store.
type safeMsg string

func (e safeMsg) Error() string { return string(e) }

// subjectOf is the event as a one-line subject: no line breaks, bounded.
func subjectOf(ev Event) string {
	s := "[liftoss] " + ev.Title
	if ev.Project != "" {
		s += " (" + ev.Project + ")"
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 150 {
		s = string(r[:150]) + "…"
	}
	return s
}

// buildMail renders the RFC 5322 message.
func buildMail(from config.SMTPConfig, to string, ev Event, now time.Time) ([]byte, error) {
	f, err := mail.ParseAddress(from.From)
	if err != nil {
		return nil, safeMsg("smtp: invalid sender")
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	_, domain, _ := strings.Cut(f.Address, "@")
	var b bytes.Buffer
	h := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	h("From", f.String())
	h("To", (&mail.Address{Address: to}).String())
	h("Subject", mime.QEncoding.Encode("utf-8", subjectOf(ev)))
	h("Date", now.UTC().Format(time.RFC1123Z))
	h("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	h("MIME-Version", "1.0")
	h("Content-Type", `text/plain; charset="utf-8"`)
	h("Content-Transfer-Encoding", "quoted-printable")
	h("Auto-Submitted", "auto-generated")
	b.WriteString("\r\n")
	w := quotedprintable.NewWriter(&b)
	_, _ = w.Write([]byte(strings.ReplaceAll(plain(ev), "\n", "\r\n") + "\r\n"))
	_ = w.Close()
	return b.Bytes(), nil
}

func (s *Sender) sendMail(ctx context.Context, to string, ev Event) error {
	c := s.smtp
	if c.Host == "" {
		return safeMsg("email is not configured")
	}
	msg, err := buildMail(c, to, ev, time.Now())
	if err != nil {
		return err
	}
	from, _ := mail.ParseAddress(c.From)
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	d := net.Dialer{Timeout: s.timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return safeMsg("smtp: could not connect")
	}
	_ = conn.SetDeadline(time.Now().Add(s.timeout))
	tlsConf := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if c.Security == config.SMTPTLS {
		conn = tls.Client(conn, tlsConf)
	}
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		_ = conn.Close()
		return safeMsg("smtp: unexpected greeting")
	}
	defer func() { _ = cl.Close() }()
	if c.Security == config.SMTPStartTLS {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return safeMsg("smtp: server does not offer STARTTLS")
		}
		if err := cl.StartTLS(tlsConf); err != nil {
			return safeMsg("smtp: TLS handshake failed")
		}
	}
	if c.Username != "" {
		if err := cl.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return safeMsg("smtp: authentication failed")
		}
	}
	steps := []struct {
		what string
		do   func() error
	}{
		{"sender rejected", func() error { return cl.Mail(from.Address) }},
		{"recipient rejected", func() error { return cl.Rcpt(to) }},
	}
	for _, st := range steps {
		if err := st.do(); err != nil {
			return safeMsg("smtp: " + st.what)
		}
	}
	wc, err := cl.Data()
	if err != nil {
		return safeMsg("smtp: message refused")
	}
	if _, err := wc.Write(msg); err != nil {
		return safeMsg("smtp: write failed")
	}
	if err := wc.Close(); err != nil {
		return safeMsg("smtp: message refused")
	}
	_ = cl.Quit()
	return nil
}
