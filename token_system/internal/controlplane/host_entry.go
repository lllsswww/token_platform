package controlplane

import (
	"net"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

// The portal and the console are one process behind separate host names. The
// entry sent in a login body is chosen by the client, so the request Host is the
// only thing that can tie "who may sign in here" to the site the request reached.
// With PORTAL_HOST and CONSOLE_HOST unset every host is "other" and nothing
// below changes the previous behavior.

type hostRole int

const (
	hostOther hostRole = iota
	hostPortal
	hostConsole
)

// hostName returns the lower-case host of a Host header or a configured value,
// without scheme, port or path.
func hostName(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return ""
	}
	if i := strings.Index(v, "://"); i >= 0 {
		v = v[i+3:]
	}
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		v = v[:i]
	}
	if h, _, err := net.SplitHostPort(v); err == nil {
		v = h
	}
	return strings.Trim(v, "[]")
}

// requestHostRole classifies the request by its Host header. The same name on
// both sides is a misconfiguration and is treated as "other" rather than guessed.
func (s *Server) requestHostRole(c *gin.Context) hostRole {
	portal, console := hostName(s.PortalHost), hostName(s.ConsoleHost)
	if portal != "" && portal == console {
		return hostOther
	}
	host := hostName(c.Request.Host)
	if host == "" {
		return hostOther
	}
	switch {
	case portal != "" && host == portal:
		return hostPortal
	case console != "" && host == console:
		return hostConsole
	}
	return hostOther
}

// entryAllowedForHost reports whether a login with this entry may be served on
// the request Host. The portal host only takes entry=portal and the console host
// only entry=console. Any other host (a local health check, a development setup)
// is not restricted here; the account check in auth.AllowsEntry still applies.
func (s *Server) entryAllowedForHost(c *gin.Context, entry string) bool {
	switch s.requestHostRole(c) {
	case hostPortal:
		return entry == "portal"
	case hostConsole:
		return entry == "console"
	}
	return true
}

// hostOrigin builds scheme://host for a request that reached the portal or the
// console host, so links handed back to the browser stay on the site it used.
// The scheme follows AUTH_PUBLIC_BASE (TLS ends at the load balancer, so the
// request itself arrives as plain HTTP). It reports false for any other host;
// callers then keep their previous origin.
func (s *Server) hostOrigin(c *gin.Context) (string, bool) {
	if s.requestHostRole(c) == hostOther {
		return "", false
	}
	scheme := "http"
	if u, err := url.Parse(strings.TrimSpace(s.PublicBase)); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		scheme = u.Scheme
	} else if c.Request.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + strings.TrimSpace(c.Request.Host), true
}

// loginLandingPath is where a browser returns after logging out on this host.
func (s *Server) loginLandingPath(c *gin.Context) string {
	if s.requestHostRole(c) == hostPortal {
		return "/portal/login"
	}
	return "/login"
}

// downloadOrigin is the base of a signed knowledge-base link.
func (s *Server) downloadOrigin(c *gin.Context) string {
	if origin, ok := s.hostOrigin(c); ok {
		return origin
	}
	return publicOrigin(c)
}
