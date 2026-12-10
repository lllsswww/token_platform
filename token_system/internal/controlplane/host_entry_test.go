package controlplane

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"

	"github.com/gin-gonic/gin"
)

func hostEntryServer(portal, console string, ident auth.Identity) *gin.Engine {
	s := &Server{
		Auth:        &stubAuth{name: ident.User.Name, password: "secret1", ident: ident},
		Sessions:    auth.NewMemoryStore(time.Hour),
		PortalHost:  portal,
		ConsoleHost: console,
	}
	return s.Engine()
}

func hostTestPlatform() auth.Identity {
	return auth.Identity{
		User:      auth.UserInfo{ID: 1, Name: "admin"},
		Roles:     []string{"platform_admin"},
		DataScope: auth.DataScope{Type: "platform"},
	}
}

func hostTestTenant() auth.Identity {
	tid := int64(9)
	return auth.Identity{
		User:      auth.UserInfo{ID: 4, Name: "tenant@example.com"},
		Roles:     []string{"tenant_admin"},
		DataScope: auth.DataScope{Type: "tenant", TenantID: &tid},
	}
}

func loginAt(r *gin.Engine, host, name, password, entry string) *httptest.ResponseRecorder {
	body := `{"name":"` + name + `","password":"` + password + `","entry":"` + entry + `"}`
	return do(r, http.MethodPost, "/api/v1/auth/login", body, withHost(host))
}

func TestPortalHostRefusesConsoleEntry(t *testing.T) {
	r := hostEntryServer("portal.example.com", "console.internal.example.com", hostTestPlatform())
	w := loginAt(r, "portal.example.com", "admin", "secret1", "console")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "WRONG_ENTRY") {
		t.Fatalf("platform login on the portal host: %d %s", w.Code, w.Body.String())
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatalf("no session may be issued: %v", w.Result().Cookies())
	}
	// The host is checked before the password, so a wrong password does not become a 401 or a lockout count.
	for i := 0; i < 7; i++ {
		w = loginAt(r, "portal.example.com", "admin", "wrong", "console")
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "WRONG_ENTRY") {
			t.Fatalf("attempt %d: %d %s", i+1, w.Code, w.Body.String())
		}
	}
	if ok := loginAt(r, "console.internal.example.com", "admin", "secret1", "console"); ok.Code != http.StatusOK {
		t.Fatalf("platform login on the console host: %d %s", ok.Code, ok.Body.String())
	}
}

func TestConsoleHostRefusesPortalEntry(t *testing.T) {
	r := hostEntryServer("portal.example.com", "console.internal.example.com", hostTestTenant())
	w := loginAt(r, "console.internal.example.com", "tenant@example.com", "secret1", "portal")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "WRONG_ENTRY") {
		t.Fatalf("portal entry on the console host: %d %s", w.Code, w.Body.String())
	}
	if ok := loginAt(r, "portal.example.com", "tenant@example.com", "secret1", "portal"); ok.Code != http.StatusOK {
		t.Fatalf("tenant login on the portal host: %d %s", ok.Code, ok.Body.String())
	}
}

func TestHostMatchIgnoresPortAndCase(t *testing.T) {
	r := hostEntryServer("Portal.Example.com", "console.internal.example.com", hostTestPlatform())
	w := loginAt(r, "portal.example.com:8088", "admin", "secret1", "console")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "WRONG_ENTRY") {
		t.Fatalf("host with a port must still be the portal: %d %s", w.Code, w.Body.String())
	}
}

func TestUnknownHostKeepsPreviousBehavior(t *testing.T) {
	r := hostEntryServer("portal.example.com", "console.internal.example.com", hostTestPlatform())
	// install.sh check logs in against 127.0.0.1:8081 directly.
	if ok := loginAt(r, "127.0.0.1:8081", "admin", "secret1", "console"); ok.Code != http.StatusOK {
		t.Fatalf("local health login: %d %s", ok.Code, ok.Body.String())
	}
	if bad := loginAt(r, "127.0.0.1:8081", "admin", "secret1", "portal"); bad.Code != http.StatusForbidden {
		t.Fatalf("the account check still applies: %d %s", bad.Code, bad.Body.String())
	}
}

func TestHostEntryOffWhenUnset(t *testing.T) {
	r := hostEntryServer("", "", hostTestPlatform())
	if ok := loginAt(r, "portal.example.com", "admin", "secret1", "console"); ok.Code != http.StatusOK {
		t.Fatalf("unset hosts must not restrict the entry: %d %s", ok.Code, ok.Body.String())
	}
}

func TestSameNameOnBothSidesDoesNotRestrict(t *testing.T) {
	r := hostEntryServer("site.example.com", "site.example.com", hostTestPlatform())
	if ok := loginAt(r, "site.example.com", "admin", "secret1", "console"); ok.Code != http.StatusOK {
		t.Fatalf("ambiguous host config must not lock everyone out: %d %s", ok.Code, ok.Body.String())
	}
}

func hostContext(host string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.Host = host
	return c
}

func TestHostOriginFollowsRequestHostAndPublicScheme(t *testing.T) {
	s := &Server{
		PublicBase:  "https://console.internal.example.com",
		PortalHost:  "portal.example.com",
		ConsoleHost: "console.internal.example.com",
	}
	if got := s.downloadOrigin(hostContext("portal.example.com")); got != "https://portal.example.com" {
		t.Fatalf("portal download origin = %q", got)
	}
	if got := s.logoutOrigin(hostContext("portal.example.com")); got != "https://portal.example.com" {
		t.Fatalf("portal logout origin = %q", got)
	}
	if got := s.loginLandingPath(hostContext("portal.example.com")); got != "/portal/login" {
		t.Fatalf("portal landing = %q", got)
	}
	if got := s.logoutOrigin(hostContext("console.internal.example.com")); got != "https://console.internal.example.com" {
		t.Fatalf("console logout origin = %q", got)
	}
	if got := s.loginLandingPath(hostContext("console.internal.example.com")); got != "/login" {
		t.Fatalf("console landing = %q", got)
	}
	// A Host that is neither site never becomes a link base: logout keeps PublicBase.
	if got := s.logoutOrigin(hostContext("evil.example.net")); got != "https://console.internal.example.com" {
		t.Fatalf("unknown host logout origin = %q", got)
	}
	if got := s.downloadOrigin(hostContext("evil.example.net")); got != "http://evil.example.net" {
		t.Fatalf("unknown host keeps the previous download base, got %q", got)
	}
}

func TestHostOriginKeepsPortFromHost(t *testing.T) {
	s := &Server{PublicBase: "https://console.example.com", PortalHost: "portal.example.com"}
	if got := s.downloadOrigin(hostContext("portal.example.com:8443")); got != "https://portal.example.com:8443" {
		t.Fatalf("origin = %q", got)
	}
}

func TestHostNameParsing(t *testing.T) {
	cases := map[string]string{
		"Portal.Example.COM":           "portal.example.com",
		"portal.example.com:8088":      "portal.example.com",
		"https://portal.example.com/x": "portal.example.com",
		" 10.0.0.5:8080 ":              "10.0.0.5",
		"[::1]:8081":                   "::1",
		"":                             "",
	}
	for in, want := range cases {
		if got := hostName(in); got != want {
			t.Errorf("hostName(%q) = %q, want %q", in, got, want)
		}
	}
}
