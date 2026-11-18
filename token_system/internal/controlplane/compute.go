package controlplane

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/compute"
	"token_system/internal/inventory"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type poolDTO struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	ClusterRef string `json:"cluster_ref"`
	GPUType    string `json:"gpu_type"`
	Capacity   int    `json:"capacity"`
	Used       int    `json:"used"`
	Available  int    `json:"available"`
	IdleTTLSec int    `json:"idle_ttl_sec"`
	Status     string `json:"status"`
	NodeReady  bool   `json:"node_ready"`
	// Reported is true when GPU cards of this pool's cluster and model have
	// ever been reported. Such a pool's capacity is overwritten by every GPU
	// report (inventory reconcilePools), so a hand-typed capacity does not stick.
	// ReportedAt is the newest observation time (RFC3339, UTC).
	Reported   bool   `json:"reported"`
	ReportedAt string `json:"reported_at,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type instanceDTO struct {
	InstanceID string `json:"instance_id"`
	PoolID     int64  `json:"pool_id"`
	PoolName   string `json:"pool_name"`
	GPUType    string `json:"gpu_type"`
	Model      string `json:"model"`
	Status     string `json:"status"`
	GPUCount   int    `json:"gpu_count"`
	StartedAt  string `json:"started_at,omitempty"`
	ReleasedAt string `json:"released_at,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type poolWrite struct {
	Name       string `json:"name"`
	ClusterRef string `json:"cluster_ref"`
	GPUType    string `json:"gpu_type"`
	Capacity   int    `json:"capacity"`
	IdleTTLSec int    `json:"idle_ttl_sec"`
	Status     string `json:"status"`
}

func (s *Server) listComputePools(c *gin.Context) {
	if p, paged := pageRequest(c); paged {
		s.listComputePoolsPaged(c, p)
		return
	}
	items, err := s.Store.ListComputePools()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ready := s.computeReady(c)
	cover := s.gpuCoverage(c)
	out := make([]poolDTO, 0, len(items))
	for _, p := range items {
		out = append(out, withCoverage(toPoolDTO(p, ready), cover))
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "node_ready": ready})
}

// gpuCoverage loads which (cluster, model) pairs have GPU reports. A failure
// is logged and treated as "none reported": listing pools must keep working
// when the inventory tables cannot be read.
func (s *Server) gpuCoverage(c *gin.Context) map[string]time.Time {
	book := s.inventoryBook()
	if book == nil {
		return nil
	}
	cover, err := book.GPUCoverage(c.Request.Context())
	if err != nil {
		log.Printf("compute pools: gpu coverage unavailable request_id=%s: %v", requestID(c), err)
		return nil
	}
	return cover
}

func withCoverage(d poolDTO, cover map[string]time.Time) poolDTO {
	if at, ok := cover[inventory.CoverageKey(d.ClusterRef, d.GPUType)]; ok {
		d.Reported = true
		d.ReportedAt = at.UTC().Format(time.RFC3339)
	}
	return d
}

