package store

import (
	"database/sql"
	"errors"
)

// SettingReauthEnforce switches the second password check on high-risk routes.
// Value "true" or "false". When the row is absent the REAUTH_ENFORCE environment
// default (false) applies.
const SettingReauthEnforce = "security.reauth_enforce"

// GetSetting returns the stored value of a system setting. found is false when
// nobody has set it yet.
func (s *Store) GetSetting(key string) (value string, found bool, err error) {
	err = s.DB.QueryRow(`SELECT setting_value FROM system_setting WHERE setting_key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetSetting creates or replaces a system setting.
func (s *Store) SetSetting(key, value string, userID int64) error {
	_, err := s.DB.Exec(`
		INSERT INTO system_setting (setting_key, setting_value, updated_by)
		VALUES (?, ?, ?)
		ON DUPLICATE KEY UPDATE setting_value = VALUES(setting_value), updated_by = VALUES(updated_by)`,
		key, value, userID)
	return err
}
