package media

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/httperr"
	"token_system/internal/objectstore"
	"token_system/internal/snapshot"
	"token_system/internal/store"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// TaskStore is the media_task access the image and video handlers need.
type TaskStore interface {
	InsertMediaTask(store.MediaTask) error
	GetMediaTask(id string) (store.MediaTask, error)
	UpdateMediaTask(store.MediaTask) error
}

type Handler struct {
	HTTP       *http.Client
	Tasks      TaskStore
	Objects    objectstore.Store
	OnComplete func(usage.CompleteInfo)
}

type imageBody struct {
	Prompt       string   `json:"prompt"`
	N            int      `json:"n"`
	Size         string   `json:"size"`
	ImageURLs    []string `json:"image_urls"`
	ReferenceIDs []string `json:"reference_ids"`
}

func (h *Handler) Images(c *gin.Context) {
	rid := gwctx.RequestID(c)
	target, ok := gwctx.Target(c)
	if !ok {
		httperr.ModelNotFound(c, rid)
		return
	}
	if target.Adapter == "litellm" {
		httperr.InvalidRequest(c, rid, "协议转换渠道只支持对话、补全和向量")
		return
	}
	var req imageBody
	if err := json.Unmarshal(gwctx.RawBody(c), &req); err != nil {
		httperr.InvalidRequest(c, rid, "invalid json")
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		httperr.InvalidRequest(c, rid, "prompt is required")
		return
	}
	if utf8.RuneCountInString(prompt) > 800 {
		httperr.InvalidRequest(c, rid, "prompt 不超过 800 个字符")
		return
	}
	if req.N < 0 || req.N > 15 {
		httperr.InvalidRequest(c, rid, "n must be between 1 and 15")
		return
	}
	urls, err := referenceURLs(req.ImageURLs)
	if err != nil {
		httperr.InvalidRequest(c, rid, err.Error())
		return
	}
	ids, err := referenceIDs(req.ReferenceIDs)
	if err != nil {
		httperr.InvalidRequest(c, rid, err.Error())
		return
	}
	width, height, sizeOK := RatioSize(req.Size)
	if !sizeOK {
		httperr.InvalidRequest(c, rid, "size 须是 1:1、3:2、4:3、16:9、9:16、3:4 或 21:9")
		return
	}
	n := req.N
	if n == 0 {
		n = 1
	}
	if len(urls)+len(ids) > maxReferenceImages {
		httperr.InvalidRequest(c, rid, "参考图最多 10 张")
		return
	}
	if n+len(urls)+len(ids) > maxReferencePlusN {
		httperr.InvalidRequest(c, rid, "参考图与生成张数合计不能超过 15 张")
		return
	}
	if target.Adapter != "volc_visual" && target.Modality != "image" {
		httperr.InvalidRequest(c, rid, "该模型不是图像生成")
		return
	}
	if len(ids) > 0 && target.Adapter != "volc_visual" {
		httperr.InvalidRequest(c, rid, "该模型不支持本地参考图")
		return
	}
	bins, refKeys, err := h.loadReferences(c.Request.Context(), gwctx.TenantID(c), ids)
	if err != nil {
		httperr.InvalidRequest(c, rid, err.Error())
		return
	}
	timeout := 300 * time.Second
	if target.TimeoutMs > 0 {
		timeout = time.Duration(target.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
	defer cancel()
	started := time.Now()
	var images []string
	if target.Adapter == "volc_visual" {
		images, err = GenerateImage(ctx, h.client(), target.BaseURL, target.Credential, ImageInput{
			ReqKey:    jimengReqKey(target.UpstreamModel),
			Prompt:    prompt,
			ImageURLs: urls,
			Binary:    bins,
			Width:     width,
			Height:    height,
			N:         n,
		})
	} else {
		images, err = h.openAIImages(ctx, target, prompt, req.Size, n)
	}
	if err != nil {
		status, code, msg := imageErr(err)
		httperr.Write(c, status, code, msg, rid)
		h.finish(c, target, status, nil, nil, started)
		return
	}
	h.consumeReferences(gwctx.TenantID(c), ids, refKeys)
	taskID := uuid.NewString()
	saved := h.archiveImages(gwctx.TenantID(c), taskID, images)
	if len(saved) > 0 {
		now := time.Now()
		rawResult, _ := json.Marshal(store.ImageResult{
			Size:           strings.TrimSpace(req.Size),
			N:              n,
			ReferenceCount: len(urls) + len(ids),
			Files:          saved,
		})
		insertErr := errNoTaskStore
		if h != nil && h.Tasks != nil {
			insertErr = h.Tasks.InsertMediaTask(store.MediaTask{
				ID:           taskID,
				RequestID:    rid,
				TenantID:     gwctx.TenantID(c),
				TokenID:      gwctx.TokenID(c),
				PublicModel:  gwctx.PublicModel(c),
				ChannelID:    target.ChannelID,
				Kind:         "image",
				Status:       "done",
				Prompt:       trimPrompt(prompt),
				ResultJSON:   string(rawResult),
				BillQuantity: strconv.Itoa(len(images)),
				BillUnit:     "image",
				FinishedAt:   &now,
			})
		}
		if insertErr != nil {
			h.deleteObjects(saved)
			saved = nil
		}
	}
	type item struct {
		URL string `json:"url"`
	}
	data := make([]item, 0, len(images))
	for _, u := range images {
		data = append(data, item{URL: u})
	}
	payload := map[string]any{
		"created":       time.Now().Unix(),
		"history_saved": len(images) > 0 && len(saved) == len(images),
		"data":          data,
	}
	if len(saved) > 0 {
		payload["task_id"] = taskID
	}
	raw, _ := json.Marshal(payload)
	c.Data(http.StatusOK, "application/json", raw)
	qty := float64(len(images))
	h.finish(c, target, http.StatusOK, raw, &usage.MediaUsage{Kind: "image", Unit: "image", Quantity: qty}, started)
}

func (h *Handler) Videos(c *gin.Context) {
	rid := gwctx.RequestID(c)
	target, ok := gwctx.Target(c)
	if !ok {
		httperr.ModelNotFound(c, rid)
		return
	}
	if target.Adapter == "litellm" {
		httperr.InvalidRequest(c, rid, "协议转换渠道只支持对话、补全和向量")
		return
	}
	if target.Modality != "video" {
		httperr.InvalidRequest(c, rid, "该模型不是视频生成")
		return
	}
	var req struct {
		Prompt  string `json:"prompt"`
		Seconds int    `json:"seconds"`
	}
	_ = json.Unmarshal(gwctx.RawBody(c), &req)
	id := uuid.NewString()
	if h != nil && h.Tasks != nil {
		now := time.Now()
		_ = h.Tasks.InsertMediaTask(store.MediaTask{
			ID:           id,
			RequestID:    rid,
			TenantID:     gwctx.TenantID(c),
			TokenID:      gwctx.TokenID(c),
			PublicModel:  gwctx.PublicModel(c),
			ChannelID:    target.ChannelID,
			Kind:         "video",
			Status:       "failed",
			Prompt:       trimPrompt(req.Prompt),
			ErrorCode:    "VIDEO_ADAPTER_UNAVAILABLE",
			ErrorMessage: "该渠道还没有视频生成适配器",
			BillQuantity: "0",
			BillUnit:     "video_second",
			FinishedAt:   &now,
		})
	}
	httperr.Write(c, http.StatusNotImplemented, "VIDEO_ADAPTER_UNAVAILABLE", "该渠道还没有视频生成适配器", rid)
}

func (h *Handler) GetVideo(c *gin.Context) {
	rid := gwctx.RequestID(c)
	if h == nil || h.Tasks == nil {
		httperr.Write(c, http.StatusNotImplemented, "VIDEO_ADAPTER_UNAVAILABLE", "视频任务存储不可用", rid)
		return
	}
	task, err := h.Tasks.GetMediaTask(c.Param("id"))
	if err != nil {
		httperr.ModelNotFound(c, rid)
		return
	}
	if task.TenantID != gwctx.TenantID(c) {
		httperr.ModelNotFound(c, rid)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":            task.ID,
		"status":        task.Status,
		"model":         task.PublicModel,
		"result":        json.RawMessage(emptyJSON(task.ResultJSON)),
		"error_code":    task.ErrorCode,
		"error_message": task.ErrorMessage,
	})
}

func (h *Handler) Speech(c *gin.Context) {
	if target, ok := gwctx.Target(c); ok && target.Adapter == "litellm" {
		httperr.InvalidRequest(c, gwctx.RequestID(c), "协议转换渠道只支持对话、补全和向量")
		return
	}
	httperr.Write(c, http.StatusNotImplemented, "SPEECH_ADAPTER_UNAVAILABLE", "语音合成还没有厂商适配，本次不会转发到对话接口。", gwctx.RequestID(c))
}

func (h *Handler) client() *http.Client {
	if h != nil && h.HTTP != nil {
		return h.HTTP
	}
	return http.DefaultClient
}

func (h *Handler) openAIImages(ctx context.Context, target snapshot.RouteTarget, prompt, size string, n int) ([]string, error) {
	body := map[string]any{"model": target.UpstreamModel, "prompt": prompt, "n": n}
	if strings.TrimSpace(size) != "" {
		body["size"] = size
	}
	raw, _ := json.Marshal(body)
	base := strings.TrimRight(target.BaseURL, "/")
	url := base + "/images/generations"
	if strings.HasSuffix(base, "/images/generations") {
		url = base
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if target.Credential != "" {
		req.Header.Set("Authorization", "Bearer "+target.Credential)
	}
	resp, err := h.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &VolcError{HTTP: resp.StatusCode, Message: "上游图像接口返回 " + http.StatusText(resp.StatusCode)}
	}
	var parsed struct {
		Data []struct {
			URL     string `json:"url"`
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, &VolcError{HTTP: http.StatusBadGateway, Message: "上游图像结果无法解析"}
	}
	out := make([]string, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		if item.URL != "" {
			out = append(out, item.URL)
		} else if item.B64JSON != "" {
			out = append(out, "data:image/png;base64,"+item.B64JSON)
		}
	}
	if len(out) == 0 {
		return nil, &VolcError{HTTP: http.StatusBadGateway, Message: "上游没有返回图片"}
	}
	return out, nil
}

func (h *Handler) finish(c *gin.Context, target snapshot.RouteTarget, status int, body []byte, media *usage.MediaUsage, started time.Time) {
	if h == nil || h.OnComplete == nil {
		return
	}
	h.OnComplete(usage.CompleteInfo{
		RequestID:   gwctx.RequestID(c),
		TenantID:    gwctx.TenantID(c),
		TokenID:     gwctx.TokenID(c),
		Model:       gwctx.PublicModel(c),
		ChannelID:   target.ChannelID,
		StatusCode:  status,
		LatencyMs:   time.Since(started).Milliseconds(),
		SourceIP:    c.ClientIP(),
		Body:        body,
		ContentType: "application/json",
		API:         c.Request.URL.Path,
		CreatedAt:   time.Now().UTC(),
		Media:       media,
	})
}

func imageErr(err error) (int, string, string) {
	if err == nil {
		return http.StatusOK, "", ""
	}
	if err == context.DeadlineExceeded || strings.Contains(err.Error(), "context deadline") {
		return http.StatusGatewayTimeout, httperr.CodeGatewayTimeout, "upstream timeout"
	}
	if ve, ok := err.(*VolcError); ok {
		code := httperr.CodeBadGateway
		switch ve.HTTP {
		case http.StatusForbidden:
			code = httperr.CodeContentBlocked
		case http.StatusTooManyRequests:
			code = httperr.CodeRateLimited
		case http.StatusBadRequest:
			code = httperr.CodeInvalidRequest
		}
		status := ve.HTTP
		if status == 0 {
			status = http.StatusBadGateway
		}
		return status, code, ve.Message
	}
	return http.StatusBadGateway, httperr.CodeBadGateway, "upstream unreachable"
}

func jimengReqKey(upstream string) string {
	key := strings.TrimSpace(upstream)
	if strings.Contains(strings.ToLower(key), "jimeng") {
		return key
	}
	return "jimeng_t2i_v40"
}

func referenceIDs(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if !objectstore.ValidStudioID(id) {
			return nil, errText("参考图不存在或无权使用")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func referenceURLs(in []string) ([]string, error) {
	if len(in) > 10 {
		return nil, errText("参考图最多 10 张")
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(u), "data:") {
			return nil, errText("参考图需要公网可访问的 URL")
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return nil, errText("参考图需要 http 或 https URL")
		}
		out = append(out, u)
	}
	return out, nil
}

type errText string

func (e errText) Error() string { return string(e) }

func trimPrompt(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= 1000 {
		return s
	}
	r := []rune(s)
	return string(r[:1000])
}

func emptyJSON(s string) string {
	if strings.TrimSpace(s) == "" {
		return "null"
	}
	return s
}
