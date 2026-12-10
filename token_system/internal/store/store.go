package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-sql-driver/mysql"
)

type Store struct {
	DB *sql.DB
	// Loc is the time zone of the clock values the MySQL driver writes and reads
	// (the loc= parameter of MYSQL_DSN, UTC when absent). A nil Loc means UTC.
	// Code that groups by calendar in SQL needs it, because MySQL itself does
	// not know which zone the stored DATETIME values are in.
	Loc       *time.Location
	ipBLOnce  sync.Once
	ipBLCache *ipBlacklistCache
}

// ErrProviderExists is returned when a second channel tries to use the same provider_code.
var ErrProviderExists = errors.New("该厂商已接入，请编辑已有渠道")

type Channel struct {
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	BaseURL       string            `json:"base_url"`
	CredentialRef string            `json:"-"`
	Status        string            `json:"status"`
	ExtraHeaders  map[string]string `json:"extra_headers,omitempty"`
	HealthPath    string            `json:"health_path,omitempty"`
	TimeoutMs     int               `json:"timeout_ms,omitempty"`
	BreakerPolicy json.RawMessage   `json:"breaker_policy,omitempty"`
	ProviderCode  string            `json:"provider_code,omitempty"`
	Adapter       string            `json:"adapter,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

type ModelRoute struct {
	ID              int64     `json:"id"`
	PublicModel     string    `json:"public_model"`
	ChannelID       int64     `json:"channel_id"`
	ChannelName     string    `json:"channel_name,omitempty"`
	ChannelStatus   string    `json:"channel_status,omitempty"`
	UpstreamModel   string    `json:"upstream_model"`
	Status          string    `json:"status"`
	Weight          int       `json:"weight"`
	Priority        int       `json:"priority,omitempty"`
	TenantID        int64     `json:"tenant_id,omitempty"`
	CostCoef        *float64  `json:"cost_coef,omitempty"`
	CostInputPrice  *string   `json:"cost_input_price,omitempty"`
	CostOutputPrice *string   `json:"cost_output_price,omitempty"`
	CostUnitPrice   *string   `json:"cost_unit_price,omitempty"`
	Modality        string    `json:"modality,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type SnapshotRow struct {
	PublicModel   string
	ChannelID     int64
	ChannelName   string
	UpstreamModel string
	BaseURL       string
	CredentialRef string
	ExtraHeaders  map[string]string
	Weight        int
	TimeoutMs     int
	HealthPath    string
	BreakerPolicy json.RawMessage
	TenantID      int64
	CostCoef      *float64
	Adapter       string
	Modality      string
	Priority      int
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
	st := &Store{DB: db}
	if cfg, err := mysql.ParseDSN(dsn); err == nil {
		st.Loc = cfg.Loc
	}
	return st, nil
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
	if _, err := s.DB.Exec(schemaSQL); err != nil {
		return err
	}
	return s.migrateColumns()
}

const channelColumns = `id, name, base_url, credential_ref, status, extra_headers,
		       health_path, timeout_ms, breaker_policy, provider_code, IFNULL(adapter, ''), created_at, updated_at`

const routeJoinCols = `r.id, r.public_model, r.channel_id, c.name, c.status, r.upstream_model, r.status,
		       r.weight, IFNULL(r.priority, 0), IFNULL(r.tenant_id, 0), r.cost_coef, r.cost_input_price, r.cost_output_price,
		       r.cost_unit_price, IFNULL(r.modality, 'chat'), r.created_at, r.updated_at`

func (s *Store) ListChannels() ([]Channel, error) {
	rows, err := s.DB.Query(`SELECT ` + channelColumns + ` FROM channel ORDER BY id ASC`)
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
	row := s.DB.QueryRow(`SELECT `+channelColumns+` FROM channel WHERE id = ?`, id)
	return scanChannel(row)
}

func (s *Store) GetChannelByProvider(code string) (Channel, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return Channel{}, sql.ErrNoRows
	}
	row := s.DB.QueryRow(`SELECT `+channelColumns+` FROM channel WHERE provider_code = ?`, code)
	return scanChannel(row)
}

