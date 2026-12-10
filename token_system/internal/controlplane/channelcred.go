package controlplane

import (
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/snapshot"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type credentialDTO struct {
	Slot           int    `json:"slot"`
	Status         string `json:"status"`
	HasCredential  bool   `json:"has_credential"`
	CredentialMask string `json:"credential_mask"`
}

type credentialWrite struct {
	Credential string `json:"credential"`
	Slot       int    `json:"slot"`
}

func toCredentialDTO(row store.ChannelCredential) credentialDTO {
	return credentialDTO{
		Slot:           row.Slot,
		Status:         row.Status,
		HasCredential:  row.CredentialRef != "",
		CredentialMask: "••••••••",
	}
}

func (s *Server) listChannelCredentials(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetChannel(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	rows, err := s.Store.ListChannelCredentials(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]credentialDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, toCredentialDTO(row))
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) createChannelCredential(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetChannel(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in credentialWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	secret := strings.TrimSpace(in.Credential)
	if secret == "" {
		fail(c, http.StatusBadRequest, "credential is required")
		return
	}
	ref, err := s.Sealer.Seal(secret)
	if err != nil {
		fail(c, http.StatusInternalServerError, "failed to seal credential")
		return
	}
	row, err := s.Store.CreateChannelCredential(id, ref)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusCreated, toCredentialDTO(row))
}

func (s *Server) replaceChannelCredential(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	slot, err := strconv.Atoi(c.Param("slot"))
	if err != nil || slot < 1 || slot > 8 {
		fail(c, http.StatusBadRequest, "invalid slot")
		return
	}
	var in credentialWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	secret := strings.TrimSpace(in.Credential)
	if secret == "" {
		fail(c, http.StatusBadRequest, "credential is required")
		return
	}
	ref, err := s.Sealer.Seal(secret)
	if err != nil {
		fail(c, http.StatusInternalServerError, "failed to seal credential")
		return
	}
	if err := s.Store.ReplaceChannelCredential(id, slot, ref); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.JSON(http.StatusOK, credentialDTO{Slot: slot, Status: "enabled", HasCredential: true, CredentialMask: "••••••••"})
}

func (s *Server) deleteChannelCredential(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	slot, err := strconv.Atoi(c.Param("slot"))
	if err != nil || slot < 1 || slot > 8 {
		fail(c, http.StatusBadRequest, "invalid slot")
		return
	}
	if err := s.Store.DeleteChannelCredential(id, slot); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func slotsByChannel(rows []store.ChannelCredential) map[int64][]snapshot.CredentialSlot {
	out := map[int64][]snapshot.CredentialSlot{}
	for _, row := range rows {
		if row.Status != "enabled" || row.Slot < 1 {
			continue
		}
		out[row.ChannelID] = append(out[row.ChannelID], snapshot.CredentialSlot{
			Slot:          row.Slot,
			CredentialRef: row.CredentialRef,
		})
	}
	return out
}
