package controlplane

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"token_system/internal/admission"
	"token_system/internal/ai"
	"token_system/internal/alipay"
	"token_system/internal/auth"
	"token_system/internal/billing"
	"token_system/internal/catalog"
	"token_system/internal/clustertask"
	"token_system/internal/compute"
	"token_system/internal/notify"
	"token_system/internal/objectstore"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/secret"
	"token_system/internal/snapshot"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	Store      *store.Store
	Sealer     secret.Sealer
	Resolver   secret.Resolver
	WebDist    string
	Tokens     *tokenstore.Invalidator
	Auth       auth.Provider
	Sessions   auth.SessionStore
	PublicBase string
	// PortalHost and ConsoleHost name the customer portal and the operator console
	// (PORTAL_HOST, CONSOLE_HOST). A login on the portal host only accepts
	// entry=portal and one on the console host only entry=console. Links built for
	// a request on either host (federated logout, knowledge-base downloads) stay
	// on that host. Both empty keeps the previous behavior.
	PortalHost  string
	ConsoleHost string
	// AllowedOrigins is the CORS and write-request origin whitelist
	// (CP_ALLOWED_ORIGINS). nil means DefaultAllowedOrigins (local Vite dev);
	// an empty non-nil slice allows no cross-origin caller at all.
	AllowedOrigins []string
	TestIdP        *auth.TestIdP
	Redis          *redis.Client
	LimitCombine   string
	Routing        routing.Book
	RouteSelector  string
	KafkaBrokers   []string
	KafkaTopic     string
	KafkaGroup     string
	Producer       usage.Emitter
	Billing        *billing.Client
	Compute        *compute.Client
	AI             *ai.Client
	Objects        objectstore.Store
	Signer         objectstore.Signer
	Catalog        *catalog.Service
	Observe        observe.Bus
	Alerts         *observe.Alerts
	Tracer         *observe.Tracer
	KafkaLagAlert  int64
	AlertRules     AlertThresholds // resource-side alert limits; zero fields use DefaultAlertThresholds
	NodeGPU        bool            // GPU_ALLOCATION=node: the inventory summary counts GPUs per node, net of the platform's own instances
	// Agents is the cluster task queue. Nil answers 503 on /agent/v1 and
	// leaves every order path unchanged. The queue is not wired into provisioning.
	Agents               clustertask.Book
	FailPolicy           string
	RotateGrace          time.Duration
	PendingAllowed       bool
	PublicAPI            []string
	RequireVerifiedEmail bool
	ExposeVerifyToken    bool
	// AgreementVersion turns on the sign-up agreement checkbox. Empty (the default)
	// keeps registration exactly as before. AgreementURL is where the page links to.
	AgreementVersion     string
	AgreementURL         string
	DisableLocalRegister bool
	FaceCallbackToken    string
	Face                 *alipay.Client
	FaceReturnURL        string
	KYCPayeeName         string
	KYCPayeeBank         string
	KYCPayeeAccount      string
	Mailer               Mailer
	Notes                *notify.Service
	Phones               PhoneGate
	Codes                CodeSender
	loginLogHook         func(store.LoginLogRow) // tests only: replaces the auth_login_log write
	attempts             *loginAttemptGate
	attemptOnce          sync.Once
	studioDB             studioStore

	// ReauthEnforce is the startup default of the switch that turns on the
	// second-factor password check (requireReauth) and the mandatory written
	// reason (requireReason) for high-risk routes. An operator changes the live
	// value through PUT /settings/security (stored in system_setting), which
	// takes precedence over this default. Off by default: the routes then
	// behave exactly as before.
	ReauthEnforce bool
	// ReauthTTL is how long a successful POST /auth/reauth stays valid. Default 5m.
	ReauthTTL time.Duration
	// LiteLLMBaseURL is the internal protocol-conversion prefix. Empty rejects
	// adapter=litellm and leaves every other channel unchanged.
	LiteLLMBaseURL string
	// LiteLLMTimeoutMs is the middleware vendor timeout in milliseconds.
	// A litellm channel timeout must be greater. 0 only requires a positive channel timeout.
	LiteLLMTimeoutMs int
	// FailoverMaxAttempts, StickyRoute, and ResponseCacheMode validate policy rows.
	// KeyRotation decides whether the snapshot includes extra channel credentials.
	FailoverMaxAttempts int
	StickyRoute         string
	ResponseCacheMode   string
	KeyRotation         bool

	reauthSwitch reauthSwitch

	// resourceCache keeps the evaluated resource alerts for alertCacheTTL.
	resourceCache resourceAlertCache
	// resourceGather replaces the database reads of the resource rules (tests only).
	resourceGather func(ctx context.Context) resourceFacts

	// alertStates replaces Store for alert_state (tests only). Nil uses Store.
	alertStates alertStateDB
	// alertNotify replaces the log line that pages an alert (tests only).
	alertNotify func(observe.Alert, store.AlertState)
	// alertNotifyRepeat is how soon a still-firing alert pages again.
	// Zero (the default) pages once per episode. Tests set a short duration
	// to prove silence suppresses that repeat.
	alertNotifyRepeat time.Duration
	alertMu           sync.Mutex

	// exportKick wakes the CSV worker. Nil until the first kick or RunExports.
	exportKick chan struct{}
	exportOnce sync.Once

	// ProvisionSSEInterval is how often an open console stream looks for job
	// changes. Zero uses DefaultProvisionSSEInterval (1s). Negative disables
	// the stream (404 SSE_DISABLED); the page keeps its 8s poll.
	ProvisionSSEInterval time.Duration

	// usageCache holds GET /usage/summary responses for a short time.
	usageCache     *usageSummaryStore
	usageCacheOnce sync.Once

	clock     func() time.Time         // tests only; nil means time.Now
	auditHook func(row store.AuditRow) // tests only; replaces the database write
}

