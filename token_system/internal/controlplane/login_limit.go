package controlplane

import (
	"context"
	"strings"
	"sync"
	"time"

	"token_system/internal/auth"

	"github.com/redis/go-redis/v9"
)

const (
	loginFailLimit  = 5
	loginFailWindow = 15 * time.Minute
	loginFailPrefix = "auth:login:fail:"
)

type loginAttemptGate struct {
	mu     sync.Mutex
	mem    map[string]loginWindow
	rdb    *redis.Client
	window time.Duration
	limit  int
	now    func() time.Time
}

type loginWindow struct {
	n     int
	until time.Time
}

func newLoginAttemptGate(rdb *redis.Client) *loginAttemptGate {
	return &loginAttemptGate{
		mem:    map[string]loginWindow{},
		rdb:    rdb,
		window: loginFailWindow,
		limit:  loginFailLimit,
		now:    time.Now,
	}
}

func (s *Server) loginAttempts() *loginAttemptGate {
	s.attemptOnce.Do(func() {
		s.attempts = newLoginAttemptGate(s.Redis)
	})
	return s.attempts
}

func passwordLoginKey(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if phone, err := auth.NormalizePhone(name); err == nil {
		return phone
	}
	if strings.Contains(name, "@") {
		return strings.ToLower(name)
	}
	return name
}

func (g *loginAttemptGate) blocked(ctx context.Context, key string) bool {
	if g == nil || key == "" {
		return false
	}
	if g.rdb != nil {
		n, err := g.rdb.Get(ctx, loginFailPrefix+key).Int()
		return err == nil && n >= g.limit
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	win, ok := g.mem[key]
	if !ok || !g.now().Before(win.until) {
		return false
	}
	return win.n >= g.limit
}

func (g *loginAttemptGate) fail(ctx context.Context, key string) bool {
	if g == nil || key == "" {
		return false
	}
	if g.rdb != nil {
		n, err := g.rdb.Incr(ctx, loginFailPrefix+key).Result()
		if err != nil {
			return false
		}
		if n == 1 {
			_ = g.rdb.Expire(ctx, loginFailPrefix+key, g.window).Err()
		}
		return int(n) >= g.limit
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	win := g.mem[key]
	if !now.Before(win.until) {
		win = loginWindow{until: now.Add(g.window)}
	}
	win.n++
	g.mem[key] = win
	return win.n >= g.limit
}

func (g *loginAttemptGate) reset(ctx context.Context, key string) {
	if g == nil || key == "" {
		return
	}
	if g.rdb != nil {
		_ = g.rdb.Del(ctx, loginFailPrefix+key).Err()
		return
	}
	g.mu.Lock()
	delete(g.mem, key)
	g.mu.Unlock()
}
