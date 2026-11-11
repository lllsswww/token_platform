package controlplane

import (
	"log"
	"net/http"
	"sync"
	"time"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

// settingRefresh bounds how stale a replica's copy of a setting can get when
// another replica changed it.
const settingRefresh = 10 * time.Second

// reauthSwitch caches the live value of the "second password check" option.
type reauthSwitch struct {
	mu     sync.Mutex
	value  bool
	loaded bool
	fromDB bool
	at     time.Time
}

// reauthEnforced reports whether high-risk routes currently demand a recent
// password check and a written reason. The stored operator choice wins; with
// nothing stored the REAUTH_ENFORCE startup default (false) applies. A database
// error keeps the last known value.
func (s *Server) reauthEnforced() bool {
	v, _ := s.reauthState()
	return v
}

// reauthState returns the live value and whether it came from the database
// (true) or from the startup default (false).
func (s *Server) reauthState() (value, stored bool) {
	sw := &s.reauthSwitch
	sw.mu.Lock()
	defer sw.mu.Unlock()
	now := s.now()
	if sw.loaded && (s.Store == nil || now.Sub(sw.at) < settingRefresh) {
		return sw.value, sw.fromDB
	}
	if s.Store == nil {
		sw.value, sw.fromDB, sw.loaded, sw.at = s.ReauthEnforce, false, true, now
		return sw.value, sw.fromDB
	}
	raw, found, err := s.Store.GetSetting(store.SettingReauthEnforce)
	if err != nil {
		log.Printf("setting %s: %v", store.SettingReauthEnforce, err)
		if !sw.loaded {
			sw.value, sw.fromDB, sw.loaded = s.ReauthEnforce, false, true
		}
		sw.at = now
		return sw.value, sw.fromDB
	}
	if found {
		sw.value, sw.fromDB = raw == "true", true
	} else {
		sw.value, sw.fromDB = s.ReauthEnforce, false
	}
	sw.loaded, sw.at = true, now
	return sw.value, sw.fromDB
}

func (s *Server) setReauthEnforced(value bool, userID int64) error {
	if s.Store != nil {
		raw := "false"
		if value {
			raw = "true"
		}
		if err := s.Store.SetSetting(store.SettingReauthEnforce, raw, userID); err != nil {
			return err
		}
	}
	sw := &s.reauthSwitch
	sw.mu.Lock()
	sw.value, sw.fromDB, sw.loaded, sw.at = value, s.Store != nil, true, s.now()
	sw.mu.Unlock()
	return nil
}

func (s *Server) securitySettingsBody() gin.H {
	value, stored := s.reauthState()
	source := "default"
	if stored {
		source = "database"
	}
	return gin.H{
		"reauth_enforce":   value,
		"reauth_ttl_sec":   int(s.reauthTTL().Seconds()),
		"reauth_source":    source,
		"reason_min_runes": defaultReasonMin,
	}
}

// getSecuritySettings is GET /settings/security.
func (s *Server) getSecuritySettings(c *gin.Context) {
	c.JSON(http.StatusOK, s.securitySettingsBody())
}

type securitySettingsWrite struct {
	ReauthEnforce *bool `json:"reauth_enforce"`
}

// putSecuritySettings is PUT /settings/security. The route demands a fresh
// POST /auth/reauth and a written reason even while the option is off, so a
// stolen session cannot switch the protection off (or on) silently.
func (s *Server) putSecuritySettings(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		abortJSON(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	var in securitySettingsWrite
	if err := c.ShouldBindJSON(&in); err != nil || in.ReauthEnforce == nil {
		fail(c, http.StatusBadRequest, "reauth_enforce is required (true or false)")
		return
	}
	before := s.reauthEnforced()
	if err := s.setReauthEnforced(*in.ReauthEnforce, ident.User.ID); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	auditCapture(c, gin.H{"reauth_enforce": before}, gin.H{"reauth_enforce": *in.ReauthEnforce})
	c.JSON(http.StatusOK, s.securitySettingsBody())
}
