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

type ipBlacklistWrite struct {
	CIDR   string `json:"cidr"`
	Reason string `json:"reason"`
	TTLSec int64  `json:"ttl_sec"`
}

func (s *Server) listIPBlacklistInternal(c *gin.Context) {
	cidrs, err := s.Store.ActiveIPBlacklistCIDRs()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"cidrs": cidrs})
}

func (s *Server) listIPBlacklist(c *gin.Context) {
	if s.denyIPBlacklistTenantScope(c) {
		return
	}
	items, err := s.Store.ListIPBlacklist()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, row := range items {
		out = append(out, gin.H{
			"id":         row.ID,
			"cidr":       row.CIDR,
			"reason":     row.Reason,
			"expire_at":  row.ExpireAt,
			"created_at": row.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) addIPBlacklist(c *gin.Context) {
	if s.denyIPBlacklistTenantScope(c) {
		return
	}
	var in ipBlacklistWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	var expire *time.Time
	if in.TTLSec > 0 {
		t := time.Now().Add(time.Duration(in.TTLSec) * time.Second)
		expire = &t
	}
	id, err := s.Store.AddIPBlacklist(store.IPBlacklist{
		CIDR:     strings.TrimSpace(in.CIDR),
		Reason:   strings.TrimSpace(in.Reason),
		ExpireAt: expire,
	})
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "invalid cidr") || strings.Contains(msg, "cidr is required") {
			fail(c, http.StatusBadRequest, msg)
			return
		}
		fail(c, http.StatusInternalServerError, msg)
		return
	}
	out, err := s.Store.GetIPBlacklist(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"id":         out.ID,
		"cidr":       out.CIDR,
		"reason":     out.Reason,
		"expire_at":  out.ExpireAt,
		"created_at": out.CreatedAt,
	})
}

func (s *Server) deleteIPBlacklist(c *gin.Context) {
	if s.denyIPBlacklistTenantScope(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetIPBlacklist(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	if err := s.Store.DeleteIPBlacklist(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) denyIPBlacklistTenantScope(c *gin.Context) bool {
	if _, scoped := s.scopeTenantID(c); scoped {
		abortJSON(c, http.StatusForbidden, "outside data scope")
		return true
	}
	return false
}
