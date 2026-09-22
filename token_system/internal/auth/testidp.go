package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// TestIdP is a local OIDC identity source for development and tests.
type TestIdP struct {
	Issuer   string
	ClientID string
	Secret   string
	key      *rsa.PrivateKey
	mu       sync.Mutex
	codes    map[string]testGrant
	tokens   map[string]testGrant
}

type testGrant struct {
	Sub      string
	Email    string
	Name     string
	Nonce    string
	Groups   []string
	Redirect string
	Expires  time.Time
}

func NewTestIdP(issuer, clientID, secret string) (*TestIdP, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &TestIdP{
		Issuer:   strings.TrimRight(issuer, "/"),
		ClientID: clientID,
		Secret:   secret,
		key:      key,
		codes:    map[string]testGrant{},
		tokens:   map[string]testGrant{},
	}, nil
}

func (t *TestIdP) Mount(g gin.IRoutes) {
	g.GET("/.well-known/openid-configuration", t.discovery)
	g.GET("/jwks.json", t.jwks)
	g.GET("/authorize", t.authorize)
	g.POST("/authorize", t.authorize)
	g.POST("/token", t.token)
	g.GET("/userinfo", t.userinfo)
	g.GET("/end_session", t.endSession)
}

func (t *TestIdP) discovery(c *gin.Context) {
	iss := t.Issuer
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                iss,
		"authorization_endpoint":                iss + "/authorize",
		"token_endpoint":                        iss + "/token",
		"userinfo_endpoint":                     iss + "/userinfo",
		"jwks_uri":                              iss + "/jwks.json",
		"end_session_endpoint":                  iss + "/end_session",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"scopes_supported":                      []string{"openid", "profile", "email"},
	})
}

func (t *TestIdP) jwks(c *gin.Context) {
	n := t.key.N.Bytes()
	e := bigEndianInt(t.key.E)
	c.JSON(http.StatusOK, gin.H{
		"keys": []gin.H{{
			"kty": "RSA",
			"kid": "test-idp",
			"use": "sig",
			"alg": "RS256",
			"n":   base64.RawURLEncoding.EncodeToString(n),
			"e":   base64.RawURLEncoding.EncodeToString(e),
		}},
	})
}

func (t *TestIdP) authorize(c *gin.Context) {
	clientID := firstQuery(c, "client_id")
	redirect := firstQuery(c, "redirect_uri")
	state := firstQuery(c, "state")
	nonce := firstQuery(c, "nonce")
	if clientID != t.ClientID || redirect == "" {
		c.String(http.StatusBadRequest, "invalid_request")
		return
	}
	sub := strings.TrimSpace(firstQuery(c, "login_hint"))
	if sub == "" {
		sub = strings.TrimSpace(c.PostForm("username"))
	}
	groups := splitGroups(firstQuery(c, "groups"))
	if raw := strings.TrimSpace(c.PostForm("groups")); raw != "" {
		groups = splitGroups(raw)
	}
	if sub == "" && c.Request.Method == http.MethodGet {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, testLoginHTML)
		return
	}
	if sub == "" {
		c.String(http.StatusBadRequest, "invalid_request")
		return
	}
	code := uuid.NewString()
	t.mu.Lock()
	t.codes[code] = testGrant{
		Sub:      sub,
		Email:    sub + "@example.test",
		Name:     sub,
		Nonce:    nonce,
		Groups:   groups,
		Redirect: redirect,
		Expires:  time.Now().Add(5 * time.Minute),
	}
	t.mu.Unlock()
	u, err := url.Parse(redirect)
	if err != nil {
		c.String(http.StatusBadRequest, "invalid_request")
		return
	}
	q := u.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()
	c.Redirect(http.StatusFound, u.String())
}

func (t *TestIdP) token(c *gin.Context) {
	_ = c.Request.ParseForm()
	if c.PostForm("grant_type") != "authorization_code" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported_grant_type"})
		return
	}
	if c.PostForm("client_id") != t.ClientID || c.PostForm("client_secret") != t.Secret {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_client"})
		return
	}
	code := c.PostForm("code")
	t.mu.Lock()
	grant, ok := t.codes[code]
	if ok {
		delete(t.codes, code)
	}
	t.mu.Unlock()
	if !ok || time.Now().After(grant.Expires) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_grant"})
		return
	}
	if redir := c.PostForm("redirect_uri"); redir != "" && redir != grant.Redirect {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_grant"})
		return
	}
	access := uuid.NewString()
	idToken, err := t.signIDToken(grant, c.PostForm("client_id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	t.mu.Lock()
	t.tokens[access] = grant
	t.mu.Unlock()
	c.JSON(http.StatusOK, gin.H{
		"token_type":   "Bearer",
		"expires_in":   3600,
		"access_token": access,
		"id_token":     idToken,
	})
}

func (t *TestIdP) userinfo(c *gin.Context) {
	raw := c.GetHeader("Authorization")
	token := strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))
	t.mu.Lock()
	grant, ok := t.tokens[token]
	t.mu.Unlock()
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_token"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"sub":                grant.Sub,
		"email":              grant.Email,
		"name":               grant.Name,
		"preferred_username": grant.Name,
		"groups":             grant.Groups,
	})
}

func (t *TestIdP) endSession(c *gin.Context) {
	dest := firstQuery(c, "post_logout_redirect_uri")
	if dest == "" {
		c.Status(http.StatusNoContent)
		return
	}
	c.Redirect(http.StatusFound, dest)
}

func (t *TestIdP) signIDToken(g testGrant, clientID string) (string, error) {
	if clientID == "" {
		clientID = t.ClientID
	}
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "test-idp", "typ": "JWT"})
	now := time.Now().Unix()
	payload, _ := json.Marshal(map[string]any{
		"iss":                t.Issuer,
		"sub":                g.Sub,
		"aud":                clientID,
		"exp":                now + 3600,
		"iat":                now,
		"nonce":              g.Nonce,
		"email":              g.Email,
		"name":               g.Name,
		"preferred_username": g.Name,
		"groups":             g.Groups,
	})
	h := base64.RawURLEncoding.EncodeToString(header)
	p := base64.RawURLEncoding.EncodeToString(payload)
	sum := sha256.Sum256([]byte(h + "." + p))
	sig, err := rsa.SignPKCS1v15(rand.Reader, t.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return h + "." + p + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func bigEndianInt(n int) []byte {
	if n == 0 {
		return []byte{0}
	}
	var b []byte
	for v := n; v > 0; v >>= 8 {
		b = append([]byte{byte(v)}, b...)
	}
	return b
}

func firstQuery(c *gin.Context, key string) string {
	if v := strings.TrimSpace(c.Query(key)); v != "" {
		return v
	}
	return strings.TrimSpace(c.PostForm(key))
}

func splitGroups(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

const testLoginHTML = `<!doctype html>
<meta charset="utf-8">
<title>测试 IdP</title>
<body style="font-family:sans-serif;max-width:24rem;margin:3rem auto;">
<h1>测试身份源</h1>
<p>只用于本机验收。组名会按认证源映射表变成平台角色，页面仍只认能力码。</p>
<form method="post">
<label>账号 <input name="username" required autofocus></label><br><br>
<label>组（逗号分隔） <input name="groups" value="ops"></label><br><br>
<button type="submit">登录</button>
</form>
</body>`
