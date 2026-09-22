package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"token_system/internal/secret"
)

type Service struct {
	Local        *Local
	Dir          IdPDirectory
	LocalEnabled bool
	Resolver     secret.Resolver
	States       StateStore
	HTTP         *http.Client
	PublicBase   string
}

func NewService(dir IdPDirectory, localEnabled bool) *Service {
	return &Service{
		Local:        NewLocal(dir),
		Dir:          dir,
		LocalEnabled: localEnabled,
		States:       NewMemoryStateStore(10 * time.Minute),
		HTTP:         &http.Client{Timeout: 12 * time.Second},
	}
}

func (s *Service) http() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return http.DefaultClient
}

func (s *Service) Authenticate(ctx context.Context, name, password string) (Principal, error) {
	if s.LocalEnabled {
		p, err := s.Local.Authenticate(ctx, name, password)
		if err == nil {
			return p, nil
		}
	} else if password == "" || strings.TrimSpace(name) == "" {
		dummyVerify(password)
		return Principal{}, ErrInvalidCredentials
	}
	p, err := s.authenticateLDAP(ctx, name, password)
	if err != nil {
		if !errors.Is(err, ErrInvalidCredentials) && !errors.Is(err, ErrSSONotConfigured) {
			log.Printf("sso ldap: %v", err)
		}
		if s.LocalEnabled {
			return Principal{}, ErrInvalidCredentials
		}
		dummyVerify(password)
		return Principal{}, ErrInvalidCredentials
	}
	return p, nil
}

func (s *Service) CurrentUser(ctx context.Context, userID int64) (Identity, error) {
	ident, err := s.Local.CurrentUser(ctx, userID)
	if err != nil {
		return Identity{}, err
	}
	u, err := s.Dir.GetAdminUser(userID)
	if err != nil {
		return Identity{}, err
	}
	ident.User.Email = u.Email
	if u.IdPID != nil {
		idp, err := s.Dir.GetIdPConfig(*u.IdPID)
		if err == nil {
			ident.IdP = idp.Type
		}
	}
	return ident, nil
}

func (s *Service) Methods(ctx context.Context) (Methods, error) {
	_ = ctx
	out := Methods{LocalEnabled: s.LocalEnabled, Items: []IdPPublic{}}
	if s.Dir == nil {
		return out, nil
	}
	items, err := s.Dir.ListEnabledIdPs()
	if err != nil {
		return out, err
	}
	for _, it := range items {
		if it.Type != "oidc" && it.Type != "ldap" {
			continue
		}
		out.Items = append(out.Items, IdPPublic{ID: it.ID, Name: it.Name, Type: it.Type})
	}
	return out, nil
}

func (s *Service) StartSSO(ctx context.Context, idpID int64, returnTo string) (string, error) {
	idp, err := s.enabledIdP(idpID)
	if err != nil {
		return "", err
	}
	if idp.Type != "oidc" {
		return "", ErrSSONotConfigured
	}
	extra := ParseExtra(idp.Extra)
	disc, err := s.fetchDiscovery(ctx, idp.Issuer)
	if err != nil {
		log.Printf("sso discovery: %v", err)
		return "", ErrInvalidCredentials
	}
	nonce := uuid.NewString()
	stateKey, err := s.States.Put(ctx, SSOState{IdPID: idp.ID, Nonce: nonce, ReturnTo: sanitizeReturnTo(returnTo)})
	if err != nil {
		return "", err
	}
	redirectURI := s.redirectURI(extra)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", idp.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", strings.Join(extra.ScopeList(), " "))
	q.Set("state", stateKey)
	q.Set("nonce", nonce)
	sep := "?"
	if strings.Contains(disc.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return disc.AuthorizationEndpoint + sep + q.Encode(), nil
}

