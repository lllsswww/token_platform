package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/admission"
	"token_system/internal/billing"
	"token_system/internal/gateway/auth"
	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/gateway/validate"
	"token_system/internal/httperr"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/tokenstore"

	"github.com/redis/go-redis/v9"

	"github.com/gin-gonic/gin"
)

// Chain order is fixed for later stages:
// RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward
// Empty slots are no-ops. Do not fold auth/billing into Forward.

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := observe.RequestID(c.GetHeader("X-Request-Id"))
		c.Set(gwctx.RequestIDKey, id)
		c.Set(gwctx.StartAtKey, time.Now())
		gwctx.Mark(c, "start")
		c.Header("X-Request-Id", id)
		c.Next()
	}
}

func Access(reg *observe.Registry, tracer *observe.Tracer, instance string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Request.URL.Path == "/healthz" || c.Request.URL.Path == "/readyz" || c.Request.URL.Path == "/metrics" {
			return
		}
		start := gwctx.StartAt(c)
		latency := int64(0)
		if !start.IsZero() {
			latency = time.Since(start).Milliseconds()
		}
		c.Header("X-Gateway-Latency", strconv.FormatInt(latency, 10))
		status := c.Writer.Status()
		gate := gwctx.Gate(c)
		if gate == "" {
			gate = inferGate(status)
		}
		channel := ""
		if t, ok := gwctx.Target(c); ok {
			channel = strconv.FormatInt(t.ChannelID, 10)
		}
		observe.WriteAccess(observe.AccessEvent{
			RequestID:    gwctx.RequestID(c),
			Instance:     instance,
			TenantID:     gwctx.TenantID(c),
			TokenPrefix:  gwctx.TokenPrefix(c),
			Model:        gwctx.PublicModel(c),
			Channel:      channel,
			Status:       status,
			LatencyMS:    latency,
			Gate:         gate,
			InternalStep: gwctx.InternalStep(c),
			ParentID:     gwctx.ParentRequestID(c),
		})
		if reg != nil && strings.HasPrefix(c.Request.URL.Path, "/v1/") {
			reg.Observe(status, latency, gate)
		}
		if tracer != nil {
			tracer.Record(c.Request.Context(), gwctx.RequestID(c), buildSpans(c, status, latency, gate, channel))
		}
	}
}

func inferGate(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "auth"
	case http.StatusTooManyRequests:
		return "ratelimit"
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusNotFound:
		return "validate"
	case http.StatusServiceUnavailable:
		return "route"
	case http.StatusPaymentRequired:
		return "freeze"
	case http.StatusBadGateway, http.StatusGatewayTimeout:
		return "forward"
	default:
		if status >= 400 {
			return "forward"
		}
		return "forward"
	}
}

func buildSpans(c *gin.Context, status int, latency int64, gate, channel string) []observe.Span {
	start := gwctx.StartAt(c)
	if start.IsZero() {
		start = time.Now()
	}
	st := "ok"
	if status >= 400 {
		st = "error"
	}
	spans := []observe.Span{{
		Name:       "request",
		At:         start.UTC().Format(time.RFC3339Nano),
		DurationMS: latency,
		Status:     st,
		Attrs:      map[string]string{"gate": gate, "http": strconv.Itoa(status)},
	}}
	add := func(name, mark string, fallback int64) {
		at := gwctx.MarkAt(c, mark)
		if at.IsZero() {
			if fallback <= 0 {
				return
			}
			spans = append(spans, observe.Span{Name: name, At: start.UTC().Format(time.RFC3339Nano), DurationMS: fallback, Status: st})
			return
		}
		dur := time.Since(at).Milliseconds()
		if name == "forward" {
			dur = time.Since(at).Milliseconds()
		} else if next := nextMark(c, mark); !next.IsZero() && next.After(at) {
			dur = next.Sub(at).Milliseconds()
		} else {
			dur = at.Sub(start).Milliseconds()
			if dur < 0 {
				dur = 0
			}
		}
		spans = append(spans, observe.Span{
			Name:       name,
			At:         at.UTC().Format(time.RFC3339Nano),
			DurationMS: dur,
			Status:     st,
			Attrs:      map[string]string{"channel": channel},
		})
	}
	add("auth", "auth", 0)
	add("ratelimit", "ratelimit", 0)
	add("quota", "quota", 0)
	add("validate", "validate", 0)
	add("safety", "safety", 0)
	add("route", "route", 0)
	add("freeze", "freeze", 0)
	add("forward", "forward", 0)
	return spans
}

