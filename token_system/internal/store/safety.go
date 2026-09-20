package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

type SafetyWordlist struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	WordCount int       `json:"word_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type SafetyWord struct {
	ID        int64     `json:"id"`
	ListID    int64     `json:"list_id"`
	Word      string    `json:"word"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type SafetyRule struct {
	ID          int64           `json:"id"`
	Scope       string          `json:"scope"`
	ScopeID     int64           `json:"scope_id"`
	ScopeName   string          `json:"scope_name,omitempty"`
	PublicModel string          `json:"public_model,omitempty"`
	Kind        string          `json:"kind"`
	Action      string          `json:"action"`
	CheckOutput bool            `json:"check_output"`
	Extra       json.RawMessage `json:"extra,omitempty"`
	Status      string          `json:"status"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

func (s *Store) ListSafetyWordlists() ([]SafetyWordlist, error) {
	rows, err := s.DB.Query(`
		SELECT l.id, l.name, l.status, l.created_at, l.updated_at,
		       (SELECT COUNT(*) FROM safety_word w WHERE w.list_id = l.id AND w.status = 'enabled')
		FROM safety_wordlist l
		ORDER BY l.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SafetyWordlist, 0)
	for rows.Next() {
		var item SafetyWordlist
		if err := rows.Scan(&item.ID, &item.Name, &item.Status, &item.CreatedAt, &item.UpdatedAt, &item.WordCount); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetSafetyWordlist(id int64) (SafetyWordlist, error) {
	var item SafetyWordlist
	err := s.DB.QueryRow(`
		SELECT l.id, l.name, l.status, l.created_at, l.updated_at,
		       (SELECT COUNT(*) FROM safety_word w WHERE w.list_id = l.id AND w.status = 'enabled')
		FROM safety_wordlist l WHERE l.id = ?`, id).
		Scan(&item.ID, &item.Name, &item.Status, &item.CreatedAt, &item.UpdatedAt, &item.WordCount)
	return item, err
}

func (s *Store) CreateSafetyWordlist(name, status string) (int64, error) {
	res, err := s.DB.Exec(`INSERT INTO safety_wordlist (name, status) VALUES (?, ?)`, name, status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateSafetyWordlist(id int64, name, status string) error {
	res, err := s.DB.Exec(`UPDATE safety_wordlist SET name = ?, status = ? WHERE id = ?`, name, status, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteSafetyWordlist(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM safety_wordlist WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListSafetyWords(listID int64) ([]SafetyWord, error) {
	rows, err := s.DB.Query(`
		SELECT id, list_id, word, status, created_at, updated_at
		FROM safety_word WHERE list_id = ? ORDER BY id ASC`, listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SafetyWord, 0)
	for rows.Next() {
		var w SafetyWord
		if err := rows.Scan(&w.ID, &w.ListID, &w.Word, &w.Status, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) GetSafetyWord(id int64) (SafetyWord, error) {
	var w SafetyWord
	err := s.DB.QueryRow(`
		SELECT id, list_id, word, status, created_at, updated_at
		FROM safety_word WHERE id = ?`, id).
		Scan(&w.ID, &w.ListID, &w.Word, &w.Status, &w.CreatedAt, &w.UpdatedAt)
	return w, err
}

func (s *Store) AddSafetyWords(listID int64, words []string) (int, error) {
	n := 0
	for _, raw := range words {
		word := strings.TrimSpace(raw)
		if word == "" {
			continue
		}
		if len(word) > 128 {
			word = word[:128]
		}
		res, err := s.DB.Exec(`
			INSERT INTO safety_word (list_id, word, status) VALUES (?, ?, 'enabled')
			ON DUPLICATE KEY UPDATE status = 'enabled', updated_at = CURRENT_TIMESTAMP(3)`, listID, word)
		if err != nil {
			return n, err
		}
		aff, _ := res.RowsAffected()
		if aff > 0 {
			n++
		}
	}
	_, _ = s.DB.Exec(`UPDATE safety_wordlist SET updated_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, listID)
	return n, nil
}

func (s *Store) UpdateSafetyWord(id int64, status string) error {
	res, err := s.DB.Exec(`UPDATE safety_word SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteSafetyWord(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM safety_word WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

const safetyRuleSelect = `
		SELECT r.id, r.scope, r.scope_id, IFNULL(r.public_model, ''), r.kind, r.action, r.check_output,
		       r.extra, r.status, r.created_at, r.updated_at,
		       CASE
		         WHEN r.scope = 'global' THEN '全平台'
		         WHEN r.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN r.scope = 'model' THEN IFNULL(NULLIF(r.public_model, ''), '全部模型')
		         ELSE ''
		       END AS scope_name
		FROM safety_rule r
		LEFT JOIN tenant t ON r.scope = 'tenant' AND t.id = r.scope_id`

func (s *Store) ListSafetyRules() ([]SafetyRule, error) {
	rows, err := s.DB.Query(safetyRuleSelect + ` ORDER BY FIELD(r.scope, 'global', 'tenant', 'model'), r.scope_id, r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SafetyRule, 0)
	for rows.Next() {
		r, err := scanSafetyRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetSafetyRule(id int64) (SafetyRule, error) {
	return scanSafetyRule(s.DB.QueryRow(safetyRuleSelect+` WHERE r.id = ?`, id))
}

func (s *Store) CreateSafetyRule(r SafetyRule) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO safety_rule (scope, scope_id, public_model, kind, action, check_output, extra, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Scope, r.ScopeID, nullString(r.PublicModel), r.Kind, r.Action, boolInt(r.CheckOutput), nullJSON(r.Extra), r.Status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateSafetyRule(r SafetyRule) error {
	res, err := s.DB.Exec(`
		UPDATE safety_rule
		SET scope = ?, scope_id = ?, public_model = ?, kind = ?, action = ?, check_output = ?, extra = ?, status = ?
		WHERE id = ?`,
		r.Scope, r.ScopeID, nullString(r.PublicModel), r.Kind, r.Action, boolInt(r.CheckOutput), nullJSON(r.Extra), r.Status, r.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var exists int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM safety_rule WHERE id = ?`, r.ID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
	}
	return nil
}

func (s *Store) DeleteSafetyRule(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM safety_rule WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListEnabledSafetyRules() ([]SafetyRule, error) {
	rows, err := s.DB.Query(`
		SELECT id, scope, scope_id, IFNULL(public_model, ''), kind, action, check_output,
		       extra, status, created_at, updated_at, ''
		FROM safety_rule WHERE status = 'enabled' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SafetyRule, 0)
	for rows.Next() {
		r, err := scanSafetyRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledSafetyWords() ([]SafetyWord, error) {
	rows, err := s.DB.Query(`
		SELECT w.id, w.list_id, w.word, w.status, w.created_at, w.updated_at
		FROM safety_word w
		JOIN safety_wordlist l ON l.id = w.list_id
		WHERE w.status = 'enabled' AND l.status = 'enabled'
		ORDER BY w.list_id, w.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SafetyWord, 0)
	for rows.Next() {
		var w SafetyWord
		if err := rows.Scan(&w.ID, &w.ListID, &w.Word, &w.Status, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func scanSafetyRule(sc scanner) (SafetyRule, error) {
	var r SafetyRule
	var extra sql.NullString
	var check int
	err := sc.Scan(
		&r.ID, &r.Scope, &r.ScopeID, &r.PublicModel, &r.Kind, &r.Action, &check,
		&extra, &r.Status, &r.CreatedAt, &r.UpdatedAt, &r.ScopeName,
	)
	if err != nil {
		return SafetyRule{}, err
	}
	r.CheckOutput = check != 0
	r.Extra = rawJSON(extra)
	return r, nil
}

func nullJSON(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if !json.Valid(raw) {
		return nil
	}
	return []byte(raw)
}
