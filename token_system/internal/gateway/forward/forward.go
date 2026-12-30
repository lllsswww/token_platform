package forward

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/respcache"
	"token_system/internal/httperr"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

const captureLimit = 1 << 20

// ChannelStats records forward latency for lowest-latency routing.
// In-flight counts are reserved by the selector and released by the route middleware.
type ChannelStats interface {
	RecordLatency(ctx context.Context, channelID int64, latencyMs int64)
}

type Forwarder struct {
	Client          *http.Client
	Timeout         time.Duration
	OnComplete      func(usage.CompleteInfo)
	ActivatePending tokenstore.Activator
	Stats           ChannelStats
	Metrics         *observe.Registry
	ResponseCache   *respcache.Cache
	// Loop is nil unless failover, sticky routing, or key rotation is configured.
	// A nil loop leaves the single-attempt path unchanged.
	Loop    *Loop
	flights flightGroup
}

func New(timeout time.Duration) *Forwarder {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &Forwarder{
		Timeout: timeout,
		Client: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				MaxIdleConns:        128,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

func (f *Forwarder) Handle(c *gin.Context) {
	gwctx.SetGate(c, "forward")
	gwctx.Mark(c, "forward")
	if hit, ok := gwctx.ReplayOf(c); ok {
		f.replayCached(c, hit)
		return
	}
	if key := gwctx.FillKey(c); key != "" && f != nil && f.ResponseCache != nil && f.ResponseCache.Exact() {
		f.forwardShared(c, key)
		return
	}
	f.forwardUpstream(c, forwardOpts{})
}

func (f *Forwarder) forwardUpstream(c *gin.Context, opts forwardOpts) *sharedResponse {
	if gwctx.FailoverLoop(c) {
		return f.forwardLoop(c, opts)
	}
	if f.shouldRotate(c) {
		return f.forwardSlots(c, opts)
	}
	if f != nil && f.Metrics != nil && routing.FailoverPath(c.Request.URL.Path) {
		defer f.Metrics.ObserveRouteAttempts(1)
	}
	rid := gwctx.RequestID(c)
	if opts.lookup {
		gwctx.SetResponseCacheRole(c, gwctx.RoleMiss)
		c.Header("X-Response-Cache", gwctx.RoleMiss)
	}
	target, ok := gwctx.Target(c)
	if !ok {
		httperr.ModelNotFound(c, rid)
		f.storeLookup(c, opts, 0, http.StatusNotFound, "", nil, false, false, usage.ParsedUsage{})
		return localResult(0, http.StatusNotFound, httperr.CodeModelNotFound, "model not found or has no enabled mapping")
	}

	if f != nil && f.Stats != nil && target.ChannelID > 0 {
		started := time.Now()
		defer func() {
			f.Stats.RecordLatency(context.Background(), target.ChannelID, time.Since(started).Milliseconds())
		}()
	}

	body := gwctx.RawBody(c)
	upstreamModel := ""
	if target.UpstreamModel != "" && target.UpstreamModel != gwctx.PublicModel(c) {
		upstreamModel = target.UpstreamModel
	}
	body = prepareUpstreamBody(body, c.Request.URL.Path, upstreamModel)

	timeout := f.Timeout
	if target.TimeoutMs > 0 {
		timeout = time.Duration(target.TimeoutMs) * time.Millisecond
	}
	url := joinUpstream(target.BaseURL, c.Request.URL.Path)
	parent := c.Request.Context()
	if opts.lookup {
		// One client's disconnect must not cancel the shared upstream call.
		parent = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		httperr.Write(c, http.StatusBadGateway, httperr.CodeBadGateway, "failed to build upstream request", rid)
		f.emitComplete(c, target, http.StatusBadGateway, nil, "", false)
		f.storeLookup(c, opts, target.ChannelID, http.StatusBadGateway, "", nil, false, false, usage.ParsedUsage{})
		return localResult(target.ChannelID, http.StatusBadGateway, httperr.CodeBadGateway, "failed to build upstream request")
	}
	copyHeaders(c.Request.Header, upReq.Header)
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("Content-Length", strconv.Itoa(len(body)))
	upReq.ContentLength = int64(len(body))
	if target.Credential != "" {
		upReq.Header.Set("Authorization", "Bearer "+target.Credential)
	} else {
		upReq.Header.Del("Authorization")
	}
	upReq.Header.Set("X-Request-Id", rid)
	upReq.Header.Set("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
	setTenantHeader(upReq.Header, target.Adapter, gwctx.TenantID(c))
	for k, v := range target.ExtraHeaders {
		if k == "" {
			continue
		}
		upReq.Header.Set(k, v)
	}

	resp, err := f.Client.Do(upReq)
	if err != nil {
		status := http.StatusBadGateway
		code := httperr.CodeBadGateway
		msg := "upstream unreachable"
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			status = http.StatusGatewayTimeout
			code = httperr.CodeGatewayTimeout
			msg = "upstream timeout"
		}
		httperr.Write(c, status, code, msg, rid)
		f.emitComplete(c, target, status, nil, "", false)
		f.storeLookup(c, opts, target.ChannelID, status, "", nil, false, false, usage.ParsedUsage{})
		return localResult(target.ChannelID, status, code, msg)
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		if skipHopHeader(k) {
			continue
		}
		for _, v := range vs {
			c.Writer.Header().Add(k, v)
		}
	}
	c.Header("X-Request-Id", rid)
	c.Header("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
	if opts.lookup {
		c.Header("X-Response-Cache", gwctx.RoleMiss)
	}
	c.Status(resp.StatusCode)

	capture := &limitedBuffer{limit: captureLimit}
	var full bytes.Buffer
	src := io.TeeReader(resp.Body, capture)
	buf := make([]byte, 32*1024)
	clientGone := false
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if opts.lookup {
				_, _ = full.Write(chunk)
			}
			if !clientGone {
				if _, werr := c.Writer.Write(chunk); werr != nil {
					if !opts.lookup {
						break
					}
					clientGone = true
				} else if flusher, ok := c.Writer.(http.Flusher); ok {
					flusher.Flush()
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	stream := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	usageBody := capture.bytes()
	parsed := usage.Parse(usageBody, stream)
	var replay []byte
	if opts.lookup {
		replay = append([]byte(nil), full.Bytes()...)
		f.storeLookup(c, opts, target.ChannelID, resp.StatusCode, resp.Header.Get("Content-Type"), replay, stream, capture.truncated || len(replay) > respcache.MaxBodyBytes, parsed)
	}
	f.emitComplete(c, target, resp.StatusCode, usageBody, resp.Header.Get("Content-Type"), stream)
	return &sharedResponse{
		status:      resp.StatusCode,
		contentType: resp.Header.Get("Content-Type"),
		body:        replay,
		usageBody:   usageBody,
		stream:      stream,
		channelID:   target.ChannelID,
	}
}

func (f *Forwarder) emitComplete(c *gin.Context, target snapshot.RouteTarget, status int, body []byte, contentType string, stream bool) {
	if f == nil {
		return
	}
	if status >= 200 && status < 300 && gwctx.TokenPending(c) && f.ActivatePending != nil {
		id := gwctx.TokenID(c)
		if id > 0 {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if err := f.ActivatePending.ActivatePending(ctx, id); err != nil {
					log.Printf("token activate pending: %v", err)
				}
			}()
		}
	}
	latency := int64(0)
	if start := gwctx.StartAt(c); !start.IsZero() {
		latency = time.Since(start).Milliseconds()
	}
	role := gwctx.ResponseCacheRole(c)
	if f.Metrics != nil && role != gwctx.RoleHit && role != gwctx.RoleCoalesce {
		f.Metrics.ObserveForward(target.Adapter, latency)
	}
	if f.OnComplete == nil {
		return
	}
	info := usage.CompleteInfo{
		RequestID:       gwctx.RequestID(c),
		TenantID:        gwctx.TenantID(c),
		TokenID:         gwctx.TokenID(c),
		Model:           gwctx.PublicModel(c),
		ChannelID:       target.ChannelID,
		StatusCode:      status,
		LatencyMs:       latency,
		IsRetry:         gwctx.IsRetry(c),
		SourceIP:        c.ClientIP(),
		Body:            body,
		ContentType:     contentType,
		Stream:          stream,
		EstimatedTokens: gwctx.EstimatedTokens(c),
		RateWindow:      gwctx.RateWindow(c),
		DegradedTo:      gwctx.DegradedTo(c),
		UserID:          gwctx.UserID(c),
		API:             c.Request.URL.Path,
		CreatedAt:       time.Now().UTC(),
		InternalStep:    gwctx.InternalStep(c),
		ParentRequestID: gwctx.ParentRequestID(c),
	}
	switch role {
	case gwctx.RoleHit:
		info.ResponseCache = usage.ResponseCacheHit
		if hit, ok := gwctx.ReplayOf(c); ok {
			info.UseStoredUsage = true
			info.StoredPrompt = hit.PromptTokens
			info.StoredCompletion = hit.CompletionTokens
			info.StoredTotal = hit.TotalTokens
			info.StoredCacheRead = hit.CacheReadTokens
			info.StoredCacheWrite = hit.CacheWriteTokens
			if hit.ReasoningTokens > 0 {
				v := hit.ReasoningTokens
				info.StoredReasoning = &v
			}
		}
	case gwctx.RoleCoalesce:
		info.ResponseCache = usage.ResponseCacheCoalesce
	}
	f.OnComplete(info)
}

// joinUpstream appends the client path relative to /v1 onto base_url.
// A base that already ends with that path, with or without a trailing slash, is used as-is.
// A base that stops at a version prefix still receives the relative path.
func joinUpstream(baseURL, reqPath string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	rel := pathAfterV1(reqPath)
	if rel == "" {
		rel = "chat/completions"
	}
	if base == "" {
		return "/" + rel
	}
	if strings.HasSuffix(base, "/"+rel) {
		return base
	}
	return base + "/" + rel
}

func pathAfterV1(reqPath string) string {
	path := strings.TrimSpace(reqPath)
	rel := path
	switch {
	case strings.HasPrefix(path, "/v1/"):
		rel = strings.TrimPrefix(path, "/v1/")
	case path == "/v1":
		rel = ""
	case strings.HasPrefix(path, "/"):
		rel = strings.TrimPrefix(path, "/")
	}
	return strings.Trim(rel, "/")
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l == nil || l.limit <= 0 {
		return len(p), nil
	}
	_, _ = l.buf.Write(p)
	overflow := l.buf.Len() - l.limit
	if overflow > 0 {
		_ = l.buf.Next(overflow)
		l.truncated = true
	}
	return len(p), nil
}

func (l *limitedBuffer) bytes() []byte {
	if l == nil {
		return nil
	}
	out := make([]byte, l.buf.Len())
	copy(out, l.buf.Bytes())
	return out
}

// prepareUpstreamBody rewrites the upstream model and, on chat or completion streams,
// asks the provider to send a usage frame. A stream without that frame is metered as zero tokens.
func prepareUpstreamBody(raw []byte, path, upstreamModel string) []byte {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw
	}
	changed := false
	if upstreamModel != "" {
		if cur, _ := obj["model"].(string); cur != upstreamModel {
			obj["model"] = upstreamModel
			changed = true
		}
	}
	if stream, _ := obj["stream"].(bool); stream && streamUsagePath(path) {
		opts, _ := obj["stream_options"].(map[string]any)
		if opts == nil {
			opts = map[string]any{}
		}
		if on, _ := opts["include_usage"].(bool); !on {
			opts["include_usage"] = true
			obj["stream_options"] = opts
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

func streamUsagePath(path string) bool {
	p := strings.ToLower(path)
	return strings.Contains(p, "/chat/completions") || strings.HasSuffix(p, "/completions")
}

func setTenantHeader(h http.Header, adapter string, tenantID int64) {
	h.Del("X-Tenant-Id")
	if adapter == "litellm" || tenantID <= 0 {
		return
	}
	h.Set("X-Tenant-Id", strconv.FormatInt(tenantID, 10))
}

func copyHeaders(src http.Header, dst http.Header) {
	for k, vs := range src {
		if skipHopHeader(k) || strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Host") {
			continue
		}
		if strings.EqualFold(k, "X-Internal-Key") || strings.EqualFold(k, "X-Parent-Request-Id") {
			continue
		}
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}

func skipHopHeader(k string) bool {
	switch http.CanonicalHeaderKey(k) {
	case "Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Te", "Trailer", "Transfer-Encoding", "Upgrade", "Accept-Encoding":
		return true
	default:
		return false
	}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}
