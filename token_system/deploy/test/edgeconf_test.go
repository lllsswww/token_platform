// Package edgetest checks the nginx config that deploy/install.sh generates for the
// public deployment. There is no nginx or Docker on a development machine, so this
// reads the generated file and applies nginx's location-matching rules to a list of
// requests. It proves the whitelist, not that the load balancer, firewall or a real
// nginx behave the same; see TEST-PENDING.md for those checks.
package edgetest

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"token_system/internal/controlplane"
)

func init() { gin.SetMode(gin.TestMode) }

// ---- a small nginx config reader -------------------------------------------------

type node struct {
	name string
	args []string
	kids []*node
}

func tokenize(src string) []string {
	var toks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(src); i++ {
		ch := src[i]
		switch {
		case ch == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case ch == '\'' || ch == '"':
			cur.WriteByte(ch)
			for i++; i < len(src) && src[i] != ch; i++ {
				cur.WriteByte(src[i])
			}
			cur.WriteByte(ch)
		case ch == '{' || ch == '}' || ch == ';':
			flush()
			toks = append(toks, string(ch))
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
			flush()
		default:
			cur.WriteByte(ch)
		}
	}
	flush()
	return toks
}

func parse(src string) []*node {
	toks := tokenize(src)
	pos := 0
	var block func() []*node
	block = func() []*node {
		var out []*node
		var words []string
		for pos < len(toks) {
			t := toks[pos]
			pos++
			switch t {
			case ";":
				if len(words) > 0 {
					out = append(out, &node{name: words[0], args: words[1:]})
				}
				words = nil
			case "{":
				n := &node{}
				if len(words) > 0 {
					n.name, n.args = words[0], words[1:]
				}
				n.kids = block()
				out = append(out, n)
				words = nil
			case "}":
				return out
			default:
				words = append(words, t)
			}
		}
		return out
	}
	return block()
}

type location struct {
	mod string // "", "=", "^~", "~"
	pat string
	re  *regexp.Regexp
	n   *node
}

type server struct {
	listen  string
	def     bool
	names   []string
	locs    []location
	bodyMax string
}

func (c *conf) load(t *testing.T, src string) {
	tree := parse(src)
	var http *node
	for _, n := range tree {
		if n.name == "http" {
			http = n
		}
	}
	if http == nil {
		t.Fatal("no http block")
	}
	c.httpBody = "1m"
	for _, n := range http.kids {
		switch n.name {
		case "client_max_body_size":
			c.httpBody = n.args[0]
		case "server":
			s := &server{bodyMax: c.httpBody}
			for _, d := range n.kids {
				switch d.name {
				case "listen":
					s.listen = d.args[0]
					for _, a := range d.args[1:] {
						if a == "default_server" {
							s.def = true
						}
					}
				case "server_name":
					s.names = d.args
				case "client_max_body_size":
					s.bodyMax = d.args[0]
				case "location":
					l := location{n: d}
					switch {
					case len(d.args) == 1:
						l.pat = d.args[0]
					default:
						l.mod, l.pat = d.args[0], d.args[1]
					}
					if l.mod == "~" {
						re, err := regexp.Compile(l.pat)
						if err != nil {
							t.Fatalf("regex %q: %v", l.pat, err)
						}
						l.re = re
					}
					s.locs = append(s.locs, l)
				}
			}
			c.servers = append(c.servers, s)
		}
	}
}

type conf struct {
	httpBody string
	servers  []*server
}

type outcome struct {
	code    int    // 0 when the request is proxied
	proxy   string // proxy_pass target
	bodyMax string
	nobuf   bool
}

func (o outcome) String() string {
	if o.code != 0 {
		return strconv.Itoa(o.code)
	}
	return "proxy " + o.proxy
}

