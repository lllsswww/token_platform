package appconf

import (
	"bufio"
	"os"
	"strings"
	"time"
)

type Conf struct {
	MySQLDSN               string
	ControlPlaneAddr       string
	GatewayAddr            string
	SnapshotURL            string
	SnapshotPoll           time.Duration
	LocalSecretKey         string
	UpstreamTimeout        time.Duration
	WebDist                string
	RedisAddr              string
	TokenCacheTTL          time.Duration
	TokenRevokedTTL        time.Duration
	CPInternalURL          string
	AdminBootstrapPassword string
	SessionTTL             time.Duration
}

func Load() Conf {
	loadDotEnv()
	snap := env("SNAPSHOT_URL", "http://127.0.0.1:8081/internal/v1/config/snapshot")
	return Conf{
		MySQLDSN:               env("MYSQL_DSN", "root:token@tcp(127.0.0.1:3306)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true"),
		ControlPlaneAddr:       env("CP_HTTP_ADDR", "127.0.0.1:8081"),
		GatewayAddr:            env("GW_HTTP_ADDR", "127.0.0.1:8080"),
		SnapshotURL:            snap,
		SnapshotPoll:           duration("SNAPSHOT_POLL", 2*time.Second),
		LocalSecretKey:         env("LOCAL_SECRET_KEY", "phase01-local-dev-secret-change-me"),
		UpstreamTimeout:        duration("UPSTREAM_TIMEOUT", 120*time.Second),
		WebDist:                env("WEB_DIST", "web/dist"),
		RedisAddr:              env("REDIS_ADDR", "127.0.0.1:6379"),
		TokenCacheTTL:          duration("TOKEN_CACHE_TTL", 24*time.Hour),
		TokenRevokedTTL:        duration("TOKEN_REVOKED_TTL", 24*time.Hour),
		CPInternalURL:          env("CP_INTERNAL_URL", originOf(snap)),
		AdminBootstrapPassword: env("ADMIN_BOOTSTRAP_PASSWORD", "admin123"),
		SessionTTL:             duration("SESSION_TTL", 12*time.Hour),
	}
}

func originOf(raw string) string {
	u := strings.TrimSpace(raw)
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if j := strings.Index(rest, "/"); j >= 0 {
			return u[:i+3+j]
		}
		return u
	}
	return "http://127.0.0.1:8081"
}

// loadDotEnv fills os.Getenv gaps from a local file. Existing process env wins.
// Search order: TOKEN_ENV_FILE, ./.env, ./configs/local.env
func loadDotEnv() {
	candidates := []string{
		os.Getenv("TOKEN_ENV_FILE"),
		".env",
		"configs/local.env",
	}
	for _, path := range candidates {
		if path == "" {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, val, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			val = strings.TrimSpace(val)
			val = strings.Trim(val, `"'`)
			if key == "" {
				continue
			}
			if os.Getenv(key) == "" {
				_ = os.Setenv(key, val)
			}
		}
		_ = f.Close()
		return
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func duration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}
