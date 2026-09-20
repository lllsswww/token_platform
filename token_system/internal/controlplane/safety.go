package controlplane

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"token_system/internal/safety"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type wordlistWrite struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type wordsWrite struct {
	Words []string `json:"words"`
	Text  string   `json:"text"`
}

type wordStatusWrite struct {
	Status string `json:"status"`
}

type safetyRuleWrite struct {
	Scope       string          `json:"scope"`
	ScopeID     int64           `json:"scope_id"`
	PublicModel string          `json:"public_model"`
	Kind        string          `json:"kind"`
	Action      string          `json:"action"`
	CheckOutput bool            `json:"check_output"`
	Extra       json.RawMessage `json:"extra"`
	Status      string          `json:"status"`
}

func (s *Server) listSafetyWordlists(c *gin.Context) {
	items, err := s.Store.ListSafetyWordlists()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createSafetyWordlist(c *gin.Context) {
	if s.denyPlatformSafetyWrite(c) {
		return
	}
	var in wordlistWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	id, err := s.Store.CreateSafetyWordlist(name, normalizeEnabled(in.Status))
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetSafetyWordlist(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updateSafetyWordlist(c *gin.Context) {
	if s.denyPlatformSafetyWrite(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetSafetyWordlist(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in wordlistWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	if err := s.Store.UpdateSafetyWordlist(id, name, normalizeEnabled(in.Status)); err != nil {
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetSafetyWordlist(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteSafetyWordlist(c *gin.Context) {
	if s.denyPlatformSafetyWrite(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteSafetyWordlist(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) listSafetyWords(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetSafetyWordlist(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	items, err := s.Store.ListSafetyWords(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	reveal := false
	if ident, ok := identityFrom(c); ok {
		reveal = ident.Has("safety.write")
	}
	out := make([]store.SafetyWord, 0, len(items))
	for _, w := range items {
		if !reveal {
			w.Word = maskWord(w.Word)
		}
		out = append(out, w)
	}
	c.JSON(http.StatusOK, gin.H{"items": out, "masked": !reveal})
}

func (s *Server) addSafetyWords(c *gin.Context) {
	if s.denyPlatformSafetyWrite(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetSafetyWordlist(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in wordsWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	words := in.Words
	if strings.TrimSpace(in.Text) != "" {
		for _, line := range strings.Split(in.Text, "\n") {
			words = append(words, line)
		}
	}
	n, err := s.Store.AddSafetyWords(id, words)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"added": n})
}

func (s *Server) updateSafetyWord(c *gin.Context) {
	if s.denyPlatformSafetyWrite(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetSafetyWord(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in wordStatusWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.Store.UpdateSafetyWord(id, normalizeEnabled(in.Status)); err != nil {
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetSafetyWord(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteSafetyWord(c *gin.Context) {
	if s.denyPlatformSafetyWrite(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteSafetyWord(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) listSafetyRules(c *gin.Context) {
	items, err := s.Store.ListSafetyRules()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.SafetyRule, 0)
		for _, r := range items {
			if s.safetyRuleVisible(r, scopeID) {
				filtered = append(filtered, r)
			}
		}
		items = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createSafetyRule(c *gin.Context) {
	var in safetyRuleWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	r, err := s.normalizeSafetyRule(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.denySafetyRuleWrite(c, r.Scope, r.ScopeID) {
		return
	}
	id, err := s.Store.CreateSafetyRule(r)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetSafetyRule(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updateSafetyRule(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetSafetyRule(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denySafetyRuleWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	var in safetyRuleWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	r, err := s.normalizeSafetyRule(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	r.ID = id
	if s.denySafetyRuleWrite(c, r.Scope, r.ScopeID) {
		return
	}
	if err := s.Store.UpdateSafetyRule(r); err != nil {
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetSafetyRule(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteSafetyRule(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetSafetyRule(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denySafetyRuleWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	if err := s.Store.DeleteSafetyRule(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) listSafetyHits(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	tenantID := int64(0)
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		tenantID = scopeID
	} else if q := c.Query("tenant_id"); q != "" {
		tenantID, _ = strconv.ParseInt(q, 10, 64)
	}
	storeHits := safety.NewRedisHits(s.Redis)
	items := []safety.HitView{}
	if storeHits != nil {
		got, err := storeHits.Recent(tenantID, limit)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		items = got
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "redis": s.Redis != nil})
}

func (s *Server) normalizeSafetyRule(in safetyRuleWrite) (store.SafetyRule, error) {
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch scope {
	case "global", "tenant", "model":
	default:
		return store.SafetyRule{}, errors.New("scope must be global, tenant or model")
	}
	switch kind {
	case safety.KindKeyword, safety.KindRegex, safety.KindModelReview:
	default:
		return store.SafetyRule{}, errors.New("kind must be keyword, regex or model_review")
	}
	switch action {
	case safety.ActionBlock, safety.ActionReplace, safety.ActionAlert:
	default:
		return store.SafetyRule{}, errors.New("action must be block, replace or alert")
	}
	scopeID := in.ScopeID
	if scope == "global" || scope == "model" {
		scopeID = 0
	} else if scopeID <= 0 {
		return store.SafetyRule{}, errors.New("scope_id is required")
	}
	if scope == "tenant" {
		if err := s.ensureScopeExists("tenant", scopeID); err != nil {
			return store.SafetyRule{}, err
		}
	}
	extra := in.Extra
	if len(extra) == 0 {
		extra = json.RawMessage(`{}`)
	}
	if !json.Valid(extra) {
		return store.SafetyRule{}, errors.New("extra must be JSON")
	}
	var parsed struct {
		Pattern         string `json:"pattern"`
		WordlistID      int64  `json:"wordlist_id"`
		ReviewChannelID int64  `json:"review_channel_id"`
		TimeoutPolicy   string `json:"timeout_policy"`
	}
	if err := json.Unmarshal(extra, &parsed); err != nil {
		return store.SafetyRule{}, errors.New("extra must be JSON object")
	}
	switch kind {
	case safety.KindKeyword:
		if parsed.WordlistID <= 0 {
			return store.SafetyRule{}, errors.New("extra.wordlist_id is required for keyword rules")
		}
		if _, err := s.Store.GetSafetyWordlist(parsed.WordlistID); err != nil {
			return store.SafetyRule{}, errors.New("wordlist not found")
		}
	case safety.KindRegex:
		if strings.TrimSpace(parsed.Pattern) == "" {
			return store.SafetyRule{}, errors.New("extra.pattern is required for regex rules")
		}
		if _, err := regexp.Compile(parsed.Pattern); err != nil {
			return store.SafetyRule{}, errors.New("extra.pattern is not a valid regex")
		}
	case safety.KindModelReview:
		if parsed.ReviewChannelID <= 0 {
			return store.SafetyRule{}, errors.New("extra.review_channel_id is required for model_review rules")
		}
		if _, err := s.Store.GetChannel(parsed.ReviewChannelID); err != nil {
			return store.SafetyRule{}, errors.New("review channel not found")
		}
	}
	pol := strings.ToLower(strings.TrimSpace(parsed.TimeoutPolicy))
	if pol != "" && pol != "fail_open" && pol != "fail_closed" {
		return store.SafetyRule{}, errors.New("extra.timeout_policy must be fail_open or fail_closed")
	}
	return store.SafetyRule{
		Scope:       scope,
		ScopeID:     scopeID,
		PublicModel: strings.TrimSpace(in.PublicModel),
		Kind:        kind,
		Action:      action,
		CheckOutput: in.CheckOutput,
		Extra:       extra,
		Status:      normalizeEnabled(in.Status),
	}, nil
}

func (s *Server) denyPlatformSafetyWrite(c *gin.Context) bool {
	if _, scoped := s.scopeTenantID(c); scoped {
		fail(c, http.StatusForbidden, "outside data scope")
		return true
	}
	return false
}

func (s *Server) denySafetyRuleWrite(c *gin.Context, scope string, scopeID int64) bool {
	scopeTenant, scoped := s.scopeTenantID(c)
	if !scoped {
		return false
	}
	if scope != "tenant" {
		fail(c, http.StatusForbidden, "outside data scope")
		return true
	}
	if scopeID != scopeTenant {
		fail(c, http.StatusForbidden, "outside data scope")
		return true
	}
	return false
}

func (s *Server) safetyRuleVisible(r store.SafetyRule, tenantID int64) bool {
	switch r.Scope {
	case "global", "model":
		return true
	case "tenant":
		return r.ScopeID == tenantID
	default:
		return false
	}
}

func maskWord(word string) string {
	n := utf8.RuneCountInString(word)
	if n <= 1 {
		return "*"
	}
	if n == 2 {
		r, _ := utf8.DecodeRuneInString(word)
		return string(r) + "*"
	}
	first, size := utf8.DecodeRuneInString(word)
	last, _ := utf8.DecodeLastRuneInString(word)
	_ = size
	return string(first) + "***" + string(last)
}
