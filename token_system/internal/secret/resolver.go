package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
)

const refPrefix = "enc:v1:"

// Resolver decrypts a stored credential_ref into a usable upstream secret.
// Later stages can swap this for KMS without changing forward code.
type Resolver interface {
	Resolve(credentialRef string) (string, error)
}

// Sealer encrypts a plaintext secret into a credential_ref for storage.
type Sealer interface {
	Seal(plaintext string) (string, error)
}

// LocalAES is the phase-01 local key implementation of Resolver + Sealer.
type LocalAES struct {
	gcm cipher.AEAD
}

func NewLocalAES(master string) (*LocalAES, error) {
	if strings.TrimSpace(master) == "" {
		return nil, fmt.Errorf("LOCAL_SECRET_KEY is required")
	}
	sum := sha256.Sum256([]byte(master))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &LocalAES{gcm: gcm}, nil
}

func (l *LocalAES) Seal(plaintext string) (string, error) {
	if plaintext == "" {
		return "", fmt.Errorf("credential is empty")
	}
	nonce := make([]byte, l.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	out := l.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return refPrefix + base64.RawStdEncoding.EncodeToString(out), nil
}

func (l *LocalAES) Resolve(credentialRef string) (string, error) {
	if !strings.HasPrefix(credentialRef, refPrefix) {
		return "", fmt.Errorf("unsupported credential_ref")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(credentialRef, refPrefix))
	if err != nil {
		return "", fmt.Errorf("credential_ref decode: %w", err)
	}
	ns := l.gcm.NonceSize()
	if len(raw) < ns {
		return "", fmt.Errorf("credential_ref too short")
	}
	plain, err := l.gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("credential_ref decrypt: %w", err)
	}
	return string(plain), nil
}
