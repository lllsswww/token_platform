package controlplane

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"token_system/internal/objectstore"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const maxStudioConversationTurnsBytes = 1 << 20 // 1 MiB

type studioConversationSettings struct {
	Model       string  `json:"model,omitempty"`
	Size        string  `json:"size,omitempty"`
	N           int     `json:"n,omitempty"`
	Studio      string  `json:"studio,omitempty"` // chat | image；缺省按 image（兼容旧数据）
	MaxTokens   int     `json:"maxTokens,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	TopP        float64 `json:"topP,omitempty"`
	TopK        int     `json:"topK,omitempty"`
	Frequency   float64 `json:"frequency,omitempty"`
	Thinking    string  `json:"thinking,omitempty"`
	Effort      string  `json:"effort,omitempty"`
}

func (s *Server) listStudioConversations(c *gin.Context) {
	tenantID, userID, ok := s.studioConversationActor(c)
	if !ok {
		return
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return
	}
	studio := strings.TrimSpace(c.Query("studio"))
	rows, err := s.Store.ListStudioConversations(tenantID, userID, 50, studio)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, gin.H{
			"id":         row.ID,
			"title":      row.Title,
			"created_at": row.CreatedAt.Format(time.RFC3339Nano),
			"updated_at": row.UpdatedAt.Format(time.RFC3339Nano),
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

func (s *Server) createStudioConversation(c *gin.Context) {
	tenantID, userID, ok := s.studioConversationActor(c)
	if !ok {
		return
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return
	}
	var body struct {
		Title    string          `json:"title"`
		Turns    json.RawMessage `json:"turns"`
		Settings json.RawMessage `json:"settings"`
	}
	_ = c.ShouldBindJSON(&body)
	turns, err := normalizeConversationTurns(body.Turns)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	settings, err := normalizeConversationSettings(body.Settings)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = "新对话"
	}
	title = clipConversationTitle(title)
	id := uuid.NewString()
	if err := s.Store.InsertStudioConversation(store.StudioConversation{
		ID:        id,
		TenantID:  tenantID,
		UserID:    userID,
		Title:     title,
		Status:    "active",
		TurnsJSON: string(turns),
		Settings:  string(settings),
	}); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	row, err := s.Store.GetStudioConversation(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, studioConversationJSON(row))
}

func (s *Server) getStudioConversation(c *gin.Context) {
	tenantID, userID, ok := s.studioConversationActor(c)
	if !ok {
		return
	}
	row, ok := s.loadOwnedStudioConversation(c, tenantID, userID, c.Param("id"))
	if !ok {
		return
	}
	want := strings.ToLower(strings.TrimSpace(c.Query("studio")))
	if want != "" {
		if effective := store.EffectiveStudio(row.Settings, row.TurnsJSON); effective != want {
			fail(c, http.StatusNotFound, "not found")
			return
		}
	}
	// 脏数据自愈：有图像回合却标成 chat 时，写回 studio=image
	if store.HasImageTurns(row.TurnsJSON) && studioFromSettingsJSON(row.Settings) == "chat" {
		fixed := forceStudioSetting(row.Settings, "image")
		_ = s.Store.UpdateStudioConversation(store.StudioConversation{
			ID:        row.ID,
			TenantID:  row.TenantID,
			UserID:    row.UserID,
			Title:     row.Title,
			TurnsJSON: row.TurnsJSON,
			Settings:  fixed,
		})
		row.Settings = fixed
	}
	c.JSON(http.StatusOK, studioConversationJSON(row))
}

func (s *Server) updateStudioConversation(c *gin.Context) {
	tenantID, userID, ok := s.studioConversationActor(c)
	if !ok {
		return
	}
	row, ok := s.loadOwnedStudioConversation(c, tenantID, userID, c.Param("id"))
	if !ok {
		return
	}
	var body struct {
		Title    *string         `json:"title"`
		Turns    json.RawMessage `json:"turns"`
		Settings json.RawMessage `json:"settings"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	title := row.Title
	if body.Title != nil {
		title = clipConversationTitle(strings.TrimSpace(*body.Title))
		if title == "" {
			title = "新对话"
		}
	}
	turnsJSON := row.TurnsJSON
	if body.Turns != nil {
		turns, err := normalizeConversationTurns(body.Turns)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		turnsJSON = string(turns)
	}
	settingsJSON := row.Settings
	if body.Settings != nil {
		settings, err := normalizeConversationSettings(body.Settings)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		settingsJSON = string(settings)
	}
	// 图像会话不可被文本页用 studio=chat 覆盖（否则会丢掉 images 回合并污染列表）。
	if store.EffectiveStudio(row.Settings, row.TurnsJSON) == "image" {
		if studioFromSettingsJSON(settingsJSON) == "chat" {
			fail(c, http.StatusConflict, "这是图像生成会话，不能在文本对话中覆盖")
			return
		}
		settingsJSON = forceStudioSetting(settingsJSON, "image")
	}
	if err := s.Store.UpdateStudioConversation(store.StudioConversation{
		ID:        row.ID,
		TenantID:  tenantID,
		UserID:    userID,
		Title:     title,
		TurnsJSON: turnsJSON,
		Settings:  settingsJSON,
	}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.Store.GetStudioConversation(row.ID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, studioConversationJSON(updated))
}

func (s *Server) deleteStudioConversation(c *gin.Context) {
	tenantID, userID, ok := s.studioConversationActor(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if !objectstore.ValidStudioID(id) {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return
	}
	if err := s.Store.SoftDeleteStudioConversation(id, tenantID, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) studioConversationActor(c *gin.Context) (tenantID, userID int64, ok bool) {
	tenantID, ok = s.studioTenant(c)
	if !ok {
		return 0, 0, false
	}
	ident, ok := identityFrom(c)
	if !ok || ident.User.ID <= 0 {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return 0, 0, false
	}
	return tenantID, ident.User.ID, true
}

func (s *Server) loadOwnedStudioConversation(c *gin.Context, tenantID, userID int64, rawID string) (store.StudioConversation, bool) {
	id := strings.TrimSpace(rawID)
	if !objectstore.ValidStudioID(id) {
		fail(c, http.StatusNotFound, "not found")
		return store.StudioConversation{}, false
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return store.StudioConversation{}, false
	}
	row, err := s.Store.GetStudioConversation(id)
	if err != nil || row.TenantID != tenantID || row.UserID != userID || row.Status != "active" {
		fail(c, http.StatusNotFound, "not found")
		return store.StudioConversation{}, false
	}
	return row, true
}

func studioConversationJSON(row store.StudioConversation) gin.H {
	var turns any = []any{}
	if strings.TrimSpace(row.TurnsJSON) != "" {
		_ = json.Unmarshal([]byte(row.TurnsJSON), &turns)
	}
	var settings any
	if strings.TrimSpace(row.Settings) != "" {
		_ = json.Unmarshal([]byte(row.Settings), &settings)
	}
	out := gin.H{
		"id":         row.ID,
		"title":      row.Title,
		"turns":      turns,
		"created_at": row.CreatedAt.Format(time.RFC3339Nano),
		"updated_at": row.UpdatedAt.Format(time.RFC3339Nano),
	}
	if settings != nil {
		out["settings"] = settings
	}
	return out
}

func normalizeConversationTurns(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 {
		return []byte("[]"), nil
	}
	if len(raw) > maxStudioConversationTurnsBytes {
		return nil, errors.New("对话内容过大")
	}
	var turns []any
	if err := json.Unmarshal(raw, &turns); err != nil {
		return nil, errors.New("turns must be an array")
	}
	out, err := json.Marshal(turns)
	if err != nil {
		return nil, errors.New("turns must be an array")
	}
	return out, nil
}

func normalizeConversationSettings(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var settings studioConversationSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, errors.New("settings must be an object")
	}
	if settings.N < 0 {
		settings.N = 0
	}
	if settings.N > 15 {
		settings.N = 15
	}
	settings.Studio = strings.ToLower(strings.TrimSpace(settings.Studio))
	switch settings.Studio {
	case "", "chat", "image":
	default:
		return nil, errors.New("settings.studio must be chat or image")
	}
	out, err := json.Marshal(settings)
	if err != nil {
		return nil, errors.New("settings must be an object")
	}
	return out, nil
}

func clipConversationTitle(title string) string {
	title = strings.TrimSpace(strings.ReplaceAll(title, "\n", " "))
	const max = 80
	if utf8.RuneCountInString(title) <= max {
		return title
	}
	runes := []rune(title)
	return string(runes[:max])
}

func studioFromSettingsJSON(raw string) string {
	var settings studioConversationSettings
	_ = json.Unmarshal([]byte(strings.TrimSpace(raw)), &settings)
	return strings.ToLower(strings.TrimSpace(settings.Studio))
}

func forceStudioSetting(raw, studio string) string {
	var settings studioConversationSettings
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &settings)
	}
	settings.Studio = studio
	out, err := json.Marshal(settings)
	if err != nil {
		return raw
	}
	return string(out)
}
