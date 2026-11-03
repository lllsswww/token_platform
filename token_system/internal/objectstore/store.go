package objectstore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrNotFound = errors.New("object not found")
	ErrDenied   = errors.New("object key denied")
)

type Object struct {
	Key         string
	Size        int64
	ContentType string
}

type Store interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Get(ctx context.Context, key string) (io.ReadCloser, Object, error)
	Delete(ctx context.Context, key string) error
}

func KYCObjectKey(tenantID int64, filename string) (string, error) {
	name := SanitizeFilename(filename)
	if name == "" {
		return "", fmt.Errorf("filename required")
	}
	return fmt.Sprintf("%d/kyc/%d_%s", tenantID, time.Now().UnixNano(), name), nil
}

func ObjectKey(tenantID, kbID int64, filename string) (string, error) {
	name := SanitizeFilename(filename)
	if name == "" {
		return "", fmt.Errorf("filename required")
	}
	return fmt.Sprintf("%d/kb/%d/%d_%s", tenantID, kbID, time.Now().UnixNano(), name), nil
}

func SanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Trim(name, ". ")
	if name == "" || name == "." || name == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 32, r == 127:
			continue
		case strings.ContainsRune(`<>:"|?*`, r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 180 {
		out = out[:180]
	}
	return out
}

func AssertTenantPrefix(key string, tenantID int64) error {
	want := fmt.Sprintf("%d/", tenantID)
	if !strings.HasPrefix(key, want) || strings.Contains(key, "..") {
		return ErrDenied
	}
	return nil
}

// ValidStudioID is the reference and image task id used in object keys.
func ValidStudioID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// StudioImageObjectKey is {tenant}/studio/image/{taskID}/{index}.jpg|png|webp.
func StudioImageObjectKey(tenantID int64, taskID string, index int, ext string) (string, error) {
	switch ext {
	case "jpg", "png", "webp":
	default:
		return "", fmt.Errorf("invalid image ext")
	}
	if tenantID <= 0 || index < 0 || !ValidStudioID(taskID) {
		return "", fmt.Errorf("invalid image key")
	}
	key := fmt.Sprintf("%d/studio/image/%s/%d.%s", tenantID, taskID, index, ext)
	if err := AssertTenantPrefix(key, tenantID); err != nil {
		return "", err
	}
	return key, nil
}

// StudioRefObjectKey is {tenant}/studio/ref/{id}.
func StudioRefObjectKey(tenantID int64, id string) (string, error) {
	if tenantID <= 0 || !ValidStudioID(id) {
		return "", fmt.Errorf("invalid reference key")
	}
	key := fmt.Sprintf("%d/studio/ref/%s", tenantID, id)
	if err := AssertTenantPrefix(key, tenantID); err != nil {
		return "", err
	}
	return key, nil
}

type Signer struct {
	Secret []byte
}

func (s Signer) Sign(key string, exp time.Time) string {
	mac := hmac.New(sha256.New, s.Secret)
	_, _ = io.WriteString(mac, key)
	_, _ = io.WriteString(mac, "\n")
	_, _ = io.WriteString(mac, strconv.FormatInt(exp.Unix(), 10))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s Signer) Verify(key, sig string, exp time.Time) error {
	if time.Now().After(exp) {
		return fmt.Errorf("expired")
	}
	want := s.Sign(key, exp)
	got, err := hex.DecodeString(strings.TrimSpace(sig))
	if err != nil {
		return fmt.Errorf("bad signature")
	}
	sum, err := hex.DecodeString(want)
	if err != nil {
		return fmt.Errorf("bad signature")
	}
	if !hmac.Equal(got, sum) {
		return fmt.Errorf("bad signature")
	}
	return nil
}

func (s Signer) URL(base, key string, ttl time.Duration) string {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	exp := time.Now().Add(ttl)
	q := url.Values{}
	q.Set("key", key)
	q.Set("exp", strconv.FormatInt(exp.Unix(), 10))
	q.Set("sig", s.Sign(key, exp))
	return strings.TrimRight(base, "/") + "/api/v1/kb/objects?" + q.Encode()
}
