package appconf

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"token_system/internal/routing"
)

// DefaultAIInternalKey is the development value used when AI_INTERNAL_KEY is not
// set. It is public in the repository; any deployment reachable by others must
// override it (deploy/install.sh generates a random one).
const DefaultAIInternalKey = "phase11-internal-dev-key"

type Conf struct {
	MySQLDSN         string
	ControlPlaneAddr string
	GatewayAddr      string
	SnapshotURL      string
	SnapshotPoll     time.Duration
	LocalSecretKey   string
	UpstreamTimeout  time.Duration
	WebDist          string
	RedisAddr        string
	// RedisPassword is sent as AUTH when non-empty. Empty keeps the passwordless connection.
	RedisPassword string
	// PortalHost and ConsoleHost are the host names of the customer portal and the
	// operator console (PORTAL_HOST, CONSOLE_HOST). When set, the control plane ties
	// the login entry to the request Host. Both empty keeps the entry free of the Host.
	PortalHost                 string
	ConsoleHost                string
	TokenCacheTTL              time.Duration
	TokenRevokedTTL            time.Duration
	CPInternalURL              string
	AdminBootstrapPassword     string
	SessionTTL                 time.Duration
	RedisFailPolicy            string
	LimitCombine               string
	TPMFallback                int64
	RouteSelector              string
	HealthProbeInterval        time.Duration
	HealthProbeTimeout         time.Duration
	HealthFailThreshold        int
	HealthTTL                  time.Duration
	BreakerFailRate            float64
	BreakerMinRequests         int
	BreakerOpen                time.Duration
	BreakerHalfOpenMax         int
	BreakerWindow              time.Duration
	KafkaBrokers               string
	KafkaTopic                 string
	KafkaDLTTopic              string
	KafkaGroup                 string
	MeteringAddr               string
	BillingAddr                string
	BillingRPCURL              string
	KafkaSettledTopic          string
	KafkaBillingGroup          string
	HoldTTL                    time.Duration
	HoldHeartbeat              time.Duration
	AllowTestTopup             bool
	BillJobInterval            time.Duration
	ReconThreshold             string
	ComputeAddr                string
	ComputeURL                 string
	InferenceAddr              string
	InferenceBackend           string
	InferenceModels            string
	MeteringURL                string
	ComputeSampleInterval      time.Duration
	AIHTTPAddr                 string
	AIGatewayURL               string
	AIInternalKey              string
	AIChatModel                string
	AIDefaultMaxSteps          int
	ObjectStore                string
	ObjectFSRoot               string
	MinioEndpoint              string
	MinioAccessKey             string
	MinioSecretKey             string
	MinioBucket                string
	MinioUseSSL                bool
	InstanceID                 string
	KafkaLagAlert              int64
	TokenRotateGrace           time.Duration
	TokenPendingAllowed        bool
	TokenClientIPSource        string
	PSPDefault                 string
	PSPHMACSecret              string
	PSPSandbox                 bool
	PSPNotifyBase              string
	PSPQueryTimeout            time.Duration
	PSPUnverifiedMax           string
	GraceDays                  int
	BillDueDays                int
	AuthLocalEnabled           bool
	AuthTestIdP                bool
	AuthPublicBase             string
	AuthSSORedirect            string
	PortalRequireVerifiedEmail bool
	PortalExposeVerifyToken    bool
	PortalAgreementVersion     string
	PortalAgreementURL         string
	PublicAPI                  string
	NotifyFeishuURL            string
	FaceCallbackToken          string
	AlipayAppID                string
	AlipayPrivateKey           string
	AlipayPublicKey            string
	AlipayGateway              string
	AlipayFaceReturnURL        string
	KYCPayeeName               string
	KYCPayeeBank               string
	KYCPayeeAccount            string
	ReauthTTL                  time.Duration
	ReauthEnforce              bool
	CPAllowedOrigins           string
	InventoryToken             string
	InventoryAllowUnauth       bool
	// InventorySource picks where storage/network stock comes from: "legacy"
	// (SKU spec.stock, the default) or "report" (collector reports in cluster_*).
	InventorySource string
	// GPUAllocation picks how GPU instances are placed and counted: "node"
	// (reported idle cards per node; an instance must fit on one node; the
	// default) or "pool" (the pool's hand-filled capacity). Batch 1G.
	GPUAllocation string
	// Resource-side alert thresholds (batch 2C). All have defaults; see
	// controlplane.AlertThresholds for what each one drives.
	AlertProvisioningStuck time.Duration
	CapacityAlertPct       int
	InventoryStaleAlert    time.Duration
	InventoryLowSellable   int
	KYCBacklogAlert        time.Duration
	// ProvisionSSEInterval is the raw PROVISION_SSE_INTERVAL value. Empty
	// means the console stream checks once a second. "0" or "off" turns the
	// stream off and the provisioning page keeps its 8s poll.
	ProvisionSSEInterval string
	// ProvisionExecutor is "local" (default: the in-process compute allocator
	// and Observed storage/network) or "agent" (each GPU, storage and network
	// step is a cluster task). Control plane and billing must use the same value.
	ProvisionExecutor string
	// ProvisionTaskWait is how long one agent step waits for a result.
	// <=0 means clustertask.DefaultDeadline (15 minutes). Only used when
	// ProvisionExecutor is agent.
	ProvisionTaskWait time.Duration
	// LiteLLMBaseURL is the internal protocol-conversion service. Empty
	// leaves every channel on the direct path.
	LiteLLMBaseURL string
	// LiteLLMTimeoutMs is how long that service may wait on a vendor.
	// A litellm channel's timeout must be greater. 0 means unset.
	LiteLLMTimeoutMs int
	// Response cache. Empty mode and "off" leave the gateway on the original path.
	// ResponseCacheErr is set when a value is illegal; the gateway must refuse to start.
	ResponseCacheMode  string
	ResponseCacheTTL   time.Duration
	ResponseCacheEpoch int64
	ResponseCacheErr   error
	// Gateway route options. Defaults keep one attempt, no sticky route, and the primary key only.
	// GatewayRouteErr refuses gateway and control-plane startup when a value cannot be parsed.
	FailoverMaxAttempts int
	FailoverTotalBudget time.Duration
	FailoverBudgetSet   bool
	StickyRoute         string
	StickyRouteTTL      time.Duration
	ChannelKeyRotation  string
	GatewayRouteErr     error
}

