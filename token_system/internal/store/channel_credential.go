package store

import (
	"database/sql"
	"errors"
	"time"
)

// ChannelCredential is an extra key. Slot 0 remains channel.credential_ref.
type ChannelCredential struct {
	ID            int64     `json:"id"`
	ChannelID     int64     `json:"channel_id"`
	Slot          int       `json:"slot"`
	CredentialRef string    `json:"-"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

func (s *Store) ListChannelCredentials(channelID int64) ([]ChannelCredential, error) {
	rows, err := s.DB.Query(`
		SELECT id, channel_id, slot, credential_ref, status, created_at
		FROM channel_credential
		WHERE channel_id = ?
		ORDER BY slot ASC`, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCreds(rows)
}

func (s *Store) ListEnabledChannelCredentials() ([]ChannelCredential, error) {
	rows, err := s.DB.Query(`
		SELECT id, channel_id, slot, credential_ref, status, created_at
		FROM channel_credential
		WHERE status = 'enabled'
		ORDER BY channel_id ASC, slot ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCreds(rows)
}

func scanCreds(rows *sql.Rows) ([]ChannelCredential, error) {
	out := make([]ChannelCredential, 0)
	for rows.Next() {
		var row ChannelCredential
		if err := rows.Scan(&row.ID, &row.ChannelID, &row.Slot, &row.CredentialRef, &row.Status, &row.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) CreateChannelCredential(channelID int64, ref string) (ChannelCredential, error) {
	used := map[int]bool{}
	rows, err := s.ListChannelCredentials(channelID)
	if err != nil {
		return ChannelCredential{}, err
	}
	if len(rows) >= 8 {
		return ChannelCredential{}, errors.New("附加密钥最多 8 把")
	}
	for _, row := range rows {
		used[row.Slot] = true
	}
	slot := 0
	for n := 1; n <= 8; n++ {
		if !used[n] {
			slot = n
			break
		}
	}
	if slot == 0 {
		return ChannelCredential{}, errors.New("附加密钥最多 8 把")
	}
	res, err := s.DB.Exec(`
		INSERT INTO channel_credential (channel_id, slot, credential_ref, status)
		VALUES (?, ?, ?, 'enabled')`, channelID, slot, ref)
	if err != nil {
		return ChannelCredential{}, err
	}
	id, _ := res.LastInsertId()
	if err := s.touchChannel(channelID); err != nil {
		return ChannelCredential{}, err
	}
	return ChannelCredential{ID: id, ChannelID: channelID, Slot: slot, CredentialRef: ref, Status: "enabled", CreatedAt: time.Now()}, nil
}

func (s *Store) ReplaceChannelCredential(channelID int64, slot int, ref string) error {
	res, err := s.DB.Exec(`
		UPDATE channel_credential SET credential_ref = ?, status = 'enabled'
		WHERE channel_id = ? AND slot = ?`, ref, channelID, slot)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return s.touchChannel(channelID)
}

func (s *Store) DeleteChannelCredential(channelID int64, slot int) error {
	res, err := s.DB.Exec(`DELETE FROM channel_credential WHERE channel_id = ? AND slot = ?`, channelID, slot)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return s.touchChannel(channelID)
}

func (s *Store) touchChannel(id int64) error {
	_, err := s.DB.Exec(`UPDATE channel SET updated_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, id)
	return err
}
