package controlplane

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"token_system/internal/observe"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

const qualityNoteMax = 240

type scoreDraft struct {
	Name   string
	Value  string
	Source string
	Writer string
	Note   string
	Rule   bool
}

func (s *Server) listQualityScores(c *gin.Context) {
	rid := strings.TrimSpace(c.Param("request_id"))
	if rid == "" {
		fail(c, http.StatusBadRequest, "request_id is required")
		return
	}
	tenantID, ok := s.scoreTenant(c, rid)
	if !ok {
		return
	}
	items, err := s.visibleScores(c, rid, tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "latest": latestScores(items)})
}

func (s *Server) createQualityScore(c *gin.Context) {
	rid := strings.TrimSpace(c.Param("request_id"))
	if rid == "" {
		fail(c, http.StatusBadRequest, "request_id is required")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	draft, err := parseScoreDraft(raw)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	tenantID, ok := s.scoreTenant(c, rid)
	if !ok {
		return
	}
	if draft.Rule && draft.Name == "citation_ok" {
		draft.Value = "0"
		if s.Tracer != nil {
			if citationExists(s.Tracer.GetSteps(c.Request.Context(), rid)) {
				draft.Value = "1"
			}
		}
		if draft.Writer == "" {
			draft.Writer = "citation_exists"
		}
	}
	if draft.Source == "manual" {
		id := actorUserID(c)
		if id <= 0 {
			fail(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		draft.Writer = strconv.FormatInt(id, 10)
	}
	row, err := s.Store.InsertQualityScore(store.QualityScore{
		RequestID: rid,
		TenantID:  tenantID,
		Name:      draft.Name,
		Value:     draft.Value,
		Source:    draft.Source,
		Writer:    draft.Writer,
		Note:      draft.Note,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.Set(ctxAuditTargetID, rid)
	if tenantID > 0 {
		auditTenant(c, tenantID)
	}
	auditCapture(c, nil, row)
	c.JSON(http.StatusCreated, row)
}

// scoreTenant resolves the tenant from the usage event. A tenant session
// cannot score a request that has no usage event. Platform sessions can,
// and those rows keep tenant_id 0. ok is false when the response is already written.
func (s *Server) scoreTenant(c *gin.Context, requestID string) (int64, bool) {
	row, err := s.Store.GetUsageEvent(requestID)
	if err == nil {
		if s.denyIfOutsideScope(c, row.TenantID) {
			return 0, false
		}
		return row.TenantID, true
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusInternalServerError, err.Error())
		return 0, false
	}
	if _, scoped := s.scopeTenantID(c); scoped {
		fail(c, http.StatusNotFound, "trace not found")
		return 0, false
	}
	return 0, true
}

func (s *Server) visibleScores(c *gin.Context, requestID string, usageTenant int64) ([]store.QualityScore, error) {
	items, err := s.Store.ListQualityScores(requestID)
	if err != nil {
		return nil, err
	}
	scopeID, scoped := s.scopeTenantID(c)
	out := make([]store.QualityScore, 0, len(items))
	for _, item := range items {
		if scoped {
			if item.TenantID != scopeID {
				continue
			}
		} else if usageTenant > 0 && item.TenantID != 0 && item.TenantID != usageTenant {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func latestScores(items []store.QualityScore) []store.QualityScore {
	seen := map[string]struct{}{}
	out := make([]store.QualityScore, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item.Name]; ok {
			continue
		}
		seen[item.Name] = struct{}{}
		out = append(out, item)
	}
	return out
}

func citationExists(steps []observe.Step) bool {
	for _, st := range steps {
		if st.Type == observe.StepRetrieve && len(st.CitationIDs) > 0 {
			return true
		}
	}
	return false
}

func parseScoreDraft(raw []byte) (scoreDraft, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return scoreDraft{}, errors.New("invalid json")
	}
	if hasMessagesArray(raw) {
		return scoreDraft{}, errors.New("messages are not accepted")
	}
	var in struct {
		Name   string          `json:"name"`
		Value  json.RawMessage `json:"value"`
		Source string          `json:"source"`
		Writer string          `json:"writer"`
		Note   string          `json:"note"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return scoreDraft{}, errors.New("invalid json")
	}
	name := strings.TrimSpace(in.Name)
	if !validScoreName(name) {
		return scoreDraft{}, errors.New("invalid score name")
	}
	source := strings.TrimSpace(in.Source)
	if source != "manual" && source != "rule" {
		return scoreDraft{}, errors.New("source must be manual or rule")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > qualityNoteMax {
		return scoreDraft{}, errors.New("note is too long")
	}
	ruleCitation := source == "rule" && name == "citation_ok"
	value := ""
	if !ruleCitation {
		parsed, err := parseScoreValue(in.Value)
		if err != nil {
			return scoreDraft{}, err
		}
		value = parsed
	}
	writer := strings.TrimSpace(in.Writer)
	if source == "rule" {
		if writer == "" {
			writer = name
		}
		if !validScoreWriter(writer) {
			return scoreDraft{}, errors.New("invalid writer")
		}
	}
	return scoreDraft{Name: name, Value: value, Source: source, Writer: writer, Note: note, Rule: source == "rule"}, nil
}

func hasMessagesArray(raw []byte) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	msg, ok := obj["messages"]
	if !ok {
		return false
	}
	trim := bytes.TrimSpace(msg)
	return len(trim) > 0 && trim[0] == '['
}

func parseScoreValue(raw json.RawMessage) (string, error) {
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 || bytes.Equal(trim, []byte("null")) {
		return "", errors.New("value is required")
	}
	if trim[0] == '"' {
		var s string
		if json.Unmarshal(trim, &s) != nil {
			return "", errors.New("value is required")
		}
		trim = []byte(strings.TrimSpace(s))
	}
	d, err := decimal.NewFromString(string(trim))
	if err != nil {
		return "", errors.New("value must be a finite decimal")
	}
	d = d.Round(8)
	limit := decimal.RequireFromString("1000000000000")
	if d.Abs().GreaterThanOrEqual(limit) {
		return "", errors.New("value must be a finite decimal")
	}
	return d.StringFixed(8), nil
}

func validScoreName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		if i == 0 && !unicode.IsLetter(r) {
			return false
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			continue
		}
		return false
	}
	return true
}

func validScoreWriter(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}
