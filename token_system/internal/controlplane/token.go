package controlplane

import (
	"context"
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
	UserID        int64    `json:"user_id"`
	Shared        bool     `json:"shared"`
	Name          string   `json:"name"`
	ExpireAt      string   `json:"expire_at"`
	AllowedModels []string `json:"allowed_models"`
	IPAllowlist   []string `json:"ip_allowlist"`
	Status        string   `json:"status"`
}

type tokenDTO struct {
	ID             int64      `json:"id"`
	TenantID       int64      `json:"tenant_id"`
	TenantName     string     `json:"tenant_name"`
	UserID         *int64     `json:"user_id,omitempty"`
	OwnerName      string     `json:"owner_name,omitempty"`
	Name           string     `json:"name"`
	TokenPrefix    string     `json:"token_prefix"`
	Status         string     `json:"status"`
	ExpireAt       *time.Time `json:"expire_at,omitempty"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	AllowedModels  []string   `json:"allowed_models"`
	IPAllowlist    []string   `json:"ip_allowlist"`
	RotatedFromID  *int64     `json:"rotated_from_id,omitempty"`
	RotateExpireAt *time.Time `json:"rotate_expire_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	Plaintext      string     `json:"plaintext,omitempty"`
}

func toTokenDTO(tok store.Token, plaintext string) tokenDTO {
	models := tok.AllowedModels
	if models == nil {
		models = []string{}
	}
	cidrs := tok.IPAllowlist
	if cidrs == nil {
		cidrs = []string{}
	}
	return tokenDTO{
		ID:             tok.ID,
		TenantID:       tok.TenantID,
		TenantName:     tok.TenantName,
		UserID:         tok.UserID,
		OwnerName:      tok.OwnerName,
		Name:           tok.Name,
		TokenPrefix:    tok.TokenPrefix,
		Status:         tok.Status,
		ExpireAt:       tok.ExpireAt,
		LastUsedAt:     tok.LastUsedAt,
		AllowedModels:  models,
		IPAllowlist:    cidrs,
		RotatedFromID:  tok.RotatedFromID,
		RotateExpireAt: tok.RotateExpireAt,
		CreatedAt:      tok.CreatedAt,
		RevokedAt:      tok.RevokedAt,
		Plaintext:      plaintext,
	}
}

func (s *Server) dropTokenCache(tok store.Token) {
	if s.Tokens == nil {
		return
	}
	s.Tokens.DropRecord(context.Background(), tok.TokenHash, tok.RotatePeerHash)
}

