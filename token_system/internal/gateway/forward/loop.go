package forward

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/respcache"
	"token_system/internal/httperr"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

// Loop carries process-level failover, sticky routing, and key rotation.
// Zero attempts means one attempt. Sticky "" and rotation false leave those paths off.
type Loop struct {
	MaxAttempts  int
	Budget       time.Duration
	Sticky       string
	StickyTTL    time.Duration
	KeyRotation  bool
	KV           routing.StringKV
	Picker       *routing.Picker
	Snap         func() *snapshot.Snapshot
	ProcessCache string
}

type credSlot struct {
	slot int
	cred string
	err  string
}

type attemptResult struct {
	status      int
	header      http.Header
	body        []byte
	usageBody   []byte
	contentType string
	stream      bool
	wrote       bool
	local       bool
	code        string
	msg         string
	parsed      usage.ParsedUsage
	truncated   bool
	contacted   bool
	clientGone  bool
	latency     time.Duration
}

func (f *Forwarder) shouldRotate(c *gin.Context) bool {
	if f == nil || f.Loop == nil || !f.Loop.KeyRotation || c == nil {
		return false
	}
	if !routing.FailoverPath(c.Request.URL.Path) {
		return false
	}
	target, ok := gwctx.Target(c)
	if !ok {
		return false
	}
	return len(f.credentialSlots(target)) > 1
}

func (f *Forwarder) forwardSlots(c *gin.Context, opts forwardOpts) *sharedResponse {
	rid := gwctx.RequestID(c)
	target, ok := gwctx.Target(c)
	if !ok {
		httperr.ModelNotFound(c, rid)
		f.emitComplete(c, snapshot.RouteTarget{}, http.StatusNotFound, nil, "", false)
		f.storeLookup(c, opts, 0, http.StatusNotFound, "", nil, false, false, usage.ParsedUsage{})
		return localResult(0, http.StatusNotFound, httperr.CodeModelNotFound, "model not found or has no enabled mapping")
	}
	timeout := f.attemptTimeout(target, f.Timeout)
	res := f.tryChannel(c, target, timeout, false, opts, 1)
	return f.finishChannel(c, opts, target, res, 1, true)
}

