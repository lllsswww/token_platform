package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/go-sql-driver/mysql"
)

type Store struct {
	DB *sql.DB
}

type Channel struct {
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	BaseURL       string            `json:"base_url"`
	CredentialRef string            `json:"-"`
	Status        string            `json:"status"`
	ExtraHeaders  map[string]string `json:"extra_headers,omitempty"`
	ChannelType   string            `json:"channel_type"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

type ModelRoute struct {
	ID            int64     `json:"id"`
	PublicModel   string    `json:"public_model"`
	ChannelID     int64     `json:"channel_id"`
	ChannelName   string    `json:"channel_name,omitempty"`
	ChannelStatus string    `json:"channel_status,omitempty"`
	UpstreamModel string    `json:"upstream_model"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SnapshotRow struct {
	PublicModel   string
	ChannelID     int64
	UpstreamModel string
	BaseURL       string
	CredentialRef string
	ExtraHeaders  map[string]string
	ChannelType   string
}

func Open(dsn string) (*Store, error) {
	if err := ensureDatabase(dsn); err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{DB: db}, nil
}

func ensureDatabase(dsn string) error {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("parse MYSQL_DSN: %w", err)
	}
	if err := validDBName(cfg.DBName); err != nil {
		return err
	}
	adminCfg := *cfg
	adminCfg.DBName = ""
	admin, err := sql.Open("mysql", adminCfg.FormatDSN())
	if err != nil {
		return err
	}
	defer admin.Close()
	if err := admin.Ping(); err != nil {
		return fmt.Errorf("mysql: %w", err)
	}
	q := fmt.Sprintf(
		"CREATE DATABASE IF NOT EXISTS `%s` DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		cfg.DBName,
	)
	if _, err := admin.Exec(q); err != nil {
		return fmt.Errorf("create database %s: %w", cfg.DBName, err)
	}
	log.Printf("mysql database ready: %s", cfg.DBName)
	return nil
}

func validDBName(name string) error {
	if name == "" {
		return fmt.Errorf("MYSQL_DSN missing database name")
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			continue
		}
		return fmt.Errorf("invalid database name %q", name)
	}
	return nil
}

func (s *Store) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	return s.DB.Close()
}

func (s *Store) Migrate() error {
	_, err := s.DB.Exec(schemaSQL)
	return err
}

func (s *Store) ListChannels() ([]Channel, error) {
	rows, err := s.DB.Query(`
		SELECT id, name, base_url, credential_ref, status, extra_headers, channel_type, created_at, updated_at
		FROM channel ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Channel, 0)
	for rows.Next() {
		ch, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(id int64) (Channel, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, base_url, credential_ref, status, extra_headers, channel_type, created_at, updated_at
		FROM channel WHERE id = ?`, id)
	return scanChannel(row)
}