func Load() Conf {
	loadDotEnv()
	snap := env("SNAPSHOT_URL", "http://127.0.0.1:8081/internal/v1/config/snapshot")
	cacheMode, cacheTTL, cacheEpoch, cacheErr := parseResponseCache()
	route, routeErr := parseGatewayRoute()
	return Conf{
		MySQLDSN:                   env("MYSQL_DSN", "root:token@tcp(127.0.0.1:3306)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true"),
		ControlPlaneAddr:           env("CP_HTTP_ADDR", "127.0.0.1:8081"),
		GatewayAddr:                env("GW_HTTP_ADDR", "127.0.0.1:8080"),
		SnapshotURL:                snap,
		SnapshotPoll:               duration("SNAPSHOT_POLL", 2*time.Second),
		LocalSecretKey:             env("LOCAL_SECRET_KEY", "phase01-local-dev-secret-change-me"),
		UpstreamTimeout:            duration("UPSTREAM_TIMEOUT", 120*time.Second),
		WebDist:                    env("WEB_DIST", "web/dist"),
		RedisAddr:                  env("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword:              env("REDIS_PASSWORD", ""),
		PortalHost:                 strings.TrimSpace(env("PORTAL_HOST", "")),
		ConsoleHost:                strings.TrimSpace(env("CONSOLE_HOST", "")),
		TokenCacheTTL:              duration("TOKEN_CACHE_TTL", 24*time.Hour),
		TokenRevokedTTL:            duration("TOKEN_REVOKED_TTL", 24*time.Hour),
		CPInternalURL:              env("CP_INTERNAL_URL", originOf(snap)),
		AdminBootstrapPassword:     env("ADMIN_BOOTSTRAP_PASSWORD", "admin123"),
		SessionTTL:                 duration("SESSION_TTL", 12*time.Hour),
		RedisFailPolicy:            oneOf(env("REDIS_FAIL_POLICY", "allow"), "allow", "deny"),
		LimitCombine:               oneOf(env("LIMIT_COMBINE", "inherit"), "inherit", "stricter"),
		TPMFallback:                int64Env("TPM_FALLBACK_TOKENS", 256),
		RouteSelector:              routing.NormalizeSelector(env("ROUTE_SELECTOR", "weighted_rr")),
		HealthProbeInterval:        duration("HEALTH_PROBE_INTERVAL", 10*time.Second),
		HealthProbeTimeout:         duration("HEALTH_PROBE_TIMEOUT", 2*time.Second),
		HealthFailThreshold:        intEnv("HEALTH_FAIL_THRESHOLD", 3),
		HealthTTL:                  duration("HEALTH_TTL", 15*time.Second),
		BreakerFailRate:            floatEnv("BREAKER_FAIL_RATE", 0.5),
		BreakerMinRequests:         intEnv("BREAKER_MIN_REQUESTS", 5),
		BreakerOpen:                duration("BREAKER_OPEN", 30*time.Second),
		BreakerHalfOpenMax:         intEnv("BREAKER_HALF_OPEN_MAX", 1),
		BreakerWindow:              duration("BREAKER_WINDOW", 30*time.Second),
		KafkaBrokers:               env("KAFKA_BROKERS", "127.0.0.1:9092"),
		KafkaTopic:                 env("KAFKA_TOPIC", "usage-event"),
		KafkaDLTTopic:              env("KAFKA_DLT_TOPIC", "usage-event-dlt"),
		KafkaGroup:                 env("KAFKA_GROUP", "metering"),
		MeteringAddr:               env("METERING_HTTP_ADDR", "127.0.0.1:8082"),
		BillingAddr:                env("BILLING_HTTP_ADDR", "127.0.0.1:8083"),
		BillingRPCURL:              env("BILLING_RPC_URL", "http://127.0.0.1:8083"),
		KafkaSettledTopic:          env("KAFKA_SETTLED_TOPIC", "usage-settled"),
		KafkaBillingGroup:          env("KAFKA_BILLING_GROUP", "billing"),
		HoldTTL:                    duration("HOLD_TTL", 2*time.Minute),
		HoldHeartbeat:              duration("HOLD_HEARTBEAT", 15*time.Second),
		AllowTestTopup:             boolEnv("ALLOW_TEST_TOPUP", false),
		BillJobInterval:            duration("BILL_JOB_INTERVAL", 15*time.Minute),
		ReconThreshold:             env("RECON_THRESHOLD", "0.00000001"),
		ComputeAddr:                env("COMPUTE_HTTP_ADDR", "127.0.0.1:8084"),
		ComputeURL:                 env("COMPUTE_URL", "http://127.0.0.1:8084"),
		InferenceAddr:              env("INFERENCE_HTTP_ADDR", "127.0.0.1:18090"),
		InferenceBackend:           env("INFERENCE_BACKEND_URL", "http://127.0.0.1:18080/v1"),
		InferenceModels:            env("INFERENCE_MODELS", "demo-gpu"),
		MeteringURL:                env("METERING_URL", "http://127.0.0.1:8082"),
		ComputeSampleInterval:      duration("COMPUTE_SAMPLE_INTERVAL", time.Minute),
		AIHTTPAddr:                 env("AI_HTTP_ADDR", "127.0.0.1:8085"),
		AIGatewayURL:               env("AI_GATEWAY_URL", "http://127.0.0.1:8080"),
		AIInternalKey:              env("AI_INTERNAL_KEY", DefaultAIInternalKey),
		AIChatModel:                env("AI_CHAT_MODEL", "demo-gpu"),
		AIDefaultMaxSteps:          intEnv("AI_DEFAULT_MAX_STEPS", 20),
		ObjectStore:                oneOf(env("OBJECT_STORE", "fs"), "fs", "minio"),
		ObjectFSRoot:               env("OBJECT_FS_ROOT", "data/objects"),
		MinioEndpoint:              env("MINIO_ENDPOINT", "127.0.0.1:9000"),
		MinioAccessKey:             env("MINIO_ACCESS_KEY", "minioadmin"),
		MinioSecretKey:             env("MINIO_SECRET_KEY", "minioadmin"),
		MinioBucket:                env("MINIO_BUCKET", "token-kb"),
		MinioUseSSL:                boolEnv("MINIO_USE_SSL", false),
		InstanceID:                 env("INSTANCE_ID", ""),
		KafkaLagAlert:              int64Env("KAFKA_LAG_ALERT", 200),
		TokenRotateGrace:           duration("TOKEN_ROTATE_GRACE", 24*time.Hour),
		TokenPendingAllowed:        boolEnv("TOKEN_PENDING_ALLOWED", true),
		TokenClientIPSource:        oneOf(env("TOKEN_CLIENT_IP_SOURCE", "xff"), "xff", "remote"),
		PSPDefault:                 oneOf(env("PSP_DEFAULT", "wechat"), "wechat", "alipay", "manual"),
		PSPHMACSecret:              env("PSP_HMAC_SECRET", "phase17-dev-hmac-secret-change-me"),
		PSPSandbox:                 boolEnv("PSP_SANDBOX", true),
		PSPNotifyBase:              env("PSP_NOTIFY_BASE", "http://127.0.0.1:8081/api/v1/payments/callback"),
		PSPQueryTimeout:            duration("PSP_QUERY_TIMEOUT", 2*time.Minute),
		PSPUnverifiedMax:           env("PSP_UNVERIFIED_MAX", "50000"),
		GraceDays:                  intEnv("GRACE_DAYS", 7),
		BillDueDays:                intEnv("BILL_DUE_DAYS", 7),
		AuthLocalEnabled:           boolEnv("AUTH_LOCAL_ENABLED", true),
		AuthTestIdP:                boolEnv("AUTH_TEST_IDP", true),
		AuthPublicBase:             env("AUTH_PUBLIC_BASE", "http://127.0.0.1:8081"),
		AuthSSORedirect:            env("AUTH_SSO_REDIRECT", "http://127.0.0.1:5173/api/v1/auth/sso/callback"),
		PortalRequireVerifiedEmail: boolEnv("PORTAL_REQUIRE_VERIFIED_EMAIL", true),
		PortalExposeVerifyToken:    boolEnv("PORTAL_EXPOSE_VERIFY_TOKEN", true),
		PortalAgreementVersion:     env("PORTAL_AGREEMENT_VERSION", ""),
		PortalAgreementURL:         env("PORTAL_AGREEMENT_URL", ""),
		PublicAPI:                  env("CP_PUBLIC_API", ""),
		NotifyFeishuURL:            env("NOTIFY_FEISHU_WEBHOOK", ""),
		FaceCallbackToken:          env("FACE_CALLBACK_TOKEN", ""),
		AlipayAppID:                env("ALIPAY_APP_ID", ""),
		AlipayPrivateKey:           env("ALIPAY_PRIVATE_KEY", ""),
		AlipayPublicKey:            env("ALIPAY_PUBLIC_KEY", ""),
		AlipayGateway:              env("ALIPAY_GATEWAY", ""),
		AlipayFaceReturnURL:        env("ALIPAY_FACE_RETURN_URL", ""),
		KYCPayeeName:               env("KYC_PAYEE_NAME", ""),
		KYCPayeeBank:               env("KYC_PAYEE_BANK", ""),
		KYCPayeeAccount:            env("KYC_PAYEE_ACCOUNT", ""),
		ReauthTTL:                  duration("REAUTH_TTL", 5*time.Minute),
		ReauthEnforce:              boolEnv("REAUTH_ENFORCE", false),
		CPAllowedOrigins:           env("CP_ALLOWED_ORIGINS", "http://127.0.0.1:5173,http://localhost:5173"),
		InventoryToken:             strings.TrimSpace(env("INVENTORY_TOKEN", "")),
		InventoryAllowUnauth:       boolEnv("INVENTORY_ALLOW_UNAUTH", false),
		InventorySource:            oneOf(env("INVENTORY_SOURCE", "legacy"), "legacy", "report"),
		GPUAllocation:              oneOf(env("GPU_ALLOCATION", "node"), "node", "pool"),
		AlertProvisioningStuck:     duration("ALERT_PROVISIONING_STUCK", 15*time.Minute),
		CapacityAlertPct:           intEnv("CAPACITY_ALERT_PCT", 90),
		InventoryStaleAlert:        duration("INVENTORY_STALE_ALERT", 2*time.Minute),
		InventoryLowSellable:       intEnv("INVENTORY_LOW_SELLABLE_PCT", 10),
		KYCBacklogAlert:            duration("KYC_BACKLOG_ALERT", 24*time.Hour),
		ProvisionSSEInterval:       env("PROVISION_SSE_INTERVAL", ""),
		ProvisionExecutor:          oneOf(env("PROVISION_EXECUTOR", "local"), "local", "agent"),
		ProvisionTaskWait:          duration("PROVISION_TASK_WAIT", 0),
		LiteLLMBaseURL:             strings.TrimRight(strings.TrimSpace(env("LITELLM_BASE_URL", "")), "/"),
		LiteLLMTimeoutMs:           intEnv("LITELLM_TIMEOUT_MS", 0),
		ResponseCacheMode:          cacheMode,
		ResponseCacheTTL:           cacheTTL,
		ResponseCacheEpoch:         cacheEpoch,
		ResponseCacheErr:           cacheErr,
		FailoverMaxAttempts:        route.attempts,
		FailoverTotalBudget:        route.budget,
		FailoverBudgetSet:          route.budgetSet,
		StickyRoute:                route.sticky,
		StickyRouteTTL:             route.stickyTTL,
		ChannelKeyRotation:         route.rotation,
		GatewayRouteErr:            routeErr,
	}
}

type gatewayRouteParsed struct {
	attempts  int
	budget    time.Duration
	budgetSet bool
	sticky    string
	stickyTTL time.Duration
	rotation  string
}

// parseGatewayRoute reads the failover, sticky, and key-rotation switches.
// Empty values keep the previous single-attempt behavior. An unparsable value refuses startup.
// A duration that parses but sits outside its range is clamped.
func parseGatewayRoute() (gatewayRouteParsed, error) {
	out := gatewayRouteParsed{attempts: 1, sticky: "off", stickyTTL: 10 * time.Minute, rotation: "off"}
	if raw := strings.TrimSpace(os.Getenv("FAILOVER_MAX_ATTEMPTS")); raw != "" {
		switch raw {
		case "1", "2", "3":
			out.attempts = int(raw[0] - '0')
		default:
			return out, fmt.Errorf("FAILOVER_MAX_ATTEMPTS 只能是 1、2 或 3，当前是 %q", raw)
		}
	}
	if raw := strings.TrimSpace(os.Getenv("FAILOVER_TOTAL_BUDGET")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return out, fmt.Errorf("FAILOVER_TOTAL_BUDGET 无法解析 %q，请使用 Go 时长，例如 30s", raw)
		}
		if d < time.Second {
			d = time.Second
		}
		out.budget = d
		out.budgetSet = true
	}
	if raw := strings.TrimSpace(os.Getenv("STICKY_ROUTE")); raw != "" {
		switch raw {
		case "off", "user":
			out.sticky = raw
		default:
			return out, fmt.Errorf("STICKY_ROUTE 只能是 off 或 user，当前是 %q", raw)
		}
	}
	if raw := strings.TrimSpace(os.Getenv("STICKY_ROUTE_TTL")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return out, fmt.Errorf("STICKY_ROUTE_TTL 无法解析 %q，请使用 Go 时长，例如 10m", raw)
		}
		if d < time.Second {
			d = time.Second
		}
		if d > 24*time.Hour {
			d = 24 * time.Hour
		}
		out.stickyTTL = d
	}
	if raw := strings.TrimSpace(os.Getenv("CHANNEL_KEY_ROTATION")); raw != "" {
		switch raw {
		case "off", "on":
			out.rotation = raw
		default:
			return out, fmt.Errorf("CHANNEL_KEY_ROTATION 只能是 off 或 on，当前是 %q", raw)
		}
	}
	return out, nil
}

