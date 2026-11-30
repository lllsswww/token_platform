package controlplane

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"token_system/internal/routing"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

// providerCheckedOn is the date these templates were checked against vendor docs.
const providerCheckedOn = "2026-10-30"

// 本期未纳入的厂商（核对日 2026-10-30）：
//
// spark 讯飞星火。文档 https://www.xfyun.cn/doc/spark/HTTP%E8%B0%83%E7%94%A8%E6%96%87%E6%A1%A3.html
// 确认 POST https://spark-api-open.xf-yun.com/v1/chat/completions 接受
// Authorization: Bearer <APIPassword>。模型参数现为 lite、generalv3（Pro）、4.0Ultra
// （Max 套餐已于 2026-03-10 并入 Ultra）。同一篇文档没有带该密钥的轻量 GET，
// 批处理只有 POST /v1/files。不另写签名，不进卡片。

// Provider is an in-memory vendor template. It is not seeded into channel.
type Provider struct {
	Code            string
	Name            string
	Site            string
	DocURL          string
	CheckedOn       string
	BaseURL         string
	Models          []string
	ManualUpstream  bool
	AddressEditable bool
	// ProbeURL is an absolute lightweight GET when it is not {BaseURL}/models.
	ProbeURL string
	// Protocol is "litellm" for internal protocol conversion. Empty means a direct OpenAI-compatible vendor.
	Protocol string
	// AliasPrefix is the required upstream alias prefix, such as "anthropic".
	AliasPrefix string
	// Adapter and TimeoutMs are copied onto the channel. Direct vendors leave both empty.
	Adapter   string
	TimeoutMs int
}

func (p Provider) healthPath(base string) string {
	if strings.TrimSpace(p.ProbeURL) != "" {
		return strings.TrimSpace(p.ProbeURL)
	}
	return routing.ProviderProbeURL(base, "")
}

