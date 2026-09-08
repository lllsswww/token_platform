package appconf

import (
	"bufio"
	"os"
	"strings"
	"time"
)

type Conf struct {
	MySQLDSN         string
	ControlPlaneAddr string
	GatewayAddr      string
	SnapshotURL      string
	SnapshotPoll     time.Duration
	LocalSecretKey   string
	UpstreamTimeout  time.Duration
	WebDist          string
}

func Load() Conf {
	loadDotEnv()
	return Conf{
		MySQLDSN:         env("MYSQL_DSN", "root:token@tcp(127.0.0.1:3306)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true"),
		ControlPlaneAddr: env("CP_HTTP_ADDR", "127.0.0.1:8081"),
		GatewayAddr:      env("GW_HTTP_ADDR", "127.0.0.1:8080"),
		SnapshotURL:      env("SNAPSHOT_URL", "http://127.0.0.1:8081/internal/v1/config/snapshot"),
		SnapshotPoll:     duration("SNAPSHOT_POLL", 2*time.Second),
		LocalSecretKey:   env("LOCAL_SECRET_KEY", "phase01-local-dev-secret-change-me"),
		UpstreamTimeout:  duration("UPSTREAM_TIMEOUT", 120*time.Second),
		WebDist:          env("WEB_DIST", "web/dist"),
	}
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
