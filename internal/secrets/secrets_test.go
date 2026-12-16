// SPDX-License-Identifier: AGPL-3.0-only

package secrets

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func newSealer(t *testing.T) (*Sealer, *LocalKeyring) {
	t.Helper()
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	kr, err := NewLocalKeyring(k)
	if err != nil {
		t.Fatal(err)
	}
	return NewSealer(kr), kr
}

func TestSealOpenRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, kr := newSealer(t)
	aad := []byte("ws-1|github_token")
	sealed, err := s.Seal(ctx, []byte("ghp_secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if sealed.KeyID != kr.KeyID() || bytes.Contains(sealed.Ciphertext, []byte("ghp_secret")) {
		t.Fatal("ciphertext must not contain the plaintext")
	}
	pt, err := s.Open(ctx, sealed, aad)
	if err != nil || string(pt) != "ghp_secret" {
		t.Fatalf("open: %q %v", pt, err)
	}
}

func TestOpenFailures(t *testing.T) {
	ctx := context.Background()
	s, _ := newSealer(t)
	other, _ := newSealer(t)
	sealed, _ := s.Seal(ctx, []byte("x"), []byte("aad"))

	if _, err := s.Open(ctx, sealed, []byte("other-aad")); !errors.Is(err, ErrDecrypt) {
		t.Errorf("wrong aad: %v", err)
	}
	if _, err := other.Open(ctx, sealed, []byte("aad")); !errors.Is(err, ErrDecrypt) {
		t.Errorf("wrong master key: %v", err)
	}
	tampered := sealed
	tampered.Ciphertext = append([]byte{}, sealed.Ciphertext...)
	tampered.Ciphertext[len(tampered.Ciphertext)-1] ^= 1
	if _, err := s.Open(ctx, tampered, []byte("aad")); !errors.Is(err, ErrDecrypt) {
		t.Errorf("tampered: %v", err)
	}
}

func TestBadMasterKey(t *testing.T) {
	for _, k := range []string{"", "short", "AAAA"} {
		if _, err := NewLocalKeyring(k); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
}