func nextMark(c *gin.Context, mark string) time.Time {
	order := []string{"auth", "ratelimit", "quota", "validate", "safety", "route", "freeze", "forward"}
	seen := false
	for _, name := range order {
		if name == mark {
			seen = true
			continue
		}
		if seen {
			if t := gwctx.MarkAt(c, name); !t.IsZero() {
				return t
			}
		}
	}
	return time.Time{}
}

func Auth(tokens tokenstore.Store, touch tokenstore.Toucher) gin.HandlerFunc {
	return auth.Middleware(tokens, touch)
}

func AuthOpts(tokens tokenstore.Store, touch tokenstore.Toucher, opts auth.Options) gin.HandlerFunc {
	return auth.MiddlewareOpts(tokens, touch, opts)
}

func RateLimit(h *holder.Holder, stack *admission.Stack) gin.HandlerFunc {
	if stack == nil {
		return passthrough
	}
	return func(c *gin.Context) {
		gwctx.SetGate(c, "ratelimit")
		if gwctx.InternalStep(c) {
			c.Next()
			return
		}
		rid := gwctx.RequestID(c)
		raw := peekBody(c)
		dims := admission.Dims{
			TenantID: gwctx.TenantID(c),
			TokenID:  gwctx.TokenID(c),
			UserID:   gwctx.UserID(c),
			Model:    modelFromBody(raw),
			API:      c.Request.URL.Path,
			Tokens:   estimateTokens(raw, stack.TPMFallback),
		}
		d, err := stack.AllowRate(c.Request.Context(), h.Get(), dims)
		if err != nil {
			httperr.RateLimited(c, rid, 1)
			return
		}
		if !d.Allow {
			ra := d.RetryAfter
			if ra <= 0 {
				ra = 1
			}
			httperr.RateLimited(c, rid, ra)
			return
		}
		if to := strings.TrimSpace(d.DegradeTo); to != "" {
			c.Set(gwctx.DegradedToKey, to)
		}
		gwctx.Mark(c, "ratelimit")
		c.Set(gwctx.EstimatedTokensKey, dims.Tokens)
		win := d.Window
		if win == "" {
			win = admission.WindowMinute(time.Now())
		}
		c.Set(gwctx.RateWindowKey, win)
		if len(d.AcquiredConcurrency) > 0 {
			keys := d.AcquiredConcurrency
			defer stack.ReleaseConcurrency(context.Background(), keys)
		}
		c.Next()
	}
}

func Quota(h *holder.Holder, stack *admission.Stack) gin.HandlerFunc {
	if stack == nil {
		return passthrough
	}
	return func(c *gin.Context) {
		gwctx.SetGate(c, "quota")
		if gwctx.InternalStep(c) {
			c.Next()
			return
		}
		rid := gwctx.RequestID(c)
		dims := admission.Dims{
			TenantID: gwctx.TenantID(c),
			TokenID:  gwctx.TokenID(c),
		}
		res, d, err := stack.ReserveQuota(c.Request.Context(), h.Get(), dims)
		if err != nil {
			httperr.QuotaExceeded(c, rid)
			return
		}
		if !d.Allow {
			if d.RedisUnavailable {
				httperr.RateLimited(c, rid, d.RetryAfter)
				return
			}
			httperr.QuotaExceeded(c, rid)
			return
		}
		gwctx.Mark(c, "quota")
		c.Next()
		if len(res.Keys) > 0 && c.Writer.Status() >= 400 {
			_ = stack.RefundQuota(context.Background(), res)
		}
	}
}