func (f *Forwarder) forwardLoop(c *gin.Context, opts forwardOpts) *sharedResponse {
	rid := gwctx.RequestID(c)
	if opts.lookup {
		gwctx.SetResponseCacheRole(c, gwctx.RoleMiss)
		c.Header("X-Response-Cache", gwctx.RoleMiss)
	}
	snap := (*snapshot.Snapshot)(nil)
	if f != nil && f.Loop != nil && f.Loop.Snap != nil {
		snap = f.Loop.Snap()
	}
	model := gwctx.ExecModel(c)
	tenantID := gwctx.TenantID(c)
	maxAttempts := 1
	if f != nil && f.Loop != nil && f.Loop.MaxAttempts > 1 {
		maxAttempts = f.Loop.MaxAttempts
	}
	if maxAttempts > 3 {
		maxAttempts = 3
	}
	proc := routing.ProcessPolicy{Attempts: maxAttempts, Sticky: "off", Cache: "off"}
	if f != nil && f.Loop != nil {
		if f.Loop.Sticky != "" {
			proc.Sticky = f.Loop.Sticky
		}
		if f.Loop.ProcessCache != "" {
			proc.Cache = f.Loop.ProcessCache
		}
	}
	eff := routing.ResolvePolicy(nil, tenantID, model, proc)
	if snap != nil {
		eff = routing.ResolvePolicy(snap.RoutePolicies, tenantID, model, proc)
	}
	if eff.Attempts < 1 {
		eff.Attempts = 1
	}
	budget := f.Timeout
	if f != nil && f.Loop != nil && f.Loop.Budget > 0 {
		budget = f.Loop.Budget
	}
	if budget <= 0 {
		budget = 120 * time.Second
	}
	deadline := time.Now().Add(budget)

	pool := []snapshot.RouteTarget{}
	if snap != nil {
		for _, t := range snap.Visible(model, tenantID) {
			reason := ""
			if f.Loop != nil && f.Loop.Picker != nil {
				reason = f.Loop.Picker.Classify(c.Request.Context(), t)
			}
			if reason != "" {
				f.addSpan(c, 0, t, 0, reason, 0)
				continue
			}
			pool = append(pool, t)
		}
	}
	if len(pool) == 0 {
		httperr.ServiceUnavailable(c, rid)
		if f != nil && f.Metrics != nil {
			f.Metrics.ObserveRouteAttempts(0)
		}
		return localResult(0, http.StatusServiceUnavailable, httperr.CodeServiceUnavailable, "no healthy channel")
	}

	var sticky *snapshot.RouteTarget
	stickyUser, stickyOK := routing.StickyUser(c.GetHeader("Content-Type"), gwctx.RawBody(c))
	stickyKey := ""
	if eff.Sticky == "user" && stickyOK {
		stickyKey = routing.StickyKey(tenantID, gwctx.TokenID(c), model, stickyUser)
		sticky = f.takeSticky(c, stickyKey, pool)
	}

	upstreamN := 0
	var last attemptResult
	var lastTarget snapshot.RouteTarget
	var reserved int64
	release := func() {
		if reserved <= 0 || f == nil || f.Loop == nil || f.Loop.Picker == nil || f.Loop.Picker.Book == nil {
			reserved = 0
			return
		}
		f.Loop.Picker.Book.Leave(context.Background(), reserved, -1)
		reserved = 0
	}
	defer release()

	for attempt := 1; attempt <= eff.Attempts; attempt++ {
		remain := time.Until(deadline)
		if attempt > 1 && remain <= time.Millisecond {
			break
		}
		var target snapshot.RouteTarget
		var err error
		if attempt == 1 && sticky != nil {
			target = *sticky
			pool = routing.DropChannel(pool, target.ChannelID)
			reserved = f.enter(c.Request.Context(), target.ChannelID)
		} else {
			if len(pool) == 0 {
				break
			}
			group := routing.HighestPriority(pool)
			ctx, slot := routing.WithReserve(c.Request.Context())
			picker := (*routing.Picker)(nil)
			if f != nil && f.Loop != nil {
				picker = f.Loop.Picker
			}
			if picker == nil {
				target = group[0]
			} else {
				target, err = picker.SelectFrom(ctx, snap, model, group)
				if err != nil {
					break
				}
			}
			if slot.ChannelID() > 0 {
				reserved = slot.ChannelID()
			}
			pool = routing.DropChannel(pool, target.ChannelID)
		}
		limit := f.attemptTimeout(target, remain)
		if limit <= 0 {
			release()
			break
		}
		mayFailover := attempt < eff.Attempts && len(pool) > 0 && time.Until(deadline) > limit
		// The call itself consumes `limit`. Decide failover from what will remain after a full timeout
		// only when the result comes back. Pass mayFailover so a fast 502 can still move on.
		mayFailover = attempt < eff.Attempts && len(pool) > 0
		started := time.Now()
		res := f.tryChannel(c, target, limit, mayFailover, opts, attempt)
		if res.contacted {
			upstreamN++
		}
		release()
		last = res
		lastTarget = target
		if res.clientGone || res.wrote || !routing.Switchable(res.status) {
			break
		}
		if attempt >= eff.Attempts || len(pool) == 0 || time.Until(deadline) <= time.Millisecond {
			break
		}
		f.addSpan(c, attempt, target, res.status, "failed_over", time.Since(started))
		if f != nil && f.Metrics != nil {
			f.Metrics.AddFailover("failed_over")
		}
	}

	if lastTarget.ChannelID == 0 && last.status == 0 {
		httperr.ServiceUnavailable(c, rid)
		if f != nil && f.Metrics != nil {
			f.Metrics.ObserveRouteAttempts(upstreamN)
		}
		return localResult(0, http.StatusServiceUnavailable, httperr.CodeServiceUnavailable, "no healthy channel")
	}
	out := f.finishChannel(c, opts, lastTarget, last, upstreamN, true)
	if last.status >= 200 && last.status < 300 {
		f.rememberSticky(c, stickyKey, stickyOK && eff.Sticky == "user", lastTarget.ChannelID)
		if f != nil && f.Metrics != nil {
			f.Metrics.AddFailover("committed")
		}
	} else if f != nil && f.Metrics != nil {
		f.Metrics.AddFailover("exhausted")
	}
	f.addSpan(c, upstreamN, lastTarget, last.status, "committed", last.latency)
	return out
}

func (f *Forwarder) finishChannel(c *gin.Context, opts forwardOpts, target snapshot.RouteTarget, res attemptResult, attempts int, setHeader bool) *sharedResponse {
	if target.ChannelID > 0 {
		c.Set(gwctx.TargetKey, target)
	}
	if !res.wrote {
		f.writeAttempt(c, target, res, attempts, setHeader)
	}
	if f != nil && f.Metrics != nil && attempts >= 0 {
		f.Metrics.ObserveRouteAttempts(attempts)
	}
	body := res.usageBody
	if len(body) == 0 {
		body = res.body
	}
	f.emitComplete(c, target, res.status, body, res.contentType, res.stream)
	f.storeLookup(c, opts, target.ChannelID, res.status, res.contentType, res.body, res.stream, res.truncated, res.parsed)
	if res.local {
		return localResult(target.ChannelID, res.status, res.code, res.msg)
	}
	return &sharedResponse{
		status:      res.status,
		contentType: res.contentType,
		body:        append([]byte(nil), res.body...),
		usageBody:   append([]byte(nil), body...),
		stream:      res.stream,
		channelID:   target.ChannelID,
	}
}

