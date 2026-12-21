package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

// Sealer encrypts small secrets (workspace secrets, 2FA keys) with
// AES-256-GCM under the server key from SIGNALSMESH_SECRET_KEY.
type Sealer struct{ aead cipher.AEAD }

// ErrNoKey means no server key is configured.
var ErrNoKey = errors.New("SIGNALSMESH_SECRET_KEY is not set; secrets cannot be stored")

// NewSealer parses a base64 32-byte key. An empty key gives a Sealer that
// refuses to seal (and opens nothing).
func NewSealer(b64key string) (*Sealer, error) {
	if b64key == "" {
		return &Sealer{}, nil
	}
	key, err := base64.StdEncoding.DecodeString(b64key)
	if err != nil || len(key) != 32 {
		return nil, errors.New("SIGNALSMESH_SECRET_KEY must be 32 bytes in base64 (openssl rand -base64 32)")
	}
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	return &Sealer{aead: aead}, nil
}

// Enabled reports whether a key is configured.
func (s *Sealer) Enabled() bool { return s != nil && s.aead != nil }

// Seal encrypts plaintext; aad binds it to its owner (like a secret's ID).
func (s *Sealer) Seal(plaintext, aad string) (string, error) {
	if !s.Enabled() {
		return "", ErrNoKey
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := s.aead.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
	return "v1:" + base64.StdEncoding.EncodeToString(ct), nil
}

// Open decrypts what Seal produced.
func (s *Sealer) Open(sealed, aad string) (string, error) {
	if !s.Enabled() {
		return "", ErrNoKey
	}
	raw, ok := strings.CutPrefix(sealed, "v1:")
	if !ok {
		return "", errors.New("unknown sealed format")
	}
	ct, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(ct) < s.aead.NonceSize() {
		return "", errors.New("corrupt sealed value")
	}
	pt, err := s.aead.Open(nil, ct[:s.aead.NonceSize()], ct[s.aead.NonceSize():], []byte(aad))
	if err != nil {
		return "", errors.New("cannot decrypt (wrong SIGNALSMESH_SECRET_KEY?)")
	}
	return string(pt), nil
}