func Freeze(rpc billing.RPC, rdb *redis.Client, ttl, beat time.Duration) gin.HandlerFunc {
	if rpc == nil {
		return passthrough
	}
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	if beat <= 0 {
		beat = 15 * time.Second
	}
	return func(c *gin.Context) {
		gwctx.SetGate(c, "freeze")
		if gwctx.InternalStep(c) {
			c.Next()
			return
		}
		rid := gwctx.RequestID(c)
		raw := peekBody(c)
		prompt, completion := estimateFreezeTokens(raw)
		if fallback := gwctx.EstimatedTokens(c); completion == 0 && fallback > 0 {
			completion = fallback
		}
		qty, billUnit := int64(0), ""
		ttlSec := int64(ttl / time.Second)
		if strings.HasSuffix(c.Request.URL.Path, "/images/generations") {
			billUnit = "image"
			qty = imageQuantity(raw)
			prompt, completion = 0, 0
			if ttlSec < 360 {
				ttlSec = 360
			}
		}
		reply, err := rpc.Freeze(c.Request.Context(), billing.FreezeReq{
			TenantID:         gwctx.TenantID(c),
			TokenID:          gwctx.TokenID(c),
			RequestID:        rid,
			Model:            gwctx.PublicModel(c),
			PromptTokens:     prompt,
			CompletionTokens: completion,
			Quantity:         qty,
			BillUnit:         billUnit,
			TTLSeconds:       ttlSec,
		})
		if err != nil {
			switch {
			case errors.Is(err, billing.ErrInsufficientBalance):
				httperr.InsufficientBalance(c, rid)
			case errors.Is(err, billing.ErrBudgetExceeded):
				httperr.BudgetExceeded(c, rid)
			case errors.Is(err, billing.ErrCreditLimitExceeded):
				httperr.CreditLimitExceeded(c, rid)
			case errors.Is(err, billing.ErrPriceUnavailable):
				httperr.PriceUnavailable(c, rid)
			default:
				httperr.BillingUnavailable(c, rid)
			}
			return
		}
		c.Set(gwctx.HoldIDKey, reply.HoldID)
		gwctx.Mark(c, "freeze")
		stop := startHoldHeartbeat(c.Request.Context(), rdb, reply.HoldID, beat)
		defer stop()
		c.Next()
		if c.Writer.Status() >= 400 && reply.HoldID != "" {
			_, _ = rpc.Release(context.Background(), billing.ReleaseReq{RequestID: rid, Reason: "forward_failed"})
		}
	}
}

func passthrough(c *gin.Context) {
	c.Next()
}

type chatRequest struct {
	Model     string `json:"model"`
	MaxTokens int64  `json:"max_tokens"`
}

func peekBody(c *gin.Context) []byte {
	if raw := gwctx.RawBody(c); len(raw) > 0 {
		return raw
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil
	}
	_ = c.Request.Body.Close()
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	c.Set(gwctx.RawBodyKey, raw)
	return raw
}

func estimateFreezeTokens(raw []byte) (prompt, completion int64) {
	if len(raw) == 0 {
		return 64, 256
	}
	var req struct {
		Model     string `json:"model"`
		MaxTokens int64  `json:"max_tokens"`
		Messages  []any  `json:"messages"`
		Prompt    any    `json:"prompt"`
	}
	_ = json.Unmarshal(raw, &req)
	if req.MaxTokens > 0 {
		completion = req.MaxTokens
	} else {
		completion = 256
	}
	approx := int64(len(raw) / 4)
	if approx < 1 {
		approx = 1
	}
	if approx > 8000 {
		approx = 8000
	}
	prompt = approx
	if len(req.Messages) == 0 && req.Prompt == nil {
		prompt = 64
	}
	return prompt, completion
}

func imageQuantity(raw []byte) int64 {
	var req struct {
		N int64 `json:"n"`
	}
	_ = json.Unmarshal(raw, &req)
	if req.N < 1 {
		return 1
	}
	if req.N > 15 {
		return 15
	}
	return req.N
}

func startHoldHeartbeat(ctx context.Context, rdb *redis.Client, holdID string, every time.Duration) func() {
	if rdb == nil || holdID == "" {
		return func() {}
	}
	if every <= 0 {
		every = 15 * time.Second
	}
	done := make(chan struct{})
	write := func() {
		_ = rdb.Set(context.Background(), billing.HeartbeatKey(holdID), "1", every*3).Err()
	}
	write()
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				write()
			}
		}
	}()
	return func() { close(done) }
}

func modelFromBody(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var req chatRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return ""
	}
	return strings.TrimSpace(req.Model)
}