func (s *Store) CreateChannel(ch Channel) (int64, error) {
	headers, err := marshalHeaders(ch.ExtraHeaders)
	if err != nil {
		return 0, err
	}
	res, err := s.DB.Exec(`
		INSERT INTO channel (name, base_url, credential_ref, status, extra_headers, channel_type)
		VALUES (?, ?, ?, ?, ?, ?)`,
		ch.Name, ch.BaseURL, ch.CredentialRef, ch.Status, headers, ch.ChannelType)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateChannel(ch Channel, updateCredential bool) error {
	headers, err := marshalHeaders(ch.ExtraHeaders)
	if err != nil {
		return err
	}
	if updateCredential {
		_, err = s.DB.Exec(`
			UPDATE channel
			SET name = ?, base_url = ?, credential_ref = ?, status = ?, extra_headers = ?, channel_type = ?
			WHERE id = ?`,
			ch.Name, ch.BaseURL, ch.CredentialRef, ch.Status, headers, ch.ChannelType, ch.ID)
	} else {
		_, err = s.DB.Exec(`
			UPDATE channel
			SET name = ?, base_url = ?, status = ?, extra_headers = ?, channel_type = ?
			WHERE id = ?`,
			ch.Name, ch.BaseURL, ch.Status, headers, ch.ChannelType, ch.ID)
	}
	return err
}

func (s *Store) DeleteChannel(id int64) error {
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM model_route WHERE channel_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("channel has %d route(s); delete mappings first", n)
	}
	res, err := s.DB.Exec(`DELETE FROM channel WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListRoutes() ([]ModelRoute, error) {
	rows, err := s.DB.Query(`
		SELECT r.id, r.public_model, r.channel_id, c.name, c.status, r.upstream_model, r.status, r.created_at, r.updated_at
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		ORDER BY r.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ModelRoute, 0)
	for rows.Next() {
		var m ModelRoute
		if err := rows.Scan(&m.ID, &m.PublicModel, &m.ChannelID, &m.ChannelName, &m.ChannelStatus, &m.UpstreamModel, &m.Status, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetRoute(id int64) (ModelRoute, error) {
	var m ModelRoute
	err := s.DB.QueryRow(`
		SELECT r.id, r.public_model, r.channel_id, c.name, c.status, r.upstream_model, r.status, r.created_at, r.updated_at
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.id = ?`, id).Scan(
		&m.ID, &m.PublicModel, &m.ChannelID, &m.ChannelName, &m.ChannelStatus, &m.UpstreamModel, &m.Status, &m.CreatedAt, &m.UpdatedAt)
	return m, err
}

func (s *Store) CreateRoute(m ModelRoute) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO model_route (public_model, channel_id, upstream_model, status)
		VALUES (?, ?, ?, ?)`, m.PublicModel, m.ChannelID, m.UpstreamModel, m.Status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateRoute(m ModelRoute) error {
	res, err := s.DB.Exec(`
		UPDATE model_route
		SET public_model = ?, channel_id = ?, upstream_model = ?, status = ?
		WHERE id = ?`, m.PublicModel, m.ChannelID, m.UpstreamModel, m.Status, m.ID)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteRoute(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM model_route WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) LoadEnabledRoutes() ([]SnapshotRow, string, error) {
	rows, err := s.DB.Query(`
		SELECT r.public_model, r.channel_id, r.upstream_model, c.base_url, c.credential_ref, c.extra_headers, c.channel_type
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.status = 'enabled' AND c.status = 'enabled'
		ORDER BY r.id ASC`)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := make([]SnapshotRow, 0)
	for rows.Next() {
		var row SnapshotRow
		var headers sql.NullString
		if err := rows.Scan(&row.PublicModel, &row.ChannelID, &row.UpstreamModel, &row.BaseURL, &row.CredentialRef, &headers, &row.ChannelType); err != nil {
			return nil, "", err
		}
		row.ExtraHeaders = unmarshalHeaders(headers)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var ver sql.NullString
	err = s.DB.QueryRow(`
		SELECT CONCAT(
			CAST(GREATEST(
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM channel), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM model_route), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM rate_limit_policy), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM quota_policy), 0)
			) AS CHAR),
			':',
			(SELECT COUNT(*) FROM channel),
			':',
			(SELECT COUNT(*) FROM model_route),
			':',
			(SELECT COUNT(*) FROM rate_limit_policy),
			':',
			(SELECT COUNT(*) FROM quota_policy)
		)`).Scan(&ver)
	if err != nil {
		return nil, "", err
	}
	version := "0"
	if ver.Valid && ver.String != "" {
		version = ver.String
	}
	return out, version, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanChannel(sc scanner) (Channel, error) {
	var ch Channel
	var headers sql.NullString
	err := sc.Scan(&ch.ID, &ch.Name, &ch.BaseURL, &ch.CredentialRef, &ch.Status, &headers, &ch.ChannelType, &ch.CreatedAt, &ch.UpdatedAt)
	if err != nil {
		return Channel{}, err
	}
	ch.ExtraHeaders = unmarshalHeaders(headers)
	return ch, nil
}

func marshalHeaders(h map[string]string) ([]byte, error) {
	if h == nil {
		h = map[string]string{}
	}
	return json.Marshal(h)
}

func unmarshalHeaders(ns sql.NullString) map[string]string {
	out := map[string]string{}
	if !ns.Valid || strings.TrimSpace(ns.String) == "" || ns.String == "null" {
		return out
	}
	_ = json.Unmarshal([]byte(ns.String), &out)
	if out == nil {
		return map[string]string{}
	}
	return out
}
