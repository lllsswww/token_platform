package controlplane

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/catalog"

	"github.com/gin-gonic/gin"
)

func (s *Server) requireCatalog(c *gin.Context) *catalog.Service {
	if s == nil || s.Catalog == nil {
		failCode(c, http.StatusServiceUnavailable, "catalog is not configured", "CATALOG_NOT_CONFIGURED")
		return nil
	}
	return s.Catalog
}

func (s *Server) listSKUs(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	items, err := cat.ListCatalog(c.Request.Context(), c.Query("resource_type"), c.Query("status"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	kind, tenantScoped := portalKind(c)
	out := make([]catalog.SKUDTO, 0, len(items))
	for _, it := range items {
		if tenantScoped {
			if !catalog.VisibleToTenant(it.Status, it.Audience, kind) {
				continue
			}
			it.Refs = nil
		}
		dto := it.ToDTO()
		if tenantScoped {
			dto = dto.ForTenant()
		}
		out = append(out, dto)
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) getSKU(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	item, err := cat.GetSKU(c.Request.Context(), id)
	if err != nil {
		failCatalog(c, err)
		return
	}
	if kind, scoped := portalKind(c); scoped {
		if !catalog.VisibleToTenant(item.Status, item.Audience, kind) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		item.Refs = nil
		c.JSON(http.StatusOK, item.ToDTO().ForTenant())
		return
	}
	c.JSON(http.StatusOK, item.ToDTO())
}

func (s *Server) createSKU(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	var in catalog.SKUWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.CreateSKU(c.Request.Context(), in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusCreated, item.ToDTO())
}

func (s *Server) updateSKU(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in catalog.SKUWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.UpdateSKU(c.Request.Context(), id, in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, item.ToDTO())
}

func (s *Server) deleteSKU(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := cat.DeleteSKU(c.Request.Context(), id); err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) catalogTargets(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	out, err := cat.SaleTargets(c.Request.Context())
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.tenantScoped(c) {
		out = out.ForTenant()
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) previewPlan(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	codes := splitCSV(c.Query("sku_code"))
	bundleID, _ := strconv.ParseInt(c.Query("bundle_id"), 10, 64)
	compose := c.Query("compose") == "1" || c.Query("compose") == "true"
	var bind *catalog.BindToRequest
	if id := strings.TrimSpace(c.Query("bind_to")); id != "" {
		buyer := int64(0)
		if tid, scoped := s.scopeTenantID(c); scoped {
			buyer = tid
		} else if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
			buyer, _ = strconv.ParseInt(raw, 10, 64)
			if s.denyIfOutsideScope(c, buyer) {
				return
			}
		}
		bind = &catalog.BindToRequest{
			OrderNo:          "preview",
			AnchorInstanceID: id,
			BuyerTenantID:    buyer,
			RequestedCluster: c.Query("cluster_ref"),
			Now:              time.Now(),
		}
	}
	plan, _, err := cat.PreviewPlanBound(c.Request.Context(), codes, nil, bundleID, compose, bind)
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.tenantScoped(c) {
		plan = catalog.ScrubPlanForTenant(plan)
	}
	c.JSON(http.StatusOK, gin.H{"items": plan})
}

func (s *Server) listBundleScenarios(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	all := c.Query("all") == "1"
	if all {
		ident, ok := identityFrom(c)
		if !ok || !ident.Has("bundle.write") {
			all = false
		}
	}
	items, err := cat.ListScenarios(c.Request.Context(), all)
	if err != nil {
		failCatalog(c, err)
		return
	}
	out := make([]catalog.ScenarioDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.ToDTO())
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) createBundleScenario(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	var in catalog.ScenarioWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.CreateScenario(c.Request.Context(), in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusCreated, item.ToDTO())
}

func (s *Server) updateBundleScenario(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	var in catalog.ScenarioWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.UpdateScenario(c.Request.Context(), c.Param("code"), in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, item.ToDTO())
}

func (s *Server) listBundles(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	items, err := cat.ListBundles(c.Request.Context())
	if err != nil {
		failCatalog(c, err)
		return
	}
	kind, tenantScoped := portalKind(c)
	audienceBySKU := map[int64]string{}
	if tenantScoped {
		skus, err := cat.Store.ListSKUs(c.Request.Context(), "", "")
		if err != nil {
			failCatalog(c, err)
			return
		}
		for _, sku := range skus {
			audienceBySKU[sku.ID] = sku.Audience
		}
	}
	out := make([]catalog.BundleDTO, 0, len(items))
	for _, it := range items {
		if tenantScoped {
			if it.Status != catalog.StatusOnSale {
				continue
			}
			keep := true
			for _, item := range it.Items {
				if !catalog.VisibleToTenant(catalog.StatusOnSale, audienceBySKU[item.SKUID], kind) {
					keep = false
					break
				}
			}
			if !keep {
				continue
			}
		}
		out = append(out, it.ToDTO())
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) getBundle(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	item, err := cat.Store.GetBundle(c.Request.Context(), id)
	if err != nil {
		failCatalog(c, err)
		return
	}
	if kind, scoped := portalKind(c); scoped {
		if item.Status != catalog.StatusOnSale {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		skus, err := cat.Store.ListSKUs(c.Request.Context(), "", "")
		if err != nil {
			failCatalog(c, err)
			return
		}
		audienceBySKU := map[int64]string{}
		for _, sku := range skus {
			audienceBySKU[sku.ID] = sku.Audience
		}
		for _, part := range item.Items {
			if !catalog.VisibleToTenant(catalog.StatusOnSale, audienceBySKU[part.SKUID], kind) {
				fail(c, http.StatusNotFound, "not found")
				return
			}
		}
	}
	c.JSON(http.StatusOK, item.ToDTO())
}

func (s *Server) createBundle(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	var in catalog.BundleWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.CreateBundle(c.Request.Context(), in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusCreated, item.ToDTO())
}

func (s *Server) updateBundle(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in catalog.BundleWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.UpdateBundle(c.Request.Context(), id, in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, item.ToDTO())
}

func (s *Server) listSKUMappings(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	items, err := cat.ListMappings(c.Request.Context())
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createSKUMapping(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	var in catalog.MappingWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.CreateMapping(c.Request.Context(), in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (s *Server) updateSKUMapping(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in catalog.MappingWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := cat.UpdateMapping(c.Request.Context(), id, in)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Server) listProvisioning(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	f := catalog.ListFilter{
		Status: strings.TrimSpace(c.Query("status")),
		Query:  strings.TrimSpace(c.Query("q")),
	}
	f.Page, _ = strconv.Atoi(c.Query("page"))
	f.PageSize, _ = strconv.Atoi(c.Query("page_size"))
	var ok bool
	if f.From, f.To, ok = parseCreatedRange(c); !ok {
		return
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		f.TenantID = id
	} else if raw := c.Query("tenant_id"); raw != "" {
		f.TenantID, _ = strconv.ParseInt(raw, 10, 64)
		if s.denyIfOutsideScope(c, f.TenantID) {
			return
		}
	}
	items, total, err := cat.Store.ListJobs(c.Request.Context(), f)
	if err != nil {
		failCatalog(c, err)
		return
	}
	out := make([]catalog.JobDTO, 0, len(items))
	for _, it := range items {
		out = append(out, s.jobOut(c, it))
	}
	pageSize, _ := f.LimitOffset()
	page := f.Page
	if page < 1 {
		page = 1
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "total": total, "page": page, "page_size": pageSize})
}

// parseJobTime reads an optional time filter. It takes RFC 3339 or a plain
// date (server local time); an upper bound given as a date covers that whole
// day. A value that does not parse is a 400, never silently ignored.
func parseJobTime(c *gin.Context, key string, upper bool) (time.Time, bool) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return time.Time{}, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	if d, err := time.ParseInLocation("2006-01-02", raw, time.Local); err == nil {
		if upper {
			d = d.AddDate(0, 0, 1)
		}
		return d, true
	}
	failCode(c, http.StatusBadRequest, "时间格式不正确："+key, "INVALID_FILTER")
	return time.Time{}, false
}

// parseCreatedRange reads the optional `from` / `to` pair that the list
// endpoints accept for a creation-time window (also used by the CSV export on
// the console). The window is half open, [from, to): `to` is exclusive, and a
// plain date as `to` already means "up to the end of that day". A bad value or
// an empty or inverted window is a 400, never silently ignored. The response
// has been written when ok is false.
func parseCreatedRange(c *gin.Context) (from, to time.Time, ok bool) {
	if from, ok = parseJobTime(c, "from", false); !ok {
		return time.Time{}, time.Time{}, false
	}
	if to, ok = parseJobTime(c, "to", true); !ok {
		return time.Time{}, time.Time{}, false
	}
	if !from.IsZero() && !to.IsZero() && !to.After(from) {
		failCode(c, http.StatusBadRequest, "结束时间必须晚于开始时间", "INVALID_FILTER")
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

// provisioningStats counts jobs per status over everything the caller may see:
// the whole table for the platform, the own tenant for a tenant session.
func (s *Server) provisioningStats(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	var tenantID int64
	if id, scoped := s.scopeTenantID(c); scoped {
		if id <= 0 { // a tenant session must never fall through to "all tenants"
			abortJSON(c, http.StatusForbidden, "outside data scope")
			return
		}
		tenantID = id
	}
	out, err := cat.Store.JobStats(c.Request.Context(), tenantID)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) getProvisioning(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	item, err := cat.Store.GetJob(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.denyIfOutsideScope(c, item.TenantID) {
		return
	}
	steps, err := cat.Store.ListSteps(c.Request.Context(), item.ProvisioningID)
	if err != nil {
		failCatalog(c, err)
		return
	}
	item.Steps = steps
	c.JSON(http.StatusOK, s.jobOut(c, item))
}

func (s *Server) retryProvisioning(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	cur, err := cat.Store.GetJob(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.denyIfOutsideScope(c, cur.TenantID) {
		return
	}
	item, err := cat.Retry(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, s.jobOut(c, item))
}

func (s *Server) releaseProvisioning(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	job, err := cat.Store.GetJob(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.denyIfOutsideScope(c, job.TenantID) {
		return
	}
	peers, err := cat.Store.ListInstancesByProvisioning(c.Request.Context(), job.ProvisioningID)
	if err != nil {
		failCatalog(c, err)
		return
	}
	target := ""
	for _, p := range peers {
		if p.Status != catalog.InstReleased {
			target = p.InstanceID
			break
		}
	}
	if target == "" {
		c.JSON(http.StatusOK, s.jobOut(c, job))
		return
	}
	if _, err := cat.ReleaseInstance(c.Request.Context(), target); err != nil {
		failCatalog(c, err)
		return
	}
	out, err := cat.Store.GetJob(c.Request.Context(), job.ProvisioningID)
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, s.jobOut(c, out))
}

func (s *Server) listResources(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	f := catalog.ListFilter{
		Status:       strings.TrimSpace(c.Query("status")),
		ResourceType: strings.TrimSpace(c.Query("resource_type")),
		SKUCode:      strings.TrimSpace(c.Query("sku_code")),
		Cluster:      strings.TrimSpace(c.Query("cluster")),
		Query:        strings.TrimSpace(c.Query("q")),
	}
	f.Page, _ = strconv.Atoi(c.Query("page"))
	f.PageSize, _ = strconv.Atoi(c.Query("page_size"))
	var ok bool
	if f.From, f.To, ok = parseCreatedRange(c); !ok {
		return
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		f.TenantID = id
		// Filtering by cluster would tell a tenant which cluster names exist.
		f.Cluster = ""
	} else if raw := c.Query("tenant_id"); raw != "" {
		f.TenantID, _ = strconv.ParseInt(raw, 10, 64)
		if s.denyIfOutsideScope(c, f.TenantID) {
			return
		}
	}
	items, total, err := cat.Store.ListInstances(c.Request.Context(), f)
	if err != nil {
		failCatalog(c, err)
		return
	}
	out := make([]catalog.InstanceDTO, 0, len(items))
	for _, it := range items {
		out = append(out, s.instanceOut(c, it))
	}
	pageSize, _ := f.LimitOffset()
	page := f.Page
	if page < 1 {
		page = 1
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "total": total, "page": page, "page_size": pageSize})
}

func (s *Server) getResource(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	item, err := cat.Store.GetInstance(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.denyIfOutsideScope(c, item.TenantID) {
		return
	}
	c.JSON(http.StatusOK, s.instanceOut(c, item))
}

func (s *Server) releaseResource(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	cur, err := cat.Store.GetInstance(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.denyIfOutsideScope(c, cur.TenantID) {
		return
	}
	item, err := cat.ReleaseInstance(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	c.JSON(http.StatusOK, s.instanceOut(c, item))
}

// jobOut and instanceOut are the DTOs a caller may read: tenants get them
// without cluster or node names (internal/redact), the platform gets all of it.
func (s *Server) jobOut(c *gin.Context, j catalog.Job) catalog.JobDTO {
	dto := j.ToDTO()
	if s.tenantScoped(c) {
		return dto.ForTenant()
	}
	return dto
}

func (s *Server) instanceOut(c *gin.Context, i catalog.Instance) catalog.InstanceDTO {
	dto := i.ToDTO()
	if s.tenantScoped(c) {
		return dto.ForTenant()
	}
	return dto
}

func failCatalog(c *gin.Context, err error) {
	status, code, msg := catalog.MapError(err)
	failErrCode(c, status, msg, code)
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
