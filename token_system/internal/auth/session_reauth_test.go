package auth

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// exerciseReauthStore runs the same expectations against every ReauthStore.
func exerciseReauthStore(t *testing.T, st interface {
	SessionStore
	ReauthStore
}) {
	t.Helper()
	ctx := context.Background()
	sid, err := st.Create(ctx, 42)
	if err != nil {
		t.Fatal(err)
	}
	if at, err := st.LastReauth(ctx, sid); err != nil || !at.IsZero() {
		t.Fatalf("fresh session: at=%v err=%v", at, err)
	}
	stamp := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	if err := st.MarkReauth(ctx, sid, stamp); err != nil {
		t.Fatal(err)
	}
	at, err := st.LastReauth(ctx, sid)
	if err != nil || !at.Equal(stamp) {
		t.Fatalf("at=%v want %v err=%v", at, stamp, err)
	}
	if _, err := st.LastReauth(ctx, "no-such-session"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("unknown session: %v", err)
	}
	if err := st.MarkReauth(ctx, "no-such-session", stamp); !errors.Is(err, ErrNoSession) {
		t.Fatalf("mark unknown session: %v", err)
	}
	if err := st.Delete(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LastReauth(ctx, sid); !errors.Is(err, ErrNoSession) {
		t.Fatalf("deleted session must forget its reauth: %v", err)
	}

	sid2, _ := st.Create(ctx, 43)
	_ = st.MarkReauth(ctx, sid2, stamp)
	if err := st.DeleteByUser(ctx, 43); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LastReauth(ctx, sid2); !errors.Is(err, ErrNoSession) {
		t.Fatalf("DeleteByUser must drop reauth too: %v", err)
	}
}

func TestMemoryStoreReauth(t *testing.T) {
	exerciseReauthStore(t, NewMemoryStore(time.Hour))
}

// Runs only when REDIS_ADDR points at a reachable Redis.
func TestRedisStoreReauth(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	defer rdb.Close()
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		t.Skip(err.Error())
	}
	exerciseReauthStore(t, NewRedisStore(rdb, time.Hour))
}