// providerCatalog order is the card order. Spark is omitted; see the comment above.
var providerCatalog = []Provider{
	{
		Code: "bailian", Name: "阿里云百炼", Site: "bailian.aliyun.com", CheckedOn: providerCheckedOn,
		// 对话与 Bearer：https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope
		// Base URL 仍可用：https://www.alibabacloud.com/help/en/model-studio/base-url （2026-10-11）
		// 官方模型列表 GET /api/v1/models 在北京地域要业务空间域名，不能写成固定探活。
		// 探活用同一兼容前缀上的 GET /models，仍带 Bearer，不退回主机根路径。
		DocURL:  "https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope",
		BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		Models:  []string{"qwen-turbo", "qwen-plus", "qwen-max", "qwen-flash", "qwen-long"},
	},
	{
		Code: "qianfan", Name: "百度千帆", Site: "cloud.baidu.com", CheckedOn: providerCheckedOn,
		// 对话 Bearer：https://cloud.baidu.com/doc/qianfan/s/Hmh4suq26
		// 探活 GET /v2/models：https://cloud.baidu.com/doc/qianfan-api/s/Dmba8k71y （2026-10-09）
		// 旧 IAM 签名已由 v2 的 API Key Bearer 取代，本期保留。
		DocURL:  "https://cloud.baidu.com/doc/qianfan-api/s/Dmba8k71y",
		BaseURL: "https://qianfan.baidubce.com/v2",
		Models:  []string{"ernie-4.0-turbo-8k", "ernie-3.5-8k"},
	},
	{
		Code: "ark", Name: "火山方舟", Site: "volcengine.com", CheckedOn: providerCheckedOn,
		// 对话与 Bearer：https://ark.volcengine.com/region:cn-beijing/docs/base-url-and-authentication
		// 没有可预选的模型 ID。探活 GET {base}/models，与同一 Bearer。
		DocURL:         "https://ark.volcengine.com/region:cn-beijing/docs/base-url-and-authentication",
		BaseURL:        "https://ark.cn-beijing.volces.com/api/v3",
		ManualUpstream: true,
	},
	{
		Code: "hunyuan", Name: "腾讯云混元", Site: "cloud.tencent.com", CheckedOn: providerCheckedOn,
		// 原 https://api.hunyuan.cloud.tencent.com/v1 已于 2026-09-30 停服。
		// 现入口 TokenHub：Bearer 对话与 GET /v1/models 见
		// https://cloud.tencent.com/document/product/1823/130078
		// 混元模型 ID：https://cloud.tencent.com/document/product/1823/132252
		// hunyuan-turbos-latest、hunyuan-standard、hunyuan-lite 已不在该前缀上。
		DocURL:  "https://cloud.tencent.com/document/product/1823/130078",
		BaseURL: "https://tokenhub.tencentmaas.com/v1",
		Models:  []string{"hy4-preview", "hy3", "hunyuan-role-latest"},
	},
	{
		Code: "pangu", Name: "华为云盘古", Site: "modelarts.huaweicloud.com", CheckedOn: providerCheckedOn,
		// 对话 Bearer 与统一前缀 /openai/v1：https://support.huaweicloud.com/model-call-maas/model-call-021.html
		// 因此地址不可编辑。探活不是该前缀下的 /models，文档中的轻量 GET 是
		// https://api.modelarts-maas.com/v2/models （https://support.huaweicloud.com/model-call-maas/model-call-029.html ，2026-10-15）。
		DocURL:   "https://support.huaweicloud.com/model-call-maas/model-call-021.html",
		BaseURL:  "https://api.modelarts-maas.com/openai/v1",
		ProbeURL: "https://api.modelarts-maas.com/v2/models",
		Models:   []string{"openpangu-2.0-pro", "openpangu-2.0-flash", "glm-5.3", "glm-5.2", "deepseek-v4-flash"},
	},
	{
		Code: "zhipu", Name: "智谱 AI", Site: "bigmodel.cn", CheckedOn: providerCheckedOn,
		// 对话 Bearer：https://docs.bigmodel.cn/cn/api/introduction
		// 探活 GET {base}/models，同一密钥。
		// 2026-10-30 对话补全枚举已不含 glm-4-plus 与不带后缀的 glm-4.5。
		DocURL:  "https://docs.bigmodel.cn/cn/api/introduction",
		BaseURL: "https://open.bigmodel.cn/api/paas/v4",
		Models:  []string{"glm-4-flash-250414", "glm-4.5-flash", "glm-4.7"},
	},
	{
		Code: "deepseek", Name: "DeepSeek", Site: "platform.deepseek.com", CheckedOn: providerCheckedOn,
		// 对话：https://api-docs.deepseek.com/api/create-chat-completion ，Base URL 用 /v1 以便 joinUpstream 拼出 /v1/chat/completions。
		// 文档中的模型列表是 GET https://api.deepseek.com/models ，不是 {base}/models。
		DocURL:   "https://api-docs.deepseek.com/api/list-models",
		BaseURL:  "https://api.deepseek.com/v1",
		ProbeURL: "https://api.deepseek.com/models",
		Models:   []string{"deepseek-chat", "deepseek-reasoner"},
	},
	{
		Code: "kimi", Name: "Kimi", Site: "platform.moonshot.cn", CheckedOn: providerCheckedOn,
		// 对话与 GET /v1/models 均带 Bearer：https://platform.moonshot.cn/docs/api/chat
		DocURL:  "https://platform.moonshot.cn/docs/api/chat",
		BaseURL: "https://api.moonshot.cn/v1",
		Models:  []string{"moonshot-v1-8k", "moonshot-v1-32k", "moonshot-v1-128k"},
	},
	{
		Code: "siliconflow", Name: "硅基流动", Site: "siliconflow.cn", CheckedOn: providerCheckedOn,
		// GET /v1/models：https://docs.siliconflow.cn/cn/api-reference/models/get-model-list
		// 对话：https://docs.siliconflow.cn/cn/api-reference/chat-completions/chat-completions
		// 带 / 的 ID 原样作为 public_model 与 upstream_model。
		DocURL:  "https://docs.siliconflow.cn/cn/api-reference/models/get-model-list",
		BaseURL: "https://api.siliconflow.cn/v1",
		Models:  []string{"deepseek-ai/DeepSeek-V3", "Qwen/Qwen2.5-72B-Instruct", "THUDM/glm-4-9b-chat"},
	},
}

