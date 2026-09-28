package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type blacklistWrite struct {
	Kind        string `json:"kind"`
	TokenID     int64  `json:"token_id"`
	TokenHash   string `json:"token_hash"`
	TokenPrefix string `json:"token_prefix"`
	Reason      string `json:"reason"`
	TTLSec      int64  `json:"ttl_sec"`
}

func (s *Server) listTokenBlacklist(c *gin.Context) {
	items, err := s.Store.ListTokenBlacklist()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.TokenBlacklist, 0)
		for _, row := range items {
			if row.Kind != "hash" || row.TokenHash == "" {
				continue
			}
			owned, err := s.Store.TenantHasTokenHash(scopeID, row.TokenHash)
			if err != nil {
				fail(c, http.StatusInternalServerError, err.Error())
				return
			}
			if owned {
				filtered = append(filtered, row)
			}
		}
		items = filtered
	}
	out := make([]gin.H, 0, len(items))
	for _, row := range items {
		out = append(out, gin.H{
			"id":           row.ID,
			"kind":         row.Kind,
			"token_prefix": row.TokenPrefix,
			"token_hash":   shortenHash(row.TokenHash),
			"reason":       row.Reason,
			"expire_at":    row.ExpireAt,
			"created_at":   row.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) addTokenBlacklist(c *gin.Context) {
	var in blacklistWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	s.writeBlacklist(c, in)
}

func (s *Server) blacklistToken(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in blacklistWrite
	_ = c.ShouldBindJSON(&in)
	in.TokenID = id
	in.Kind = "hash"
	s.writeBlacklist(c, in)
}

func (s *Server) writeBlacklist(c *gin.Context, in blacklistWrite) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	hash := strings.ToLower(strings.TrimSpace(in.TokenHash))
	prefix := strings.TrimSpace(in.TokenPrefix)
	if _, scoped := s.scopeTenantID(c); scoped && in.TokenID <= 0 {
		abortJSON(c, http.StatusForbidden, "outside data scope")
		return
	}
	if in.TokenID > 0 {
		tok, err := s.Store.GetToken(in.TokenID)
		if err != nil {
			notFoundOr500(c, err)
			return
		}
		if s.denyIfOutsideScope(c, tok.TenantID) || denyEmployeeForeignToken(c, tok) {
			return
		}
		hash = tok.TokenHash
		prefix = tok.TokenPrefix
		if kind == "" || s.tenantScoped(c) {
			kind = "hash"
		}
		s.dropTokenCache(tok)
	}
	if kind == "" {
		if hash != "" {
			kind = "hash"
		} else {
			kind = "prefix"
		}
	}
	if kind != "hash" && kind != "prefix" {
		fail(c, http.StatusBadRequest, "kind must be hash or prefix")
		return
	}
	if kind == "hash" && len(hash) != 64 {
		fail(c, http.StatusBadRequest, "token_hash or token_id is required")
		return
	}
	if kind == "prefix" && prefix == "" {
		fail(c, http.StatusBadRequest, "token_prefix is required")
		return
	}
	var expire *time.Time
	ttl := time.Duration(0)
	if in.TTLSec > 0 {
		ttl = time.Duration(in.TTLSec) * time.Second
		t := time.Now().Add(ttl)
		expire = &t
	}
	row := store.TokenBlacklist{
		Kind:        kind,
		Reason:      strings.TrimSpace(in.Reason),
		ExpireAt:    expire,
		TokenPrefix: prefix,
	}
	if kind == "hash" {
		row.TokenHash = hash
	} else {
		row.TokenHash = ""
	}
	id, err := s.Store.AddTokenBlacklist(row)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	blHash, blPrefix := "", ""
	if kind == "hash" {
		blHash = hash
	} else {
		blPrefix = prefix
	}
	_ = s.Tokens.MarkBlacklisted(c.Request.Context(), blHash, blPrefix, ttl)
	out, err := s.Store.GetTokenBlacklist(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"id":           out.ID,
		"kind":         out.Kind,
		"token_prefix": out.TokenPrefix,
		"token_hash":   shortenHash(out.TokenHash),
		"reason":       out.Reason,
		"expire_at":    out.ExpireAt,
		"created_at":   out.CreatedAt,
	})
}

func (s *Server) deleteTokenBlacklist(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	row, err := s.Store.GetTokenBlacklist(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		owned := false
		if row.Kind == "hash" && row.TokenHash != "" {
			owned, err = s.Store.TenantHasTokenHash(scopeID, row.TokenHash)
			if err != nil {
				fail(c, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if !owned {
			abortJSON(c, http.StatusForbidden, "outside data scope")
			return
		}
	}
	if err := s.Store.DeleteTokenBlacklist(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	hash, prefix := "", ""
	if row.Kind == "hash" {
		hash = row.TokenHash
	} else {
		prefix = row.TokenPrefix
	}
	_ = s.Tokens.UnmarkBlacklisted(c.Request.Context(), hash, prefix)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func shortenHash(hash string) string {
	hash = strings.TrimSpace(hash)
	if len(hash) <= 12 {
		return hash
	}
	return hash[:12]
}
