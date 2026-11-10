package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// StudioConversation is one image-studio chat session for a tenant user.
type StudioConversation struct {
	ID        string
	TenantID  int64
	UserID    int64
	Title     string
	Status    string
	TurnsJSON string
	Settings  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// StudioConversationListItem is a list row without turns payload.
type StudioConversationListItem struct {
	ID        string
	TenantID  int64
	UserID    int64
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (s *Store) InsertStudioConversation(row StudioConversation) error {
	if row.Status == "" {
		row.Status = "active"
	}
	if strings.TrimSpace(row.TurnsJSON) == "" {
		row.TurnsJSON = "[]"
	}
	_, err := s.DB.Exec(`
		INSERT INTO studio_conversation (
			id, tenant_id, user_id, title, status, turns_json, settings_json
		) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		row.ID, row.TenantID, row.UserID, row.Title, row.Status,
		nullJSONString(row.TurnsJSON), nullJSONString(row.Settings))
	return err
}

func (s *Store) GetStudioConversation(id string) (StudioConversation, error) {
	row := s.DB.QueryRow(`
		SELECT id, tenant_id, user_id, title, status, IFNULL(turns_json, '[]'), IFNULL(settings_json, ''),
		       created_at, updated_at
		FROM studio_conversation WHERE id = ?`, id)
	return scanStudioConversation(row)
}

func (s *Store) ListStudioConversations(tenantID, userID int64, limit int, studio string) ([]StudioConversationListItem, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	studio = strings.ToLower(strings.TrimSpace(studio))
	// 多取一些再按「有效 studio」过滤：避免 settings.studio 被误标为 chat、但 turns 仍是图像内容的脏数据漏进文本对话列表。
	fetch := limit * 3
	if fetch < 50 {
		fetch = 50
	}
	if fetch > 200 {
		fetch = 200
	}
	rows, err := s.DB.Query(`
		SELECT id, tenant_id, user_id, title, created_at, updated_at,
		       IFNULL(settings_json, ''), IFNULL(turns_json, '[]')
		FROM studio_conversation
		WHERE tenant_id = ? AND user_id = ? AND status = 'active'
		ORDER BY updated_at DESC, id DESC
		LIMIT ?`, tenantID, userID, fetch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]StudioConversationListItem, 0, limit)
	for rows.Next() {
		var item StudioConversationListItem
		var settingsJSON, turnsJSON string
		if err := rows.Scan(&item.ID, &item.TenantID, &item.UserID, &item.Title, &item.CreatedAt, &item.UpdatedAt, &settingsJSON, &turnsJSON); err != nil {
			return nil, err
		}
		effective := EffectiveStudio(settingsJSON, turnsJSON)
		if studio != "" && effective != studio {
			continue
		}
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// EffectiveStudio 判定会话归属：只要 turns 含图像回合，一律视为 image（防止误标 studio=chat 污染文本页）。
// 否则看 settings.studio；缺省按 image（兼容图像页上线初期的旧数据）。
func EffectiveStudio(settingsJSON, turnsJSON string) string {
	if HasImageTurns(turnsJSON) {
		return "image"
	}
	var settings struct {
		Studio string `json:"studio"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(settingsJSON)), &settings)
	switch strings.ToLower(strings.TrimSpace(settings.Studio)) {
	case "chat":
		return "chat"
	case "image":
		return "image"
	default:
		return "image"
	}
}

// HasImageTurns reports whether turns_json contains an image-studio assistant turn.
func HasImageTurns(turnsJSON string) bool {
	raw := strings.TrimSpace(turnsJSON)
	if raw == "" || raw == "[]" || raw == "null" {
		return false
	}
	var turns []struct {
		Kind   string          `json:"kind"`
		Images json.RawMessage `json:"images"`
	}
	if err := json.Unmarshal([]byte(raw), &turns); err != nil {
		return false
	}
	for _, turn := range turns {
		if strings.EqualFold(strings.TrimSpace(turn.Kind), "images") {
			return true
		}
		if len(turn.Images) > 0 && string(turn.Images) != "null" && string(turn.Images) != "[]" {
			return true
		}
	}
	return false
}

func (s *Store) UpdateStudioConversation(row StudioConversation) error {
	res, err := s.DB.Exec(`
		UPDATE studio_conversation
		SET title = ?, turns_json = ?, settings_json = ?, updated_at = CURRENT_TIMESTAMP(3)
		WHERE id = ? AND tenant_id = ? AND user_id = ? AND status = 'active'`,
		row.Title, nullJSONString(row.TurnsJSON), nullJSONString(row.Settings),
		row.ID, row.TenantID, row.UserID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) SoftDeleteStudioConversation(id string, tenantID, userID int64) error {
	res, err := s.DB.Exec(`
		UPDATE studio_conversation
		SET status = 'deleted', updated_at = CURRENT_TIMESTAMP(3)
		WHERE id = ? AND tenant_id = ? AND user_id = ? AND status = 'active'`,
		id, tenantID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func scanStudioConversation(sc scanner) (StudioConversation, error) {
	var row StudioConversation
	err := sc.Scan(
		&row.ID, &row.TenantID, &row.UserID, &row.Title, &row.Status,
		&row.TurnsJSON, &row.Settings, &row.CreatedAt, &row.UpdatedAt,
	)
	if err != nil {
		return StudioConversation{}, err
	}
	return row, nil
}

func nullJSONString(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if !json.Valid([]byte(raw)) {
		return nil
	}
	return raw
}

// AutoStudioConversationTitle builds a short title from the first user prompt.
func AutoStudioConversationTitle(prompt string) string {
	prompt = strings.TrimSpace(strings.ReplaceAll(prompt, "\n", " "))
	if prompt == "" {
		return "新对话"
	}
	const max = 20
	if utf8.RuneCountInString(prompt) <= max {
		return prompt
	}
	runes := []rune(prompt)
	return string(runes[:max]) + "…"
}

// ErrStudioConversationNotFound is returned when a conversation is missing or not owned.
var ErrStudioConversationNotFound = errors.New("studio conversation not found")