func (s *Server) listTokens(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	switch {
	case status == "" || status == "all":
		status = "all"
	case store.TokenStatusOK(status):
	default:
		fail(c, http.StatusBadRequest, "status must be all, pending, active, frozen, expired, revoked or rotating")
		return
	}
	tenantID := int64(0)
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		tenantID = scopeID
	}
	owner := int64(0)
	if id, restricted := employeeOwner(c); restricted {
		owner = id
	}
	if p, paged := pageRequest(c); paged {
		s.listTokensPaged(c, p, status, tenantID, owner)
		return
	}
	items, err := s.Store.ListTokensOwned(status, tenantID, owner)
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
	if id, scoped := s.scopeTenantID(c); scoped {
		in.TenantID = id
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
	if !store.TenantAdmitted(ten.Status) {
		fail(c, http.StatusBadRequest, "tenant is suspended")
		return
	}
	ident, _ := identityFrom(c)
	_, employee := employeeOwner(c)
	_, scoped := s.scopeTenantID(c)
	holder, err := chooseTokenHolder(holderChoice{
		Requested:   in.UserID,
		Shared:      in.Shared,
		Self:        ident.User.ID,
		Employee:    employee,
		Individual:  hasRole(ident, "individual"),
		PortalAdmin: scoped && hasRole(ident, "tenant_admin"),
	})
	if err != nil {
		fail(c, http.StatusForbidden, "employees can only hold their own keys")
		return
	}
	if holder != nil {
		okMember, err := s.Store.ActiveMember(in.TenantID, *holder)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		if !okMember {
			fail(c, http.StatusBadRequest, "assignee is not an active member")
			return
		}
	}
	expireAt, err := parseExpireAt(in.ExpireAt)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	cidrs, err := store.NormalizeCIDRs(in.IPAllowlist)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "pending" {
		fail(c, http.StatusBadRequest, "status must be active or pending")
		return
	}
	plain, prefix, hash, err := tokenhash.Issue()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	id, err := s.Store.CreateToken(store.Token{
		TenantID:      in.TenantID,
		UserID:        holder,
		Name:          name,
		TokenHash:     hash,
		TokenPrefix:   prefix,
		Status:        status,
		ExpireAt:      expireAt,
		AllowedModels: in.AllowedModels,
		IPAllowlist:   cidrs,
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
	IPAllowlist   []string `json:"ip_allowlist"`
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
	if s.denyIfOutsideScope(c, tok.TenantID) || denyEmployeeForeignToken(c, tok) {
		return
	}
	if tok.Status == "revoked" || tok.Status == "expired" {
		fail(c, http.StatusBadRequest, "revoked or expired token cannot be updated")
		return
	}
	var in tokenUpdate
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	cidrs := tok.IPAllowlist
	if in.IPAllowlist != nil {
		parsed, err := store.NormalizeCIDRs(in.IPAllowlist)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		cidrs = parsed
	}
	models := tok.AllowedModels
	if in.AllowedModels != nil {
		models = in.AllowedModels
	}
	if err := s.Store.UpdateTokenMeta(id, models, cidrs); err != nil {
		notFoundOr500(c, err)
		return
	}
	s.dropTokenCache(tok)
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
	if s.denyIfOutsideScope(c, tok.TenantID) || denyEmployeeForeignToken(c, tok) {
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
	if tok.RotatePeerHash != "" {
		_ = s.Tokens.Drop(c.Request.Context(), tok.RotatePeerHash)
	}
	out, err := s.Store.GetToken(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, toTokenDTO(out, ""))
}

func (s *Server) freezeToken(c *gin.Context) {
	s.changeTokenStatus(c, s.Store.FreezeToken)
}

func (s *Server) unfreezeToken(c *gin.Context) {
	s.changeTokenStatus(c, s.Store.UnfreezeToken)
}

func (s *Server) changeTokenStatus(c *gin.Context, fn func(int64) error) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	tok, err := s.Store.GetToken(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, tok.TenantID) || denyEmployeeForeignToken(c, tok) {
		return
	}
	if err := fn(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusBadRequest, "token status does not allow this operation")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.dropTokenCache(tok)
	out, err := s.Store.GetToken(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, toTokenDTO(out, ""))
}

func (s *Server) rotateToken(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	tok, err := s.Store.GetToken(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, tok.TenantID) || denyEmployeeForeignToken(c, tok) {
		return
	}
	plain, prefix, hash, err := tokenhash.Issue()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	grace := s.RotateGrace
	if grace <= 0 {
		grace = 24 * time.Hour
	}
	until := time.Now().Add(grace)
	newID, err := s.Store.RotateToken(tok, hash, prefix, until)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusBadRequest, "only pending/active/rotating keys can be rotated")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.dropTokenCache(tok)
	out, err := s.Store.GetToken(newID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, toTokenDTO(out, plain))
}

func (s *Server) activatePending(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	tok, err := s.Store.GetToken(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if err := s.Store.ActivatePending(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusOK, gin.H{"ok": true, "status": tok.Status})
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.dropTokenCache(tok)
	c.JSON(http.StatusOK, gin.H{"ok": true, "status": "active"})
}

var errForeignHolder = errors.New("foreign holder")

type holderChoice struct {
	Requested   int64
	Shared      bool
	Self        int64
	Employee    bool
	Individual  bool
	PortalAdmin bool
}

func chooseTokenHolder(c holderChoice) (*int64, error) {
	if c.Employee || c.Individual {
		if c.Shared || (c.Requested > 0 && c.Requested != c.Self) {
			return nil, errForeignHolder
		}
		id := c.Self
		return &id, nil
	}
	if c.Shared {
		return nil, nil
	}
	if c.Requested > 0 {
		id := c.Requested
		return &id, nil
	}
	id := c.Self
	return &id, nil
}

func denyEmployeeForeignToken(c *gin.Context, tok store.Token) bool {
	owner, restricted := employeeOwner(c)
	if !restricted {
		return false
	}
	if tok.UserID == nil || *tok.UserID != owner {
		fail(c, http.StatusNotFound, "not found")
		return true
	}
	return false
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
