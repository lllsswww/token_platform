package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"token_system/internal/admission"
	"token_system/internal/auth"
	"token_system/internal/secret"
	"token_system/internal/snapshot"
	"token_system/internal/store"
	"token_system/internal/tokenstore"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	Store        *store.Store
	Sealer       secret.Sealer
	WebDist      string
	Tokens       *tokenstore.Invalidator
	Auth         auth.Provider
	Sessions     auth.SessionStore
	Redis        *redis.Client
	LimitCombine string
}

func (s *Server) Engine() *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(cors)

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/internal/v1/config/snapshot", s.getSnapshot)
	r.GET("/internal/v1/tokens/by-hash/:hash", s.lookupTokenByHash)
	r.POST("/internal/v1/tokens/:id/touch", s.touchToken)

	api := r.Group("/api/v1")
	api.POST("/auth/login", s.login)
	api.POST("/auth/logout", s.logout)

	priv := r.Group("/api/v1")
	priv.Use(s.requireLogin())
	{
		priv.GET("/auth/me", s.me)

		priv.GET("/channels", s.requireCap("channel.read"), s.listChannels)
		priv.POST("/channels", s.requireCap("channel.write"), s.createChannel)
		priv.GET("/channels/:id", s.requireCap("channel.read"), s.getChannel)
		priv.PUT("/channels/:id", s.requireCap("channel.write"), s.updateChannel)
		priv.DELETE("/channels/:id", s.requireCap("channel.write"), s.deleteChannel)

		priv.GET("/routes", s.requireCap("route.read"), s.listRoutes)
		priv.POST("/routes", s.requireCap("route.write"), s.createRoute)
		priv.GET("/routes/:id", s.requireCap("route.read"), s.getRoute)
		priv.PUT("/routes/:id", s.requireCap("route.write"), s.updateRoute)
		priv.DELETE("/routes/:id", s.requireCap("route.write"), s.deleteRoute)

		priv.GET("/tenants", s.requireCap("tenant.read"), s.listTenants)
		priv.POST("/tenants", s.requireCap("tenant.write"), s.createTenant)
		priv.GET("/tenants/:id", s.requireCap("tenant.read"), s.getTenant)
		priv.PUT("/tenants/:id", s.requireCap("tenant.write"), s.updateTenant)

		priv.GET("/tokens", s.requireCap("token.read"), s.listTokens)
		priv.POST("/tokens", s.requireCap("token.issue"), s.createToken)
		priv.POST("/tokens/:id/revoke", s.requireCap("token.revoke"), s.revokeToken)

		priv.GET("/iam/users", s.requireCap("iam.read"), s.listUsers)
		priv.POST("/iam/users", s.requireCap("iam.write"), s.createUser)
		priv.PUT("/iam/users/:id", s.requireCap("iam.write"), s.updateUser)
		priv.GET("/iam/roles", s.requireAny("iam.read", "iam.write"), s.listRoles)
		priv.POST("/iam/roles", s.requireCap("iam.write"), s.createRole)
		priv.DELETE("/iam/roles/:id", s.requireCap("iam.write"), s.deleteRole)
		priv.GET("/iam/capabilities", s.requireAny("iam.read", "iam.write"), s.listCapabilities)
		priv.GET("/iam/roles/:id/capabilities", s.requireAny("iam.read", "iam.write"), s.getRoleCapabilities)
		priv.PUT("/iam/roles/:id/capabilities", s.requireCap("iam.write"), s.putRoleCapabilities)

		priv.GET("/admission/meta", s.requireAny("ratelimit.read", "quota.read"), s.admissionMeta)
		priv.GET("/counters", s.requireAny("ratelimit.read", "quota.read"), s.getCounters)

		priv.GET("/rate-limits", s.requireCap("ratelimit.read"), s.listRateLimits)
		priv.POST("/rate-limits", s.requireCap("ratelimit.write"), s.createRateLimit)
		priv.PUT("/rate-limits/:id", s.requireCap("ratelimit.write"), s.updateRateLimit)
		priv.DELETE("/rate-limits/:id", s.requireCap("ratelimit.write"), s.deleteRateLimit)

		priv.GET("/quotas", s.requireCap("quota.read"), s.listQuotas)
		priv.POST("/quotas", s.requireCap("quota.write"), s.createQuota)
		priv.PUT("/quotas/:id", s.requireCap("quota.write"), s.updateQuota)
		priv.DELETE("/quotas/:id", s.requireCap("quota.write"), s.deleteQuota)
	}

	if s.WebDist != "" {
		assets := filepath.Join(s.WebDist, "assets")
		r.Static("/assets", assets)
		r.NoRoute(func(c *gin.Context) {
			p := c.Request.URL.Path
			if strings.HasPrefix(p, "/api") || strings.HasPrefix(p, "/internal") {
				c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
				return
			}
			c.File(filepath.Join(s.WebDist, "index.html"))
		})
	}
	return r
}

