package controlplane

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/objectstore"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type kbWrite struct {
	TenantID       int64  `json:"tenant_id"`
	Name           string `json:"name"`
	PublicModel    string `json:"public_model"`
	EmbeddingModel string `json:"embedding_model"`
	SystemPrompt   string `json:"system_prompt"`
	Status         string `json:"status"`
}

type toolWrite struct {
	Name       string          `json:"name"`
	SchemaJSON json.RawMessage `json:"schema_json"`
	Status     string          `json:"status"`
	TenantID   int64           `json:"tenant_id"`
	Enabled    *bool           `json:"enabled"`
}

type agentWrite struct {
	TenantID     int64           `json:"tenant_id"`
	Name         string          `json:"name"`
	PublicModel  string          `json:"public_model"`
	MaxSteps     int             `json:"max_steps"`
	ToolNames    []string        `json:"tool_names"`
	WorkflowJSON json.RawMessage `json:"workflow_json"`
	SystemPrompt string          `json:"system_prompt"`
	Status       string          `json:"status"`
}

func (s *Server) listKnowledgeBases(c *gin.Context) {
	tenantID := int64(0)
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		tenantID = scopeID
	} else if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
		tenantID, _ = strconv.ParseInt(raw, 10, 64)
	}
	items, err := s.Store.ListKnowledgeBases(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) getKnowledgeBase(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	kb, err := s.Store.GetKnowledgeBase(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, kb.TenantID) {
		return
	}
	docs, err := s.Store.ListKBDocuments(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"knowledge_base": kb, "documents": docs})
}

