package tokenhash

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const (
	PrefixTag   = "sk-"
	SecretBytes = 24
	PrefixLen   = 12
)

func SumHex(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

func PrefixOf(plaintext string) string {
	s := strings.TrimPrefix(plaintext, PrefixTag)
	if len(s) >= PrefixLen {
		return s[:PrefixLen]
	}
	return s
}

func Issue() (plaintext, prefix, hashHex string, err error) {
	var b [SecretBytes]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", "", "", err
	}
	secret := hex.EncodeToString(b[:])
	plaintext = PrefixTag + secret
	prefix = secret[:PrefixLen]
	hashHex = SumHex(plaintext)
	return plaintext, prefix, hashHex, nil
}

func LooksLikeKey(plaintext string) bool {
	if !strings.HasPrefix(plaintext, PrefixTag) {
		return false
	}
	return len(plaintext) > len(PrefixTag)
}