func (f *Forwarder) writeAttempt(c *gin.Context, target snapshot.RouteTarget, res attemptResult, attempts int, setHeader bool) {
	rid := gwctx.RequestID(c)
	if setHeader && attempts > 0 {
		c.Header("X-Route-Attempts", strconv.Itoa(attempts))
	}
	c.Header("X-Request-Id", rid)
	if target.ChannelID > 0 {
		c.Header("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
	}
	if res.local || res.header == nil {
		status := res.status
		if status == 0 {
			status = http.StatusBadGateway
		}
		code := res.code
		msg := res.msg
		if code == "" {
			code = httperr.CodeBadGateway
			msg = "upstream unreachable"
			if status == http.StatusGatewayTimeout {
				code = httperr.CodeGatewayTimeout
				msg = "upstream timeout"
			}
		}
		httperr.Write(c, status, code, msg, rid)
		return
	}
	for k, vs := range res.header {
		if skipHopHeader(k) {
			continue
		}
		for _, v := range vs {
			c.Writer.Header().Add(k, v)
		}
	}
	c.Header("X-Request-Id", rid)
	if target.ChannelID > 0 {
		c.Header("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
	}
	if setHeader && attempts > 0 {
		c.Header("X-Route-Attempts", strconv.Itoa(attempts))
	}
	status := res.status
	if status == 0 {
		status = http.StatusBadGateway
	}
	c.Status(status)
	if len(res.body) > 0 {
		_, _ = c.Writer.Write(res.body)
	}
}

func (f *Forwarder) tryChannel(c *gin.Context, target snapshot.RouteTarget, timeout time.Duration, mayFailover bool, opts forwardOpts, attempt int) attemptResult {
	slots := f.credentialSlots(target)
	rotate := f != nil && f.Loop != nil && f.Loop.KeyRotation && routing.FailoverPath(c.Request.URL.Path) && len(slots) > 1
	if !rotate {
		cred := target.Credential
		if len(slots) > 0 {
			cred = slots[0].cred
		}
		res := f.exchange(c, target, cred, timeout, mayFailover, false, opts, attempt)
		f.observeStatus(c, target, res)
		return res
	}
	start := f.slotStart(c.Request.Context(), target.ChannelID, len(slots))
	ordered := rotateSlots(slots, start)
	var last attemptResult
	sent := false
	for i, slot := range ordered {
		if slot.err != "" {
			f.addSpan(c, attempt, target, 0, "skipped_credential", 0)
			continue
		}
		more := false
		for _, next := range ordered[i+1:] {
			if next.err == "" {
				more = true
				break
			}
		}
		res := f.exchange(c, target, slot.cred, timeout, mayFailover, more, opts, attempt)
		f.observeStatus(c, target, res)
		last = res
		if res.contacted {
			sent = true
		}
		if res.clientGone || res.wrote {
			return res
		}
		if more && (res.status == http.StatusUnauthorized || res.status == http.StatusTooManyRequests) {
			f.addSpan(c, attempt, target, res.status, "skipped_credential", res.latency)
			continue
		}
		return res
	}
	if !sent {
		return attemptResult{
			status: http.StatusBadGateway,
			local:  true,
			code:   httperr.CodeBadGateway,
			msg:    "upstream credential unavailable",
		}
	}
	return last
}

func (f *Forwarder) observeStatus(c *gin.Context, target snapshot.RouteTarget, res attemptResult) {
	if !res.contacted || f == nil || f.Loop == nil || f.Loop.Picker == nil {
		return
	}
	f.Loop.Picker.Observe(context.Background(), target, res.status)
	if f.Stats != nil && target.ChannelID > 0 {
		f.Stats.RecordLatency(context.Background(), target.ChannelID, res.latency.Milliseconds())
	}
}

func (f *Forwarder) exchange(c *gin.Context, target snapshot.RouteTarget, cred string, timeout time.Duration, mayFailover, moreSlots bool, opts forwardOpts, attempt int) attemptResult {
	started := time.Now()
	res := attemptResult{latency: 0}
	rid := gwctx.RequestID(c)
	if timeout <= 0 {
		timeout = time.Millisecond
	}
	body := gwctx.RawBody(c)
	upstreamModel := ""
	if target.UpstreamModel != "" && target.UpstreamModel != gwctx.PublicModel(c) {
		upstreamModel = target.UpstreamModel
	}
	body = prepareUpstreamBody(body, c.Request.URL.Path, upstreamModel)
	parent := c.Request.Context()
	if opts.lookup {
		parent = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	url := joinUpstream(target.BaseURL, c.Request.URL.Path)
	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		res.status = http.StatusBadGateway
		res.local = true
		res.code = httperr.CodeBadGateway
		res.msg = "failed to build upstream request"
		res.latency = time.Since(started)
		return res
	}
	copyHeaders(c.Request.Header, upReq.Header)
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("Content-Length", strconv.Itoa(len(body)))
	upReq.ContentLength = int64(len(body))
	if cred != "" {
		upReq.Header.Set("Authorization", "Bearer "+cred)
	} else {
		upReq.Header.Del("Authorization")
	}
	upReq.Header.Set("X-Request-Id", rid)
	upReq.Header.Set("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
	if target.Adapter == "litellm" {
		upReq.Header.Del("X-Tenant-Id")
	} else if tid := gwctx.TenantID(c); tid > 0 {
		upReq.Header.Set("X-Tenant-Id", strconv.FormatInt(tid, 10))
	}
	for k, v := range target.ExtraHeaders {
		if k == "" {
			continue
		}
		upReq.Header.Set(k, v)
	}
	resp, err := f.Client.Do(upReq)
	res.latency = time.Since(started)
	res.contacted = true
	if err != nil {
		res.local = true
		res.status = http.StatusBadGateway
		res.code = httperr.CodeBadGateway
		res.msg = "upstream unreachable"
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			res.status = http.StatusGatewayTimeout
			res.code = httperr.CodeGatewayTimeout
			res.msg = "upstream timeout"
		}
		if !opts.lookup && errors.Is(c.Request.Context().Err(), context.Canceled) {
			res.clientGone = true
			res.status = 499
			res.code = httperr.CodeBadGateway
			res.msg = "client closed request"
		}
		return res
	}
	defer resp.Body.Close()
	res.status = resp.StatusCode
	res.header = resp.Header.Clone()
	res.contentType = resp.Header.Get("Content-Type")
	res.stream = strings.Contains(strings.ToLower(res.contentType), "text/event-stream")
	if holdUpstream(res.status, mayFailover, moreSlots) {
		buf, _ := io.ReadAll(io.LimitReader(resp.Body, int64(captureLimit+1)))
		if len(buf) > captureLimit {
			res.truncated = true
			buf = buf[:captureLimit]
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		res.body = buf
		res.usageBody = append([]byte(nil), buf...)
		res.parsed = usage.Parse(res.usageBody, res.stream)
		res.latency = time.Since(started)
		return res
	}
	f.writeLive(c, target, resp, opts, attempt, &res)
	res.wrote = true
	res.latency = time.Since(started)
	return res
}

func holdUpstream(status int, mayFailover, moreSlots bool) bool {
	if moreSlots && (status == http.StatusUnauthorized || status == http.StatusTooManyRequests) {
		return true
	}
	return mayFailover && routing.Switchable(status)
}

func (f *Forwarder) writeLive(c *gin.Context, target snapshot.RouteTarget, resp *http.Response, opts forwardOpts, attempt int, res *attemptResult) {
	rid := gwctx.RequestID(c)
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
	if attempt > 0 {
		c.Header("X-Route-Attempts", strconv.Itoa(attempt))
	}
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
	if clientGone || errors.Is(c.Request.Context().Err(), context.Canceled) {
		res.clientGone = true
	}
	res.usageBody = capture.bytes()
	res.parsed = usage.Parse(res.usageBody, res.stream)
	if opts.lookup {
		res.body = append([]byte(nil), full.Bytes()...)
	} else {
		res.body = append([]byte(nil), res.usageBody...)
	}
	res.truncated = capture.truncated || len(res.body) > respcache.MaxBodyBytes
	res.contentType = resp.Header.Get("Content-Type")
	res.stream = strings.Contains(strings.ToLower(res.contentType), "text/event-stream")
	res.status = resp.StatusCode
}

func (f *Forwarder) credentialSlots(target snapshot.RouteTarget) []credSlot {
	out := []credSlot{{slot: 0, cred: target.Credential}}
	if f == nil || f.Loop == nil || !f.Loop.KeyRotation || f.Loop.Snap == nil {
		return out
	}
	snap := f.Loop.Snap()
	if snap == nil {
		return out
	}
	for _, ch := range snap.Channels {
		if ch.ID != target.ChannelID {
			continue
		}
		extra := append([]snapshot.CredentialSlot(nil), ch.Slots...)
		sort.SliceStable(extra, func(i, j int) bool { return extra[i].Slot < extra[j].Slot })
		for _, slot := range extra {
			if slot.Slot < 1 {
				continue
			}
			out = append(out, credSlot{slot: slot.Slot, cred: slot.Credential, err: slot.CredentialError})
		}
	}
	return out
}

func (f *Forwarder) slotStart(ctx context.Context, channelID int64, n int) int {
	if n <= 1 || f == nil || f.Loop == nil || f.Loop.KV == nil {
		return 0
	}
	v, err := f.Loop.KV.Incr(ctx, routing.KeySlotKey(channelID))
	if err != nil || v <= 0 {
		return 0
	}
	return int(v % int64(n))
}

func rotateSlots(slots []credSlot, start int) []credSlot {
	if len(slots) == 0 {
		return nil
	}
	start %= len(slots)
	if start < 0 {
		start = 0
	}
	out := make([]credSlot, 0, len(slots))
	out = append(out, slots[start:]...)
	out = append(out, slots[:start]...)
	return out
}

func (f *Forwarder) attemptTimeout(target snapshot.RouteTarget, remain time.Duration) time.Duration {
	limit := f.Timeout
	if limit <= 0 {
		limit = 120 * time.Second
	}
	if target.TimeoutMs > 0 {
		limit = time.Duration(target.TimeoutMs) * time.Millisecond
	}
	if remain > 0 && remain < limit {
		limit = remain
	}
	return limit
}

func (f *Forwarder) enter(ctx context.Context, channelID int64) int64 {
	if channelID <= 0 || f == nil || f.Loop == nil || f.Loop.Picker == nil || f.Loop.Picker.Book == nil {
		return 0
	}
	f.Loop.Picker.Book.Enter(ctx, channelID)
	return channelID
}

func (f *Forwarder) takeSticky(c *gin.Context, key string, pool []snapshot.RouteTarget) *snapshot.RouteTarget {
	if f == nil || f.Loop == nil || f.Loop.KV == nil || key == "" {
		return nil
	}
	val, err := f.Loop.KV.Get(c.Request.Context(), key)
	if err != nil {
		if errors.Is(err, routing.ErrNotFound) {
			f.addSpan(c, 0, snapshot.RouteTarget{}, 0, "sticky_miss", 0)
			if f.Metrics != nil {
				f.Metrics.AddSticky("miss")
			}
		}
		return nil
	}
	id, conv := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
	if conv != nil || id <= 0 {
		_ = f.Loop.KV.Del(c.Request.Context(), key)
		f.addSpan(c, 0, snapshot.RouteTarget{}, 0, "sticky_break", 0)
		if f.Metrics != nil {
			f.Metrics.AddSticky("break")
		}
		return nil
	}
	for _, t := range pool {
		if t.ChannelID == id {
			cp := t
			f.addSpan(c, 1, cp, 0, "sticky_hit", 0)
			if f.Metrics != nil {
				f.Metrics.AddSticky("hit")
			}
			return &cp
		}
	}
	_ = f.Loop.KV.Del(c.Request.Context(), key)
	f.addSpan(c, 0, snapshot.RouteTarget{ChannelID: id}, 0, "sticky_break", 0)
	if f.Metrics != nil {
		f.Metrics.AddSticky("break")
	}
	return nil
}

func (f *Forwarder) rememberSticky(c *gin.Context, key string, on bool, channelID int64) {
	if !on || key == "" || channelID <= 0 || f == nil || f.Loop == nil || f.Loop.KV == nil {
		return
	}
	ttl := f.Loop.StickyTTL
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	_ = f.Loop.KV.Set(context.Background(), key, strconv.FormatInt(channelID, 10), ttl)
}

func (f *Forwarder) addSpan(c *gin.Context, attempt int, target snapshot.RouteTarget, status int, result string, dur time.Duration) {
	if dur < 0 {
		dur = 0
	}
	at := time.Now().Add(-dur)
	gwctx.AddRouteSpan(c, gwctx.RouteSpan{
		Attempt:     attempt,
		ChannelID:   target.ChannelID,
		Priority:    target.Priority,
		Status:      status,
		Result:      result,
		CacheBypass: gwctx.CacheBypass(c),
		At:          at,
		Duration:    dur,
	})
}
