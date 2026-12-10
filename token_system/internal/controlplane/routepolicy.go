package controlplane

import (
	"errors"
	"net/http"
	"strings"

	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type routePolicyWrite struct {
	Scope            string  `json:"scope"`
	TenantID         *int64  `json:"tenant_id"`
	PublicModel      *string `json:"public_model"`
	FailoverAttempts *int    `json:"failover_attempts"`
	Sticky           *string `json:"sticky"`
	Cache            *string `json:"cache"`
	Status           string  `json:"status"`
}

func (s *Server) processPolicy() routing.ProcessPolicy {
	attempts := 1
	sticky := "off"
	cache := "off"
	if s != nil {
		if s.FailoverMaxAttempts >= 1 && s.FailoverMaxAttempts <= 3 {
			attempts = s.FailoverMaxAttempts
		}
		if s.StickyRoute == "user" {
			sticky = "user"
		}
		if s.ResponseCacheMode == "exact" {
			cache = "exact"
		}
	}
	return routing.ProcessPolicy{Attempts: attempts, Sticky: sticky, Cache: cache}
}

func validateRoutePolicy(in routePolicyWrite, proc routing.ProcessPolicy) (store.RoutePolicy, error) {
	scope := strings.TrimSpace(in.Scope)
	tenantID := int64(0)
	if in.TenantID != nil {
		tenantID = *in.TenantID
	}
	model := ""
	if in.PublicModel != nil {
		model = strings.TrimSpace(*in.PublicModel)
	}
	switch scope {
	case "model":
		if tenantID != 0 {
			return store.RoutePolicy{}, errors.New("model 范围不能填写租户")
		}
		if model == "" {
			return store.RoutePolicy{}, errors.New("model 范围必须填写对外模型")
		}
	case "tenant":
		if tenantID <= 0 {
			return store.RoutePolicy{}, errors.New("tenant 范围必须填写租户")
		}
		if model != "" {
			return store.RoutePolicy{}, errors.New("tenant 范围不能填写对外模型")
		}
	case "tenant_model":
		if tenantID <= 0 || model == "" {
			return store.RoutePolicy{}, errors.New("tenant_model 范围必须同时填写租户和对外模型")
		}
	default:
		return store.RoutePolicy{}, errors.New("scope 只能是 model、tenant 或 tenant_model")
	}
	if in.FailoverAttempts != nil {
		n := *in.FailoverAttempts
		if n < 1 || n > 3 || n > proc.Attempts {
			return store.RoutePolicy{}, errors.New("尝试次数只能收紧到不超过进程上限的 1、2 或 3")
		}
	}
	sticky := ""
	if in.Sticky != nil {
		sticky = strings.TrimSpace(*in.Sticky)
	}
	if sticky != "" && sticky != "off" {
		return store.RoutePolicy{}, errors.New("粘滞只能留空或收紧为 off")
	}
	cache := ""
	if in.Cache != nil {
		cache = strings.TrimSpace(*in.Cache)
	}
	if cache != "" && cache != "off" {
		return store.RoutePolicy{}, errors.New("缓存只能留空或收紧为 off")
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "enabled"
	}
	if status != "enabled" && status != "disabled" {
		return store.RoutePolicy{}, errors.New("status 只能是 enabled 或 disabled")
	}
	return store.RoutePolicy{
		Scope:            scope,
		TenantID:         tenantID,
		PublicModel:      model,
		FailoverAttempts: in.FailoverAttempts,
		Sticky:           sticky,
		Cache:            cache,
		Status:           status,
	}, nil
}

func (s *Server) listRoutePolicies(c *gin.Context) {
	items, err := s.Store.ListRoutePolicies()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.RoutePolicy{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createRoutePolicy(c *gin.Context) {
	var in routePolicyWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	row, err := validateRoutePolicy(in, s.processPolicy())
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Store.CreateRoutePolicy(row)
	if err != nil {
		if strings.Contains(err.Error(), "already exists") {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	got, err := s.Store.GetRoutePolicy(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, got)
}

func (s *Server) updateRoutePolicy(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetRoutePolicy(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in routePolicyWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	row, err := validateRoutePolicy(in, s.processPolicy())
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	row.ID = id
	if err := s.Store.UpdateRoutePolicy(row); err != nil {
		if strings.Contains(err.Error(), "already exists") {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		notFoundOr500(c, err)
		return
	}
	got, err := s.Store.GetRoutePolicy(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, got)
}

func (s *Server) deleteRoutePolicy(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteRoutePolicy(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func policiesForSnapshot(rows []store.RoutePolicy) []snapshot.RoutePolicy {
	out := make([]snapshot.RoutePolicy, 0, len(rows))
	for _, row := range rows {
		if row.Status != "enabled" {
			continue
		}
		out = append(out, snapshot.RoutePolicy{
			Scope:            row.Scope,
			TenantID:         row.TenantID,
			PublicModel:      row.PublicModel,
			FailoverAttempts: row.FailoverAttempts,
			Sticky:           row.Sticky,
			Cache:            row.Cache,
		})
	}
	return out
}
