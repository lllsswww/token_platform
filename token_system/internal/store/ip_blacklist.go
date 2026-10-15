package store

import (
	"database/sql"
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

type IPBlacklist struct {
	ID        int64      `json:"id"`
	CIDR      string     `json:"cidr"`
	Reason    string     `json:"reason,omitempty"`
	ExpireAt  *time.Time `json:"expire_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type ipBlacklistCache struct {
	mu    sync.RWMutex
	cidrs []string
}

func (s *Store) ipBL() *ipBlacklistCache {
	s.ipBLOnce.Do(func() {
		s.ipBLCache = &ipBlacklistCache{}
	})
	return s.ipBLCache
}

func (s *Store) ListIPBlacklist() ([]IPBlacklist, error) {
	rows, err := s.DB.Query(`
		SELECT id, cidr, IFNULL(reason, ''), expire_at, created_at
		FROM ip_blacklist
		WHERE expire_at IS NULL OR expire_at > CURRENT_TIMESTAMP(3)
		ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]IPBlacklist, 0)
	for rows.Next() {
		var row IPBlacklist
		var exp sql.NullTime
		if err := rows.Scan(&row.ID, &row.CIDR, &row.Reason, &exp, &row.CreatedAt); err != nil {
			return nil, err
		}
		row.ExpireAt = timePtr(exp)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) GetIPBlacklist(id int64) (IPBlacklist, error) {
	var row IPBlacklist
	var exp sql.NullTime
	err := s.DB.QueryRow(`
		SELECT id, cidr, IFNULL(reason, ''), expire_at, created_at
		FROM ip_blacklist WHERE id = ?`, id).Scan(
		&row.ID, &row.CIDR, &row.Reason, &exp, &row.CreatedAt)
	if err != nil {
		return IPBlacklist{}, err
	}
	row.ExpireAt = timePtr(exp)
	return row, nil
}

func (s *Store) AddIPBlacklist(row IPBlacklist) (int64, error) {
	cidr, err := normalizeOneCIDR(row.CIDR)
	if err != nil {
		return 0, err
	}
	res, err := s.DB.Exec(`
		INSERT INTO ip_blacklist (cidr, reason, expire_at)
		VALUES (?, ?, ?)`,
		cidr, emptyToNil(row.Reason), nullTime(row.ExpireAt))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	s.invalidateIPBlacklistCache()
	return id, nil
}

func (s *Store) DeleteIPBlacklist(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM ip_blacklist WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	s.invalidateIPBlacklistCache()
	return nil
}

// Match reports whether ip hits any non-expired blacklist CIDR (exact IP or network).
func (s *Store) Match(ip string) bool {
	cidrs, err := s.activeIPBlacklistCIDRs()
	if err != nil || len(cidrs) == 0 {
		return false
	}
	return MatchCIDRs(ip, cidrs)
}

func (s *Store) ActiveIPBlacklistCIDRs() ([]string, error) {
	return s.activeIPBlacklistCIDRs()
}

// MatchCIDRs reports whether ip is covered by any entry (exact IP or CIDR).
func MatchCIDRs(ip string, cidrs []string) bool {
	return matchIPAgainstCIDRs(ip, cidrs)
}

func (s *Store) activeIPBlacklistCIDRs() ([]string, error) {
	cache := s.ipBL()
	cache.mu.RLock()
	if cache.cidrs != nil {
		out := append([]string(nil), cache.cidrs...)
		cache.mu.RUnlock()
		return out, nil
	}
	cache.mu.RUnlock()

	items, err := s.ListIPBlacklist()
	if err != nil {
		return nil, err
	}
	cidrs := make([]string, 0, len(items))
	for _, row := range items {
		cidrs = append(cidrs, row.CIDR)
	}
	cache.mu.Lock()
	cache.cidrs = cidrs
	cache.mu.Unlock()
	return append([]string(nil), cidrs...), nil
}

func (s *Store) invalidateIPBlacklistCache() {
	cache := s.ipBL()
	cache.mu.Lock()
	cache.cidrs = nil
	cache.mu.Unlock()
}

func matchIPAgainstCIDRs(ip string, cidrs []string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, raw := range cidrs {
		if cidrContainsIP(parsed, raw) {
			return true
		}
	}
	return false
}

func cidrContainsIP(ip net.IP, raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if !strings.Contains(raw, "/") {
		other := net.ParseIP(raw)
		return other != nil && ip.Equal(other)
	}
	_, network, err := net.ParseCIDR(raw)
	if err != nil || network == nil {
		return false
	}
	return network.Contains(ip)
}

func normalizeOneCIDR(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("cidr is required")
	}
	out, err := NormalizeCIDRs([]string{raw})
	if err != nil {
		return "", err
	}
	if len(out) == 0 {
		return "", errors.New("cidr is required")
	}
	return out[0], nil
}