func (s *Store) CreateChannel(ch Channel) (int64, error) {
	headers, err := marshalHeaders(ch.ExtraHeaders)
	if err != nil {
		return 0, err
	}
	breaker, err := marshalBreaker(ch.BreakerPolicy)
	if err != nil {
		return 0, err
	}
	res, err := s.DB.Exec(`
		INSERT INTO channel (name, base_url, credential_ref, status, extra_headers, health_path, timeout_ms, breaker_policy, provider_code, adapter)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ch.Name, ch.BaseURL, ch.CredentialRef, ch.Status, headers, nullString(ch.HealthPath), nullInt(ch.TimeoutMs), breaker, nullString(ch.ProviderCode), nullString(ch.Adapter))
	if err != nil {
		return 0, mapChannelInsertErr(err, ch.ProviderCode)
	}
	return res.LastInsertId()
}

func (s *Store) UpdateChannel(ch Channel, updateCredential bool) error {
	headers, err := marshalHeaders(ch.ExtraHeaders)
	if err != nil {
		return err
	}
	breaker, err := marshalBreaker(ch.BreakerPolicy)
	if err != nil {
		return err
	}
	if updateCredential {
		_, err = s.DB.Exec(`
			UPDATE channel
			SET name = ?, base_url = ?, credential_ref = ?, status = ?, extra_headers = ?,
			    health_path = ?, timeout_ms = ?, breaker_policy = ?, adapter = ?
			WHERE id = ?`,
			ch.Name, ch.BaseURL, ch.CredentialRef, ch.Status, headers,
			nullString(ch.HealthPath), nullInt(ch.TimeoutMs), breaker, nullString(ch.Adapter), ch.ID)
	} else {
		_, err = s.DB.Exec(`
			UPDATE channel
			SET name = ?, base_url = ?, status = ?, extra_headers = ?,
			    health_path = ?, timeout_ms = ?, breaker_policy = ?, adapter = ?
			WHERE id = ?`,
			ch.Name, ch.BaseURL, ch.Status, headers,
			nullString(ch.HealthPath), nullInt(ch.TimeoutMs), breaker, nullString(ch.Adapter), ch.ID)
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
		SELECT ` + routeJoinCols + `
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		ORDER BY r.public_model ASC, r.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ModelRoute, 0)
	for rows.Next() {
		m, err := scanRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetRoute(id int64) (ModelRoute, error) {
	row := s.DB.QueryRow(`
		SELECT `+routeJoinCols+`
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.id = ?`, id)
	return scanRoute(row)
}

func (s *Store) CountRouteByModelChannel(publicModel string, channelID, tenantID, exceptID int64) (int, error) {
	var n int
	if tenantID < 0 {
		tenantID = 0
	}
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM model_route
		WHERE public_model = ? AND channel_id = ? AND IFNULL(tenant_id, 0) = ? AND id <> ?`,
		publicModel, channelID, tenantID, exceptID).Scan(&n)
	return n, err
}

func (s *Store) CreateRoute(m ModelRoute) (int64, error) {
	n, err := s.CountRouteByModelChannel(m.PublicModel, m.ChannelID, m.TenantID, 0)
	if err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, fmt.Errorf("this model already maps to the selected channel")
	}
	res, err := s.DB.Exec(`
		INSERT INTO model_route (public_model, channel_id, upstream_model, status, weight, priority, tenant_id, cost_coef, cost_input_price, cost_output_price, cost_unit_price, modality)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.PublicModel, m.ChannelID, m.UpstreamModel, m.Status, normalizeWeight(m.Weight), nullInt(m.Priority), nullTenant(m.TenantID), nullCoef(m.CostCoef), nullPrice(m.CostInputPrice), nullPrice(m.CostOutputPrice), nullPrice(m.CostUnitPrice), normalizeModality(m.Modality))
	if err != nil {
		if isDupErr(err) {
			return 0, fmt.Errorf("this model already maps to the selected channel")
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateRouteWeight(id int64, weight int) error {
	res, err := s.DB.Exec(`UPDATE model_route SET weight = ? WHERE id = ?`, normalizeWeight(weight), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var exists int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM model_route WHERE id = ?`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
	}
	return nil
}