func (s *Service) HandleCallback(ctx context.Context, in CallbackInput) (Principal, string, error) {
	if strings.TrimSpace(in.State) == "" || strings.TrimSpace(in.Code) == "" {
		return Principal{}, "", ErrInvalidCredentials
	}
	st, err := s.States.Take(ctx, in.State)
	if err != nil {
		return Principal{}, "", ErrInvalidCredentials
	}
	idp, err := s.enabledIdP(st.IdPID)
	if err != nil {
		return Principal{}, "", ErrInvalidCredentials
	}
	if idp.Type != "oidc" {
		return Principal{}, "", ErrInvalidCredentials
	}
	extra := ParseExtra(idp.Extra)
	disc, err := s.fetchDiscovery(ctx, idp.Issuer)
	if err != nil {
		log.Printf("sso discovery: %v", err)
		return Principal{}, "", ErrInvalidCredentials
	}
	secretVal, err := s.resolveSecret(idp.ClientSecretRef)
	if err != nil {
		log.Printf("sso secret: %v", err)
		return Principal{}, "", ErrInvalidCredentials
	}
	idToken, _, err := s.exchangeCode(ctx, disc.TokenEndpoint, idp.ClientID, secretVal, in.Code, s.redirectURI(extra))
	if err != nil {
		log.Printf("sso token: %v", err)
		return Principal{}, "", ErrInvalidCredentials
	}
	claims, err := s.verifyIDToken(ctx, idToken, disc.Issuer, idp.ClientID, st.Nonce, disc.JWKSURI, secretVal)
	if err != nil {
		log.Printf("sso id_token: %v", err)
		return Principal{}, "", ErrInvalidCredentials
	}
	groups := claimsGroups(claims, extra, jwtPayload(idToken))
	p, err := s.provision(ctx, idp, extra, claims.Sub, displayName(claims), claims.Email, groups)
	if err != nil {
		return Principal{}, "", err
	}
	return p, st.ReturnTo, nil
}

