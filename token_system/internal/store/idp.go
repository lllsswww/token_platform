package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"token_system/internal/auth"
)

type AuthIdP struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Type            string          `json:"type"`
	Issuer          string          `json:"issuer,omitempty"`
	ClientID        string          `json:"client_id,omitempty"`
	ClientSecretRef string          `json:"-"`
	Status          string          `json:"status"`
	Extra           json.RawMessage `json:"extra,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type AuthIdPRoleMap struct {
	ID            int64  `json:"id"`
	IdPID         int64  `json:"idp_id"`
	ExternalGroup string `json:"external_group"`
	RoleCode      string `json:"role_code"`
}

func (s *Store) ListIdPs() ([]AuthIdP, error) {
	rows, err := s.DB.Query(`
		SELECT id, name, type, issuer, client_id, client_secret_ref, status, extra, created_at, updated_at
		FROM auth_idp ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuthIdP, 0)
	for rows.Next() {
		item, err := scanIdP(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledIdPs() ([]auth.IdPConfig, error) {
	rows, err := s.DB.Query(`
		SELECT id, name, type, issuer, client_id, client_secret_ref, status, extra
		FROM auth_idp WHERE status = 'enabled' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.IdPConfig, 0)
	for rows.Next() {
		cfg, err := scanIdPConfig(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, cfg)
	}
	return out, rows.Err()
}

func (s *Store) GetIdP(id int64) (AuthIdP, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, type, issuer, client_id, client_secret_ref, status, extra, created_at, updated_at
		FROM auth_idp WHERE id = ?`, id)
	return scanIdP(row)
}

func (s *Store) GetIdPConfig(id int64) (auth.IdPConfig, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, type, issuer, client_id, client_secret_ref, status, extra
		FROM auth_idp WHERE id = ?`, id)
	return scanIdPConfig(row)
}

func (s *Store) GetIdPByName(name string) (AuthIdP, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, type, issuer, client_id, client_secret_ref, status, extra, created_at, updated_at
		FROM auth_idp WHERE name = ?`, name)
	return scanIdP(row)
}

func (s *Store) CreateIdP(in AuthIdP) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO auth_idp (name, type, issuer, client_id, client_secret_ref, status, extra)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		strings.TrimSpace(in.Name), strings.TrimSpace(in.Type), nullIfEmpty(in.Issuer),
		nullIfEmpty(in.ClientID), nullIfEmpty(in.ClientSecretRef), in.Status, jsonOrNull(in.Extra))
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateIdP(in AuthIdP) error {
	_, err := s.DB.Exec(`
		UPDATE auth_idp
		SET name = ?, type = ?, issuer = ?, client_id = ?, client_secret_ref = ?, status = ?, extra = ?
		WHERE id = ?`,
		strings.TrimSpace(in.Name), strings.TrimSpace(in.Type), nullIfEmpty(in.Issuer),
		nullIfEmpty(in.ClientID), nullIfEmpty(in.ClientSecretRef), in.Status, jsonOrNull(in.Extra), in.ID)
	if err != nil {
		if isDupErr(err) {
			return ErrDuplicate
		}
		return err
	}
	_, err = s.GetIdP(in.ID)
	return err
}