func (s *Store) UpdateRoute(m ModelRoute) error {
	n, err := s.CountRouteByModelChannel(m.PublicModel, m.ChannelID, m.TenantID, m.ID)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("this model already maps to the selected channel")
	}
	res, err := s.DB.Exec(`
		UPDATE model_route
		SET public_model = ?, channel_id = ?, upstream_model = ?, status = ?, weight = ?, priority = ?, tenant_id = ?, cost_coef = ?, cost_input_price = ?, cost_output_price = ?, cost_unit_price = ?, modality = ?
		WHERE id = ?`,
		m.PublicModel, m.ChannelID, m.UpstreamModel, m.Status, normalizeWeight(m.Weight), nullInt(m.Priority), nullTenant(m.TenantID), nullCoef(m.CostCoef), nullPrice(m.CostInputPrice), nullPrice(m.CostOutputPrice), nullPrice(m.CostUnitPrice), normalizeModality(m.Modality), m.ID)
	if err != nil {
		if isDupErr(err) {
			return fmt.Errorf("this model already maps to the selected channel")
		}
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		var exists int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM model_route WHERE id = ?`, m.ID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
	}
	return nil
}

func (s *Store) ListChannelRoutes(channelID int64) ([]ModelRoute, error) {
	rows, err := s.DB.Query(`
		SELECT `+routeJoinCols+`
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.channel_id = ?
		ORDER BY r.id ASC`, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ModelRoute, 0)
	for rows.Next() {
		m, err := scanRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SetRouteStatus(id int64, status string) error {
	if status != "enabled" && status != "disabled" {
		return fmt.Errorf("status must be enabled or disabled")
	}
	res, err := s.DB.Exec(`UPDATE model_route SET status = ? WHERE id = ?`, status, id)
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
		SELECT r.public_model, r.channel_id, c.name, r.upstream_model, c.base_url, c.credential_ref, c.extra_headers,
		       r.weight, IFNULL(r.priority, 0), IFNULL(c.timeout_ms, 0), IFNULL(c.health_path, ''), c.breaker_policy,
		       IFNULL(r.tenant_id, 0), r.cost_coef, IFNULL(c.adapter, ''), IFNULL(r.modality, 'chat')
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.status = 'enabled' AND c.status = 'enabled'
		ORDER BY r.public_model ASC, r.channel_id ASC`)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := make([]SnapshotRow, 0)
	for rows.Next() {
		var row SnapshotRow
		var headers sql.NullString
		var breaker sql.NullString
		var coef sql.NullFloat64
		if err := rows.Scan(
			&row.PublicModel, &row.ChannelID, &row.ChannelName, &row.UpstreamModel, &row.BaseURL, &row.CredentialRef, &headers,
			&row.Weight, &row.Priority, &row.TimeoutMs, &row.HealthPath, &breaker, &row.TenantID, &coef, &row.Adapter, &row.Modality,
		); err != nil {
			return nil, "", err
		}
		row.ExtraHeaders = unmarshalHeaders(headers)
		row.BreakerPolicy = rawJSON(breaker)
		row.Weight = normalizeWeight(row.Weight)
		row.CostCoef = floatPtr(coef)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	version, err := s.SnapshotVersion()
	if err != nil {
		return nil, "", err
	}
	return out, version, nil
}

