package controlplane

import (
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

// Shared paging contract for the console lists (batch 3A).
//
//	GET /…?page=2&page_size=20&q=acme&sort=name&order=desc
//
// A request WITHOUT `page` is answered exactly as before the contract existed
// (the whole list, in its original shape): many pages use these endpoints as
// full dropdown sources. Only a request WITH `page` is paged, and then the body is
// {items, total, page, page_size}. `q`, `sort` and `order` are honoured only on
// a paged request. page_size defaults to 20 and is capped at 100; `sort` is
// checked against a per-list whitelist and falls back to the list's default
// order when unknown.

// pageRequest reads the paging parameters. paged is false when the request has
// no `page`, which means "keep the legacy behaviour".
func pageRequest(c *gin.Context) (q store.PageQuery, paged bool) {
	if _, ok := c.GetQuery("page"); !ok {
		return store.PageQuery{}, false
	}
	page, _ := strconv.Atoi(strings.TrimSpace(c.Query("page")))
	size, _ := strconv.Atoi(strings.TrimSpace(c.Query("page_size")))
	return store.PageQuery{
		Page:     page,
		PageSize: size,
		Q:        c.Query("q"),
		Sort:     c.Query("sort"),
		Order:    c.Query("order"),
	}.Norm(), true
}

// pageJSON writes a paged list body.
func pageJSON(c *gin.Context, status int, items any, total int, p store.PageQuery, extra gin.H) {
	body := gin.H{"items": items, "total": total, "page": p.Page, "page_size": p.PageSize}
	for k, v := range extra {
		body[k] = v
	}
	c.JSON(status, body)
}

func (s *Server) listTenantsPaged(c *gin.Context, p store.PageQuery) {
	var ok bool
	if p.From, p.To, ok = parseCreatedRange(c); !ok {
		return
	}
	var only int64
	if id, scoped := s.scopeTenantID(c); scoped {
		only = id
		if only <= 0 {
			// A scoped session without a tenant must see nothing, not everything.
			pageJSON(c, http.StatusOK, []store.Tenant{}, 0, p, nil)
			return
		}
	}
	// The customer page asks for this. Dropdowns that load every tenant
	// (bills, provisioning) leave it off, so a closed customer can still be picked.
	p.OmitClosed = c.Query("omit_closed") == "1"
	items, total, err := s.Store.ListTenantsPage(p, only)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	views, err := s.decorateTenants(items)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	pageJSON(c, http.StatusOK, views, total, p, nil)
}

func (s *Server) listUsersPaged(c *gin.Context, p store.PageQuery) {
	items, total, err := s.Store.ListAdminUsersPage(p)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.buildUserDTOs(items)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	pageJSON(c, http.StatusOK, out, total, p, nil)
}

func (s *Server) listChannelsPaged(c *gin.Context, p store.PageQuery) {
	items, total, err := s.Store.ListChannelsPage(p)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]channelDTO, 0, len(items))
	for _, ch := range items {
		out = append(out, s.toChannelDTO(ch))
	}
	pageJSON(c, http.StatusOK, out, total, p, nil)
}

func (s *Server) listRoutesPaged(c *gin.Context, p store.PageQuery) {
	items, total, err := s.Store.ListRoutesPage(p)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	pageJSON(c, http.StatusOK, items, total, p, nil)
}

func (s *Server) listComputePoolsPaged(c *gin.Context, p store.PageQuery) {
	items, total, err := s.Store.ListComputePoolsPage(p)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ready := s.computeReady(c)
	cover := s.gpuCoverage(c)
	out := make([]poolDTO, 0, len(items))
	for _, it := range items {
		out = append(out, withCoverage(toPoolDTO(it, ready), cover))
	}
	pageJSON(c, http.StatusOK, out, total, p, gin.H{"node_ready": ready})
}

func (s *Server) listComputeInstancesPaged(c *gin.Context, p store.PageQuery, q store.ComputeInstanceQuery) {
	items, total, err := s.Store.ListComputeInstancesPage(q, p)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]instanceDTO, 0, len(items))
	for _, in := range items {
		out = append(out, toInstanceDTO(in))
	}
	pageJSON(c, http.StatusOK, out, total, p, nil)
}

func (s *Server) listTokensPaged(c *gin.Context, p store.PageQuery, status string, tenantID, owner int64) {
	items, total, err := s.Store.ListTokensPage(status, tenantID, owner, p)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]tokenDTO, 0, len(items))
	for _, tok := range items {
		out = append(out, toTokenDTO(tok, ""))
	}
	pageJSON(c, http.StatusOK, out, total, p, nil)
}