func (s *Server) createComputePool(c *gin.Context) {
	var in poolWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validatePool(in, true); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Store.CreateComputePool(store.ComputePool{
		Name:       strings.TrimSpace(in.Name),
		ClusterRef: strings.TrimSpace(in.ClusterRef),
		GPUType:    strings.TrimSpace(in.GPUType),
		Capacity:   in.Capacity,
		IdleTTLSec: in.IdleTTLSec,
		Status:     store.NormalizePoolStatus(in.Status),
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	p, err := s.Store.GetComputePool(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, withCoverage(toPoolDTO(p, s.computeReady(c)), s.gpuCoverage(c)))
}

func (s *Server) updateComputePool(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetComputePool(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	var in poolWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := validatePool(in, false); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	next := poolFromWrite(id, in)
	if poolUnchanged(cur, next) {
		// Same persisted values: do not bump the row and do not write an audit line.
		c.Set(ctxAuditSkip, true)
		c.JSON(http.StatusOK, withCoverage(toPoolDTO(cur, s.computeReady(c)), s.gpuCoverage(c)))
		return
	}
	auditCapture(c, poolAuditDocOf(cur), nil)
	if err := s.Store.UpdateComputePool(next); err != nil {
		notFoundOr500(c, err)
		return
	}
	p, err := s.Store.GetComputePool(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	auditCapture(c, nil, poolAuditDocOf(p))
	c.JSON(http.StatusOK, withCoverage(toPoolDTO(p, s.computeReady(c)), s.gpuCoverage(c)))
}

// poolFromWrite is the row an update would persist. Text is trimmed and an
// empty status becomes active, the same normalization as the UPDATE itself.
func poolFromWrite(id int64, in poolWrite) store.ComputePool {
	return store.ComputePool{
		ID:         id,
		Name:       strings.TrimSpace(in.Name),
		ClusterRef: strings.TrimSpace(in.ClusterRef),
		GPUType:    strings.TrimSpace(in.GPUType),
		Capacity:   in.Capacity,
		IdleTTLSec: in.IdleTTLSec,
		Status:     store.NormalizePoolStatus(in.Status),
	}
}

// poolUnchanged reports whether the update would store the same values.
func poolUnchanged(cur, next store.ComputePool) bool {
	return cur.Name == next.Name &&
		cur.ClusterRef == next.ClusterRef &&
		cur.GPUType == next.GPUType &&
		cur.Capacity == next.Capacity &&
		cur.IdleTTLSec == next.IdleTTLSec &&
		cur.Status == next.Status
}

// poolAuditDoc is the before/after body of compute.pool.update. It keeps the
// writable fields so a capacity or status change is visible on its own.
type poolAuditDoc struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	ClusterRef string `json:"cluster_ref"`
	GPUType    string `json:"gpu_type"`
	Capacity   int    `json:"capacity"`
	IdleTTLSec int    `json:"idle_ttl_sec"`
	Status     string `json:"status"`
}

func poolAuditDocOf(p store.ComputePool) poolAuditDoc {
	return poolAuditDoc{
		ID:         p.ID,
		Name:       p.Name,
		ClusterRef: p.ClusterRef,
		GPUType:    p.GPUType,
		Capacity:   p.Capacity,
		IdleTTLSec: p.IdleTTLSec,
		Status:     p.Status,
	}
}

func (s *Server) listComputeInstances(c *gin.Context) {
	q := store.ComputeInstanceQuery{
		Model:  strings.TrimSpace(c.Query("model")),
		Status: strings.TrimSpace(c.Query("status")),
	}
	if raw := strings.TrimSpace(c.Query("pool_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 0 {
			fail(c, http.StatusBadRequest, "invalid pool_id")
			return
		}
		q.PoolID = id
	}
	if p, paged := pageRequest(c); paged {
		s.listComputeInstancesPaged(c, p, q)
		return
	}
	items, err := s.Store.ListComputeInstances(q)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]instanceDTO, 0, len(items))
	for _, in := range items {
		out = append(out, toInstanceDTO(in))
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) allocateCompute(c *gin.Context) {
	cli := s.requireCompute(c)
	if cli == nil {
		return
	}
	var in struct {
		Model    string `json:"model"`
		PoolID   int64  `json:"pool_id"`
		GPUCount int    `json:"gpu_count"`
		GPUType  string `json:"gpu_type"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	out, err := cli.Allocate(c.Request.Context(), in.Model, compute.Hints{
		PoolID:   in.PoolID,
		GPUCount: in.GPUCount,
		GPUType:  in.GPUType,
	})
	if err != nil {
		failCompute(c, err)
		return
	}
	c.JSON(http.StatusCreated, toInstanceDTO(out))
}

func (s *Server) releaseCompute(c *gin.Context) {
	cli := s.requireCompute(c)
	if cli == nil {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		fail(c, http.StatusBadRequest, "instance_id is required")
		return
	}
	out, err := cli.Release(c.Request.Context(), id)
	if err != nil {
		failCompute(c, err)
		return
	}
	c.JSON(http.StatusOK, toInstanceDTO(out))
}

func (s *Server) sampleCompute(c *gin.Context) {
	cli := s.requireCompute(c)
	if cli == nil {
		return
	}
	if err := cli.Sample(c.Request.Context()); err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) requireCompute(c *gin.Context) *compute.Client {
	if s == nil || s.Compute == nil || strings.TrimSpace(s.Compute.Base) == "" {
		failCode(c, http.StatusServiceUnavailable, "compute service is not configured", "COMPUTE_NOT_CONFIGURED")
		return nil
	}
	return s.Compute
}

func (s *Server) computeReady(c *gin.Context) bool {
	if s == nil || s.Compute == nil {
		return false
	}
	ok, err := s.Compute.Health(c.Request.Context())
	return err == nil && ok
}

func toPoolDTO(p store.ComputePool, ready bool) poolDTO {
	return poolDTO{
		ID:         p.ID,
		Name:       p.Name,
		ClusterRef: p.ClusterRef,
		GPUType:    p.GPUType,
		Capacity:   p.Capacity,
		Used:       p.Used,
		Available:  p.Available,
		IdleTTLSec: p.IdleTTLSec,
		Status:     p.Status,
		NodeReady:  ready && p.Status == store.PoolActive,
		CreatedAt:  p.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:  p.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func toInstanceDTO(in store.ComputeInstance) instanceDTO {
	d := instanceDTO{
		InstanceID: in.InstanceID,
		PoolID:     in.PoolID,
		PoolName:   in.PoolName,
		GPUType:    in.GPUType,
		Model:      in.Model,
		Status:     in.Status,
		GPUCount:   in.GPUCount,
		CreatedAt:  in.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:  in.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
	if in.StartedAt != nil {
		d.StartedAt = in.StartedAt.UTC().Format(time.RFC3339)
	}
	if in.ReleasedAt != nil {
		d.ReleasedAt = in.ReleasedAt.UTC().Format(time.RFC3339)
	}
	return d
}

func validatePool(in poolWrite, creating bool) error {
	if strings.TrimSpace(in.Name) == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(in.ClusterRef) == "" {
		return errors.New("cluster_ref is required")
	}
	if strings.TrimSpace(in.GPUType) == "" {
		return errors.New("gpu_type is required")
	}
	if in.Capacity < 0 || in.Capacity > 100000 {
		return errors.New("capacity must be between 0 and 100000")
	}
	if creating && in.Capacity < 1 {
		return errors.New("capacity must be at least 1")
	}
	if in.IdleTTLSec < 0 {
		return errors.New("idle_ttl_sec must be >= 0")
	}
	if in.Status != "" && in.Status != store.PoolActive && in.Status != store.PoolMaintenance {
		return errors.New("status must be active or maintenance")
	}
	return nil
}

func (s *Server) inventoryBook() *inventory.DB {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return nil
	}
	return &inventory.DB{SQL: s.Store.DB, NodeGPU: s.NodeGPU}
}

func (s *Server) getComputeInventory(c *gin.Context) {
	book := s.inventoryBook()
	if book == nil {
		failCode(c, http.StatusServiceUnavailable, "inventory is not configured", "INVENTORY_NOT_CONFIGURED")
		return
	}
	snap, err := book.Snapshot(c.Request.Context())
	if err != nil {
		failCompute(c, err)
		return
	}
	c.JSON(http.StatusOK, snap)
}

// getComputeInventorySummary returns the sellable view of the reported
// inventory: per target, the physical free amount, open holds, watermark and
// what is still sellable, plus freshness and GPU counts by node.
func (s *Server) getComputeInventorySummary(c *gin.Context) {
	book := s.inventoryBook()
	if book == nil {
		failCode(c, http.StatusServiceUnavailable, "inventory is not configured", "INVENTORY_NOT_CONFIGURED")
		return
	}
	sum, err := book.Summary(c.Request.Context())
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, sum)
}

func (s *Server) applyComputeInventory(c *gin.Context) {
	book := s.inventoryBook()
	if book == nil {
		failCode(c, http.StatusServiceUnavailable, "inventory is not configured", "INVENTORY_NOT_CONFIGURED")
		return
	}
	var report inventory.Report
	if err := c.ShouldBindJSON(&report); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(report.ClusterRef) == "" {
		fail(c, http.StatusBadRequest, "cluster_ref is required")
		return
	}
	if report.ObservedAt.IsZero() {
		report.ObservedAt = time.Now()
	}
	if err := book.Apply(c.Request.Context(), report); err != nil {
		failCompute(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "cluster_ref": report.ClusterRef})
}

func failCompute(c *gin.Context, err error) {
	msg := err.Error()
	status := http.StatusBadRequest
	switch {
	case strings.Contains(msg, "not found"):
		status = http.StatusNotFound
	case strings.Contains(msg, "capacity"), strings.Contains(msg, "maintenance"), strings.Contains(msg, "already released"):
		status = http.StatusConflict
	case strings.Contains(msg, "not configured"):
		failCode(c, http.StatusServiceUnavailable, msg, "COMPUTE_NOT_CONFIGURED")
		return
	}
	fail(c, status, msg)
}