func (s *Store) LoadOfflineModels() ([]string, error) {
	rows, err := s.DB.Query(`
		SELECT DISTINCT r.public_model
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.status = 'enabled' AND c.status = 'offline' AND r.tenant_id IS NULL
		  AND r.public_model NOT IN (
			SELECT r2.public_model
			FROM model_route r2
			JOIN channel c2 ON c2.id = r2.channel_id
			WHERE r2.status = 'enabled' AND c2.status = 'enabled' AND r2.tenant_id IS NULL
		  )
		ORDER BY r.public_model ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanChannel(sc scanner) (Channel, error) {
	var ch Channel
	var headers sql.NullString
	var health sql.NullString
	var timeout sql.NullInt64
	var breaker sql.NullString
	var provider sql.NullString
	err := sc.Scan(
		&ch.ID, &ch.Name, &ch.BaseURL, &ch.CredentialRef, &ch.Status, &headers,
		&health, &timeout, &breaker, &provider, &ch.Adapter, &ch.CreatedAt, &ch.UpdatedAt,
	)
	if err != nil {
		return Channel{}, err
	}
	ch.ExtraHeaders = unmarshalHeaders(headers)
	if health.Valid {
		ch.HealthPath = health.String
	}
	if timeout.Valid {
		ch.TimeoutMs = int(timeout.Int64)
	}
	ch.BreakerPolicy = rawJSON(breaker)
	if provider.Valid {
		ch.ProviderCode = provider.String
	}
	return ch, nil
}

func mapChannelInsertErr(err error, providerCode string) error {
	if err == nil {
		return nil
	}
	if strings.TrimSpace(providerCode) != "" && isDupErr(err) {
		return ErrProviderExists
	}
	return err
}

func scanRoute(sc scanner) (ModelRoute, error) {
	var m ModelRoute
	var coef sql.NullFloat64
	var inPrice, outPrice, unitPrice sql.NullString
	err := sc.Scan(
		&m.ID, &m.PublicModel, &m.ChannelID, &m.ChannelName, &m.ChannelStatus, &m.UpstreamModel, &m.Status,
		&m.Weight, &m.Priority, &m.TenantID, &coef, &inPrice, &outPrice, &unitPrice, &m.Modality, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return ModelRoute{}, err
	}
	m.Weight = normalizeWeight(m.Weight)
	m.CostCoef = floatPtr(coef)
	m.CostInputPrice = stringPtr(inPrice)
	m.CostOutputPrice = stringPtr(outPrice)
	m.CostUnitPrice = stringPtr(unitPrice)
	m.Modality = normalizeModality(m.Modality)
	return m, nil
}

func normalizeModality(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "image", "video", "speech", "completion", "embedding":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "chat"
	}
}

func marshalHeaders(h map[string]string) ([]byte, error) {
	if h == nil {
		h = map[string]string{}
	}
	return json.Marshal(h)
}

func marshalBreaker(raw json.RawMessage) (any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("breaker_policy must be JSON")
	}
	return []byte(raw), nil
}

func rawJSON(ns sql.NullString) json.RawMessage {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" || ns.String == "null" {
		return nil
	}
	return json.RawMessage(ns.String)
}

func nullString(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func nullTenant(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nullCoef(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullPrice(v *string) any {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return nil
	}
	return s
}

func stringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := strings.TrimSpace(v.String)
	if s == "" {
		return nil
	}
	return &s
}

type TenantOfflineModels struct {
	TenantID int64
	Models   []string
}

func (s *Store) LoadTenantOfflineModels() ([]TenantOfflineModels, error) {
	rows, err := s.DB.Query(`
		SELECT r.tenant_id, r.public_model
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.status = 'enabled' AND c.status = 'offline' AND r.tenant_id IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1
			FROM model_route r2
			JOIN channel c2 ON c2.id = r2.channel_id
			WHERE r2.public_model = r.public_model AND r2.status = 'enabled' AND c2.status = 'enabled'
			  AND r2.tenant_id IS NULL
		  )
		  AND NOT EXISTS (
			SELECT 1
			FROM model_route r3
			JOIN channel c3 ON c3.id = r3.channel_id
			WHERE r3.public_model = r.public_model AND r3.tenant_id = r.tenant_id
			  AND r3.status = 'enabled' AND c3.status = 'enabled'
		  )
		ORDER BY r.tenant_id ASC, r.public_model ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TenantOfflineModels
	seen := map[int64]map[string]struct{}{}
	for rows.Next() {
		var tenantID int64
		var model string
		if err := rows.Scan(&tenantID, &model); err != nil {
			return nil, err
		}
		if tenantID <= 0 || model == "" {
			continue
		}
		if seen[tenantID] == nil {
			seen[tenantID] = map[string]struct{}{}
			out = append(out, TenantOfflineModels{TenantID: tenantID})
		}
		if _, ok := seen[tenantID][model]; ok {
			continue
		}
		seen[tenantID][model] = struct{}{}
		out[len(out)-1].Models = append(out[len(out)-1].Models, model)
	}
	return out, rows.Err()
}

func normalizeWeight(w int) int {
	if w < 1 {
		return 1
	}
	if w > 1000 {
		return 1000
	}
	return w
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
