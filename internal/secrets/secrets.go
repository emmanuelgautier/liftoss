// SPDX-License-Identifier: AGPL-3.0-only

// Package secrets seals stored credentials with envelope encryption: each
// secret gets a fresh random 256-bit data key, the secret is encrypted with
// it (AES-256-GCM), and the data key is itself encrypted ("wrapped") by a
// Keyring. Only the local Keyring exists today (master key from config); a
// KMS or Vault backend is another Keyring implementation.
//
// Associated data binds a ciphertext to where it is stored (workspace and
// credential kind), so a sealed value copied to another row does not open.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
)

// ErrDecrypt hides why opening failed: wrong key, tampering and corruption
// all look the same to a caller.
var ErrDecrypt = errors.New("secrets: cannot decrypt")

// Sealed is an envelope: the wrapped data key and the encrypted secret.
// Neither part is secret on its own.
type Sealed struct {
	KeyID      string
	WrappedKey []byte
	Ciphertext []byte
}

// Keyring wraps and unwraps data keys.
type Keyring interface {
	// KeyID names the key currently used to wrap.
	KeyID() string
	Wrap(ctx context.Context, dataKey, aad []byte) ([]byte, error)
	Unwrap(ctx context.Context, keyID string, wrapped, aad []byte) ([]byte, error)
}

// Sealer seals and opens secrets with a Keyring.
type Sealer struct{ kr Keyring }

// NewSealer builds a Sealer.
func NewSealer(kr Keyring) *Sealer { return &Sealer{kr: kr} }

// Seal encrypts plaintext under a new data key.
func (s *Sealer) Seal(ctx context.Context, plaintext, aad []byte) (Sealed, error) {
	dk := make([]byte, 32)
	if _, err := rand.Read(dk); err != nil {
		return Sealed{}, err
	}
	defer clear(dk)
	ct, err := gcmSeal(dk, plaintext, aad)
	if err != nil {
		return Sealed{}, err
	}
	wrapped, err := s.kr.Wrap(ctx, dk, aad)
	if err != nil {
		return Sealed{}, err
	}
	return Sealed{KeyID: s.kr.KeyID(), WrappedKey: wrapped, Ciphertext: ct}, nil
}

// Open decrypts a Sealed. The caller must clear the result after use.
func (s *Sealer) Open(ctx context.Context, sealed Sealed, aad []byte) ([]byte, error) {
	dk, err := s.kr.Unwrap(ctx, sealed.KeyID, sealed.WrappedKey, aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	defer clear(dk)
	pt, err := gcmOpen(dk, sealed.Ciphertext, aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// LocalKeyring wraps data keys with a 32-byte master key held in memory.
type LocalKeyring struct {
	id  string
	key []byte
}

// NewLocalKeyring decodes a base64 master key. Its ID is derived from the key
// (not secret: a truncated hash), so a rotated key is detectable.
func NewLocalKeyring(b64 string) (*LocalKeyring, error) {
	key, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(key) != 32 {
		return nil, errors.New("secrets: master key must be 32 bytes, base64-encoded")
	}
	sum := sha256.Sum256(append([]byte("liftoss-keyid:"), key...))
	return &LocalKeyring{id: "local:" + hex.EncodeToString(sum[:6]), key: key}, nil
}

// KeyID implements Keyring.
func (l *LocalKeyring) KeyID() string { return l.id }

// Wrap implements Keyring.
func (l *LocalKeyring) Wrap(_ context.Context, dataKey, aad []byte) ([]byte, error) {
	return gcmSeal(l.key, dataKey, aad)
}

// Unwrap implements Keyring.
func (l *LocalKeyring) Unwrap(_ context.Context, keyID string, wrapped, aad []byte) ([]byte, error) {
	if keyID != l.id {
		return nil, fmt.Errorf("secrets: sealed with key %s, have %s", keyID, l.id)
	}
	return gcmOpen(l.key, wrapped, aad)
}

// CredentialAAD is the associated data of a stored credential: it binds the
// ciphertext to its workspace and kind.
func CredentialAAD(workspaceID, kind string) []byte {
	return []byte("liftoss-credential|" + workspaceID + "|" + kind)
}

// GenerateKey returns a new random master key, base64-encoded.
func GenerateKey() (string, error) {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(k), nil
}

// gcmSeal returns nonce || ciphertext.
func gcmSeal(key, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, aad), nil
}

func gcmOpen(key, data, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(data) < gcm.NonceSize() {
		return nil, ErrDecrypt
	}
	return gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], aad)
}