func (s *Server) createKnowledgeBase(c *gin.Context) {
	var in kbWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	tenantID := s.writeTenantID(c, in.TenantID)
	if tenantID == 0 {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	emb := strings.TrimSpace(in.EmbeddingModel)
	if emb == "" {
		emb = "local-hash"
	}
	status := "active"
	if in.Status == "disabled" {
		status = "disabled"
	}
	id, err := s.Store.CreateKnowledgeBase(store.KnowledgeBase{
		TenantID:       tenantID,
		Name:           name,
		PublicModel:    strings.TrimSpace(in.PublicModel),
		EmbeddingModel: emb,
		SystemPrompt:   strings.TrimSpace(in.SystemPrompt),
		Status:         status,
		CollectionRef:  "",
	})
	if err != nil {
		if isDup(err) {
			fail(c, http.StatusConflict, "public_model already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.Store.RefreshKBCounts(id)
	kb, err := s.Store.GetKnowledgeBase(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, kb)
}

func (s *Server) updateKnowledgeBase(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	kb, err := s.Store.GetKnowledgeBase(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, kb.TenantID) {
		return
	}
	var in kbWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	model := strings.TrimSpace(in.PublicModel)
	if model == "" {
		model = kb.PublicModel
	}
	emb := strings.TrimSpace(in.EmbeddingModel)
	if emb == "" {
		emb = kb.EmbeddingModel
	}
	status := kb.Status
	if in.Status == "disabled" || in.Status == "active" {
		status = in.Status
	}
	column, action := store.DecidePromptSave(kb.StoredSystemPrompt, kb.SystemPrompt, in.SystemPrompt)
	if err := s.Store.UpdateKnowledgeBase(store.KnowledgeBase{
		ID: id, Name: name, PublicModel: model, EmbeddingModel: emb,
		SystemPrompt: column, Status: status,
	}); err != nil {
		if isDup(err) {
			fail(c, http.StatusConflict, "public_model already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.commitPromptChange(action, store.PromptObjectKB, id, kb.TenantID, actorUserID(c), in.SystemPrompt); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetKnowledgeBase(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteKnowledgeBase(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	kb, err := s.Store.GetKnowledgeBase(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, kb.TenantID) {
		return
	}
	docs, _ := s.Store.ListKBDocuments(id)
	if err := s.Store.DeleteKnowledgeBase(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	for _, d := range docs {
		if s.Objects != nil {
			_ = s.Objects.Delete(c.Request.Context(), d.ObjectKey)
		}
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) uploadKBDocument(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	kb, err := s.Store.GetKnowledgeBase(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, kb.TenantID) {
		return
	}
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "object store not configured", "OBJECT_STORE_NOT_CONFIGURED")
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		fail(c, http.StatusBadRequest, "file is required")
		return
	}
	if fh.Size > 8<<20 {
		fail(c, http.StatusBadRequest, "file too large (max 8MB)")
		return
	}
	src, err := fh.Open()
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	defer src.Close()
	key, err := objectstore.ObjectKey(kb.TenantID, kb.ID, fh.Filename)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ct := fh.Header.Get("Content-Type")
	if err := s.Objects.Put(c.Request.Context(), key, src, fh.Size, ct); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	docID, err := s.Store.CreateKBDocument(store.KBDocument{
		KBID:        kb.ID,
		TenantID:    kb.TenantID,
		Filename:    objectstore.SanitizeFilename(fh.Filename),
		ObjectKey:   key,
		ContentType: ct,
		ByteSize:    fh.Size,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.Store.RefreshKBCounts(kb.ID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if s.AI != nil {
			if err := s.AI.Index(ctx, docID); err != nil {
				_ = s.Store.UpdateKBDocumentIndex(docID, store.IndexFailed, 0, err.Error())
				_ = s.Store.RefreshKBCounts(kb.ID)
			}
		}
	}()
	doc, err := s.Store.GetKBDocument(docID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, doc)
}

func (s *Server) reindexKBDocument(c *gin.Context) {
	doc, ok := s.loadDocInScope(c)
	if !ok {
		return
	}
	if s.AI == nil {
		failCode(c, http.StatusServiceUnavailable, "ai platform not configured", "AI_NOT_CONFIGURED")
		return
	}
	if err := s.AI.Index(c.Request.Context(), doc.ID); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, _ := s.Store.GetKBDocument(doc.ID)
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteKBDocument(c *gin.Context) {
	doc, ok := s.loadDocInScope(c)
	if !ok {
		return
	}
	deleted, err := s.Store.DeleteKBDocument(doc.ID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.Objects != nil {
		_ = s.Objects.Delete(c.Request.Context(), deleted.ObjectKey)
	}
	_ = s.Store.RefreshKBCounts(deleted.KBID)
	c.Status(http.StatusNoContent)
}

func (s *Server) presignKBDocument(c *gin.Context) {
	doc, ok := s.loadDocInScope(c)
	if !ok {
		return
	}
	if s.Signer.Secret == nil {
		failCode(c, http.StatusServiceUnavailable, "download signer not configured", "SIGNER_NOT_CONFIGURED")
		return
	}
	url := s.Signer.URL(s.downloadOrigin(c), doc.ObjectKey, 15*time.Minute)
	c.JSON(http.StatusOK, gin.H{"url": url, "object_key": doc.ObjectKey, "filename": doc.Filename})
}

func (s *Server) downloadKBObject(c *gin.Context) {
	key := strings.TrimSpace(c.Query("key"))
	sig := strings.TrimSpace(c.Query("sig"))
	expUnix, _ := strconv.ParseInt(c.Query("exp"), 10, 64)
	if key == "" || sig == "" || expUnix == 0 {
		fail(c, http.StatusBadRequest, "missing signature")
		return
	}
	if err := s.Signer.Verify(key, sig, time.Unix(expUnix, 0)); err != nil {
		fail(c, http.StatusForbidden, err.Error())
		return
	}
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "object store not configured", "OBJECT_STORE_NOT_CONFIGURED")
		return
	}
	rc, obj, err := s.Objects.Get(c.Request.Context(), key)
	if err != nil {
		if errors.Is(err, objectstore.ErrNotFound) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rc.Close()
	name := key
	if i := strings.LastIndex(key, "/"); i >= 0 {
		name = key[i+1:]
	}
	c.Header("Content-Type", obj.ContentType)
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, rc)
}

func (s *Server) listTools(c *gin.Context) {
	tenantID := int64(0)
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		tenantID = scopeID
	} else if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
		tenantID, _ = strconv.ParseInt(raw, 10, 64)
	}
	items, err := s.Store.ListTools(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createTool(c *gin.Context) {
	var in toolWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || !json.Valid(in.SchemaJSON) {
		fail(c, http.StatusBadRequest, "name and JSON schema are required")
		return
	}
	status := store.ToolEnabled
	if in.Status == store.ToolDisabled {
		status = store.ToolDisabled
	}
	id, err := s.Store.CreateTool(store.Tool{Name: name, SchemaJSON: in.SchemaJSON, Status: status})
	if err != nil {
		if isDup(err) {
			fail(c, http.StatusConflict, "tool name already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	t, err := s.Store.GetTool(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, t)
}

func (s *Server) updateTool(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetTool(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in toolWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || !json.Valid(in.SchemaJSON) {
		fail(c, http.StatusBadRequest, "name and JSON schema are required")
		return
	}
	status := store.ToolEnabled
	if in.Status == store.ToolDisabled {
		status = store.ToolDisabled
	}
	if err := s.Store.UpdateTool(store.Tool{ID: id, Name: name, SchemaJSON: in.SchemaJSON, Status: status}); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if in.Enabled != nil {
		tenantID := s.writeTenantID(c, in.TenantID)
		if tenantID == 0 {
			return
		}
		st := store.ToolEnabled
		if !*in.Enabled {
			st = store.ToolDisabled
		}
		if err := s.Store.SetTenantTool(tenantID, id, st); err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
	}
	t, _ := s.Store.GetTool(id)
	c.JSON(http.StatusOK, t)
}

func (s *Server) listAgents(c *gin.Context) {
	tenantID := int64(0)
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		tenantID = scopeID
	} else if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
		tenantID, _ = strconv.ParseInt(raw, 10, 64)
	}
	items, err := s.Store.ListAgentDefs(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createAgent(c *gin.Context) {
	var in agentWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	tenantID := s.writeTenantID(c, in.TenantID)
	if tenantID == 0 {
		return
	}
	a, err := s.normalizedAgent(in, tenantID)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Store.CreateAgentDef(a)
	if err != nil {
		if isDup(err) {
			fail(c, http.StatusConflict, "public_model already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetAgentDef(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updateAgent(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	existing, err := s.Store.GetAgentDef(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, existing.TenantID) {
		return
	}
	var in agentWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	a, err := s.normalizedAgent(in, existing.TenantID)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	a.ID = id
	column, action := store.DecidePromptSave(existing.StoredSystemPrompt, existing.SystemPrompt, in.SystemPrompt)
	a.WorkflowJSON = store.WorkflowWithStoredPrompt(a.WorkflowJSON, column)
	if err := s.Store.UpdateAgentDef(a); err != nil {
		if isDup(err) {
			fail(c, http.StatusConflict, "public_model already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.commitPromptChange(action, store.PromptObjectAgent, id, existing.TenantID, actorUserID(c), in.SystemPrompt); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, _ := s.Store.GetAgentDef(id)
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteAgent(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	existing, err := s.Store.GetAgentDef(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, existing.TenantID) {
		return
	}
	if err := s.Store.DeleteAgentDef(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) normalizedAgent(in agentWrite, tenantID int64) (store.AgentDef, error) {
	name := strings.TrimSpace(in.Name)
	model := strings.TrimSpace(in.PublicModel)
	if name == "" || model == "" {
		return store.AgentDef{}, errors.New("name and public_model are required")
	}
	max := in.MaxSteps
	if max <= 0 {
		max = 20
	}
	if max > 50 {
		max = 50
	}
	status := store.AgentActive
	if in.Status == store.AgentInactive {
		status = store.AgentInactive
	}
	names := make([]string, 0, len(in.ToolNames))
	for _, n := range in.ToolNames {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if _, ok, err := s.Store.ToolEnabledForTenant(tenantID, n); err != nil {
			return store.AgentDef{}, err
		} else if !ok {
			return store.AgentDef{}, errors.New("tool not enabled: " + n)
		}
		names = append(names, n)
	}
	wf, err := mergeAgentWorkflow(in.WorkflowJSON, in.SystemPrompt)
	if err != nil {
		return store.AgentDef{}, err
	}
	return store.AgentDef{
		TenantID:     tenantID,
		Name:         name,
		PublicModel:  model,
		MaxSteps:     max,
		ToolNames:    names,
		WorkflowJSON: wf,
		Status:       status,
	}, nil
}

func mergeAgentWorkflow(raw json.RawMessage, prompt string) (json.RawMessage, error) {
	obj := map[string]any{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, errors.New("workflow_json must be an object")
		}
	}
	prompt = strings.TrimSpace(prompt)
	if prompt != "" {
		obj["system_prompt"] = prompt
	} else {
		delete(obj, "system_prompt")
	}
	if len(obj) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Server) loadDocInScope(c *gin.Context) (store.KBDocument, bool) {
	id, err := strconv.ParseInt(c.Param("docId"), 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return store.KBDocument{}, false
	}
	doc, err := s.Store.GetKBDocument(id)
	if err != nil {
		notFoundOr500(c, err)
		return store.KBDocument{}, false
	}
	if s.denyIfOutsideScope(c, doc.TenantID) {
		return store.KBDocument{}, false
	}
	return doc, true
}

func (s *Server) writeTenantID(c *gin.Context, requested int64) int64 {
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		if requested > 0 && requested != scopeID {
			fail(c, http.StatusForbidden, "outside data scope")
			return 0
		}
		return scopeID
	}
	if requested <= 0 {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return 0
	}
	return requested
}

func isDup(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate")
}

func publicOrigin(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	host := c.Request.Host
	if host == "" {
		host = "127.0.0.1:8081"
	}
	return scheme + "://" + host
}

func (s *Server) getAgent(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	a, err := s.Store.GetAgentDef(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			notFoundOr500(c, err)
			return
		}
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, a.TenantID) {
		return
	}
	c.JSON(http.StatusOK, a)
}

func (s *Server) getAIEntry(c *gin.Context) {
	chs, err := s.Store.ListChannels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	routes, err := s.Store.ListRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	chByID := make(map[int64]store.Channel, len(chs))
	for _, ch := range chs {
		chByID[ch.ID] = ch
	}
	host := s.aiHostPort()
	for _, r := range routes {
		if r.Status != "enabled" {
			continue
		}
		ch, ok := chByID[r.ChannelID]
		if !ok || ch.Status != "enabled" {
			continue
		}
		if pointsToAI(ch.BaseURL, host) {
			c.JSON(http.StatusOK, gin.H{
				"public_model": r.PublicModel,
				"channel_name": ch.Name,
				"base_url":     ch.BaseURL,
			})
			return
		}
	}
	fail(c, http.StatusNotFound, "还没有映射指向 AI 渠道。请到映射页把任意对外名指到 http://"+host+"/v1")
}

func (s *Server) aiHostPort() string {
	base := "127.0.0.1:8085"
	if s != nil && s.AI != nil && strings.TrimSpace(s.AI.Base) != "" {
		base = strings.TrimSpace(s.AI.Base)
	}
	u := strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://")
	u = strings.TrimRight(u, "/")
	if i := strings.Index(u, "/"); i >= 0 {
		u = u[:i]
	}
	return u
}

func pointsToAI(baseURL, aiHost string) bool {
	u := strings.ToLower(strings.TrimSpace(baseURL))
	host := strings.ToLower(strings.TrimSpace(aiHost))
	if host != "" && strings.Contains(u, host) {
		return true
	}
	return strings.Contains(u, ":8085")
}