// protocolProviders are internal protocol-conversion cards. They stay out of
// providerCatalog so an unconfigured deployment does not change the direct-vendor checks.
var protocolProviders = []Provider{
	{
		Code: "anthropic", Name: "Claude", Site: "内部协议转换", CheckedOn: providerCheckedOn,
		DocURL:   "https://docs.anthropic.com/en/api/messages",
		Protocol: "litellm", AliasPrefix: "anthropic", ManualUpstream: true,
	},
	{
		Code: "gemini", Name: "Gemini", Site: "内部协议转换", CheckedOn: providerCheckedOn,
		DocURL:   "https://ai.google.dev/gemini-api/docs",
		Protocol: "litellm", AliasPrefix: "gemini", ManualUpstream: true,
	},
	{
		Code: "dashscope_native", Name: "通义原生", Site: "内部协议转换", CheckedOn: providerCheckedOn,
		DocURL:   "https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope",
		Protocol: "litellm", AliasPrefix: "dashscope", ManualUpstream: true,
	},
}

func allProviders() []Provider {
	out := make([]Provider, 0, len(providerCatalog)+len(protocolProviders))
	out = append(out, providerCatalog...)
	out = append(out, protocolProviders...)
	return out
}

func providerByCode(code string) (Provider, bool) {
	code = strings.TrimSpace(code)
	for _, p := range allProviders() {
		if p.Code == code {
			return p, true
		}
	}
	return Provider{}, false
}

type providerModelIn struct {
	ID       string `json:"id"`
	Upstream string `json:"upstream"`
}

type routeChange struct {
	Op          string
	ID          int64
	PublicModel string
	Upstream    string
}

type sharedHit struct {
	PublicModel string   `json:"public_model"`
	Channels    []string `json:"channels"`
}

type linkedChannel struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status,omitempty"`
}

func providerChannelFields(tpl Provider, name, status, baseOverride string) (store.Channel, error) {
	base := strings.TrimRight(strings.TrimSpace(tpl.BaseURL), "/")
	if tpl.AddressEditable {
		custom := strings.TrimSpace(baseOverride)
		if custom != "" {
			base = strings.TrimRight(custom, "/")
		}
		if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
			return store.Channel{}, errors.New("base_url must start with http:// or https://")
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = tpl.Name
	}
	if len(name) > 128 {
		return store.Channel{}, errors.New("名称过长")
	}
	switch status {
	case "disabled", "offline":
	default:
		status = "enabled"
	}
	health := ""
	if tpl.Protocol != "litellm" {
		health = tpl.healthPath(base)
	}
	return store.Channel{
		Name:         name,
		BaseURL:      base,
		Status:       status,
		ExtraHeaders: map[string]string{},
		HealthPath:   health,
		TimeoutMs:    tpl.TimeoutMs,
		ProviderCode: tpl.Code,
		Adapter:      tpl.Adapter,
	}, nil
}

func normalizeProviderModels(tpl Provider, in []providerModelIn) ([]providerModelIn, error) {
	_ = tpl
	out := make([]providerModelIn, 0, len(in))
	seen := map[string]struct{}{}
	for _, m := range in {
		id := strings.TrimSpace(m.ID)
		up := strings.TrimSpace(m.Upstream)
		if id == "" && up == "" {
			continue
		}
		if id == "" {
			return nil, errors.New("对外模型名不能为空")
		}
		if _, ok := seen[id]; ok {
			return nil, errors.New("对外模型名重复")
		}
		seen[id] = struct{}{}
		if up == "" {
			up = id
		}
		if prefix := strings.Trim(strings.TrimSpace(tpl.AliasPrefix), "/"); prefix != "" && !strings.HasPrefix(up, prefix+"/") {
			return nil, prefixError(prefix)
		}
		out = append(out, providerModelIn{ID: id, Upstream: up})
	}
	return out, nil
}

