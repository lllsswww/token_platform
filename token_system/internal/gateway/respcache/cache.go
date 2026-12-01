package respcache

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"token_system/internal/observe"
)

const (
	lookupTimeout = 300 * time.Millisecond
	writeTimeout  = 500 * time.Millisecond
)

var (
	ErrMiss  = errors.New("response cache miss")
	ErrDirty = errors.New("response cache entry rejected")
)

// KV is the Redis (or fixture) string store. A missing key is an empty string and a nil error.
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Del(ctx context.Context, key string) error
}

// Entry is a decoded cache value plus the key it was read from.
type Entry struct {
	Key              string
	Status           int
	ContentType      string
	Stream           bool
	Body             []byte
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	ChannelID        int64
}

type wireEntry struct {
	Status           int    `json:"status"`
	ContentType      string `json:"content_type"`
	Stream           bool   `json:"stream"`
	BodyB64          string `json:"body_b64"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	ReasoningTokens  int64  `json:"reasoning_tokens"`
	ChannelID        int64  `json:"channel_id"`
	StoredAt         string `json:"stored_at"`
}

// StoreRequest is one finished upstream response that may be written.
type StoreRequest struct {
	Path        string
	Status      int
	ContentType string
	Stream      bool
	Body        []byte
	Truncated   bool
	ChannelID   int64
	Prompt      int64
	Completion  int64
	Total       int64
	CacheRead   int64
	CacheWrite  int64
	Reasoning   int64
	UsageFound  bool
}

type Cache struct {
	KV      KV
	Mode    string
	TTL     time.Duration
	Epoch   int64
	Metrics *observe.Registry
	Now     func() time.Time
}

func New(kv KV, mode string, ttl time.Duration, epoch int64, metrics *observe.Registry) *Cache {
	if mode != "exact" {
		mode = "off"
	}
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if epoch < 1 {
		epoch = 1
	}
	return &Cache{KV: kv, Mode: mode, TTL: ttl, Epoch: epoch, Metrics: metrics}
}

func (c *Cache) Exact() bool {
	return c != nil && c.Mode == "exact"
}

func (c *Cache) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now().UTC()
}

// Key is resp:v1:{tenant}:{sha256}. The digest covers the version, epoch, tenant, path, model, fingerprint and canonical body.
func Key(tenantID, epoch int64, path, model, fingerprint string, canonical []byte) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		KeyVersion,
		strconv.FormatInt(epoch, 10),
		strconv.FormatInt(tenantID, 10),
		path,
		model,
		fingerprint,
		string(canonical),
	}, "\n")))
	return fmt.Sprintf("resp:v1:%d:%x", tenantID, sum[:])
}

func (c *Cache) Bypass(path, reason string) {
	if c == nil || c.Metrics == nil {
		return
	}
	c.Metrics.ResponseCacheBypass(MetricPath(path), reason)
}

func (c *Cache) Lookup(path string) {
	if c != nil && c.Metrics != nil {
		c.Metrics.ResponseCacheLookup(MetricPath(path))
	}
}

func (c *Cache) Hit(path string) {
	if c != nil && c.Metrics != nil {
		c.Metrics.ResponseCacheHit(MetricPath(path))
	}
}

func (c *Cache) Miss(path string) {
	if c != nil && c.Metrics != nil {
		c.Metrics.ResponseCacheMiss(MetricPath(path))
	}
}

func (c *Cache) NoteBlocked() {
	if c != nil && c.Metrics != nil {
		c.Metrics.ResponseCacheBlocked()
	}
}

func (c *Cache) NoteDeleteError() {
	if c != nil && c.Metrics != nil {
		c.Metrics.ResponseCacheDeleteError()
	}
}

func (c *Cache) NoteError() {
	if c != nil && c.Metrics != nil {
		c.Metrics.ResponseCacheError()
	}
}

// Get reads one entry. ErrMiss means the key is empty. ErrDirty means the entry was unusable and a delete was attempted.
// Any other error is a Redis failure; the caller still forwards and may store later.
func (c *Cache) Get(ctx context.Context, key string) (Entry, error) {
	if c == nil || c.KV == nil {
		return Entry{}, errors.New("response cache unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	raw, err := c.KV.Get(ctx, key)
	if err != nil {
		return Entry{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return Entry{}, ErrMiss
	}
	ent, err := decodeEntry(raw)
	if err != nil || !usable(ent) {
		if delErr := c.Delete(context.Background(), key); delErr != nil {
			c.NoteDeleteError()
			log.Printf("response cache delete: %v", delErr)
		}
		return Entry{}, ErrDirty
	}
	ent.Key = key
	return ent, nil
}

func usable(ent Entry) bool {
	if ent.Status < 200 || ent.Status >= 300 || len(ent.Body) == 0 || len(ent.Body) > MaxBodyBytes {
		return false
	}
	if ent.PromptTokens < 0 || ent.CompletionTokens < 0 || ent.CacheReadTokens < 0 || ent.CacheWriteTokens < 0 {
		return false
	}
	return ent.CacheReadTokens+ent.CacheWriteTokens <= ent.PromptTokens
}

// Delete removes one key. The caller decides how to count a failure.
func (c *Cache) Delete(ctx context.Context, key string) error {
	if c == nil || c.KV == nil || key == "" {
		return errors.New("response cache delete unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	return c.KV.Del(ctx, key)
}

// Store writes a successful, complete response. It counts a bypass reason when the response cannot be cached.
// A Redis error is counted and does not change the response already prepared for the client.
func (c *Cache) Store(ctx context.Context, key string, in StoreRequest) {
	if c == nil || !c.Exact() || key == "" {
		return
	}
	path := MetricPath(in.Path)
	if in.Status < 200 || in.Status >= 300 {
		c.Bypass(path, "status")
		return
	}
	if in.Truncated || len(in.Body) > MaxBodyBytes {
		c.Bypass(path, "truncated")
		return
	}
	if len(in.Body) == 0 || !in.UsageFound {
		c.Bypass(path, "usage_missing")
		return
	}
	if in.CacheRead+in.CacheWrite > in.Prompt || in.Prompt < 0 || in.Completion < 0 {
		c.Bypass(path, "usage_missing")
		return
	}
	if c.KV == nil {
		c.NoteError()
		log.Printf("response cache set: unavailable")
		return
	}
	total := in.Total
	if total <= 0 {
		total = in.Prompt + in.Completion
	}
	wire := wireEntry{
		Status:           in.Status,
		ContentType:      in.ContentType,
		Stream:           in.Stream,
		BodyB64:          base64.StdEncoding.EncodeToString(in.Body),
		PromptTokens:     in.Prompt,
		CompletionTokens: in.Completion,
		TotalTokens:      total,
		CacheReadTokens:  in.CacheRead,
		CacheWriteTokens: in.CacheWrite,
		ReasoningTokens:  in.Reasoning,
		ChannelID:        in.ChannelID,
		StoredAt:         c.now().UTC().Format(time.RFC3339),
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		c.NoteError()
		log.Printf("response cache encode: %v", err)
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	if err := c.KV.Set(ctx, key, string(raw), c.TTL); err != nil {
		c.NoteError()
		log.Printf("response cache set: %v", err)
		return
	}
	if c.Metrics != nil {
		c.Metrics.ResponseCacheStore(path)
	}
}

func decodeEntry(raw string) (Entry, error) {
	var wire wireEntry
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return Entry{}, err
	}
	body, err := base64.StdEncoding.DecodeString(wire.BodyB64)
	if err != nil {
		return Entry{}, err
	}
	return Entry{
		Status:           wire.Status,
		ContentType:      wire.ContentType,
		Stream:           wire.Stream,
		Body:             body,
		PromptTokens:     wire.PromptTokens,
		CompletionTokens: wire.CompletionTokens,
		TotalTokens:      wire.TotalTokens,
		CacheReadTokens:  wire.CacheReadTokens,
		CacheWriteTokens: wire.CacheWriteTokens,
		ReasoningTokens:  wire.ReasoningTokens,
		ChannelID:        wire.ChannelID,
	}, nil
}
