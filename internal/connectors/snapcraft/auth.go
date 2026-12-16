// SPDX-License-Identifier: AGPL-3.0-only

package snapcraft

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"gopkg.in/macaroon.v2"
)

// ErrBadCredential means the credential is not an exported Snap Store login.
var ErrBadCredential = errors.New("snapcraft: the credential is not the output of `snapcraft export-login`")

// exported is what `snapcraft export-login` writes (base64 of this JSON):
// a root macaroon issued by the store and its discharge from Ubuntu One.
type exported struct {
	Type  string `json:"t"`
	Value struct {
		Root      string `json:"r"`
		Discharge string `json:"d"`
	} `json:"v"`
}

// AuthorizationHeader turns an exported login into the header the store
// expects: the root macaroon and the discharge bound to it, as craft-store
// does (Macaroon root=…, discharge=…). The result is a secret too.
func AuthorizationHeader(credential string) (string, error) {
	norm, err := NormalizeCredential(credential)
	if err != nil {
		return "", err
	}
	b, _ := base64.StdEncoding.DecodeString(norm)
	var e exported
	_ = json.Unmarshal(b, &e)
	root, err := decodeMacaroon(e.Value.Root)
	if err != nil {
		return "", ErrBadCredential
	}
	discharge, err := decodeMacaroon(e.Value.Discharge)
	if err != nil {
		return "", ErrBadCredential
	}
	discharge.Bind(root.Signature())
	bound, err := discharge.MarshalBinary()
	if err != nil {
		return "", ErrBadCredential
	}
	return "Macaroon root=" + e.Value.Root + ", discharge=" + base64.URLEncoding.EncodeToString(bound), nil
}

// NormalizeCredential extracts the exported login from what a person
// pasted: the file `snapcraft export-login <file>` writes, the full output
// of `snapcraft export-login -` (with its "Exported login credentials:"
// header and trailing note), or the decoded JSON. It returns the base64
// form snapcraft uses, or ErrBadCredential.
func NormalizeCredential(text string) (string, error) {
	candidates := strings.Fields(text)
	if t := strings.TrimSpace(text); strings.HasPrefix(t, "{") {
		candidates = []string{base64.StdEncoding.EncodeToString([]byte(t))}
	}
	for _, c := range candidates {
		b, err := base64.StdEncoding.DecodeString(c)
		if err != nil {
			continue
		}
		var e exported
		if json.Unmarshal(b, &e) != nil || e.Type != "u1-macaroon" || e.Value.Root == "" || e.Value.Discharge == "" {
			continue
		}
		if _, err := decodeMacaroon(e.Value.Root); err != nil {
			continue
		}
		if _, err := decodeMacaroon(e.Value.Discharge); err != nil {
			continue
		}
		return c, nil
	}
	return "", ErrBadCredential
}

// decodeMacaroon reads a serialized macaroon (base64, URL or standard
// alphabet, padded or not; binary v1 or v2).
func decodeMacaroon(s string) (*macaroon.Macaroon, error) {
	var b []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.URLEncoding, base64.RawURLEncoding, base64.StdEncoding, base64.RawStdEncoding} {
		if b, err = enc.DecodeString(s); err == nil {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	var m macaroon.Macaroon
	if err := m.UnmarshalBinary(b); err != nil {
		return nil, err
	}
	return &m, nil
}