// parseResponseCache reads RESPONSE_CACHE, RESPONSE_CACHE_TTL and RESPONSE_CACHE_EPOCH.
// Empty and "off" disable the cache. Only "exact" enables it. Other spellings are errors.
// An unparsable TTL or an epoch below 1 is an error. A parsed TTL is clamped to 1s..24h.
func parseResponseCache() (mode string, ttl time.Duration, epoch int64, err error) {
	modeRaw := strings.TrimSpace(os.Getenv("RESPONSE_CACHE"))
	switch modeRaw {
	case "", "off":
		mode = "off"
	case "exact":
		mode = "exact"
	default:
		return "", 0, 0, fmt.Errorf("RESPONSE_CACHE 只能是 off 或 exact，当前是 %q", modeRaw)
	}
	ttl = 10 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("RESPONSE_CACHE_TTL")); raw != "" {
		d, perr := time.ParseDuration(raw)
		if perr != nil {
			return "", 0, 0, fmt.Errorf("RESPONSE_CACHE_TTL 无法解析 %q，请使用 Go 时长，例如 10m", raw)
		}
		if d < time.Second {
			d = time.Second
		}
		if d > 24*time.Hour {
			d = 24 * time.Hour
		}
		ttl = d
	}
	epoch = 1
	if raw := strings.TrimSpace(os.Getenv("RESPONSE_CACHE_EPOCH")); raw != "" {
		n, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil || n < 1 {
			return "", 0, 0, fmt.Errorf("RESPONSE_CACHE_EPOCH 必须是大于等于 1 的整数，当前是 %q", raw)
		}
		epoch = n
	}
	return mode, ttl, epoch, nil
}

func oneOf(v string, allowed ...string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	if len(allowed) > 0 {
		return allowed[0]
	}
	return v
}

func intEnv(key string, fallback int) int {
	n := int64Env(key, int64(fallback))
	return int(n)
}

func floatEnv(key string, fallback float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func int64Env(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return fallback
	}
	return n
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

func boolEnv(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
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
