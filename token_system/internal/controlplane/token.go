package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"token_system/internal/store"
	"token_system/internal/tokenhash"

	"github.com/gin-gonic/gin"
)

type tokenWrite struct {
	TenantID      int64    `json:"tenant_id"`
	Name          string   `json:"name"`
	ExpireAt      string   `json:"expire_at"`
	AllowedModels []string `json:"allowed_models"`
}

type tokenDTO struct {
	ID            int64      `json:"id"`
	TenantID      int64      `json:"tenant_id"`
	TenantName    string     `json:"tenant_name"`
	Name          string     `json:"name"`
	TokenPrefix   string     `json:"token_prefix"`
	Status        string     `json:"status"`
	ExpireAt      *time.Time `json:"expire_at,omitempty"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	AllowedModels []string   `json:"allowed_models"`
	CreatedAt     time.Time  `json:"created_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	Plaintext     string     `json:"plaintext,omitempty"`
}

func toTokenDTO(tok store.Token, plaintext string) tokenDTO {
	models := tok.AllowedModels
	if models == nil {
		models = []string{}
	}
	return tokenDTO{
		ID:            tok.ID,
		TenantID:      tok.TenantID,
		TenantName:    tok.TenantName,
		Name:          tok.Name,
		TokenPrefix:   tok.TokenPrefix,
		Status:        tok.Status,
		ExpireAt:      tok.ExpireAt,
		LastUsedAt:    tok.LastUsedAt,
		AllowedModels: models,
		CreatedAt:     tok.CreatedAt,
		RevokedAt:     tok.RevokedAt,
		Plaintext:     plaintext,
	}
}

func (s *Server) listTokens(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	switch status {
	case "", "all", "active", "revoked":
		if status == "all" {
			status = ""
		}
	default:
		fail(c, http.StatusBadRequest, "status must be all, active or revoked")
		return
	}
	tenantID := int64(0)
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		tenantID = scopeID
	}
	items, err := s.Store.ListTokens(status, tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]tokenDTO, 0, len(items))
	for _, tok := range items {
		out = append(out, toTokenDTO(tok, ""))
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) createToken(c *gin.Context) {
	var in tokenWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	if in.TenantID <= 0 {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return
	}
	if s.denyIfOutsideScope(c, in.TenantID) {
		return
	}
	ten, err := s.Store.GetTenant(in.TenantID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if ten.Status != "active" {
		fail(c, http.StatusBadRequest, "tenant is disabled")
		return
	}
	expireAt, err := parseExpireAt(in.ExpireAt)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	plain, prefix, hash, err := tokenhash.Issue()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	id, err := s.Store.CreateToken(store.Token{
		TenantID:      in.TenantID,
		Name:          name,
		TokenHash:     hash,
		TokenPrefix:   prefix,
		Status:        "active",
		ExpireAt:      expireAt,
		AllowedModels: in.AllowedModels,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	tok, err := s.Store.GetToken(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, toTokenDTO(tok, plain))
}

type tokenUpdate struct {
	AllowedModels []string `json:"allowed_models"`
}

func (s *Server) updateToken(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	tok, err := s.Store.GetToken(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, tok.TenantID) {
		return
	}
	if tok.Status == "revoked" {
		fail(c, http.StatusBadRequest, "revoked token cannot be updated")
		return
	}
	var in tokenUpdate
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.Store.UpdateTokenModels(id, in.AllowedModels); err != nil {
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetToken(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, toTokenDTO(out, ""))
}

func (s *Server) revokeToken(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	tok, err := s.Store.GetToken(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, tok.TenantID) {
		return
	}
	if err := s.Store.RevokeToken(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.Tokens.Invalidate(c.Request.Context(), tok.TokenHash)
	out, err := s.Store.GetToken(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, toTokenDTO(out, ""))
}

func parseExpireAt(raw string) (*time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			if !t.After(time.Now()) {
				return nil, errors.New("expire_at must be in the future")
			}
			return &t, nil
		}
	}
	return nil, errors.New("invalid expire_at")
}