func cors(c *gin.Context) {
	origin := c.GetHeader("Origin")
	switch origin {
	case "http://127.0.0.1:5173", "http://localhost:5173":
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Access-Control-Allow-Credentials", "true")
	default:
		c.Header("Access-Control-Allow-Origin", "*")
	}
	c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id")
	c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	c.Header("Access-Control-Expose-Headers", "X-Request-Id, X-Target-Channel")
	if c.Request.Method == http.MethodOptions {
		c.AbortWithStatus(http.StatusNoContent)
		return
	}
	c.Next()
}

type channelDTO struct {
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	BaseURL        string            `json:"base_url"`
	Status         string            `json:"status"`
	ExtraHeaders   map[string]string `json:"extra_headers,omitempty"`
	ChannelType    string            `json:"channel_type"`
	HasCredential  bool              `json:"has_credential"`
	CredentialMask string            `json:"credential_mask"`
	CreatedAt      string            `json:"created_at"`
	UpdatedAt      string            `json:"updated_at"`
}

type channelWrite struct {
	Name         string            `json:"name"`
	BaseURL      string            `json:"base_url"`
	Credential   string            `json:"credential"`
	Status       string            `json:"status"`
	ExtraHeaders map[string]string `json:"extra_headers"`
	ChannelType  string            `json:"channel_type"`
}

type routeWrite struct {
	PublicModel   string `json:"public_model"`
	ChannelID     int64  `json:"channel_id"`
	UpstreamModel string `json:"upstream_model"`
	Status        string `json:"status"`
}

