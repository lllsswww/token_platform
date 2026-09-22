package auth

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type oidcDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

type oidcClaims struct {
	Iss               string   `json:"iss"`
	Sub               string   `json:"sub"`
	Aud               audience `json:"aud"`
	Exp               int64    `json:"exp"`
	Iat               int64    `json:"iat"`
	Nonce             string   `json:"nonce"`
	Email             string   `json:"email"`
	Name              string   `json:"name"`
	PreferredUsername string   `json:"preferred_username"`
	Groups            []string `json:"groups"`
}

type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*a = []string{s}
		return nil
	}
	var arr []string
	if err := json.Unmarshal(b, &arr); err != nil {
		return err
	}
	*a = arr
	return nil
}

type jwksDoc struct {
	Keys []jwkKey `json:"keys"`
}

type jwkKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	K   string `json:"k"`
}

func (s *Service) fetchDiscovery(ctx context.Context, issuer string) (oidcDiscovery, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		return oidcDiscovery{}, fmt.Errorf("issuer required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return oidcDiscovery{}, err
	}
	res, err := s.http().Do(req)
	if err != nil {
		return oidcDiscovery{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return oidcDiscovery{}, fmt.Errorf("discovery status %d", res.StatusCode)
	}
	var doc oidcDiscovery
	if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
		return oidcDiscovery{}, err
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" {
		return oidcDiscovery{}, fmt.Errorf("discovery missing endpoints")
	}
	if doc.Issuer == "" {
		doc.Issuer = issuer
	}
	return doc, nil
}

func (s *Service) exchangeCode(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI string) (idToken, accessToken string, err error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.http().Do(req)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("token status %d", res.StatusCode)
	}
	var tok struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", "", err
	}
	if tok.IDToken == "" {
		return "", "", fmt.Errorf("missing id_token")
	}
	return tok.IDToken, tok.AccessToken, nil
}

func (s *Service) verifyIDToken(ctx context.Context, raw, issuer, clientID, nonce, jwksURI, clientSecret string) (oidcClaims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return oidcClaims{}, fmt.Errorf("malformed jwt")
	}
	headerJSON, err := b64Decode(parts[0])
	if err != nil {
		return oidcClaims{}, err
	}
	payloadJSON, err := b64Decode(parts[1])
	if err != nil {
		return oidcClaims{}, err
	}
	sig, err := b64Decode(parts[2])
	if err != nil {
		return oidcClaims{}, err
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return oidcClaims{}, err
	}
	signingInput := parts[0] + "." + parts[1]
	switch header.Alg {
	case "HS256":
		if clientSecret == "" {
			return oidcClaims{}, fmt.Errorf("hs256 without secret")
		}
		mac := hmac.New(sha256.New, []byte(clientSecret))
		mac.Write([]byte(signingInput))
		if !hmac.Equal(mac.Sum(nil), sig) {
			return oidcClaims{}, fmt.Errorf("bad signature")
		}
	case "RS256":
		if jwksURI == "" {
			return oidcClaims{}, fmt.Errorf("jwks_uri required")
		}
		key, err := s.lookupRSA(ctx, jwksURI, header.Kid)
		if err != nil {
			return oidcClaims{}, err
		}
		sum := sha256.Sum256([]byte(signingInput))
		if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
			return oidcClaims{}, fmt.Errorf("bad signature")
		}
	default:
		return oidcClaims{}, fmt.Errorf("unsupported alg")
	}
	var claims oidcClaims
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return oidcClaims{}, err
	}
	if claims.Iss != issuer {
		return oidcClaims{}, fmt.Errorf("iss mismatch")
	}
	if !audContains(claims.Aud, clientID) {
		return oidcClaims{}, fmt.Errorf("aud mismatch")
	}
	if claims.Exp <= time.Now().Unix() {
		return oidcClaims{}, fmt.Errorf("expired")
	}
	if nonce != "" && claims.Nonce != nonce {
		return oidcClaims{}, fmt.Errorf("nonce mismatch")
	}
	if claims.Sub == "" {
		return oidcClaims{}, fmt.Errorf("missing sub")
	}
	return claims, nil
}

func (s *Service) lookupRSA(ctx context.Context, jwksURI, kid string) (*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return nil, err
	}
	res, err := s.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks status %d", res.StatusCode)
	}
	var doc jwksDoc
	if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
		return nil, err
	}
	var chosen *jwkKey
	for i := range doc.Keys {
		k := &doc.Keys[i]
		if k.Kty != "RSA" {
			continue
		}
		if kid == "" || k.Kid == kid {
			chosen = k
			break
		}
	}
	if chosen == nil {
		return nil, fmt.Errorf("jwk not found")
	}
	return jwkToRSA(*chosen)
}

func jwkToRSA(k jwkKey) (*rsa.PublicKey, error) {
	nBytes, err := b64Decode(k.N)
	if err != nil {
		return nil, err
	}
	eBytes, err := b64Decode(k.E)
	if err != nil {
		return nil, err
	}
	var eInt int
	for _, b := range eBytes {
		eInt = eInt<<8 + int(b)
	}
	if eInt == 0 {
		eInt = 65537
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: eInt}, nil
}

func b64Decode(s string) ([]byte, error) {
	if raw, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

func audContains(aud audience, clientID string) bool {
	for _, a := range aud {
		if a == clientID {
			return true
		}
	}
	return false
}

func claimsGroups(claims oidcClaims, extra IdPExtra, payload json.RawMessage) []string {
	name := extra.GroupClaimName()
	if name == "groups" && len(claims.Groups) > 0 {
		return claims.Groups
	}
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil {
		return claims.Groups
	}
	v, ok := obj[name]
	if !ok {
		return claims.Groups
	}
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		return []string{t}
	default:
		return claims.Groups
	}
}

func jwtPayload(raw string) json.RawMessage {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := b64Decode(parts[1])
	if err != nil {
		return nil
	}
	return b
}

func displayName(claims oidcClaims) string {
	for _, v := range []string{claims.PreferredUsername, claims.Name, claims.Email, claims.Sub} {
		v = strings.TrimSpace(v)
		if v != "" {
			return v
		}
	}
	return claims.Sub
}