func (s *Service) LogoutURL(ctx context.Context, userID int64, postLogoutRedirect string) (string, error) {
	u, err := s.Dir.GetAdminUser(userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	if u.IdPID == nil {
		return "", nil
	}
	idp, err := s.Dir.GetIdPConfig(*u.IdPID)
	if err != nil {
		return "", nil
	}
	extra := ParseExtra(idp.Extra)
	if !extra.FederatedLogout {
		return "", nil
	}
	endpoint := strings.TrimSpace(extra.EndSessionEndpoint)
	if endpoint == "" && idp.Type == "oidc" && idp.Issuer != "" {
		if disc, err := s.fetchDiscovery(ctx, idp.Issuer); err == nil {
			endpoint = disc.EndSessionEndpoint
		}
	}
	if endpoint == "" {
		return "", nil
	}
	if strings.TrimSpace(postLogoutRedirect) == "" {
		return endpoint, nil
	}
	u2, err := url.Parse(endpoint)
	if err != nil {
		return endpoint, nil
	}
	q := u2.Query()
	q.Set("post_logout_redirect_uri", postLogoutRedirect)
	u2.RawQuery = q.Encode()
	return u2.String(), nil
}

func (s *Service) authenticateLDAP(ctx context.Context, name, password string) (Principal, error) {
	_ = ctx
	if s.Dir == nil {
		return Principal{}, ErrSSONotConfigured
	}
	items, err := s.Dir.ListEnabledIdPs()
	if err != nil {
		return Principal{}, err
	}
	var last error = ErrSSONotConfigured
	for _, idp := range items {
		if idp.Type != "ldap" {
			continue
		}
		extra := ParseExtra(idp.Extra)
		ident, err := ldapAuthenticate(extra, name, password)
		if err != nil {
			last = err
			continue
		}
		return s.provision(ctx, idp, extra, ident.Sub, ident.Name, ident.Email, ident.Groups)
	}
	return Principal{}, last
}

func (s *Service) provision(ctx context.Context, idp IdPConfig, extra IdPExtra, sub, name, email string, groups []string) (Principal, error) {
	_ = ctx
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return Principal{}, ErrInvalidCredentials
	}
	existing, err := s.Dir.GetAdminUserByIdP(idp.ID, sub)
	if err == nil {
		if existing.Status != "active" {
			return Principal{}, ErrInvalidCredentials
		}
		return Principal{UserID: existing.ID, Name: existing.Name}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Principal{}, err
	}
	maps, err := s.Dir.ListIdPRoleMaps(idp.ID)
	if err != nil {
		return Principal{}, err
	}
	roleCodes := MapGroupsToRoles(groups, maps, extra.DefaultRoleCode)
	roleIDs := make([]int64, 0, len(roleCodes))
	for _, code := range roleCodes {
		r, err := s.Dir.GetAuthRoleByCode(code)
		if err != nil || r.Status != "active" {
			continue
		}
		roleIDs = append(roleIDs, r.ID)
	}
	if len(roleIDs) == 0 {
		log.Printf("sso provision: no mapped role for idp=%d sub=%s", idp.ID, sub)
		return Principal{}, ErrInvalidCredentials
	}
	uname := uniqueNameCandidate(name, email, idp.ID, sub)
	id, err := s.Dir.CreateSSOUser(uname, email, "active", idp.ID, sub)
	if err != nil {
		if existing, err2 := s.Dir.GetAdminUserByIdP(idp.ID, sub); err2 == nil {
			if existing.Status != "active" {
				return Principal{}, ErrInvalidCredentials
			}
			return Principal{UserID: existing.ID, Name: existing.Name}, nil
		}
		if !isDupErr(err) {
			return Principal{}, err
		}
		for i := 0; i < 5; i++ {
			uname = uniqueNameCandidate(fmt.Sprintf("%s-%d", uname, i+1), email, idp.ID, sub)
			id, err = s.Dir.CreateSSOUser(uname, email, "active", idp.ID, sub)
			if err == nil {
				break
			}
			if existing, err2 := s.Dir.GetAdminUserByIdP(idp.ID, sub); err2 == nil {
				if existing.Status != "active" {
					return Principal{}, ErrInvalidCredentials
				}
				return Principal{UserID: existing.ID, Name: existing.Name}, nil
			}
			if !isDupErr(err) {
				return Principal{}, err
			}
		}
		if err != nil {
			return Principal{}, err
		}
	}
	if err := s.Dir.ReplaceUserRoles(id, roleIDs); err != nil {
		return Principal{}, err
	}
	return Principal{UserID: id, Name: uname}, nil
}

func isDupErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "Duplicate")
}

func uniqueNameCandidate(name, email string, idpID int64, sub string) string {
	for _, v := range []string{name, email} {
		v = sanitizeName(v)
		if v != "" {
			return v
		}
	}
	return sanitizeName(fmt.Sprintf("sso-%d-%s", idpID, shortSub(sub)))
}

func sanitizeName(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range v {
		if unicode.IsSpace(r) {
			b.WriteByte('-')
			continue
		}
		if r == '/' || r == '\\' || r == '@' {
			b.WriteByte('-')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

func shortSub(sub string) string {
	sub = strings.TrimSpace(sub)
	if len(sub) > 24 {
		return sub[:24]
	}
	return sub
}

func (s *Service) enabledIdP(id int64) (IdPConfig, error) {
	idp, err := s.Dir.GetIdPConfig(id)
	if err != nil {
		return IdPConfig{}, err
	}
	if idp.Status != "enabled" {
		return IdPConfig{}, ErrSSONotConfigured
	}
	return idp, nil
}

func (s *Service) redirectURI(extra IdPExtra) string {
	if strings.TrimSpace(extra.RedirectURI) != "" {
		return strings.TrimSpace(extra.RedirectURI)
	}
	base := strings.TrimRight(s.PublicBase, "/")
	if base == "" {
		base = "http://127.0.0.1:8081"
	}
	return base + "/api/v1/auth/sso/callback"
}

func (s *Service) resolveSecret(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	if s.Resolver == nil {
		return "", fmt.Errorf("resolver missing")
	}
	return s.Resolver.Resolve(ref)
}

func sanitizeReturnTo(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") {
		return "/home"
	}
	return v
}
