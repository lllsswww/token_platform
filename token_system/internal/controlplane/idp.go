package controlplane

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type idpDTO struct {
	ID         int64                `json:"id"`
	Name       string               `json:"name"`
	Type       string               `json:"type"`
	Issuer     string               `json:"issuer,omitempty"`
	ClientID   string               `json:"client_id,omitempty"`
	Status     string               `json:"status"`
	HasSecret  bool                 `json:"has_secret"`
	Extra      json.RawMessage      `json:"extra,omitempty"`
	RoleMaps   []store.AuthIdPRoleMap `json:"role_maps"`
	CreatedAt  string               `json:"created_at"`
	UpdatedAt  string               `json:"updated_at"`
}

type idpWrite struct {
	Name       string                 `json:"name"`
	Type       string                 `json:"type"`
	Issuer     string                 `json:"issuer"`
	ClientID   string                 `json:"client_id"`
	Secret     string                 `json:"client_secret"`
	Status     string                 `json:"status"`
	Extra      json.RawMessage        `json:"extra"`
	RoleMaps   []store.AuthIdPRoleMap `json:"role_maps"`
}

func (s *Server) toIdPDTO(in store.AuthIdP, maps []store.AuthIdPRoleMap) idpDTO {
	if maps == nil {
		maps = []store.AuthIdPRoleMap{}
	}
	return idpDTO{
		ID:        in.ID,
		Name:      in.Name,
		Type:      in.Type,
		Issuer:    in.Issuer,
		ClientID:  in.ClientID,
		Status:    in.Status,
		HasSecret: in.ClientSecretRef != "",
		Extra:     in.Extra,
		RoleMaps:  maps,
		CreatedAt: in.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt: in.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func (s *Server) loadIdPDTO(id int64) (idpDTO, error) {
	item, err := s.Store.GetIdP(id)
	if err != nil {
		return idpDTO{}, err
	}
	maps, err := s.Store.ListIdPRoleMapsDetailed(id)
	if err != nil {
		return idpDTO{}, err
	}
	return s.toIdPDTO(item, maps), nil
}

func (s *Server) listIdPs(c *gin.Context) {
	items, err := s.Store.ListIdPs()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]idpDTO, 0, len(items))
	for _, it := range items {
		maps, err := s.Store.ListIdPRoleMapsDetailed(it.ID)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		out = append(out, s.toIdPDTO(it, maps))
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) getIdP(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	dto, err := s.loadIdPDTO(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	c.JSON(http.StatusOK, dto)
}

func (s *Server) createIdP(c *gin.Context) {
	var in idpWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	row, err := s.buildIdP(in, store.AuthIdP{}, true)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Store.CreateIdP(row)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "name already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Store.ReplaceIdPRoleMaps(id, in.RoleMaps); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	dto, err := s.loadIdPDTO(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, dto)
}

func (s *Server) updateIdP(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetIdP(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	var in idpWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	row, err := s.buildIdP(in, cur, false)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	row.ID = id
	if err := s.Store.UpdateIdP(row); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "name already exists")
			return
		}
		notFoundOr500(c, err)
		return
	}
	if in.RoleMaps != nil {
		if err := s.Store.ReplaceIdPRoleMaps(id, in.RoleMaps); err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	dto, err := s.loadIdPDTO(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, dto)
}

func (s *Server) deleteIdP(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteIdP(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) buildIdP(in idpWrite, cur store.AuthIdP, creating bool) (store.AuthIdP, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.AuthIdP{}, errors.New("name is required")
	}
	typ := strings.ToLower(strings.TrimSpace(in.Type))
	if typ != "oidc" && typ != "ldap" {
		return store.AuthIdP{}, errors.New("type must be oidc or ldap")
	}
	status := "enabled"
	if in.Status == "disabled" {
		status = "disabled"
	}
	ref := cur.ClientSecretRef
	if strings.TrimSpace(in.Secret) != "" {
		if s.Sealer == nil {
			return store.AuthIdP{}, errors.New("secret sealer unavailable")
		}
		sealed, err := s.Sealer.Seal(strings.TrimSpace(in.Secret))
		if err != nil {
			return store.AuthIdP{}, err
		}
		ref = sealed
	}
	if creating && typ == "oidc" && ref == "" {
		return store.AuthIdP{}, errors.New("client_secret is required")
	}
	issuer := strings.TrimSpace(in.Issuer)
	clientID := strings.TrimSpace(in.ClientID)
	if typ == "oidc" {
		if issuer == "" {
			return store.AuthIdP{}, errors.New("issuer is required")
		}
		if clientID == "" {
			return store.AuthIdP{}, errors.New("client_id is required")
		}
	}
	extra := in.Extra
	if len(extra) == 0 {
		extra = cur.Extra
	}
	return store.AuthIdP{
		Name:            name,
		Type:            typ,
		Issuer:          issuer,
		ClientID:        clientID,
		ClientSecretRef: ref,
		Status:          status,
		Extra:           extra,
	}, nil
}