func estimateTokens(raw []byte, fallback int64) int64 {
	if fallback <= 0 {
		fallback = 256
	}
	if len(raw) == 0 {
		return fallback
	}
	var req chatRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return fallback
	}
	if req.MaxTokens > 0 {
		return req.MaxTokens
	}
	return fallback
}

func Validate(h *holder.Holder) gin.HandlerFunc {
	return ValidateWith(h, validate.Default())
}

func ValidateWith(h *holder.Holder, checker validate.Checker) gin.HandlerFunc {
	if checker == nil {
		checker = validate.Default()
	}
	return func(c *gin.Context) {
		gwctx.SetGate(c, "validate")
		rid := gwctx.RequestID(c)
		raw := peekBody(c)
		if raw == nil {
			httperr.InvalidRequest(c, rid, "failed to read request body")
			return
		}
		res := checker.Check(h.Get(), validate.Request{
			Path:     c.Request.URL.Path,
			Body:     raw,
			TenantID: gwctx.TenantID(c),
			TokenID:  gwctx.TokenID(c),
			Internal: gwctx.InternalStep(c),
		})
		if res.Model != "" {
			c.Set(gwctx.PublicModelKey, res.Model)
		}
		if !res.OK() {
			switch res.Code {
			case httperr.CodeInvalidRequest:
				httperr.InvalidRequest(c, rid, res.Msg)
			case httperr.CodeValidationError:
				httperr.ValidationError(c, rid, res.Msg)
			case httperr.CodeModelNotAuthorized:
				httperr.ModelNotAuthorized(c, rid)
			case httperr.CodeModelOffline:
				httperr.ModelOffline(c, rid)
			default:
				httperr.ModelNotFound(c, rid)
			}
			return
		}
		gwctx.Mark(c, "validate")
		c.Next()
	}
}

func degradeTargetOK(snap *snapshot.Snapshot, model string, tenantID, tokenID int64) bool {
	if snap == nil || model == "" {
		return false
	}
	if len(snap.Visible(model, tenantID)) == 0 {
		return false
	}
	return snap.ModelAuthorized(tenantID, tokenID, model)
}

func Route(h *holder.Holder, picker routepicker.Picker) gin.HandlerFunc {
	return func(c *gin.Context) {
		gwctx.SetGate(c, "route")
		// A cache hit replays a stored body. It does not pick a channel or take an in-flight slot.
		if _, ok := gwctx.ReplayOf(c); ok {
			gwctx.Mark(c, "route")
			c.Next()
			return
		}
		// Degrade picks another public model here. The picker only reads that model's mapping.
		model := gwctx.PublicModel(c)
		if alt := strings.TrimSpace(gwctx.DegradedTo(c)); alt != "" {
			model = alt
			if !degradeTargetOK(h.Get(), model, gwctx.TenantID(c), gwctx.TokenID(c)) {
				httperr.RateLimited(c, gwctx.RequestID(c), 1)
				return
			}
		}
		ctx, reserved := routing.WithReserve(routing.WithTenantID(c.Request.Context(), gwctx.TenantID(c)))
		target, err := picker.Pick(ctx, h.Get(), model)
		if err != nil {
			if routing.IsNoHealthy(err) {
				httperr.ServiceUnavailable(c, gwctx.RequestID(c))
				return
			}
			// Mapping absence is Validate's job (404). Do not emit 503 here.
			httperr.ModelNotFound(c, gwctx.RequestID(c))
			return
		}
		if id := reserved.ChannelID(); id > 0 {
			if rp, ok := picker.(*routing.Picker); ok && rp != nil && rp.Book != nil {
				defer rp.Book.Leave(context.Background(), id, -1)
			}
		}
		c.Set(gwctx.TargetKey, target)
		c.Header("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
		gwctx.Mark(c, "route")
		c.Next()
		// Coalesced waiters replay another request's upstream call and must not move this channel's breaker.
		if gwctx.ResponseCacheRole(c) == gwctx.RoleCoalesce {
			return
		}
		if obs, ok := picker.(routepicker.Observer); ok {
			obs.Observe(context.Background(), target, c.Writer.Status())
		}
	}
}

func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id, X-Parent-Request-Id, X-Internal-Key, X-Tenant-Id")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Expose-Headers", "X-Request-Id, X-Target-Channel, Retry-After, X-Gateway-Latency, X-Response-Cache")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