func (s *Store) DeleteIdP(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM auth_idp_role_map WHERE idp_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM auth_idp WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

func (s *Store) ListIdPRoleMaps(idpID int64) ([]auth.RoleMap, error) {
	rows, err := s.DB.Query(`
		SELECT idp_id, external_group, role_code
		FROM auth_idp_role_map WHERE idp_id = ? ORDER BY id ASC`, idpID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.RoleMap, 0)
	for rows.Next() {
		var m auth.RoleMap
		if err := rows.Scan(&m.IdPID, &m.ExternalGroup, &m.RoleCode); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) ListIdPRoleMapsDetailed(idpID int64) ([]AuthIdPRoleMap, error) {
	rows, err := s.DB.Query(`
		SELECT id, idp_id, external_group, role_code
		FROM auth_idp_role_map WHERE idp_id = ? ORDER BY id ASC`, idpID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuthIdPRoleMap, 0)
	for rows.Next() {
		var m AuthIdPRoleMap
		if err := rows.Scan(&m.ID, &m.IdPID, &m.ExternalGroup, &m.RoleCode); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) ReplaceIdPRoleMaps(idpID int64, maps []AuthIdPRoleMap) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM auth_idp_role_map WHERE idp_id = ?`, idpID); err != nil {
		return err
	}
	seen := map[string]struct{}{}
	for _, m := range maps {
		g := strings.TrimSpace(m.ExternalGroup)
		code := strings.TrimSpace(m.RoleCode)
		if g == "" || code == "" {
			continue
		}
		key := strings.ToLower(g)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if _, err := tx.Exec(`
			INSERT INTO auth_idp_role_map (idp_id, external_group, role_code)
			VALUES (?, ?, ?)`, idpID, g, code); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanIdP(scanner interface {
	Scan(dest ...any) error
}) (AuthIdP, error) {
	var in AuthIdP
	var issuer, clientID, secretRef sql.NullString
	var extra []byte
	if err := scanner.Scan(&in.ID, &in.Name, &in.Type, &issuer, &clientID, &secretRef, &in.Status, &extra, &in.CreatedAt, &in.UpdatedAt); err != nil {
		return AuthIdP{}, err
	}
	in.Issuer = issuer.String
	in.ClientID = clientID.String
	in.ClientSecretRef = secretRef.String
	if len(extra) > 0 {
		in.Extra = json.RawMessage(extra)
	}
	return in, nil
}

func scanIdPConfig(scanner interface {
	Scan(dest ...any) error
}) (auth.IdPConfig, error) {
	var in auth.IdPConfig
	var issuer, clientID, secretRef sql.NullString
	var extra []byte
	if err := scanner.Scan(&in.ID, &in.Name, &in.Type, &issuer, &clientID, &secretRef, &in.Status, &extra); err != nil {
		return auth.IdPConfig{}, err
	}
	in.Issuer = issuer.String
	in.ClientID = clientID.String
	in.ClientSecretRef = secretRef.String
	if len(extra) > 0 {
		in.Extra = json.RawMessage(extra)
	}
	return in, nil
}

func (s *Store) SeedTestIdP(name, issuer, clientID, secretRef, redirectURI, defaultRole string) (int64, error) {
	extra, _ := json.Marshal(map[string]any{
		"default_role_code":    defaultRole,
		"redirect_uri":         redirectURI,
		"federated_logout":     true,
		"end_session_endpoint": strings.TrimRight(issuer, "/") + "/end_session",
		"group_claim":          "groups",
		"test":                 true,
	})
	cur, err := s.GetIdPByName(name)
	if err == nil {
		cur.Issuer = issuer
		cur.ClientID = clientID
		if secretRef != "" {
			cur.ClientSecretRef = secretRef
		}
		cur.Status = "enabled"
		cur.Extra = extra
		if err := s.UpdateIdP(cur); err != nil {
			return 0, err
		}
		maps, err := s.ListIdPRoleMaps(cur.ID)
		if err != nil {
			return 0, err
		}
		if len(maps) == 0 {
			if err := s.ReplaceIdPRoleMaps(cur.ID, []AuthIdPRoleMap{
				{IdPID: cur.ID, ExternalGroup: "ops", RoleCode: defaultRole},
			}); err != nil {
				return 0, err
			}
		}
		return cur.ID, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	id, err := s.CreateIdP(AuthIdP{
		Name:            name,
		Type:            "oidc",
		Issuer:          issuer,
		ClientID:        clientID,
		ClientSecretRef: secretRef,
		Status:          "enabled",
		Extra:           extra,
	})
	if err != nil {
		return 0, err
	}
	if err := s.ReplaceIdPRoleMaps(id, []AuthIdPRoleMap{
		{IdPID: id, ExternalGroup: "ops", RoleCode: defaultRole},
	}); err != nil {
		return 0, err
	}
	return id, nil
}