func (c *conf) pick(listen, host string) *server {
	var def *server
	for _, s := range c.servers {
		if s.listen != listen {
			continue
		}
		if s.def {
			def = s
		}
		for _, n := range s.names {
			if n != "_" && strings.EqualFold(n, host) {
				return s
			}
		}
	}
	return def
}

func (s *server) match(method, path string) *location {
	// exact
	for i := range s.locs {
		if s.locs[i].mod == "=" && s.locs[i].pat == path {
			return &s.locs[i]
		}
	}
	// longest prefix (plain or ^~)
	var best *location
	for i := range s.locs {
		l := &s.locs[i]
		if (l.mod == "" || l.mod == "^~") && strings.HasPrefix(path, l.pat) {
			if best == nil || len(l.pat) > len(best.pat) {
				best = l
			}
		}
	}
	if best != nil && best.mod == "^~" {
		return best
	}
	for i := range s.locs {
		if s.locs[i].mod == "~" && s.locs[i].re.MatchString(path) {
			return &s.locs[i]
		}
	}
	return best
}

func (c *conf) serve(listen, host, method, path string, hdr map[string]string) outcome {
	s := c.pick(listen, host)
	if s == nil {
		return outcome{code: 444}
	}
	l := s.match(method, path)
	if l == nil {
		return outcome{code: 404}
	}
	out := outcome{bodyMax: s.bodyMax}
	var proxy string
	// rewrite phase: if / return
	for _, d := range l.n.kids {
		switch d.name {
		case "if":
			if strings.Contains(strings.Join(d.args, " "), "$http_x_forwarded_for") && hdr["X-Forwarded-For"] != "" {
				return outcome{code: 404}
			}
		case "return":
			code, _ := strconv.Atoi(d.args[0])
			return outcome{code: code}
		case "client_max_body_size":
			out.bodyMax = d.args[0]
		case "proxy_pass":
			proxy = d.args[0]
		case "proxy_buffering":
			out.nobuf = d.args[0] == "off"
		}
	}
	// access phase: limit_except
	for _, d := range l.n.kids {
		if d.name != "limit_except" {
			continue
		}
		ok := false
		for _, m := range d.args {
			if m == method || (m == "GET" && method == "HEAD") {
				ok = true
			}
		}
		if !ok {
			return outcome{code: 403}
		}
	}
	if proxy == "" {
		return outcome{code: 404}
	}
	out.proxy = proxy
	return out
}

// ---- fixture ---------------------------------------------------------------------

func bashPath() string {
	for _, p := range []string{`D:\Program Files\Git\bin\bash.exe`, `C:\Program Files\Git\bin\bash.exe`} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("bash"); err == nil {
		// WSL's bash.exe stub on Windows cannot run the script.
		l := strings.ToLower(p)
		if !strings.Contains(l, `system32`) && !strings.Contains(l, `windowsapps`) {
			return p
		}
	}
	return ""
}