func planRouteSync(existing []store.ModelRoute, desired []providerModelIn, tpl Provider) ([]routeChange, []string) {
	pool := map[string]store.ModelRoute{}
	for _, r := range existing {
		if r.TenantID > 0 {
			continue
		}
		pool[r.PublicModel] = r
	}
	wanted := map[string]providerModelIn{}
	for _, m := range desired {
		wanted[m.ID] = m
	}
	_ = tpl
	var changes []routeChange
	var notices []string
	for _, m := range desired {
		cur, ok := pool[m.ID]
		if !ok {
			changes = append(changes, routeChange{Op: "create", PublicModel: m.ID, Upstream: m.Upstream})
			continue
		}
		if cur.UpstreamModel != m.Upstream {
			notices = append(notices, m.ID+" 的上游模型已在映射页改过，请到映射页处理")
			continue
		}
		if cur.Status != "enabled" {
			changes = append(changes, routeChange{Op: "enable", ID: cur.ID})
		}
	}
	for _, cur := range existing {
		if cur.TenantID > 0 {
			continue
		}
		if _, ok := wanted[cur.PublicModel]; ok {
			continue
		}
		if cur.Status == "enabled" {
			changes = append(changes, routeChange{Op: "disable", ID: cur.ID})
		}
	}
	return changes, notices
}

func sharedPublic(routes []store.ModelRoute, selfID int64, publics []string) []sharedHit {
	out := make([]sharedHit, 0)
	for _, id := range publics {
		names := make([]string, 0)
		seen := map[string]struct{}{}
		for _, r := range routes {
			if r.PublicModel != id || r.ChannelID == selfID || r.TenantID > 0 || r.Status != "enabled" {
				continue
			}
			name := r.ChannelName
			if name == "" {
				name = fmt.Sprintf("渠道%d", r.ChannelID)
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			names = append(names, name)
		}
		if len(names) > 0 {
			out = append(out, sharedHit{PublicModel: id, Channels: names})
		}
	}
	return out
}

func providerWriteStatus(err error) (int, bool) {
	if errors.Is(err, store.ErrProviderExists) {
		return http.StatusBadRequest, true
	}
	return 0, false
}

func channelHost(base string) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func (s *Server) listChannelProviders(c *gin.Context) {
	channels, err := s.Store.ListChannels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	byCode := map[string]store.Channel{}
	for _, ch := range channels {
		if ch.ProviderCode != "" {
			byCode[ch.ProviderCode] = ch
		}
	}
	items := make([]gin.H, 0, len(providerCatalog)+len(protocolProviders))
	for _, raw := range allProviders() {
		tpl, configured := s.presentProvider(raw)
		row := gin.H{
			"code":             tpl.Code,
			"name":             tpl.Name,
			"site":             tpl.Site,
			"base_url":         tpl.BaseURL,
			"models":           tpl.Models,
			"manual_upstream":  tpl.ManualUpstream,
			"address_editable": tpl.AddressEditable,
			"configured":       configured,
		}
		if tpl.Protocol != "" {
			row["protocol"] = tpl.Protocol
			row["alias_prefix"] = tpl.AliasPrefix
		}
		if tpl.Models == nil {
			row["models"] = []string{}
		}
		if ch, ok := byCode[tpl.Code]; ok {
			row["channel"] = linkedChannel{ID: ch.ID, Name: ch.Name, Status: ch.Status}
		}
		host := channelHost(tpl.BaseURL)
		same := make([]linkedChannel, 0)
		for _, ch := range channels {
			if ch.ProviderCode != "" || channelHost(ch.BaseURL) == "" || channelHost(ch.BaseURL) != host {
				continue
			}
			same = append(same, linkedChannel{ID: ch.ID, Name: ch.Name, Status: ch.Status})
		}
		if len(same) > 0 {
			row["same_host_channels"] = same
		}
		items = append(items, row)
	}
	base := ""
	timeoutMs := 0
	if s != nil {
		base = s.LiteLLMBaseURL
		timeoutMs = s.LiteLLMTimeoutMs
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "litellm": litellmPublic(base, timeoutMs)})
}

type connectBody struct {
	ProviderCode string            `json:"provider_code"`
	Credential   string            `json:"credential"`
	Name         string            `json:"name"`
	BaseURL      string            `json:"base_url"`
	Models       []providerModelIn `json:"models"`
}

