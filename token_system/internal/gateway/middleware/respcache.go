package middleware

import (
	"context"
	"errors"
	"log"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/respcache"

	"github.com/gin-gonic/gin"
)

// ResponseCache looks up an exact response after input safety and before routing.
// A nil cache or a switch other than exact does not read Redis and does not set a response header.
func ResponseCache(h *holder.Holder, cache *respcache.Cache) gin.HandlerFunc {
	if cache == nil || !cache.Exact() {
		return func(c *gin.Context) {
			if cache != nil {
				cache.Bypass(c.Request.URL.Path, "disabled")
			}
			c.Next()
		}
	}
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		body := peekBody(c)
		visible := 0
		upstreams := 0
		fingerprint := ""
		if h != nil {
			routes := h.Get().Visible(gwctx.PublicModel(c), gwctx.TenantID(c))
			visible = len(routes)
			fingerprint, upstreams = respcache.Fingerprint(routes)
		}
		reason := respcache.BypassReason(path, body, gwctx.InternalStep(c), gwctx.IsRetry(c), gwctx.DegradedTo(c), visible, upstreams)
		if reason != "" {
			label := path
			if reason == "path" {
				label = "-"
			}
			cache.Bypass(label, reason)
			c.Next()
			return
		}
		canon, err := respcache.Canonical(body)
		if err != nil {
			cache.Bypass(path, "ineligible")
			c.Next()
			return
		}
		key := respcache.Key(gwctx.TenantID(c), cache.Epoch, path, gwctx.PublicModel(c), fingerprint, canon)
		gwctx.SetResponseCacheDeleter(c, cache)
		cache.Lookup(path)
		ent, err := cache.Get(c.Request.Context(), key)
		switch {
		case err == nil:
			cache.Hit(path)
			gwctx.SetReplay(c, gwctx.Replay{
				Key:              ent.Key,
				Status:           ent.Status,
				ContentType:      ent.ContentType,
				Stream:           ent.Stream,
				Body:             ent.Body,
				PromptTokens:     ent.PromptTokens,
				CompletionTokens: ent.CompletionTokens,
				TotalTokens:      ent.TotalTokens,
				CacheReadTokens:  ent.CacheReadTokens,
				CacheWriteTokens: ent.CacheWriteTokens,
				ReasoningTokens:  ent.ReasoningTokens,
				ChannelID:        ent.ChannelID,
			})
		case errors.Is(err, respcache.ErrMiss), errors.Is(err, respcache.ErrDirty):
			cache.Miss(path)
			gwctx.SetFillKey(c, key)
		default:
			cache.NoteError()
			log.Printf("response cache get: %v", err)
			gwctx.SetFillKey(c, key)
		}
		c.Next()
	}
}

func discardCachedAfterBlock(c *gin.Context) {
	d := gwctx.ResponseCacheDeleterOf(c)
	if d == nil {
		return
	}
	key := ""
	if hit, ok := gwctx.ReplayOf(c); ok && hit.Key != "" {
		key = hit.Key
		d.NoteBlocked()
	} else {
		key = gwctx.FillKey(c)
	}
	if key == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := d.Delete(ctx, key); err != nil {
		d.NoteDeleteError()
		log.Printf("response cache delete: %v", err)
	}
}
