package forward

import (
	"context"
	"log"
	"net/http"
	"sync"
	"sync/atomic"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/respcache"
	"token_system/internal/httperr"
	"token_system/internal/snapshot"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

// forwardOpts selects the cache miss path. lookup is set only when this request may fill Redis.
type forwardOpts struct {
	lookup  bool
	fillKey string
}

// sharedResponse is the leader's upstream result, replayed to waiters in this process.
type sharedResponse struct {
	status      int
	contentType string
	body        []byte
	usageBody   []byte
	stream      bool
	channelID   int64
	local       bool
	code        string
	msg         string
}

func localResult(channelID int64, status int, code, msg string) *sharedResponse {
	return &sharedResponse{local: true, channelID: channelID, status: status, code: code, msg: msg}
}

type flightCall struct {
	wg  sync.WaitGroup
	val *sharedResponse
}

// flightGroup merges same-key upstream calls inside one process, after each request has frozen.
type flightGroup struct {
	mu      sync.Mutex
	calls   map[string]*flightCall
	waiters atomic.Int32
}

func (g *flightGroup) Do(key string, fn func() *sharedResponse) (*sharedResponse, bool) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = map[string]*flightCall{}
	}
	if existing, ok := g.calls[key]; ok {
		g.waiters.Add(1)
		g.mu.Unlock()
		existing.wg.Wait()
		g.waiters.Add(-1)
		if existing.val == nil {
			return localResult(0, http.StatusBadGateway, httperr.CodeBadGateway, "upstream failed"), true
		}
		return existing.val, true
	}
	call := &flightCall{}
	call.wg.Add(1)
	g.calls[key] = call
	g.mu.Unlock()
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("response cache coalesce: %v", rec)
			if call.val == nil {
				call.val = localResult(0, http.StatusBadGateway, httperr.CodeBadGateway, "upstream failed")
			}
		}
		call.wg.Done()
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
	}()
	call.val = fn()
	if call.val == nil {
		call.val = localResult(0, http.StatusBadGateway, httperr.CodeBadGateway, "upstream failed")
	}
	return call.val, false
}

func (f *Forwarder) ResponseCacheWaiters() int32 {
	if f == nil {
		return 0
	}
	return f.flights.waiters.Load()
}

func (f *Forwarder) forwardShared(c *gin.Context, key string) {
	out, shared := f.flights.Do(key, func() *sharedResponse {
		return f.forwardUpstream(c, forwardOpts{lookup: true, fillKey: key})
	})
	if !shared {
		return
	}
	if f != nil && f.Metrics != nil {
		f.Metrics.ResponseCacheCoalesce(respcache.MetricPath(c.Request.URL.Path))
	}
	f.writeCoalesced(c, out)
}

func (f *Forwarder) replayCached(c *gin.Context, hit gwctx.Replay) {
	gwctx.SetResponseCacheRole(c, gwctx.RoleHit)
	rid := gwctx.RequestID(c)
	if hit.ContentType != "" {
		c.Header("Content-Type", hit.ContentType)
	}
	c.Header("X-Request-Id", rid)
	c.Header("X-Response-Cache", gwctx.RoleHit)
	status := hit.Status
	if status == 0 {
		status = http.StatusOK
	}
	c.Status(status)
	if len(hit.Body) > 0 {
		_, _ = c.Writer.Write(hit.Body)
	}
	if hit.Stream {
		if fl, ok := c.Writer.(http.Flusher); ok {
			fl.Flush()
		}
	}
	f.emitComplete(c, snapshot.RouteTarget{ChannelID: hit.ChannelID}, status, hit.Body, hit.ContentType, hit.Stream)
}

func (f *Forwarder) writeCoalesced(c *gin.Context, out *sharedResponse) {
	if out == nil {
		out = localResult(0, http.StatusBadGateway, httperr.CodeBadGateway, "upstream failed")
	}
	gwctx.SetResponseCacheRole(c, gwctx.RoleCoalesce)
	rid := gwctx.RequestID(c)
	if out.local {
		c.Header("X-Response-Cache", gwctx.RoleCoalesce)
		httperr.Write(c, out.status, out.code, out.msg, rid)
		f.emitComplete(c, snapshot.RouteTarget{ChannelID: out.channelID}, out.status, nil, "", false)
		return
	}
	if out.contentType != "" {
		c.Header("Content-Type", out.contentType)
	}
	c.Header("X-Request-Id", rid)
	c.Header("X-Response-Cache", gwctx.RoleCoalesce)
	status := out.status
	if status == 0 {
		status = http.StatusOK
	}
	c.Status(status)
	if len(out.body) > 0 {
		_, _ = c.Writer.Write(out.body)
	}
	if out.stream {
		if fl, ok := c.Writer.(http.Flusher); ok {
			fl.Flush()
		}
	}
	usageBody := out.usageBody
	if len(usageBody) == 0 {
		usageBody = out.body
	}
	f.emitComplete(c, snapshot.RouteTarget{ChannelID: out.channelID}, status, usageBody, out.contentType, out.stream)
}

func (f *Forwarder) storeLookup(c *gin.Context, opts forwardOpts, channelID int64, status int, contentType string, body []byte, stream, truncated bool, parsed usage.ParsedUsage) {
	if f == nil || !opts.lookup || f.ResponseCache == nil || opts.fillKey == "" {
		return
	}
	f.ResponseCache.Store(context.Background(), opts.fillKey, respcache.StoreRequest{
		Path:        c.Request.URL.Path,
		Status:      status,
		ContentType: contentType,
		Stream:      stream,
		Body:        body,
		Truncated:   truncated,
		ChannelID:   channelID,
		Prompt:      parsed.PromptTokens,
		Completion:  parsed.CompletionTokens,
		Total:       parsed.TotalTokens,
		CacheRead:   parsed.CacheReadTokens,
		CacheWrite:  parsed.CacheWriteTokens,
		Reasoning:   parsed.ReasoningTokens,
		UsageFound:  parsed.Found,
	})
}
