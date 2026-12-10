package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

func (s *Server) listKBPromptVersions(c *gin.Context) {
	kb, ok := s.knowledgeBaseInScope(c)
	if !ok {
		return
	}
	s.writePromptVersions(c, store.PromptObjectKB, kb.ID)
}

func (s *Server) publishKBPromptVersion(c *gin.Context) {
	kb, ok := s.knowledgeBaseInScope(c)
	if !ok {
		return
	}
	body, ok := s.readPromptBody(c)
	if !ok {
		return
	}
	row, err := s.Store.PublishPromptVersion(store.PromptObjectKB, kb.ID, kb.TenantID, actorUserID(c), body)
	if err != nil {
		writePromptErr(c, err)
		return
	}
	auditTenant(c, kb.TenantID)
	auditCapture(c, nil, row)
	c.JSON(http.StatusCreated, row)
}

func (s *Server) rollbackKBPromptVersion(c *gin.Context) {
	kb, ok := s.knowledgeBaseInScope(c)
	if !ok {
		return
	}
	s.rollbackPrompt(c, store.PromptObjectKB, kb.ID, kb.TenantID)
}

func (s *Server) deleteKBPromptVersions(c *gin.Context) {
	kb, ok := s.knowledgeBaseInScope(c)
	if !ok {
		return
	}
	if err := s.Store.DeletePromptVersions(store.PromptObjectKB, kb.ID); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	auditTenant(c, kb.TenantID)
	c.Status(http.StatusNoContent)
}

func (s *Server) listAgentPromptVersions(c *gin.Context) {
	agent, ok := s.agentInScope(c)
	if !ok {
		return
	}
	s.writePromptVersions(c, store.PromptObjectAgent, agent.ID)
}

func (s *Server) publishAgentPromptVersion(c *gin.Context) {
	agent, ok := s.agentInScope(c)
	if !ok {
		return
	}
	body, ok := s.readPromptBody(c)
	if !ok {
		return
	}
	row, err := s.Store.PublishPromptVersion(store.PromptObjectAgent, agent.ID, agent.TenantID, actorUserID(c), body)
	if err != nil {
		writePromptErr(c, err)
		return
	}
	auditTenant(c, agent.TenantID)
	auditCapture(c, nil, row)
	c.JSON(http.StatusCreated, row)
}

func (s *Server) rollbackAgentPromptVersion(c *gin.Context) {
	agent, ok := s.agentInScope(c)
	if !ok {
		return
	}
	s.rollbackPrompt(c, store.PromptObjectAgent, agent.ID, agent.TenantID)
}

func (s *Server) deleteAgentPromptVersions(c *gin.Context) {
	agent, ok := s.agentInScope(c)
	if !ok {
		return
	}
	if err := s.Store.DeletePromptVersions(store.PromptObjectAgent, agent.ID); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	auditTenant(c, agent.TenantID)
	c.Status(http.StatusNoContent)
}

func (s *Server) writePromptVersions(c *gin.Context, objectType string, objectID int64) {
	items, err := s.Store.ListPromptVersions(objectType, objectID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) rollbackPrompt(c *gin.Context, objectType string, objectID, tenantID int64) {
	versionID, err := strconv.ParseInt(strings.TrimSpace(c.Param("version_id")), 10, 64)
	if err != nil || versionID <= 0 {
		fail(c, http.StatusBadRequest, "invalid version_id")
		return
	}
	row, err := s.Store.MovePromptProduction(objectType, objectID, versionID)
	if err != nil {
		writePromptErr(c, err)
		return
	}
	auditTenant(c, tenantID)
	auditCapture(c, nil, row)
	c.JSON(http.StatusOK, row)
}

func (s *Server) readPromptBody(c *gin.Context) (string, bool) {
	var in struct {
		Body string `json:"body"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return "", false
	}
	body := strings.TrimSpace(in.Body)
	if body == "" {
		fail(c, http.StatusBadRequest, "prompt body is empty")
		return "", false
	}
	return body, true
}

func writePromptErr(c *gin.Context, err error) {
	if errors.Is(err, store.ErrEmptyPrompt) {
		fail(c, http.StatusBadRequest, "prompt body is empty")
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusNotFound, "prompt version not found")
		return
	}
	fail(c, http.StatusInternalServerError, err.Error())
}

func (s *Server) knowledgeBaseInScope(c *gin.Context) (store.KnowledgeBase, bool) {
	id, ok := pathID(c)
	if !ok {
		return store.KnowledgeBase{}, false
	}
	kb, err := s.Store.GetKnowledgeBase(id)
	if err != nil {
		notFoundOr500(c, err)
		return store.KnowledgeBase{}, false
	}
	if s.denyIfOutsideScope(c, kb.TenantID) {
		return store.KnowledgeBase{}, false
	}
	return kb, true
}

func (s *Server) agentInScope(c *gin.Context) (store.AgentDef, bool) {
	id, ok := pathID(c)
	if !ok {
		return store.AgentDef{}, false
	}
	agent, err := s.Store.GetAgentDef(id)
	if err != nil {
		notFoundOr500(c, err)
		return store.AgentDef{}, false
	}
	if s.denyIfOutsideScope(c, agent.TenantID) {
		return store.AgentDef{}, false
	}
	return agent, true
}

func actorUserID(c *gin.Context) int64 {
	ident, ok := identityFrom(c)
	if !ok {
		return 0
	}
	return ident.User.ID
}

// commitPromptChange runs after the legacy row is saved. A failed object
// update therefore does not publish or delete a version.
func (s *Server) commitPromptChange(action, objectType string, objectID, tenantID, actor int64, submitted string) error {
	switch action {
	case store.PromptClear:
		return s.Store.DeletePromptVersions(objectType, objectID)
	case store.PromptPublish:
		_, err := s.Store.PublishPromptVersion(objectType, objectID, tenantID, actor, strings.TrimSpace(submitted))
		return err
	default:
		return nil
	}
}
