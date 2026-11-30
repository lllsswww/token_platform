package controlplane

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

func validateLiteLLMChannel(adapter, configuredBase string, middlewareMs int, base string, timeout int) error {
	if strings.TrimSpace(adapter) != "litellm" {
		return nil
	}
	if middlewareMs < 0 || middlewareMs > 300000 {
		return errors.New("LITELLM_TIMEOUT_MS 必须在 0 到 300000 之间")
	}
	want := strings.TrimRight(strings.TrimSpace(configuredBase), "/")
	if want == "" {
		return errors.New("内部协议转换未配置，请先设置 LITELLM_BASE_URL")
	}
	if !strings.HasPrefix(want, "http://") && !strings.HasPrefix(want, "https://") {
		return errors.New("LITELLM_BASE_URL 须以 http:// 或 https:// 开头")
	}
	got := strings.TrimRight(strings.TrimSpace(base), "/")
	if got != want {
		return errors.New("协议转换渠道的 Base URL 必须是已配置的内部地址")
	}
	if timeout <= 0 {
		return errors.New("协议转换渠道必须填写转发超时")
	}
	if timeout > 300000 {
		return errors.New("timeout_ms must be between 0 and 300000")
	}
	if middlewareMs > 0 && timeout <= middlewareMs {
		return errors.New("转发超时必须大于内部协议转换访问厂商的超时")
	}
	if middlewareMs >= 300000 {
		return errors.New("LITELLM_TIMEOUT_MS 必须小于 300000")
	}
	return nil
}

// liteLLMChannelTimeout is the timeout stored on a provider card.
// It stays above the middleware timeout and within the channel limit.
func liteLLMChannelTimeout(middlewareMs int) (int, error) {
	if middlewareMs < 0 || middlewareMs >= 300000 {
		return 0, errors.New("LITELLM_TIMEOUT_MS 必须小于 300000")
	}
	timeout := middlewareMs + 5000
	if timeout < 180000 {
		timeout = 180000
	}
	if timeout > 300000 {
		timeout = 300000
	}
	if timeout <= middlewareMs {
		return 0, errors.New("无法安排大于内部协议转换超时的渠道超时")
	}
	return timeout, nil
}

func aliasVendor(upstream string) (string, bool) {
	upstream = strings.TrimSpace(upstream)
	i := strings.Index(upstream, "/")
	if i <= 0 || i >= len(upstream)-1 {
		return "", false
	}
	vendor := strings.TrimSpace(upstream[:i])
	if vendor == "" || strings.Contains(vendor, " ") {
		return "", false
	}
	return vendor, true
}

func litellmRouteError(adapter, upstream, modality string, enabledUpstreams []string) error {
	if strings.TrimSpace(adapter) != "litellm" {
		return nil
	}
	vendor, ok := aliasVendor(upstream)
	if !ok {
		return errors.New("协议转换的上游模型须是厂商前缀/模型名，例如 anthropic/claude-sonnet")
	}
	switch strings.ToLower(strings.TrimSpace(modality)) {
	case "", "chat", "completion", "embedding":
	default:
		return errors.New("协议转换渠道只支持对话、补全和向量")
	}
	for _, raw := range enabledUpstreams {
		other, ok := aliasVendor(raw)
		if ok && other != vendor {
			return errors.New("同一协议转换渠道只能绑定一家厂商")
		}
	}
	return nil
}

func (s *Server) rejectLiteLLMRoute(c *gin.Context, channelID, routeID int64, upstream, modality string) bool {
	if s == nil || s.Store == nil {
		fail(c, http.StatusInternalServerError, "store unavailable")
		return true
	}
	ch, err := s.Store.GetChannel(channelID)
	if err != nil {
		notFoundOr500(c, err)
		return true
	}
	if ch.Adapter != "litellm" {
		return false
	}
	routes, err := s.Store.ListChannelRoutes(channelID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return true
	}
	enabled := make([]string, 0, len(routes))
	for _, r := range routes {
		if routeID > 0 && r.ID == routeID {
			continue
		}
		if r.Status != "enabled" {
			continue
		}
		enabled = append(enabled, r.UpstreamModel)
	}
	if err := litellmRouteError(ch.Adapter, strings.TrimSpace(upstream), modality, enabled); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return true
	}
	return false
}

func (s *Server) litellmManifest(c *gin.Context) {
	if s == nil || s.Store == nil {
		fail(c, http.StatusInternalServerError, "store unavailable")
		return
	}
	channels, err := s.Store.ListChannels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	byID := map[int64]store.Channel{}
	for _, ch := range channels {
		byID[ch.ID] = ch
	}
	routes, err := s.Store.ListRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	models := make([]gin.H, 0)
	for _, r := range routes {
		if r.Status != "enabled" {
			continue
		}
		ch, ok := byID[r.ChannelID]
		if !ok || ch.Adapter != "litellm" || ch.Status != "enabled" {
			continue
		}
		vendor, _ := aliasVendor(r.UpstreamModel)
		models = append(models, gin.H{
			"public_model": r.PublicModel,
			"alias":        r.UpstreamModel,
			"vendor":       vendor,
			"channel_id":   ch.ID,
			"channel_name": ch.Name,
		})
	}
	base := strings.TrimRight(strings.TrimSpace(s.LiteLLMBaseURL), "/")
	c.JSON(http.StatusOK, gin.H{
		"configured": base != "",
		"base_url":   base,
		"models":     models,
	})
}

func (s *Server) resolveProvider(tpl Provider) (Provider, error) {
	if tpl.Protocol != "litellm" {
		return tpl, nil
	}
	base := ""
	timeoutMs := 0
	if s != nil {
		base = strings.TrimRight(strings.TrimSpace(s.LiteLLMBaseURL), "/")
		timeoutMs = s.LiteLLMTimeoutMs
	}
	if base == "" {
		return tpl, errors.New("内部协议转换未配置，请先设置 LITELLM_BASE_URL")
	}
	timeout, err := liteLLMChannelTimeout(timeoutMs)
	if err != nil {
		return tpl, err
	}
	tpl.BaseURL = base
	tpl.Adapter = "litellm"
	tpl.TimeoutMs = timeout
	return tpl, nil
}

func (s *Server) presentProvider(tpl Provider) (Provider, bool) {
	if tpl.Protocol != "litellm" {
		return tpl, true
	}
	base := ""
	timeoutMs := 0
	if s != nil {
		base = strings.TrimRight(strings.TrimSpace(s.LiteLLMBaseURL), "/")
		timeoutMs = s.LiteLLMTimeoutMs
	}
	tpl.Adapter = "litellm"
	tpl.BaseURL = base
	if timeout, err := liteLLMChannelTimeout(timeoutMs); err == nil {
		tpl.TimeoutMs = timeout
	}
	return tpl, base != ""
}

func litellmPublic(base string, timeoutMs int) gin.H {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	return gin.H{
		"base_url":   base,
		"configured": base != "",
		"timeout_ms": timeoutMs,
	}
}

func prefixError(prefix string) error {
	return fmt.Errorf("上游模型须以 %s/ 开头", strings.Trim(prefix, "/"))
}