func loadGenerated(t *testing.T) *conf {
	t.Helper()
	bash := bashPath()
	if bash == "" {
		t.Skip("bash not available")
	}
	out := filepath.Join(t.TempDir(), "edge.conf")
	cmd := exec.Command(bash, "gen_edge_conf.sh", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate: %v\n%s", err, b)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	c := &conf{}
	c.load(t, string(raw))
	return c
}

const (
	edge    = "10.0.0.5:8088"
	console = "10.0.0.5:8089"
	cluster = "10.0.0.5:8090"
	portal  = "portal.example.com"
	api     = "api.example.com"
	cons    = "console.internal.example.com"
)

type req struct {
	listen, host, method, path string
	xff                        string
	want                       string // "404", "403", or "proxy <target>"
}

func check(t *testing.T, c *conf, cases []req) {
	t.Helper()
	for _, r := range cases {
		hdr := map[string]string{}
		if r.xff != "" {
			hdr["X-Forwarded-For"] = r.xff
		}
		got := c.serve(r.listen, r.host, r.method, r.path, hdr).String()
		if got != r.want {
			t.Errorf("%s %s%s -> %s, want %s", r.method, r.host, r.path, got, r.want)
		}
	}
}

const (
	cp = "proxy http://127.0.0.1:8081"
	gw = "proxy http://127.0.0.1:8080"
)

func TestPublicEdgeHasNoDefaultSite(t *testing.T) {
	c := loadGenerated(t)
	check(t, c, []req{
		{edge, "", http.MethodGet, "/", "", "404"},
		{edge, "10.0.0.5", http.MethodGet, "/login", "", "404"},
		{edge, "10.0.0.5", http.MethodGet, "/v1/models", "", "404"},
		{edge, "10.0.0.5", http.MethodGet, "/api/v1/auth/methods", "", "404"},
		{edge, "evil.example.net", http.MethodGet, "/metrics", "", "404"},
		{edge, "evil.example.net", http.MethodGet, "/internal/v1/config/snapshot", "", "404"},
		// Load balancer probe: no X-Forwarded-For. Customer traffic always carries one.
		{edge, "10.0.0.5", http.MethodGet, "/healthz", "", gw + "/healthz"},
		{edge, "10.0.0.5", http.MethodGet, "/healthz", "203.0.113.9", "404"},
		{edge, "10.0.0.5", http.MethodGet, "/readyz", "203.0.113.9", "404"},
	})
}

func TestAPISiteOnlyServesV1(t *testing.T) {
	c := loadGenerated(t)
	check(t, c, []req{
		{edge, api, http.MethodGet, "/v1/models", "", gw},
		{edge, api, http.MethodPost, "/v1/chat/completions", "", gw},
		{edge, api, http.MethodPost, "/v1/images/generations", "", gw},
		{edge, api, http.MethodGet, "/v1/videos/abc", "", gw},
		{edge, api, http.MethodGet, "/", "", "404"},
		{edge, api, http.MethodGet, "/login", "", "404"},
		{edge, api, http.MethodGet, "/api/v1/auth/me", "", "404"},
		{edge, api, http.MethodGet, "/internal/v1/tokens/by-hash/x", "", "404"},
		{edge, api, http.MethodPost, "/agent/v1/heartbeat", "", "404"},
		{edge, api, http.MethodGet, "/metrics", "", "404"},
		{edge, api, http.MethodGet, "/metrics", "203.0.113.9", "404"},
		{edge, api, http.MethodPost, "/api/v1/payments/callback", "", "404"},
		{edge, api, http.MethodGet, "/healthz", "", gw + "/healthz"},
		{edge, api, http.MethodGet, "/healthz", "203.0.113.9", "404"},
	})
	o := c.serve(edge, api, http.MethodPost, "/v1/chat/completions", nil)
	if !o.nobuf {
		t.Error("streaming responses need proxy_buffering off on /v1/")
	}
	if o.bodyMax != "20m" {
		t.Errorf("API body limit = %q", o.bodyMax)
	}
}

func TestPortalWhitelist(t *testing.T) {
	c := loadGenerated(t)
	p := func(method, path, want string) req { return req{edge, portal, method, path, "", want} }
	check(t, c, []req{
		// pages
		p("GET", "/", cp), p("GET", "/portal/login", cp), p("GET", "/home", cp), p("GET", "/tokens", cp),
		p("GET", "/models", cp), p("GET", "/studio/chat", cp), p("GET", "/studio/image", cp),
		p("GET", "/billing-details", cp), p("GET", "/account/password", cp), p("GET", "/cashier/PAY-1", cp),
		p("GET", "/orders", cp), p("GET", "/members", cp), p("GET", "/assets/index-abc.js", cp),
		p("POST", "/home", "403"),
		// console pages and everything internal
		p("GET", "/login", "404"), p("GET", "/channels", "404"), p("GET", "/routes", "404"), p("GET", "/tenants", "404"),
		p("GET", "/users", "404"), p("GET", "/audit", "404"), p("GET", "/alerts", "404"), p("GET", "/compute/pools", "404"),
		p("GET", "/kyc-review", "404"), p("GET", "/token-blacklist", "404"), p("GET", "/tools", "404"),
		p("GET", "/internal/v1/config/snapshot", "404"), p("POST", "/agent/v1/tasks/claim", "404"),
		p("GET", "/metrics", "404"), p("GET", "/readyz", "404"), p("GET", "/v1/models", "404"),
		p("GET", "/healthz", cp+"/healthz"),
		// console APIs
		p("GET", "/api/v1/channels", "404"), p("GET", "/api/v1/channel-providers", "404"), p("GET", "/api/v1/routes", "404"),
		p("GET", "/api/v1/route-policies", "404"), p("GET", "/api/v1/tenants", "404"), p("GET", "/api/v1/iam/users", "404"),
		p("PUT", "/api/v1/settings/security", "404"), p("PUT", "/api/v1/rate-limits/1", "404"),
		p("POST", "/api/v1/safety/rules", "404"), p("POST", "/api/v1/validate-policies", "404"),
		p("GET", "/api/v1/counters", "404"), p("GET", "/api/v1/admission/meta", "404"),
		p("GET", "/api/v1/metering/pipeline", "404"), p("GET", "/api/v1/token-blacklist", "404"),
		p("GET", "/api/v1/ip-blacklist", "404"), p("GET", "/api/v1/exchange-rates", "404"),
		p("GET", "/api/v1/recon-tickets", "404"), p("GET", "/api/v1/compute/pools", "404"),
		p("GET", "/api/v1/health", "404"), p("GET", "/api/v1/traces/abc", "404"), p("GET", "/api/v1/alerts", "404"),
		p("GET", "/api/v1/audit", "404"), p("GET", "/api/v1/price-plans", "404"), p("POST", "/api/v1/price-plans/1/publish", "404"),
		p("GET", "/api/v1/holds", "404"), p("GET", "/api/v1/billing/anomalies", cp), p("POST", "/api/v1/billing/anomalies", "403"), p("GET", "/api/v1/billing/topups", "404"),
		// platform actions inside allowed prefixes
		p("POST", "/api/v1/accounts/1/test-topup", "404"), p("PUT", "/api/v1/accounts/1", "403"),
		p("POST", "/api/v1/payments/PAY1/sandbox-pay", "404"), p("POST", "/api/v1/payments/PAY1/refund", "404"),
		p("POST", "/api/v1/payments/PAY1/sync", "404"), p("POST", "/api/v1/payments/corporate", "403"),
		p("POST", "/api/v1/recharges/R1/confirm", "404"), p("POST", "/api/v1/orders/O1/confirm", "404"),
		p("POST", "/api/v1/orders/O1/refund", "404"), p("POST", "/api/v1/invoices/I1/issue", "404"),
		p("POST", "/api/v1/invoices/I1/credit", "404"), p("POST", "/api/v1/kyc/1/review", "404"),
		p("POST", "/api/v1/provisioning/1/retry", "404"), p("GET", "/api/v1/provisioning/1/force-release", "404"),
		p("POST", "/api/v1/resources/1/force-release", "404"), p("GET", "/api/v1/resources/1/force-release", "404"),
		p("POST", "/api/v1/credits", "403"), p("POST", "/api/v1/bills", "403"), p("POST", "/api/v1/bills/B1/adjust", "403"),
		p("POST", "/api/v1/bills/B1/pay", "403"), p("POST", "/api/v1/skus", "403"), p("POST", "/api/v1/tools", "403"),
		p("POST", "/api/v1/quotas", "403"), p("POST", "/api/v1/bundles", "403"), p("PUT", "/api/v1/sku-mappings/1", "403"),
		p("POST", "/api/v1/provisioning/stats", "403"),
		// public auth surface and callbacks
		p("POST", "/api/v1/auth/login", cp), p("POST", "/api/v1/auth/logout", cp), p("POST", "/api/v1/auth/register", cp),
		p("GET", "/api/v1/auth/methods", cp), p("GET", "/api/v1/auth/sso/start", cp), p("GET", "/api/v1/auth/sso/callback", cp),
		p("POST", "/api/v1/auth/sso/callback", cp), p("POST", "/api/v1/auth/phone/status", cp), p("POST", "/api/v1/auth/sms/send", cp),
		p("POST", "/api/v1/auth/verify-email", cp), p("POST", "/api/v1/auth/verify-email/resend", cp),
		p("POST", "/api/v1/auth/password/forgot", cp), p("POST", "/api/v1/auth/password/reset", cp), p("GET", "/api/v1/auth/login-log", cp),
		p("POST", "/api/v1/auth/password/other", "404"),
		// operator actions on accounts stay on the console
		p("POST", "/api/v1/iam/users/1/reset-password", "404"), p("POST", "/api/v1/iam/users/1/force-logout", "404"),
		p("GET", "/api/v1/iam/login-log", "404"),
		p("GET", "/api/v1/auth/me", cp), p("POST", "/api/v1/auth/password", cp), p("POST", "/api/v1/auth/reauth", cp),
		p("POST", "/api/v1/payments/callback", cp), p("POST", "/api/v1/payments/callback/wechat", cp),
		p("GET", "/api/v1/payments/callback", "403"), p("POST", "/api/v1/kyc/face/callback", cp),
		p("GET", "/api/v1/kb/objects", cp), p("POST", "/api/v1/kb/objects", "403"),
		// tenant surface
		p("GET", "/api/v1/tokens", cp), p("POST", "/api/v1/tokens", cp), p("POST", "/api/v1/tokens/9/rotate", cp),
		p("PUT", "/api/v1/tokens/9", cp), p("GET", "/api/v1/usage", cp), p("GET", "/api/v1/usage/summary", cp),
		p("GET", "/api/v1/usage/members", cp), p("POST", "/api/v1/usage", "403"),
		p("GET", "/api/v1/accounts", cp), p("GET", "/api/v1/accounts/1", cp), p("GET", "/api/v1/ledger", cp),
		p("POST", "/api/v1/recharges", cp), p("GET", "/api/v1/recharges/R1", cp), p("GET", "/api/v1/payments", cp),
		p("GET", "/api/v1/payments/PAY1", cp), p("POST", "/api/v1/orders", cp), p("POST", "/api/v1/orders/O1/pay", cp),
		p("POST", "/api/v1/orders/O1/close", cp), p("GET", "/api/v1/bills", cp), p("GET", "/api/v1/bills/B1", cp),
		p("POST", "/api/v1/bills/B1/settle", cp), p("POST", "/api/v1/invoices", cp), p("GET", "/api/v1/invoices/I1", cp),
		p("PUT", "/api/v1/invoice-profile", cp), p("POST", "/api/v1/invoice-profile/sync", cp), p("GET", "/api/v1/billing-guide", cp),
		p("GET", "/api/v1/credits", cp), p("GET", "/api/v1/price-plans/effective", cp), p("POST", "/api/v1/price-plans/quote", cp),
		p("GET", "/api/v1/spend-budgets", cp), p("POST", "/api/v1/spend-budgets", cp), p("DELETE", "/api/v1/spend-budgets/1", cp),
		p("GET", "/api/v1/quotas", cp),
		p("GET", "/api/v1/skus", cp), p("GET", "/api/v1/skus/1", cp), p("GET", "/api/v1/catalog/targets", cp),
		p("GET", "/api/v1/catalog/preview", cp), p("GET", "/api/v1/bundles", cp), p("GET", "/api/v1/bundle-scenarios", cp),
		p("GET", "/api/v1/sku-mappings", cp), p("GET", "/api/v1/provisioning", cp), p("GET", "/api/v1/provisioning/stats", cp),
		p("GET", "/api/v1/provisioning/events", cp), p("GET", "/api/v1/provisioning/5", cp), p("POST", "/api/v1/provisioning/5/release", cp),
		p("GET", "/api/v1/resources", cp), p("GET", "/api/v1/resources/5", cp), p("GET", "/api/v1/resources/5/samples", cp),
		p("POST", "/api/v1/resources/5/release", cp),
		p("GET", "/api/v1/members", cp), p("POST", "/api/v1/members/sub-accounts", cp), p("POST", "/api/v1/members/invites", cp),
		p("POST", "/api/v1/members/3/status", cp), p("GET", "/api/v1/me/invites", cp), p("POST", "/api/v1/me/invites/accept", cp),
		p("POST", "/api/v1/me/enterprise-email", cp), p("GET", "/api/v1/email-domains", cp), p("POST", "/api/v1/email-domains/verify", cp),
		p("GET", "/api/v1/kyc", cp), p("POST", "/api/v1/kyc", cp), p("POST", "/api/v1/kyc/documents", cp), p("GET", "/api/v1/kyc/documents", cp),
		p("POST", "/api/v1/kyc/1/payment", cp), p("POST", "/api/v1/kyc/1/payment/dispatch", "404"),
		p("POST", "/api/v1/kyc/1/face/start", cp), p("POST", "/api/v1/kyc/1/face/query", cp),
		p("GET", "/api/v1/knowledge-bases", cp), p("POST", "/api/v1/knowledge-bases/3/documents", cp),
		p("POST", "/api/v1/kb-documents/3/reindex", cp), p("GET", "/api/v1/kb-documents/3/download", cp), p("GET", "/api/v1/ai-entry", cp),
		p("POST", "/api/v1/studio/references", cp), p("GET", "/api/v1/studio/images", cp), p("GET", "/api/v1/studio/conversations", cp),
		p("GET", "/api/v1/agents", cp), p("POST", "/api/v1/agents/2/prompt-versions", cp), p("GET", "/api/v1/tools", cp),
		p("GET", "/api/v1/notifications", cp), p("POST", "/api/v1/notifications/read-all", cp), p("PUT", "/api/v1/notification-subscriptions", cp),
		p("GET", "/api/v1/notification-deliveries", cp), p("PUT", "/api/v1/notification-destinations/feishu", cp),
		p("POST", "/api/v1/exports", cp), p("GET", "/api/v1/exports/1", cp), p("GET", "/api/v1/exports/1/file", cp),
	})

	for _, up := range []string{"/api/v1/kyc/documents", "/api/v1/knowledge-bases/3/documents", "/api/v1/studio/references"} {
		o := c.serve(edge, portal, http.MethodPost, up, nil)
		if o.bodyMax != "20m" {
			t.Errorf("%s body limit = %q, want 20m", up, o.bodyMax)
		}
	}
	for _, other := range []string{"/api/v1/tokens", "/api/v1/auth/login", "/api/v1/orders"} {
		o := c.serve(edge, portal, http.MethodPost, other, nil)
		if o.bodyMax != "1m" {
			t.Errorf("%s body limit = %q, want 1m", other, o.bodyMax)
		}
	}
	if o := c.serve(edge, portal, http.MethodGet, "/api/v1/provisioning/events", nil); !o.nobuf {
		t.Error("the provisioning stream needs proxy_buffering off")
	}
}

func TestConsoleEdge(t *testing.T) {
	c := loadGenerated(t)
	check(t, c, []req{
		{console, cons, http.MethodGet, "/login", "", cp},
		{console, cons, http.MethodGet, "/channels", "", cp},
		{console, cons, http.MethodGet, "/api/v1/channels", "", cp},
		{console, cons, http.MethodPost, "/api/v1/auth/login", "", cp},
		{console, cons, http.MethodGet, "/api/v1/provisioning/events", "", cp},
		{console, cons, http.MethodGet, "/internal/v1/config/snapshot", "", "404"},
		{console, cons, http.MethodGet, "/internal/oidc-test/jwks.json", "", "404"},
		{console, cons, http.MethodPost, "/agent/v1/heartbeat", "", "404"},
		{console, cons, http.MethodGet, "/v1/models", "", "404"},
		{console, cons, http.MethodGet, "/metrics", "", "404"},
		{console, "10.0.0.5", http.MethodGet, "/login", "", "404"},
		{console, portal, http.MethodGet, "/login", "", "404"},
	})
}

func TestClusterEdge(t *testing.T) {
	c := loadGenerated(t)
	inv := "proxy http://127.0.0.1:8084"
	check(t, c, []req{
		{cluster, "", http.MethodPost, "/agent/v1/heartbeat", "", cp},
		{cluster, "", http.MethodPost, "/agent/v1/tasks/claim", "", cp},
		{cluster, "", http.MethodPost, "/agent/v1/tasks/T1/result", "", cp},
		{cluster, "", http.MethodGet, "/agent/v1/heartbeat", "", "403"},
		{cluster, "", http.MethodPost, "/v1/inventory", "", inv},
		{cluster, "", http.MethodGet, "/v1/inventory", "", "403"},
		{cluster, "", http.MethodPost, "/v1/allocate", "", "404"},
		{cluster, "", http.MethodPost, "/v1/chat/completions", "", "404"},
		{cluster, "", http.MethodGet, "/login", "", "404"},
		{cluster, "", http.MethodPost, "/api/v1/auth/login", "", "404"},
		{cluster, "", http.MethodGet, "/internal/v1/config/snapshot", "", "404"},
		{cluster, "", http.MethodGet, "/healthz", "", cp + "/healthz"},
	})
}

// Every route the control plane registers, classified as the portal site would treat it.
// The allowed set is logged so a review can read what a tenant-facing site really exposes.
// The assertions below pin the routes that must never be reachable from the portal.
func TestPortalAgainstRegisteredRoutes(t *testing.T) {
	c := loadGenerated(t)
	srv := &controlplane.Server{WebDist: ""}
	routes := srv.Engine().Routes()
	idParam := regexp.MustCompile(`:[A-Za-z_]+`)

	never := []string{
		"/internal/", "/agent/", "/api/v1/channels", "/api/v1/channel-providers", "/api/v1/routes", "/api/v1/route-policies",
		"/api/v1/routing/", "/api/v1/tenants", "/api/v1/iam/", "/api/v1/settings/", "/api/v1/rate-limits", "/api/v1/validate-policies",
		"/api/v1/safety/", "/api/v1/counters", "/api/v1/admission/", "/api/v1/metering/", "/api/v1/token-blacklist", "/api/v1/ip-blacklist",
		"/api/v1/exchange-rates", "/api/v1/recon-tickets", "/api/v1/compute/", "/api/v1/health", "/api/v1/traces", "/api/v1/alerts", "/api/v1/audit",
		"/api/v1/holds", "/api/v1/billing/topups",
	}
	neverExact := map[string]bool{
		"POST /api/v1/accounts/:id/test-topup": true, "PUT /api/v1/accounts/:id": true,
		"POST /api/v1/payments/:no/sandbox-pay": true, "POST /api/v1/payments/:no/sync": true, "POST /api/v1/payments/:no/refund": true,
		"POST /api/v1/payments/corporate":    true,
		"POST /api/v1/recharges/:no/confirm": true, "POST /api/v1/orders/:no/confirm": true, "POST /api/v1/orders/:no/refund": true,
		"POST /api/v1/invoices/:no/issue": true, "POST /api/v1/invoices/:no/credit": true,
		"POST /api/v1/kyc/:id/review":            true,
		"POST /api/v1/kyc/:id/payment/dispatch": true,
		"POST /api/v1/provisioning/:id/retry": true, "GET /api/v1/provisioning/:id/force-release": true, "POST /api/v1/provisioning/:id/force-release": true,
		"GET /api/v1/resources/:id/force-release": true, "POST /api/v1/resources/:id/force-release": true,
		"POST /api/v1/credits": true, "POST /api/v1/bills": true, "POST /api/v1/bills/:no/collect": true, "POST /api/v1/bills/:no/pay": true,
		"POST /api/v1/bills/:no/reconcile": true, "POST /api/v1/bills/:no/adjust": true,
		"POST /api/v1/skus": true, "PUT /api/v1/skus/:id": true, "DELETE /api/v1/skus/:id": true,
		"POST /api/v1/quotas": true, "PUT /api/v1/quotas/:id": true, "DELETE /api/v1/quotas/:id": true,
		"POST /api/v1/bundles": true, "PUT /api/v1/bundles/:id": true, "POST /api/v1/bundle-scenarios": true,
		"POST /api/v1/sku-mappings": true, "PUT /api/v1/sku-mappings/:id": true,
		"POST /api/v1/tools": true, "PUT /api/v1/tools/:id": true,
		"POST /api/v1/price-plans": true, "PUT /api/v1/price-plans/:id": true, "POST /api/v1/price-plans/:id/publish": true,
		"GET /api/v1/price-plans": true,
	}

	var allowed []string
	for _, r := range routes {
		key := r.Method + " " + r.Path
		path := idParam.ReplaceAllString(r.Path, "7")
		o := c.serve(edge, portal, r.Method, path, nil)
		open := o.code == 0
		if open {
			allowed = append(allowed, key)
		}
		for _, pfx := range never {
			if strings.HasPrefix(r.Path, pfx) && open {
				t.Errorf("portal exposes %s", key)
			}
		}
		if neverExact[key] && open {
			t.Errorf("portal exposes %s", key)
		}
		// internal and agent routes are never reachable.
		if (strings.HasPrefix(r.Path, "/internal") || strings.HasPrefix(r.Path, "/agent")) && open {
			t.Errorf("portal exposes %s", key)
		}
	}
	sort.Strings(allowed)
	t.Logf("%d of %d registered routes are reachable on the portal:\n%s", len(allowed), len(routes), strings.Join(allowed, "\n"))
}

// Frontend API calls that the portal site would block. Console pages (channels, routes, tenants...)
// legitimately call these; the log lets a reviewer confirm nothing a tenant page needs is in it.
func TestFrontendCallsOnPortal(t *testing.T) {
	c := loadGenerated(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "api.js"))
	if err != nil {
		t.Skip("web/src/api.js not found")
	}
	callRe := regexp.MustCompile("(?s)request\\(\\s*([`'\"])(/api/v1/[^`'\"]*)[`'\"]\\s*(?:,\\s*\\{(.*?)\\}\\s*\\))?")
	methRe := regexp.MustCompile(`method:\s*'(\w+)'`)
	tmpl := regexp.MustCompile(`\$\{[^}]*\}`)
	qsRe := regexp.MustCompile(`\$\{qs.*$`)
	seen := map[string]bool{}
	var blocked []string
	for _, m := range callRe.FindAllStringSubmatch(string(raw), -1) {
		method := "GET"
		if mm := methRe.FindStringSubmatch(m[3]); mm != nil {
			method = mm[1]
		}
		p := strings.SplitN(tmpl.ReplaceAllString(qsRe.ReplaceAllString(m[2], ""), "7"), "?", 2)[0]
		k := method + " " + p
		if seen[k] {
			continue
		}
		seen[k] = true
		if o := c.serve(edge, portal, method, p, nil); o.code != 0 {
			blocked = append(blocked, k+" -> "+o.String())
		}
	}
	sort.Strings(blocked)
	t.Logf("%d frontend calls, %d blocked on the portal:\n%s", len(seen), len(blocked), strings.Join(blocked, "\n"))
}