func toChannelDTO(ch store.Channel) channelDTO {
	return channelDTO{
		ID:             ch.ID,
		Name:           ch.Name,
		BaseURL:        ch.BaseURL,
		Status:         ch.Status,
		ExtraHeaders:   ch.ExtraHeaders,
		ChannelType:    ch.ChannelType,
		HasCredential:  ch.CredentialRef != "",
		CredentialMask: "••••••••",
		CreatedAt:      ch.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:      ch.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func (s *Server) listChannels(c *gin.Context) {
	items, err := s.Store.ListChannels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]channelDTO, 0, len(items))
	for _, ch := range items {
		out = append(out, toChannelDTO(ch))
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) getChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ch, err := s.Store.GetChannel(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	c.JSON(http.StatusOK, toChannelDTO(ch))
}

func (s *Server) createChannel(c *gin.Context) {
	var in channelWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validateChannel(in, true); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ref, err := s.Sealer.Seal(in.Credential)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Store.CreateChannel(store.Channel{
		Name:          strings.TrimSpace(in.Name),
		BaseURL:       strings.TrimRight(strings.TrimSpace(in.BaseURL), "/"),
		CredentialRef: ref,
		Status:        normalizeStatus(in.Status),
		ExtraHeaders:  in.ExtraHeaders,
		ChannelType:   normalizeType(in.ChannelType),
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ch, err := s.Store.GetChannel(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, toChannelDTO(ch))
}

func (s *Server) updateChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetChannel(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in channelWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validateChannel(in, false); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ch := store.Channel{
		ID:           id,
		Name:         strings.TrimSpace(in.Name),
		BaseURL:      strings.TrimRight(strings.TrimSpace(in.BaseURL), "/"),
		Status:       normalizeStatus(in.Status),
		ExtraHeaders: in.ExtraHeaders,
		ChannelType:  normalizeType(in.ChannelType),
	}
	updateCred := strings.TrimSpace(in.Credential) != ""
	if updateCred {
		ref, err := s.Sealer.Seal(in.Credential)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		ch.CredentialRef = ref
	}
	if err := s.Store.UpdateChannel(ch, updateCred); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetChannel(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, toChannelDTO(out))
}

func (s *Server) deleteChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteChannel(id); err != nil {
		if strings.Contains(err.Error(), "route") {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) listRoutes(c *gin.Context) {
	items, err := s.Store.ListRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) getRoute(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	m, err := s.Store.GetRoute(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (s *Server) createRoute(c *gin.Context) {
	var in routeWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validateRoute(in); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Store.GetChannel(in.ChannelID); err != nil {
		notFoundOr500(c, err)
		return
	}
	id, err := s.Store.CreateRoute(store.ModelRoute{
		PublicModel:   strings.TrimSpace(in.PublicModel),
		ChannelID:     in.ChannelID,
		UpstreamModel: strings.TrimSpace(in.UpstreamModel),
		Status:        normalizeStatus(in.Status),
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	m, err := s.Store.GetRoute(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, m)
}

func (s *Server) updateRoute(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetRoute(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in routeWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validateRoute(in); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Store.GetChannel(in.ChannelID); err != nil {
		notFoundOr500(c, err)
		return
	}
	err := s.Store.UpdateRoute(store.ModelRoute{
		ID:            id,
		PublicModel:   strings.TrimSpace(in.PublicModel),
		ChannelID:     in.ChannelID,
		UpstreamModel: strings.TrimSpace(in.UpstreamModel),
		Status:        normalizeStatus(in.Status),
	})
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	m, err := s.Store.GetRoute(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, m)
}

func (s *Server) deleteRoute(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteRoute(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) getSnapshot(c *gin.Context) {
	rows, version, err := s.Store.LoadEnabledRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	rates, err := s.Store.ListEnabledRateLimits()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	quotas, err := s.Store.ListEnabledQuotas()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	snap := snapshot.Snapshot{
		Version:      version,
		Routes:       map[string][]snapshot.RouteTarget{},
		RateLimits:   make([]snapshot.RateLimitRule, 0, len(rates)),
		Quotas:       make([]snapshot.QuotaRule, 0, len(quotas)),
		LimitCombine: admission.NormalizeCombine(s.LimitCombine),
	}
	for _, row := range rows {
		snap.Routes[row.PublicModel] = append(snap.Routes[row.PublicModel], snapshot.RouteTarget{
			ChannelID:     row.ChannelID,
			UpstreamModel: row.UpstreamModel,
			BaseURL:       row.BaseURL,
			CredentialRef: row.CredentialRef,
			ExtraHeaders:  row.ExtraHeaders,
			ChannelType:   row.ChannelType,
		})
	}
	for _, p := range rates {
		snap.RateLimits = append(snap.RateLimits, snapshot.RateLimitRule{
			Scope:     p.Scope,
			ScopeID:   p.ScopeID,
			Metric:    p.Metric,
			Threshold: p.Threshold,
		})
	}
	for _, p := range quotas {
		snap.Quotas = append(snap.Quotas, snapshot.QuotaRule{
			Scope:      p.Scope,
			ScopeID:    p.ScopeID,
			Period:     p.Period,
			LimitValue: p.LimitValue,
		})
	}
	c.JSON(http.StatusOK, snap)
}

func pathID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"error": msg})
}

func notFoundOr500(c *gin.Context, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	fail(c, http.StatusInternalServerError, err.Error())
}

func validateChannel(in channelWrite, requireCred bool) error {
	if strings.TrimSpace(in.Name) == "" {
		return errors.New("name is required")
	}
	u := strings.TrimSpace(in.BaseURL)
	if u == "" {
		return errors.New("base_url is required")
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return errors.New("base_url must start with http:// or https://")
	}
	if requireCred && strings.TrimSpace(in.Credential) == "" {
		return errors.New("credential is required")
	}
	if in.Status != "" && in.Status != "enabled" && in.Status != "disabled" {
		return errors.New("status must be enabled or disabled")
	}
	if in.ChannelType != "" && in.ChannelType != "openai_compat" && in.ChannelType != "self_hosted" && in.ChannelType != "custom" {
		return errors.New("channel_type must be openai_compat, self_hosted or custom")
	}
	return nil
}

func validateRoute(in routeWrite) error {
	if strings.TrimSpace(in.PublicModel) == "" {
		return errors.New("public_model is required")
	}
	if in.ChannelID <= 0 {
		return errors.New("channel_id is required")
	}
	if strings.TrimSpace(in.UpstreamModel) == "" {
		return errors.New("upstream_model is required")
	}
	if in.Status != "" && in.Status != "enabled" && in.Status != "disabled" {
		return errors.New("status must be enabled or disabled")
	}
	return nil
}

func normalizeStatus(s string) string {
	if s == "disabled" {
		return "disabled"
	}
	return "enabled"
}

func normalizeType(s string) string {
	switch s {
	case "self_hosted", "custom":
		return s
	default:
		return "openai_compat"
	}
}
