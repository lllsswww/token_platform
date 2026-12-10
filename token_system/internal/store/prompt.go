package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	PromptObjectKB        = "knowledge_base"
	PromptObjectAgent     = "agent"
	PromptLabelProduction = "production"

	PromptKeep    = "keep"
	PromptPublish = "publish"
	PromptClear   = "clear"
)

var ErrEmptyPrompt = errors.New("prompt body is empty")

// PromptVersion is one immutable system-prompt body. Production is true when
// this row currently holds the production label.
type PromptVersion struct {
	ID         int64     `json:"id"`
	ObjectType string    `json:"object_type"`
	ObjectID   int64     `json:"object_id"`
	TenantID   int64     `json:"tenant_id"`
	Body       string    `json:"body"`
	CreatedBy  int64     `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	Production bool      `json:"production"`
}

// DecidePromptSave chooses what to do with a submitted system prompt.
// The legacy column (or workflow JSON field) stays as the fallback and is
// only cleared when the caller asks to return to the default prompt.
// effective is the text a call would use now: the production body, or the
// stored text when no version is published.
func DecidePromptSave(stored, effective, submitted string) (column, action string) {
	stored = strings.TrimSpace(stored)
	effective = strings.TrimSpace(effective)
	submitted = strings.TrimSpace(submitted)
	if effective == "" {
		effective = stored
	}
	if submitted == "" {
		return "", PromptClear
	}
	if submitted == effective {
		return stored, PromptKeep
	}
	return stored, PromptPublish
}

// WorkflowWithStoredPrompt keeps every workflow field except system_prompt,
// which is set back to the legacy stored text. An empty stored text removes
// the key so a later read still falls through to the default prompt.
func WorkflowWithStoredPrompt(raw json.RawMessage, stored string) json.RawMessage {
	obj := map[string]any{}
	if len(bytesTrim(raw)) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &obj) != nil {
			return raw
		}
	}
	stored = strings.TrimSpace(stored)
	if stored == "" {
		delete(obj, "system_prompt")
	} else {
		obj["system_prompt"] = stored
	}
	if len(obj) == 0 {
		return nil
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return b
}

func bytesTrim(raw json.RawMessage) []byte {
	return []byte(strings.TrimSpace(string(raw)))
}

func (s *Store) ListPromptVersions(objectType string, objectID int64) ([]PromptVersion, error) {
	rows, err := s.DB.Query(`
		SELECT v.id, v.object_type, v.object_id, v.tenant_id, v.body, v.created_by, v.created_at,
		       CASE WHEN l.version_id IS NULL THEN 0 ELSE 1 END
		FROM prompt_version v
		LEFT JOIN prompt_label l
		  ON l.object_type = v.object_type AND l.object_id = v.object_id
		 AND l.label = ? AND l.version_id = v.id
		WHERE v.object_type = ? AND v.object_id = ?
		ORDER BY v.id DESC`, PromptLabelProduction, objectType, objectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PromptVersion, 0)
	for rows.Next() {
		var v PromptVersion
		var prod int
		if err := rows.Scan(&v.ID, &v.ObjectType, &v.ObjectID, &v.TenantID, &v.Body, &v.CreatedBy, &v.CreatedAt, &prod); err != nil {
			return nil, err
		}
		v.Body = strings.TrimSpace(v.Body)
		v.Production = prod == 1
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) GetPromptVersion(id int64) (PromptVersion, error) {
	var v PromptVersion
	var prod int
	err := s.DB.QueryRow(`
		SELECT v.id, v.object_type, v.object_id, v.tenant_id, v.body, v.created_by, v.created_at,
		       CASE WHEN l.version_id IS NULL THEN 0 ELSE 1 END
		FROM prompt_version v
		LEFT JOIN prompt_label l
		  ON l.object_type = v.object_type AND l.object_id = v.object_id
		 AND l.label = ? AND l.version_id = v.id
		WHERE v.id = ?`, PromptLabelProduction, id).Scan(
		&v.ID, &v.ObjectType, &v.ObjectID, &v.TenantID, &v.Body, &v.CreatedBy, &v.CreatedAt, &prod)
	if err != nil {
		return PromptVersion{}, err
	}
	v.Body = strings.TrimSpace(v.Body)
	v.Production = prod == 1
	return v, nil
}

// PublishPromptVersion appends a non-empty body and moves production onto it
// in the same transaction. Publishing the current production text again
// returns that row and does not insert another one.
func (s *Store) PublishPromptVersion(objectType string, objectID, tenantID, createdBy int64, body string) (PromptVersion, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return PromptVersion{}, ErrEmptyPrompt
	}
	cur, err := s.productionPrompt(objectType, objectID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PromptVersion{}, err
	}
	if err == nil && cur.Body == body {
		return cur, nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return PromptVersion{}, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`
		INSERT INTO prompt_version (object_type, object_id, tenant_id, body, created_by)
		VALUES (?, ?, ?, ?, ?)`, objectType, objectID, tenantID, body, createdBy)
	if err != nil {
		return PromptVersion{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return PromptVersion{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO prompt_label (object_type, object_id, label, version_id)
		VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE version_id = VALUES(version_id)`,
		objectType, objectID, PromptLabelProduction, id); err != nil {
		return PromptVersion{}, err
	}
	if err := tx.Commit(); err != nil {
		return PromptVersion{}, err
	}
	return s.GetPromptVersion(id)
}

// MovePromptProduction points production at an existing non-empty version of
// the same object. Tool configuration is not stored on the version and is
// left untouched.
func (s *Store) MovePromptProduction(objectType string, objectID, versionID int64) (PromptVersion, error) {
	v, err := s.GetPromptVersion(versionID)
	if err != nil {
		return PromptVersion{}, err
	}
	if v.ObjectType != objectType || v.ObjectID != objectID {
		return PromptVersion{}, sql.ErrNoRows
	}
	if strings.TrimSpace(v.Body) == "" {
		return PromptVersion{}, ErrEmptyPrompt
	}
	if _, err := s.DB.Exec(`
		INSERT INTO prompt_label (object_type, object_id, label, version_id)
		VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE version_id = VALUES(version_id)`,
		objectType, objectID, PromptLabelProduction, versionID); err != nil {
		return PromptVersion{}, err
	}
	return s.GetPromptVersion(versionID)
}

// DeletePromptVersions removes every version and label for one object.
// The next read uses the legacy column or workflow JSON, the same path as
// when the version table has no rows.
func (s *Store) DeletePromptVersions(objectType string, objectID int64) error {
	if _, err := s.DB.Exec(`DELETE FROM prompt_label WHERE object_type = ? AND object_id = ?`, objectType, objectID); err != nil {
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM prompt_version WHERE object_type = ? AND object_id = ?`, objectType, objectID)
	return err
}

func (s *Store) productionPrompt(objectType string, objectID int64) (PromptVersion, error) {
	var v PromptVersion
	err := s.DB.QueryRow(`
		SELECT v.id, v.object_type, v.object_id, v.tenant_id, v.body, v.created_by, v.created_at
		FROM prompt_label l
		JOIN prompt_version v ON v.id = l.version_id
		WHERE l.object_type = ? AND l.object_id = ? AND l.label = ?`,
		objectType, objectID, PromptLabelProduction).Scan(
		&v.ID, &v.ObjectType, &v.ObjectID, &v.TenantID, &v.Body, &v.CreatedBy, &v.CreatedAt)
	if err != nil {
		return PromptVersion{}, err
	}
	v.Body = strings.TrimSpace(v.Body)
	v.Production = true
	return v, nil
}