func (s *Server) Engine() *gin.Engine {
	r := gin.New()
	r.MaxMultipartMemory = 8 << 20
	r.Use(requestIDMiddleware())
	r.Use(gin.CustomRecovery(recoverJSON))
	r.Use(s.corsMiddleware())
	r.Use(s.sameOriginWrites())

	r.GET("/healthz", func(c *gin.Context) {
		kind := s.sessionStoreKind()
		c.JSON(http.StatusOK, gin.H{"ok": true, "session_store": kind, "sessions_shared": kind == "redis"})
	})
	r.GET("/readyz", func(c *gin.Context) {
		if err := s.Store.DB.Ping(); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false, "ready": false})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "ready": true})
	})
	r.GET("/internal/v1/config/snapshot", s.getSnapshot)
	r.GET("/internal/v1/config/version", s.getSnapshotVersion)
	r.GET("/internal/v1/tokens/by-hash/:hash", s.lookupTokenByHash)
	r.POST("/internal/v1/tokens/:id/touch", s.touchToken)
	r.POST("/internal/v1/tokens/:id/activate-pending", s.activatePending)
	r.GET("/internal/v1/ip-blacklist", s.listIPBlacklistInternal)
	if s.TestIdP != nil {
		s.TestIdP.Mount(r.Group("/internal/oidc-test"))
	}
	s.mountAgent(r)

	api := r.Group("/api/v1")
	s.mountPublicAPI(api)

	priv := r.Group("/api/v1")
	priv.Use(s.requireLogin(), s.blockUntilPasswordChanged(), s.auditWrites())
	{
		priv.GET("/auth/me", s.me)
		priv.POST("/auth/password", s.changePassword)
		priv.GET("/auth/login-log", s.myLoginLog)
		priv.POST("/auth/reauth", s.reauth)
		priv.GET("/settings/security", s.requireAny("iam.read", "iam.write"), s.requirePlatformAudience(), s.getSecuritySettings)
		priv.PUT("/settings/security", s.requireCap("iam.write"), s.requirePlatformAudience(), s.requireReauthAlways(0), s.requireReasonAlways(0), s.putSecuritySettings)
		priv.POST("/auth/verify-email/resend", s.resendVerify)

		priv.GET("/channel-providers", s.requireCap("channel.read"), s.listChannelProviders)
		priv.POST("/channel-providers/test", s.requireCap("channel.write"), s.requirePlatformAudience(), s.testChannelProvider)
		priv.GET("/channels", s.requireCap("channel.read"), s.listChannels)
		priv.GET("/channels/litellm-manifest", s.requireCap("channel.read"), s.litellmManifest)
		priv.POST("/channels/connect", s.requireCap("channel.write"), s.requirePlatformAudience(), s.connectChannel)
		priv.POST("/channels", s.requireCap("channel.write"), s.requirePlatformAudience(), s.createChannel)
		priv.GET("/channels/:id", s.requireCap("channel.read"), s.getChannel)
		priv.GET("/channels/:id/credentials", s.requireCap("channel.read"), s.requirePlatformAudience(), s.listChannelCredentials)
		priv.POST("/channels/:id/credentials", s.requireCap("channel.write"), s.requirePlatformAudience(), s.createChannelCredential)
		priv.PUT("/channels/:id/credentials/:slot", s.requireCap("channel.write"), s.requirePlatformAudience(), s.replaceChannelCredential)
		priv.DELETE("/channels/:id/credentials/:slot", s.requireCap("channel.write"), s.requirePlatformAudience(), s.deleteChannelCredential)
		priv.PUT("/channels/:id", s.requireCap("channel.write"), s.requirePlatformAudience(), s.updateChannel)
		priv.DELETE("/channels/:id", s.requireCap("channel.write"), s.requirePlatformAudience(), s.deleteChannel)

		priv.GET("/routes", s.requireCap("route.read"), s.listRoutes)
		priv.POST("/routes", s.requireCap("route.write"), s.requirePlatformAudience(), s.createRoute)
		priv.GET("/routes/:id", s.requireCap("route.read"), s.getRoute)
		priv.PUT("/routes/:id", s.requireAny("route.write", "route.weight.write"), s.requirePlatformAudience(), s.updateRoute)
		priv.DELETE("/routes/:id", s.requireCap("route.write"), s.requirePlatformAudience(), s.deleteRoute)
		priv.GET("/route-policies", s.requireCap("route.read"), s.requirePlatformAudience(), s.listRoutePolicies)
		priv.POST("/route-policies", s.requireCap("route.write"), s.requirePlatformAudience(), s.createRoutePolicy)
		priv.PUT("/route-policies/:id", s.requireCap("route.write"), s.requirePlatformAudience(), s.updateRoutePolicy)
		priv.DELETE("/route-policies/:id", s.requireCap("route.write"), s.requirePlatformAudience(), s.deleteRoutePolicy)

		priv.GET("/routing/observe", s.requireCap("channel.health.read"), s.observeRouting)

		priv.GET("/tenants", s.requireCap("tenant.read"), s.listTenants)
		priv.POST("/tenants", s.requireCap("tenant.write"), s.requirePlatformAudience(), s.createTenant)
		priv.GET("/tenants/:id", s.requireCap("tenant.read"), s.getTenant)
		priv.POST("/tenants/:id/owner", s.requireCap("tenant.write"), s.requirePlatformAudience(), s.attachTenantOwner)
		priv.POST("/tenants/:id/account", s.requireCap("tenant.write"), s.requirePlatformAudience(), s.ensureTenantAccountRow)
		priv.PUT("/tenants/:id", s.requireCap("tenant.write"), s.requirePlatformAudience(), s.updateTenant)
		priv.POST("/tenants/:id/suspend", s.requireCap("tenant.write"), s.requirePlatformAudience(), s.suspendTenant)
		priv.POST("/tenants/:id/unsuspend", s.requireCap("tenant.write"), s.requirePlatformAudience(), s.unsuspendTenant)
		priv.DELETE("/tenants/:id", s.requireCap("tenant.write"), s.requirePlatformAudience(), s.deleteTenant)
		priv.PUT("/tenants/:id/billing", s.requireCap("tenant.billing.write"), s.requirePlatformAudience(), s.updateTenantBilling)

		priv.GET("/tokens", s.requireCap("token.read"), s.listTokens)
		priv.POST("/tokens", s.requireCap("token.issue"), s.requireTenantAudience(), s.createToken)
		priv.PUT("/tokens/:id", s.requireAny("token.issue", "token.write"), s.updateToken)
		priv.POST("/tokens/:id/revoke", s.requireCap("token.revoke"), s.revokeToken)
		priv.POST("/tokens/:id/freeze", s.requireCap("token.write"), s.freezeToken)
		priv.POST("/tokens/:id/unfreeze", s.requireCap("token.write"), s.unfreezeToken)
		priv.POST("/tokens/:id/rotate", s.requireCap("token.write"), s.rotateToken)
		priv.POST("/tokens/:id/blacklist", s.requireCap("token.write"), s.blacklistToken)
		priv.GET("/token-blacklist", s.requireCap("token.read"), s.listTokenBlacklist)
		priv.POST("/token-blacklist", s.requireCap("token.write"), s.addTokenBlacklist)
		priv.DELETE("/token-blacklist/:id", s.requireCap("token.write"), s.deleteTokenBlacklist)
		priv.GET("/ip-blacklist", s.requireCap("token.read"), s.listIPBlacklist)
		priv.POST("/ip-blacklist", s.requireCap("token.write"), s.addIPBlacklist)
		priv.DELETE("/ip-blacklist/:id", s.requireCap("token.write"), s.deleteIPBlacklist)

		priv.GET("/iam/users", s.requireCap("iam.read"), s.listUsers)
		priv.POST("/iam/users", s.requireCap("iam.write"), s.requirePlatformAudience(), s.createUser)
		priv.PUT("/iam/users/:id", s.requireCap("iam.write"), s.requirePlatformAudience(), s.updateUser)
		priv.POST("/iam/users/:id/reset-password", s.requireCap("iam.write"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.adminResetPassword)
		priv.POST("/iam/users/:id/force-logout", s.requireCap("iam.write"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.forceLogout)
		priv.GET("/iam/login-log", s.requireCap("audit.read"), s.requirePlatformAudience(), s.listLoginLog)
		priv.GET("/iam/roles", s.requireAny("iam.read", "iam.write"), s.listRoles)
		priv.POST("/iam/roles", s.requireCap("iam.write"), s.requirePlatformAudience(), s.createRole)
		priv.DELETE("/iam/roles/:id", s.requireCap("iam.write"), s.requirePlatformAudience(), s.deleteRole)
		priv.GET("/iam/capabilities", s.requireAny("iam.read", "iam.write"), s.listCapabilities)
		priv.GET("/iam/roles/:id/capabilities", s.requireAny("iam.read", "iam.write"), s.getRoleCapabilities)
		priv.PUT("/iam/roles/:id/capabilities", s.requireCap("iam.write"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.putRoleCapabilities)

		priv.GET("/iam/idps", s.requireCap("iam.idp.read"), s.listIdPs)
		priv.POST("/iam/idps", s.requireCap("iam.idp.write"), s.requirePlatformAudience(), s.createIdP)
		priv.GET("/iam/idps/:id", s.requireCap("iam.idp.read"), s.getIdP)
		priv.PUT("/iam/idps/:id", s.requireCap("iam.idp.write"), s.requirePlatformAudience(), s.updateIdP)
		priv.DELETE("/iam/idps/:id", s.requireCap("iam.idp.write"), s.requirePlatformAudience(), s.deleteIdP)

		priv.GET("/admission/meta", s.requireAny("ratelimit.read", "quota.read"), s.admissionMeta)
		priv.GET("/counters", s.requireAny("ratelimit.read", "quota.read"), s.getCounters)

		priv.GET("/rate-limits", s.requireCap("ratelimit.read"), s.listRateLimits)
		priv.POST("/rate-limits", s.requireCap("ratelimit.write"), s.createRateLimit)
		priv.PUT("/rate-limits/:id", s.requireCap("ratelimit.write"), s.updateRateLimit)
		priv.DELETE("/rate-limits/:id", s.requireCap("ratelimit.write"), s.deleteRateLimit)

		priv.GET("/quotas", s.requireCap("quota.read"), s.listQuotas)
		priv.POST("/quotas", s.requireCap("quota.write"), s.requirePlatformAudience(), s.createQuota)
		priv.PUT("/quotas/:id", s.requireCap("quota.write"), s.requirePlatformAudience(), s.updateQuota)
		priv.DELETE("/quotas/:id", s.requireCap("quota.write"), s.requirePlatformAudience(), s.deleteQuota)

		priv.GET("/spend-budgets", s.requireCap("budget.read"), s.listSpendBudgets)
		priv.POST("/spend-budgets", s.requireCap("budget.write"), s.requireTenantAudience(), s.createSpendBudget)
		priv.PUT("/spend-budgets/:id", s.requireCap("budget.write"), s.requireTenantAudience(), s.updateSpendBudget)
		priv.DELETE("/spend-budgets/:id", s.requireCap("budget.write"), s.requireTenantAudience(), s.deleteSpendBudget)

		priv.GET("/validate-policies", s.requireCap("validate.read"), s.listValidatePolicies)
		priv.POST("/validate-policies", s.requireCap("validate.write"), s.createValidatePolicy)
		priv.PUT("/validate-policies/:id", s.requireCap("validate.write"), s.updateValidatePolicy)
		priv.DELETE("/validate-policies/:id", s.requireCap("validate.write"), s.deleteValidatePolicy)

		priv.GET("/safety/wordlists", s.requireCap("safety.read"), s.listSafetyWordlists)
		priv.POST("/safety/wordlists", s.requireCap("safety.write"), s.createSafetyWordlist)
		priv.PUT("/safety/wordlists/:id", s.requireCap("safety.write"), s.updateSafetyWordlist)
		priv.DELETE("/safety/wordlists/:id", s.requireCap("safety.write"), s.deleteSafetyWordlist)
		priv.GET("/safety/wordlists/:id/words", s.requireCap("safety.read"), s.listSafetyWords)
		priv.POST("/safety/wordlists/:id/words", s.requireCap("safety.write"), s.addSafetyWords)
		priv.PUT("/safety/words/:id", s.requireCap("safety.write"), s.updateSafetyWord)
		priv.DELETE("/safety/words/:id", s.requireCap("safety.write"), s.deleteSafetyWord)
		priv.GET("/safety/rules", s.requireCap("safety.read"), s.listSafetyRules)
		priv.POST("/safety/rules", s.requireCap("safety.write"), s.createSafetyRule)
		priv.PUT("/safety/rules/:id", s.requireCap("safety.write"), s.updateSafetyRule)
		priv.DELETE("/safety/rules/:id", s.requireCap("safety.write"), s.deleteSafetyRule)
		priv.GET("/safety/hits", s.requireCap("safety.read"), s.listSafetyHits)

		priv.GET("/usage", s.requireCap("usage.read"), s.listUsage)
		priv.GET("/usage/summary", s.requireCap("usage.read"), s.usageSummary)
		priv.GET("/usage/members", s.requireCap("usage.read"), s.listMemberUsage)
		priv.GET("/usage/:request_id", s.requireCap("usage.read"), s.getUsage)

		priv.GET("/metering/pipeline", s.requireCap("metering.read"), s.getMeteringPipeline)
		priv.GET("/metering/records", s.requireCap("metering.read"), s.listMeteringRecords)
		priv.GET("/metering/records/:id/events", s.requireCap("metering.read"), s.listMeteringRecordEvents)
		priv.GET("/metering/dead-letters", s.requireCap("metering.read"), s.listDeadLetters)
		priv.POST("/metering/replay", s.requireCap("metering.replay"), s.requirePlatformAudience(), s.replayDeadLetter)

		priv.GET("/accounts", s.requireCap("account.read"), s.listAccounts)
		priv.GET("/accounts/:id", s.requireCap("account.read"), s.getAccount)
		priv.PUT("/accounts/:id", s.requireCap("tenant.billing.write"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.updateAccountCredit)
		priv.POST("/accounts/:id/test-topup", s.requireCap("billing.test_topup"), s.testTopup)
		priv.GET("/ledger", s.requireCap("ledger.read"), s.listLedger)
		priv.GET("/holds", s.requireCap("hold.read"), s.listHolds)
		priv.GET("/billing/anomalies", s.requireCap("ledger.read"), s.listAnomalies)
		priv.GET("/billing/topups", s.requireCap("account.read"), s.listTopups)
		priv.GET("/credits", s.requireCap("credit.read"), s.listCredits)
		priv.POST("/credits", s.requireCap("credit.grant"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.grantCredit)
		priv.GET("/billing-guide", s.requireCap("bill.read"), s.billingGuide)
		priv.GET("/price-plans", s.requireCap("price.read"), s.listPrices)
		priv.GET("/price-plans/effective", s.requireAny("price.read", "sku.read"), s.effectivePrices)
		priv.POST("/price-plans/quote", s.requireCap("price.read"), s.quotePrice)
		priv.POST("/price-plans", s.requireCap("price.publish"), s.requirePlatformAudience(), s.createPrice)
		priv.PUT("/price-plans/:id", s.requireCap("price.publish"), s.requirePlatformAudience(), s.updatePrice)
		priv.POST("/price-plans/:id/publish", s.requireCap("price.publish"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.publishPrice)
		priv.POST("/price-plans/:id/retire", s.requireCap("price.publish"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.retirePrice)
		priv.POST("/price-plans/:id/restore", s.requireCap("price.publish"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.restorePrice)
		priv.DELETE("/price-plans/:id", s.requireCap("price.publish"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.deletePrice)
		priv.GET("/exchange-rates", s.requireCap("price.read"), s.listFX)
		priv.POST("/exchange-rates", s.requireCap("price.publish"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.createFX)

		priv.GET("/recharges", s.requireCap("recharge.read"), s.listRecharges)
		priv.POST("/recharges", s.requireCap("recharge.write"), s.requireTenantAudience(), s.createRecharge)
		priv.GET("/recharges/:no", s.requireCap("recharge.read"), s.getRecharge)
		priv.POST("/recharges/:no/confirm", s.requireCap("payment.settle"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.confirmRecharge)

		priv.GET("/payments", s.requireCap("recharge.read"), s.listPayments)
		priv.GET("/payments/:no", s.requireCap("recharge.read"), s.getPayment)
		priv.POST("/payments/:no/sync", s.requireCap("payment.settle"), s.requirePlatformAudience(), s.syncPayment)
		priv.POST("/payments/:no/refund", s.requireCap("payment.refund"), s.requirePlatformAudience(), s.refundPayment)
		priv.POST("/payments/:no/sandbox-pay", s.requireAny("order.write", "recharge.write"), s.requireTenantAudience(), s.sandboxPay)
		priv.POST("/payments/corporate", s.requireCap("recharge.write"), s.requireTenantAudience(), s.corporatePay)

		priv.GET("/orders", s.requireCap("order.read"), s.listOrders)
		priv.POST("/orders", s.requireCap("order.write"), s.requireTenantAudience(), s.createOrder)
		priv.GET("/orders/:no", s.requireCap("order.read"), s.getOrder)
		priv.POST("/orders/:no/pay", s.requireCap("order.write"), s.requireTenantAudience(), s.payOrder)
		priv.POST("/orders/:no/confirm", s.requireCap("payment.settle"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.confirmOrder)
		priv.POST("/orders/:no/complete", s.requireCap("order.write"), s.completeOrder)
		priv.POST("/orders/:no/close", s.requireCap("order.write"), s.requireTenantAudience(), s.closeOrder)
		priv.POST("/orders/:no/refund", s.requireCap("payment.refund"), s.requirePlatformAudience(), s.refundOrder)

		priv.GET("/bills", s.requireCap("bill.read"), s.listBills)
		priv.POST("/bills", s.requireCap("bill.write"), s.requirePlatformAudience(), s.generateBill)
		priv.GET("/bills/:no", s.requireCap("bill.read"), s.getBill)
		priv.POST("/bills/:no/collect", s.requireCap("bill.write"), s.requirePlatformAudience(), s.collectBill)
		priv.POST("/bills/:no/pay", s.requireCap("bill.write"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.markBillPaid)
		priv.POST("/bills/:no/settle", s.requireAny("order.write", "recharge.write", "payment.settle"), s.settleBill)
		priv.POST("/bills/:no/reconcile", s.requireCap("bill.write"), s.requirePlatformAudience(), s.reconcileBill)
		priv.POST("/bills/:no/adjust", s.requireCap("bill.write"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.adjustBill)

		priv.GET("/invoices", s.requireCap("invoice.read"), s.listInvoices)
		priv.POST("/invoices", s.requireCap("invoice.write"), s.requireTenantAudience(), s.requestInvoice)
		priv.GET("/invoices/:no", s.requireCap("invoice.read"), s.getInvoice)
		priv.POST("/invoices/:no/issue", s.requireCap("invoice.issue"), s.requirePlatformAudience(), s.issueInvoice)
		priv.POST("/invoices/:no/credit", s.requireCap("invoice.issue"), s.requirePlatformAudience(), s.requireReauth(0), s.requireReason(0), s.creditInvoice)
		priv.GET("/invoice-profile", s.requireCap("invoice.read"), s.getInvoiceProfile)
		priv.PUT("/invoice-profile", s.requireCap("invoice.write"), s.requireTenantAudience(), s.updateInvoiceProfile)
		priv.POST("/invoice-profile/sync", s.requireCap("invoice.write"), s.requireTenantAudience(), s.syncInvoiceProfile)

		priv.GET("/recon-tickets", s.requireCap("bill.read"), s.requirePlatformAudience(), s.listReconTickets)
		priv.GET("/recon-tickets/:no", s.requireCap("bill.read"), s.requirePlatformAudience(), s.getReconTicket)
		priv.POST("/recon-tickets/:no/close", s.requireCap("bill.write"), s.requirePlatformAudience(), s.closeReconTicket)

		priv.GET("/compute/pools", s.requireCap("compute.pool.read"), s.listComputePools)
		priv.POST("/compute/pools", s.requireCap("compute.pool.write"), s.requirePlatformAudience(), s.createComputePool)
		priv.PUT("/compute/pools/:id", s.requireCap("compute.pool.write"), s.requirePlatformAudience(), s.updateComputePool)
		priv.GET("/compute/instances", s.requireCap("compute.instance.read"), s.listComputeInstances)
		priv.POST("/compute/instances", s.requireCap("compute.instance.write"), s.requirePlatformAudience(), s.allocateCompute)
		priv.POST("/compute/instances/:id/release", s.requireCap("compute.instance.write"), s.requirePlatformAudience(), s.releaseCompute)
		priv.POST("/compute/sample", s.requireCap("compute.instance.write"), s.requirePlatformAudience(), s.sampleCompute)
		priv.GET("/compute/inventory", s.requireCap("compute.pool.read"), s.getComputeInventory)
		priv.GET("/compute/inventory/summary", s.requireCap("compute.pool.read"), s.requirePlatformAudience(), s.getComputeInventorySummary)
		priv.POST("/compute/inventory", s.requireCap("compute.pool.write"), s.requirePlatformAudience(), s.applyComputeInventory)

		priv.GET("/knowledge-bases", s.requireCap("kb.read"), s.listKnowledgeBases)
		priv.POST("/knowledge-bases", s.requireCap("kb.write"), s.requireTenantAudience(), s.createKnowledgeBase)
		priv.GET("/knowledge-bases/:id", s.requireCap("kb.read"), s.getKnowledgeBase)
		priv.PUT("/knowledge-bases/:id", s.requireCap("kb.write"), s.requireTenantAudience(), s.updateKnowledgeBase)
		priv.DELETE("/knowledge-bases/:id", s.requireCap("kb.write"), s.requireTenantAudience(), s.deleteKnowledgeBase)
		priv.GET("/knowledge-bases/:id/prompt-versions", s.requireCap("kb.read"), s.listKBPromptVersions)
		priv.POST("/knowledge-bases/:id/prompt-versions", s.requireCap("kb.write"), s.requireTenantAudience(), s.publishKBPromptVersion)
		priv.POST("/knowledge-bases/:id/prompt-versions/:version_id/production", s.requireCap("kb.write"), s.requireTenantAudience(), s.rollbackKBPromptVersion)
		priv.DELETE("/knowledge-bases/:id/prompt-versions", s.requireCap("kb.write"), s.requireTenantAudience(), s.deleteKBPromptVersions)
		priv.POST("/knowledge-bases/:id/documents", s.requireCap("kb.write"), s.requireTenantAudience(), s.uploadKBDocument)
		priv.POST("/kb-documents/:docId/reindex", s.requireCap("kb.write"), s.requireTenantAudience(), s.reindexKBDocument)
		priv.DELETE("/kb-documents/:docId", s.requireCap("kb.write"), s.requireTenantAudience(), s.deleteKBDocument)
		priv.GET("/kb-documents/:docId/download", s.requireCap("kb.read"), s.presignKBDocument)
		priv.GET("/ai-entry", s.requireAny("playground.execute", "kb.read"), s.getAIEntry)
		priv.POST("/studio/references", s.requireCap("playground.execute"), s.requireTenantAudience(), s.uploadStudioReference)
		priv.GET("/studio/references/:id", s.requireCap("playground.execute"), s.requireTenantAudience(), s.getStudioReference)
		priv.DELETE("/studio/references/:id", s.requireCap("playground.execute"), s.requireTenantAudience(), s.deleteStudioReference)
		priv.GET("/studio/images", s.requireCap("playground.execute"), s.requireTenantAudience(), s.listStudioImages)
		priv.GET("/studio/images/:id/files/:index", s.requireCap("playground.execute"), s.requireTenantAudience(), s.getStudioImageFile)
		priv.GET("/studio/conversations", s.requireCap("playground.execute"), s.requireTenantAudience(), s.listStudioConversations)
		priv.POST("/studio/conversations", s.requireCap("playground.execute"), s.requireTenantAudience(), s.createStudioConversation)
		priv.GET("/studio/conversations/:id", s.requireCap("playground.execute"), s.requireTenantAudience(), s.getStudioConversation)
		priv.PUT("/studio/conversations/:id", s.requireCap("playground.execute"), s.requireTenantAudience(), s.updateStudioConversation)
		priv.DELETE("/studio/conversations/:id", s.requireCap("playground.execute"), s.requireTenantAudience(), s.deleteStudioConversation)

		priv.GET("/tools", s.requireCap("tool.read"), s.listTools)
		priv.POST("/tools", s.requireCap("tool.write"), s.requirePlatformAudience(), s.createTool)
		priv.PUT("/tools/:id", s.requireCap("tool.write"), s.requirePlatformAudience(), s.updateTool)

		priv.GET("/agents", s.requireCap("agent.read"), s.listAgents)
		priv.POST("/agents", s.requireCap("agent.write"), s.requireTenantAudience(), s.createAgent)
		priv.GET("/agents/:id", s.requireCap("agent.read"), s.getAgent)
		priv.PUT("/agents/:id", s.requireCap("agent.write"), s.requireTenantAudience(), s.updateAgent)
		priv.DELETE("/agents/:id", s.requireCap("agent.write"), s.requireTenantAudience(), s.deleteAgent)
		priv.GET("/agents/:id/prompt-versions", s.requireCap("agent.read"), s.listAgentPromptVersions)
		priv.POST("/agents/:id/prompt-versions", s.requireCap("agent.write"), s.requireTenantAudience(), s.publishAgentPromptVersion)
		priv.POST("/agents/:id/prompt-versions/:version_id/production", s.requireCap("agent.write"), s.requireTenantAudience(), s.rollbackAgentPromptVersion)
		priv.DELETE("/agents/:id/prompt-versions", s.requireCap("agent.write"), s.requireTenantAudience(), s.deleteAgentPromptVersions)

		priv.GET("/skus", s.requireCap("sku.read"), s.listSKUs)
		priv.POST("/skus", s.requireCap("sku.write"), s.requirePlatformAudience(), s.createSKU)
		priv.GET("/skus/:id", s.requireCap("sku.read"), s.getSKU)
		priv.PUT("/skus/:id", s.requireCap("sku.write"), s.requirePlatformAudience(), s.updateSKU)
		priv.DELETE("/skus/:id", s.requireCap("sku.write"), s.requirePlatformAudience(), s.deleteSKU)
		priv.GET("/catalog/preview", s.requireCap("sku.read"), s.previewPlan)
		priv.GET("/catalog/targets", s.requireCap("sku.read"), s.catalogTargets)

		priv.GET("/bundle-scenarios", s.requireCap("sku.read"), s.listBundleScenarios)
		priv.POST("/bundle-scenarios", s.requireCap("bundle.write"), s.requirePlatformAudience(), s.createBundleScenario)
		priv.PUT("/bundle-scenarios/:code", s.requireCap("bundle.write"), s.requirePlatformAudience(), s.updateBundleScenario)

		priv.GET("/bundles", s.requireCap("sku.read"), s.listBundles)
		priv.POST("/bundles", s.requireCap("bundle.write"), s.requirePlatformAudience(), s.createBundle)
		priv.GET("/bundles/:id", s.requireCap("sku.read"), s.getBundle)
		priv.PUT("/bundles/:id", s.requireCap("bundle.write"), s.requirePlatformAudience(), s.updateBundle)

		priv.GET("/sku-mappings", s.requireCap("sku.read"), s.listSKUMappings)
		priv.POST("/sku-mappings", s.requireCap("bundle.write"), s.requirePlatformAudience(), s.createSKUMapping)
		priv.PUT("/sku-mappings/:id", s.requireCap("bundle.write"), s.requirePlatformAudience(), s.updateSKUMapping)

		priv.GET("/provisioning", s.requireCap("provisioning.read"), s.listProvisioning)
		priv.GET("/provisioning/stats", s.requireCap("provisioning.read"), s.provisioningStats)
		priv.GET("/provisioning/events", s.requireCap("provisioning.read"), s.provisioningEvents)
		priv.GET("/provisioning/:id", s.requireCap("provisioning.read"), s.getProvisioning)
		priv.POST("/provisioning/:id/retry", s.requireCap("provisioning.retry"), s.requirePlatformAudience(), s.retryProvisioning)
		priv.POST("/provisioning/:id/release", s.requireCap("provisioning.release"), s.requireTenantAudience(), s.releaseProvisioning)
		priv.GET("/provisioning/:id/force-release", s.requireCap("resource.force_release"), s.requirePlatformAudience(), s.previewForceRelease(catalog.ForceTargetJob))
		priv.POST("/provisioning/:id/force-release", s.requireCap("resource.force_release"), s.requirePlatformAudience(), s.requireReauthAlways(0), s.requireReasonAlways(catalog.ForceReleaseMinReason), s.forceRelease(catalog.ForceTargetJob))

		priv.GET("/resources", s.requireCap("provisioning.read"), s.listResources)
		priv.GET("/resources/:id", s.requireCap("provisioning.read"), s.getResource)
		priv.GET("/resources/:id/samples", s.requireCap("provisioning.read"), s.listResourceSamples)
		priv.GET("/resources/:id/force-release", s.requireCap("resource.force_release"), s.requirePlatformAudience(), s.previewForceRelease(catalog.ForceTargetInstance))
		priv.POST("/resources/:id/force-release", s.requireCap("resource.force_release"), s.requirePlatformAudience(), s.requireReauthAlways(0), s.requireReasonAlways(catalog.ForceReleaseMinReason), s.forceRelease(catalog.ForceTargetInstance))
		priv.GET("/members", s.requireCap("member.read"), s.listMembers)
		priv.POST("/members/sub-accounts", s.requireCap("member.write"), s.requireTenantAudience(), s.createSubAccount)
		priv.DELETE("/members/sub-accounts/:id", s.requireCap("member.write"), s.requireTenantAudience(), s.deleteSubAccount)
		priv.GET("/members/invites", s.requireCap("member.read"), s.listInvites)
		priv.POST("/members/invites", s.requireCap("member.write"), s.requireTenantAudience(), s.inviteMember)
		priv.POST("/members/invites/:id/revoke", s.requireCap("member.write"), s.requireTenantAudience(), s.revokeInvite)
		priv.GET("/me/invites", s.listMyInvites)
		priv.POST("/me/invites/accept", s.acceptInvite)
		priv.POST("/me/invites/decline", s.declineInvite)
		priv.POST("/me/enterprise-email", s.bindEnterpriseEmail)
		priv.POST("/members/:id/status", s.requireCap("member.write"), s.requireTenantAudience(), s.setMemberStatus)
		priv.GET("/email-domains", s.requireCap("member.read"), s.listEmailDomains)
		priv.POST("/email-domains", s.requireCap("member.write"), s.requireTenantAudience(), s.createEmailDomain)
		priv.POST("/email-domains/verify", s.requireCap("member.write"), s.requireTenantAudience(), s.verifyEmailDomain)
		priv.GET("/kyc", s.requireCap("kyc.read"), s.getKYC)
		priv.POST("/kyc", s.requireCap("kyc.write"), s.requireTenantAudience(), s.submitKYC)
		priv.POST("/kyc/documents", s.requireCap("kyc.write"), s.requireTenantAudience(), s.uploadKYCDocument)
		priv.GET("/kyc/documents", s.requireCap("kyc.read"), s.downloadKYCDocument)
		priv.POST("/kyc/:id/payment", s.requireCap("kyc.write"), s.requireTenantAudience(), s.confirmKYCPayment)
		priv.POST("/kyc/:id/payment/dispatch", s.requireCap("kyc.review"), s.requirePlatformAudience(), s.dispatchKYCPayment)
		priv.POST("/kyc/:id/face/start", s.requireCap("kyc.write"), s.requireTenantAudience(), s.startFaceKYC)
		priv.POST("/kyc/:id/face/query", s.requireCap("kyc.write"), s.requireTenantAudience(), s.queryFaceKYC)
		priv.POST("/kyc/:id/review", s.requireCap("kyc.review"), s.requirePlatformAudience(), s.reviewKYC)
		priv.POST("/resources/:id/release", s.requireCap("provisioning.release"), s.requireTenantAudience(), s.releaseResource)

		priv.GET("/health", s.requireCap("health.read"), s.getHealth)
		priv.GET("/traces/:request_id", s.requireCap("trace.read"), s.getTrace)
		priv.GET("/traces/:request_id/scores", s.requireCap("trace.read"), s.listQualityScores)
		priv.POST("/traces/:request_id/scores", s.requireCap("trace.read"), s.createQualityScore)
		priv.GET("/alerts", s.requireCap("alert.read"), s.listAlerts)
		priv.POST("/alerts/silence", s.requireCap("alert.write"), s.requirePlatformAudience(), s.silenceAlert)
		priv.GET("/audit", s.requireCap("audit.read"), s.listAudit)
		priv.POST("/exports", s.createExport)
		priv.GET("/exports/:id/file", s.downloadExport)
		priv.GET("/exports/:id", s.getExport)
		priv.GET("/notifications", s.requireAny("notify.read", "notify.admin.read"), s.listNotifications)
		priv.POST("/notifications/read-all", s.requireCap("notify.read"), s.requireTenantAudience(), s.readAllNotifications)
		priv.POST("/notifications/:id/read", s.requireCap("notify.read"), s.requireTenantAudience(), s.readNotification)
		priv.GET("/notification-subscriptions", s.requireAny("notify.read", "notify.write"), s.listNotificationSubs)
		priv.PUT("/notification-subscriptions", s.requireCap("notify.write"), s.putNotificationSub)
		priv.GET("/notification-deliveries", s.requireAny("notify.write", "notify.admin.read"), s.listNotificationDeliveries)
		priv.PUT("/notification-destinations/feishu", s.requireCap("notify.write"), s.requireTenantAudience(), s.putFeishuDestination)
	}

	if s.WebDist != "" {
		assets := filepath.Join(s.WebDist, "assets")
		r.Static("/assets", assets)
		r.NoRoute(func(c *gin.Context) {
			p := c.Request.URL.Path
			if strings.HasPrefix(p, "/api") || strings.HasPrefix(p, "/internal") {
				fail(c, http.StatusNotFound, "not found")
				return
			}
			c.File(filepath.Join(s.WebDist, "index.html"))
		})
	}
	return r
}

type channelDTO struct {
	ID             int64                 `json:"id"`
	Name           string                `json:"name"`
	BaseURL        string                `json:"base_url"`
	Status         string                `json:"status"`
	ExtraHeaders   map[string]string     `json:"extra_headers,omitempty"`
	HealthPath     string                `json:"health_path,omitempty"`
	TimeoutMs      int                   `json:"timeout_ms,omitempty"`
	BreakerPolicy  json.RawMessage       `json:"breaker_policy,omitempty"`
	ProviderCode   string                `json:"provider_code,omitempty"`
	Adapter        string                `json:"adapter,omitempty"`
	Health         routing.ChannelHealth `json:"health"`
	HasCredential  bool                  `json:"has_credential"`
	CredentialMask string                `json:"credential_mask"`
	CreatedAt      string                `json:"created_at"`
	UpdatedAt      string                `json:"updated_at"`
}

type channelWrite struct {
	Name          string             `json:"name"`
	BaseURL       string             `json:"base_url"`
	Credential    string             `json:"credential"`
	Status        string             `json:"status"`
	ExtraHeaders  map[string]string  `json:"extra_headers"`
	HealthPath    string             `json:"health_path"`
	TimeoutMs     int                `json:"timeout_ms"`
	BreakerPolicy json.RawMessage    `json:"breaker_policy"`
	Adapter       string             `json:"adapter"`
	Models        *[]providerModelIn `json:"models"`
}

type routeWrite struct {
	PublicModel     string   `json:"public_model"`
	ChannelID       int64    `json:"channel_id"`
	UpstreamModel   string   `json:"upstream_model"`
	Status          string   `json:"status"`
	Weight          int      `json:"weight"`
	Priority        *int     `json:"priority"`
	TenantID        *int64   `json:"tenant_id"`
	CostCoef        *float64 `json:"cost_coef"`
	CostInputPrice  *string  `json:"cost_input_price"`
	CostOutputPrice *string  `json:"cost_output_price"`
	CostUnitPrice   *string  `json:"cost_unit_price"`
	Modality        string   `json:"modality"`
}

func (s *Server) toChannelDTO(ch store.Channel) channelDTO {
	return channelDTO{
		ID:             ch.ID,
		Name:           ch.Name,
		BaseURL:        ch.BaseURL,
		Status:         ch.Status,
		ExtraHeaders:   ch.ExtraHeaders,
		HealthPath:     ch.HealthPath,
		TimeoutMs:      ch.TimeoutMs,
		BreakerPolicy:  ch.BreakerPolicy,
		ProviderCode:   ch.ProviderCode,
		Adapter:        ch.Adapter,
		Health:         s.channelHealth(ch),
		HasCredential:  ch.CredentialRef != "",
		CredentialMask: "••••••••",
		CreatedAt:      ch.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:      ch.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func (s *Server) listChannels(c *gin.Context) {
	if p, paged := pageRequest(c); paged {
		s.listChannelsPaged(c, p)
		return
	}
	items, err := s.Store.ListChannels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]channelDTO, 0, len(items))
	for _, ch := range items {
		out = append(out, s.toChannelDTO(ch))
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) getChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ch, err := s.Store.GetChannel(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	c.JSON(http.StatusOK, s.toChannelDTO(ch))
}

func (s *Server) createChannel(c *gin.Context) {
	var in channelWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validateChannel(in, true); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ref, err := s.Sealer.Seal(in.Credential)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	adapter := normalizeAdapter(in.Adapter, in.BaseURL)
	timeout := in.TimeoutMs
	if adapter == "volc_visual" && timeout == 0 {
		timeout = 300000
	}
	if err := validateLiteLLMChannel(adapter, s.LiteLLMBaseURL, s.LiteLLMTimeoutMs, in.BaseURL, timeout); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Store.CreateChannel(store.Channel{
		Name:          strings.TrimSpace(in.Name),
		BaseURL:       strings.TrimRight(strings.TrimSpace(in.BaseURL), "/"),
		CredentialRef: ref,
		Status:        normalizeStatus(in.Status),
		ExtraHeaders:  in.ExtraHeaders,
		HealthPath:    strings.TrimSpace(in.HealthPath),
		TimeoutMs:     timeout,
		BreakerPolicy: in.BreakerPolicy,
		Adapter:       adapter,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ch, err := s.Store.GetChannel(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, s.toChannelDTO(ch))
}

func (s *Server) updateChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	existing, err := s.Store.GetChannel(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	var in channelWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	var notices []string
	var shared []sharedHit
	var ch store.Channel
	var tpl Provider
	var pendingModels []providerModelIn
	syncModels := false
	if existing.ProviderCode != "" {
		var ok bool
		tpl, ok = providerByCode(existing.ProviderCode)
		if !ok {
			fail(c, http.StatusBadRequest, "未知厂商")
			return
		}
		tpl, err = s.resolveProvider(tpl)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(in.Name) == "" {
			fail(c, http.StatusBadRequest, "name is required")
			return
		}
		if in.Status != "" && in.Status != "enabled" && in.Status != "disabled" && in.Status != "offline" {
			fail(c, http.StatusBadRequest, "status must be enabled, disabled or offline")
			return
		}
		fields, err := providerChannelFields(tpl, in.Name, in.Status, in.BaseURL)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		ch = fields
		ch.ID = id
		if in.Models != nil {
			models, err := normalizeProviderModels(tpl, *in.Models)
			if err != nil {
				fail(c, http.StatusBadRequest, err.Error())
				return
			}
			pendingModels = models
			syncModels = true
		}
	} else {
		if err := validateChannel(in, false); err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		adapter := normalizeAdapter(in.Adapter, in.BaseURL)
		timeout := in.TimeoutMs
		if adapter == "volc_visual" && timeout == 0 {
			timeout = 300000
		}
		if err := validateLiteLLMChannel(adapter, s.LiteLLMBaseURL, s.LiteLLMTimeoutMs, in.BaseURL, timeout); err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		ch = store.Channel{
			ID:            id,
			Name:          strings.TrimSpace(in.Name),
			BaseURL:       strings.TrimRight(strings.TrimSpace(in.BaseURL), "/"),
			Status:        normalizeStatus(in.Status),
			ExtraHeaders:  in.ExtraHeaders,
			HealthPath:    strings.TrimSpace(in.HealthPath),
			TimeoutMs:     timeout,
			BreakerPolicy: in.BreakerPolicy,
			Adapter:       adapter,
		}
	}
	updateCred := strings.TrimSpace(in.Credential) != ""
	if updateCred {
		ref, err := s.Sealer.Seal(in.Credential)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		ch.CredentialRef = ref
	}
	if err := s.Store.UpdateChannel(ch, updateCred); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetChannel(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if syncModels {
		notices, shared, err = s.syncProviderRoutes(id, tpl, pendingModels)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if existing.ProviderCode != "" {
		s.writeChannelResult(c, http.StatusOK, out, notices, shared)
		return
	}
	c.JSON(http.StatusOK, s.toChannelDTO(out))
}

func (s *Server) deleteChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteChannel(id); err != nil {
		if strings.Contains(err.Error(), "route") {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) listRoutes(c *gin.Context) {
	if p, paged := pageRequest(c); paged {
		s.listRoutesPaged(c, p)
		return
	}
	items, err := s.Store.ListRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) getRoute(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	m, err := s.Store.GetRoute(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (s *Server) createRoute(c *gin.Context) {
	var in routeWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validateRoute(in); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.rejectLiteLLMRoute(c, in.ChannelID, 0, in.UpstreamModel, normalizeModality(in.Modality, in.UpstreamModel)) {
		return
	}
	if s.rejectBadTenant(c, in) {
		return
	}
	id, err := s.Store.CreateRoute(store.ModelRoute{
		PublicModel:     strings.TrimSpace(in.PublicModel),
		ChannelID:       in.ChannelID,
		UpstreamModel:   strings.TrimSpace(in.UpstreamModel),
		Status:          normalizeStatus(in.Status),
		Weight:          in.Weight,
		Priority:        routePriority(in, 0),
		TenantID:        routeTenantID(in),
		CostCoef:        routeCostCoef(in),
		CostInputPrice:  routePrice(in.CostInputPrice),
		CostOutputPrice: routePrice(in.CostOutputPrice),
		CostUnitPrice:   routePrice(in.CostUnitPrice),
		Modality:        normalizeModality(in.Modality, in.UpstreamModel),
	})
	if err != nil {
		if strings.Contains(err.Error(), "already maps") {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	m, err := s.Store.GetRoute(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, m)
}

func (s *Server) updateRoute(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	existing, err := s.Store.GetRoute(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	var in routeWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if ident, ok := identityFrom(c); ok && ident.Has("route.weight.write") && !ident.Has("route.write") {
		if err := s.Store.UpdateRouteWeight(id, in.Weight); err != nil {
			notFoundOr500(c, err)
			return
		}
		m, err := s.Store.GetRoute(id)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		c.JSON(http.StatusOK, m)
		return
	}
	if err := validateRoute(in); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.rejectLiteLLMRoute(c, in.ChannelID, id, in.UpstreamModel, normalizeModality(in.Modality, in.UpstreamModel)) {
		return
	}
	if s.rejectBadTenant(c, in) {
		return
	}
	err = s.Store.UpdateRoute(store.ModelRoute{
		ID:              id,
		PublicModel:     strings.TrimSpace(in.PublicModel),
		ChannelID:       in.ChannelID,
		UpstreamModel:   strings.TrimSpace(in.UpstreamModel),
		Status:          normalizeStatus(in.Status),
		Weight:          in.Weight,
		Priority:        routePriority(in, existing.Priority),
		TenantID:        routeTenantID(in),
		CostCoef:        routeCostCoef(in),
		CostInputPrice:  routePrice(in.CostInputPrice),
		CostOutputPrice: routePrice(in.CostOutputPrice),
		CostUnitPrice:   routePrice(in.CostUnitPrice),
		Modality:        normalizeModality(in.Modality, in.UpstreamModel),
	})
	if err != nil {
		if strings.Contains(err.Error(), "already maps") {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		notFoundOr500(c, err)
		return
	}
	m, err := s.Store.GetRoute(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, m)
}

func (s *Server) deleteRoute(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteRoute(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) getSnapshot(c *gin.Context) {
	rows, version, err := s.Store.LoadEnabledRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	rates, err := s.Store.ListEnabledRateLimits()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	quotas, err := s.Store.ListEnabledQuotas()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	snap := snapshot.Snapshot{
		Version:       version,
		Routes:        map[string][]snapshot.RouteTarget{},
		RateLimits:    make([]snapshot.RateLimitRule, 0, len(rates)),
		Quotas:        make([]snapshot.QuotaRule, 0, len(quotas)),
		LimitCombine:  admission.NormalizeCombine(s.LimitCombine),
		RouteSelector: routing.NormalizeSelector(s.RouteSelector),
		Channels:      []snapshot.ChannelMeta{},
	}
	for _, row := range rows {
		snap.Routes[row.PublicModel] = append(snap.Routes[row.PublicModel], snapshot.RouteTarget{
			ChannelID:     row.ChannelID,
			ChannelName:   row.ChannelName,
			UpstreamModel: row.UpstreamModel,
			BaseURL:       row.BaseURL,
			CredentialRef: row.CredentialRef,
			ExtraHeaders:  row.ExtraHeaders,
			Adapter:       row.Adapter,
			Modality:      row.Modality,
			Weight:        row.Weight,
			TimeoutMs:     row.TimeoutMs,
			BreakerPolicy: row.BreakerPolicy,
			TenantID:      row.TenantID,
			CostCoef:      row.CostCoef,
			Priority:      row.Priority,
		})
	}
	chs, err := s.Store.ListChannels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, ch := range chs {
		if ch.Status != "enabled" {
			continue
		}
		snap.Channels = append(snap.Channels, snapshot.ChannelMeta{
			ID:            ch.ID,
			Name:          ch.Name,
			BaseURL:       ch.BaseURL,
			HealthPath:    ch.HealthPath,
			TimeoutMs:     ch.TimeoutMs,
			BreakerPolicy: ch.BreakerPolicy,
			ProviderCode:  ch.ProviderCode,
			Adapter:       ch.Adapter,
			CredentialRef: ch.CredentialRef,
		})
	}
	if s.KeyRotation {
		creds, err := s.Store.ListEnabledChannelCredentials()
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		byChannel := slotsByChannel(creds)
		for i := range snap.Channels {
			snap.Channels[i].Slots = byChannel[snap.Channels[i].ID]
		}
	}
	policies, err := s.Store.ListEnabledRoutePolicies()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	snap.RoutePolicies = policiesForSnapshot(policies)
	for _, p := range rates {
		snap.RateLimits = append(snap.RateLimits, rateSnapshotRule(p))
	}
	for _, p := range quotas {
		snap.Quotas = append(snap.Quotas, snapshot.QuotaRule{
			Scope:      p.Scope,
			ScopeID:    p.ScopeID,
			Period:     p.Period,
			LimitValue: p.LimitValue,
		})
	}
	if s.Catalog != nil {
		scopes, err := s.Catalog.Store.ListRunningTokenScopes(c.Request.Context())
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		for _, sc := range scopes {
			snap.TenantScopes = append(snap.TenantScopes, snapshot.TenantScope{TenantID: sc.TenantID, Models: sc.Models})
		}
	}
	tokenScopes, err := s.Store.ListTokenScopes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, sc := range tokenScopes {
		snap.TokenScopes = append(snap.TokenScopes, snapshot.TokenScope{TokenID: sc.TokenID, Models: sc.Models})
	}
	offline, err := s.Store.LoadOfflineModels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	snap.OfflineModels = offline
	tenantOffline, err := s.Store.LoadTenantOfflineModels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, row := range tenantOffline {
		snap.OfflineTenants = append(snap.OfflineTenants, snapshot.OfflineTenant{TenantID: row.TenantID, Models: row.Models})
	}
	vpolicies, err := s.Store.ListEnabledValidatePolicies()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, p := range vpolicies {
		snap.ValidatePolicies = append(snap.ValidatePolicies, snapshot.ValidatePolicy{
			Scope:           p.Scope,
			ScopeID:         p.ScopeID,
			MaxTokensLimit:  p.MaxTokensLimit,
			TemperatureMin:  p.TemperatureMin,
			TemperatureMax:  p.TemperatureMax,
			TopPMin:         p.TopPMin,
			TopPMax:         p.TopPMax,
			AllowSSE:        p.AllowSSE,
			AllowTools:      p.AllowTools,
			AllowMultimodal: p.AllowMultimodal,
		})
	}
	srules, err := s.Store.ListEnabledSafetyRules()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, r := range srules {
		snap.SafetyRules = append(snap.SafetyRules, snapshot.SafetyRule{
			ID:          r.ID,
			Scope:       r.Scope,
			ScopeID:     r.ScopeID,
			PublicModel: r.PublicModel,
			Kind:        r.Kind,
			Action:      r.Action,
			CheckOutput: r.CheckOutput,
			Extra:       r.Extra,
		})
	}
	swords, err := s.Store.ListEnabledSafetyWords()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, w := range swords {
		snap.SafetyWords = append(snap.SafetyWords, snapshot.SafetyWord{ListID: w.ListID, Word: w.Word})
	}
	s.Observe.Publish(c.Request.Context(), snap.Version)
	c.JSON(http.StatusOK, snap)
}

func (s *Server) getSnapshotVersion(c *gin.Context) {
	ver, err := s.Store.SnapshotVersion()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"version": ver})
}

func pathID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func notFoundOr500(c *gin.Context, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	fail(c, http.StatusInternalServerError, err.Error())
}

func validateChannel(in channelWrite, requireCred bool) error {
	if strings.TrimSpace(in.Name) == "" {
		return errors.New("name is required")
	}
	u := strings.TrimSpace(in.BaseURL)
	if u == "" {
		return errors.New("base_url is required")
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return errors.New("base_url must start with http:// or https://")
	}
	if requireCred && strings.TrimSpace(in.Credential) == "" {
		return errors.New("credential is required")
	}
	if in.Status != "" && in.Status != "enabled" && in.Status != "disabled" && in.Status != "offline" {
		return errors.New("status must be enabled, disabled or offline")
	}
	hp := strings.TrimSpace(in.HealthPath)
	if hp != "" && !strings.HasPrefix(hp, "/") && !strings.HasPrefix(hp, "http://") && !strings.HasPrefix(hp, "https://") {
		return errors.New("health_path must start with / or http")
	}
	if in.TimeoutMs < 0 || in.TimeoutMs > 300000 {
		return errors.New("timeout_ms must be between 0 and 300000")
	}
	if len(in.BreakerPolicy) > 0 && string(in.BreakerPolicy) != "null" && !json.Valid(in.BreakerPolicy) {
		return errors.New("breaker_policy must be JSON")
	}
	return nil
}

func validateRoute(in routeWrite) error {
	if strings.TrimSpace(in.PublicModel) == "" {
		return errors.New("public_model is required")
	}
	if in.ChannelID <= 0 {
		return errors.New("channel_id is required")
	}
	if strings.TrimSpace(in.UpstreamModel) == "" {
		return errors.New("upstream_model is required")
	}
	if in.Status != "" && in.Status != "enabled" && in.Status != "disabled" {
		return errors.New("status must be enabled or disabled")
	}
	if in.Weight < 0 || in.Weight > 1000 {
		return errors.New("weight must be between 1 and 1000")
	}
	if in.TenantID != nil && *in.TenantID < 0 {
		return errors.New("tenant_id must be empty or a tenant id")
	}
	if in.CostCoef != nil && (*in.CostCoef < 0 || math.IsNaN(*in.CostCoef) || math.IsInf(*in.CostCoef, 0)) {
		return errors.New("cost_coef must be empty or >= 0")
	}
	if _, err := optionalRoutePrice(in.CostInputPrice); err != nil {
		return errors.New("cost_input_price must be empty or >= 0")
	}
	if _, err := optionalRoutePrice(in.CostOutputPrice); err != nil {
		return errors.New("cost_output_price must be empty or >= 0")
	}
	if _, err := optionalRoutePrice(in.CostUnitPrice); err != nil {
		return errors.New("cost_unit_price must be empty or >= 0")
	}
	switch strings.ToLower(strings.TrimSpace(in.Modality)) {
	case "", "chat", "completion", "embedding", "image", "video", "speech":
	default:
		return errors.New("modality must be chat, completion, embedding, image, video or speech")
	}
	return nil
}

func optionalRoutePrice(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return nil, nil
	}
	d, err := billing.ParseMoney(s)
	if err != nil {
		return nil, err
	}
	out := d.StringFixed(8)
	return &out, nil
}

func routePriority(in routeWrite, fallback int) int {
	if in.Priority == nil {
		return fallback
	}
	return *in.Priority
}

func routeTenantID(in routeWrite) int64 {
	if in.TenantID == nil || *in.TenantID <= 0 {
		return 0
	}
	return *in.TenantID
}

func routeCostCoef(in routeWrite) *float64 {
	if in.CostCoef == nil {
		return nil
	}
	v := *in.CostCoef
	return &v
}

func routePrice(raw *string) *string {
	out, err := optionalRoutePrice(raw)
	if err != nil {
		return nil
	}
	return out
}

var errTenantNotFound = errors.New("tenant not found")

func (s *Server) ensureRouteTenant(in routeWrite) error {
	id := routeTenantID(in)
	if id <= 0 || s == nil || s.Store == nil {
		return nil
	}
	if _, err := s.Store.GetTenant(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errTenantNotFound
		}
		return err
	}
	return nil
}

func (s *Server) rejectBadTenant(c *gin.Context, in routeWrite) bool {
	err := s.ensureRouteTenant(in)
	if err == nil {
		return false
	}
	if errors.Is(err, errTenantNotFound) {
		fail(c, http.StatusBadRequest, err.Error())
		return true
	}
	fail(c, http.StatusInternalServerError, err.Error())
	return true
}

func normalizeStatus(s string) string {
	if s == "disabled" {
		return "disabled"
	}
	return "enabled"
}

func normalizeAdapter(adapter, base string) string {
	adapter = strings.TrimSpace(adapter)
	if adapter == "litellm" {
		return "litellm"
	}
	if adapter == "volc_visual" || strings.Contains(strings.ToLower(base), "://visual.volcengineapi.com") {
		return "volc_visual"
	}
	return ""
}

func normalizeModality(modality, upstream string) string {
	switch strings.ToLower(strings.TrimSpace(modality)) {
	case "image", "video", "speech", "completion", "embedding":
		return strings.ToLower(strings.TrimSpace(modality))
	}
	if strings.Contains(strings.ToLower(upstream), "jimeng_t2i") {
		return "image"
	}
	return "chat"
}