func (s *Server) connectChannel(c *gin.Context) {
	var in connectBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	tpl, ok := providerByCode(in.ProviderCode)
	if !ok {
		fail(c, http.StatusBadRequest, "未知厂商")
		return
	}
	tpl, err := s.resolveProvider(tpl)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(in.Credential) == "" {
		fail(c, http.StatusBadRequest, "请填写密钥")
		return
	}
	models, err := normalizeProviderModels(tpl, in.Models)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Store.GetChannelByProvider(tpl.Code); err == nil {
		fail(c, http.StatusBadRequest, store.ErrProviderExists.Error())
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ch, err := providerChannelFields(tpl, in.Name, "enabled", in.BaseURL)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ref, err := s.Sealer.Seal(strings.TrimSpace(in.Credential))
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ch.CredentialRef = ref
	id, err := s.Store.CreateChannel(ch)
	if err != nil {
		if status, ok := providerWriteStatus(err); ok {
			fail(c, status, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	changes, _ := planRouteSync(nil, models, tpl)
	if err := s.applyRouteSync(id, changes); err != nil {
		s.rollbackChannel(id)
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetChannel(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	routes, err := s.Store.ListRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	publics := make([]string, 0, len(models))
	for _, m := range models {
		publics = append(publics, m.ID)
	}
	s.writeChannelResult(c, http.StatusCreated, out, nil, sharedPublic(routes, id, publics))
}

func (s *Server) rollbackChannel(id int64) {
	routes, err := s.Store.ListChannelRoutes(id)
	if err == nil {
		for _, r := range routes {
			_ = s.Store.DeleteRoute(r.ID)
		}
	}
	_ = s.Store.DeleteChannel(id)
}

func (s *Server) applyRouteSync(channelID int64, changes []routeChange) error {
	for _, change := range changes {
		switch change.Op {
		case "create":
			_, err := s.Store.CreateRoute(store.ModelRoute{
				PublicModel:   change.PublicModel,
				ChannelID:     channelID,
				UpstreamModel: change.Upstream,
				Status:        "enabled",
				Weight:        1,
			})
			if err != nil {
				return err
			}
		case "enable":
			if err := s.Store.SetRouteStatus(change.ID, "enabled"); err != nil {
				return err
			}
		case "disable":
			if err := s.Store.SetRouteStatus(change.ID, "disabled"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) syncProviderRoutes(channelID int64, tpl Provider, models []providerModelIn) ([]string, []sharedHit, error) {
	existing, err := s.Store.ListChannelRoutes(channelID)
	if err != nil {
		return nil, nil, err
	}
	changes, notices := planRouteSync(existing, models, tpl)
	if err := s.applyRouteSync(channelID, changes); err != nil {
		return nil, nil, err
	}
	all, err := s.Store.ListRoutes()
	if err != nil {
		return notices, nil, err
	}
	publics := make([]string, 0, len(models))
	for _, m := range models {
		publics = append(publics, m.ID)
	}
	return notices, sharedPublic(all, channelID, publics), nil
}

func (s *Server) testChannelProvider(c *gin.Context) {
	var in connectBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	tpl, ok := providerByCode(in.ProviderCode)
	if !ok {
		fail(c, http.StatusBadRequest, "未知厂商")
		return
	}
	tpl, err := s.resolveProvider(tpl)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(in.Credential) == "" {
		fail(c, http.StatusBadRequest, "请填写密钥")
		return
	}
	ch, err := providerChannelFields(tpl, tpl.Name, "enabled", in.BaseURL)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	target := routing.ProviderProbeURL(ch.BaseURL, ch.HealthPath)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error()})
		return
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(in.Credential))
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error()})
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": false, "error": routing.ProbeStatusError(resp.StatusCode)})
}

type channelResult struct {
	channelDTO
	RouteNotices []string    `json:"route_notices,omitempty"`
	SharedModels []sharedHit `json:"shared_models,omitempty"`
}

func (s *Server) writeChannelResult(c *gin.Context, status int, ch store.Channel, notices []string, shared []sharedHit) {
	c.JSON(status, channelResult{
		channelDTO:   s.toChannelDTO(ch),
		RouteNotices: notices,
		SharedModels: shared,
	})
}
