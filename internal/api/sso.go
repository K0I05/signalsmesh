package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/K0I05/signalsmesh/internal/store"
)

// SSOProvider is an OpenID Connect identity provider users can sign in with.
type SSOProvider struct {
	ID             string            `json:"id"`             // short name used in URLs, like "google"
	Name           string            `json:"name"`           // button label
	Issuer         string            `json:"issuer"`         // like https://accounts.google.com
	ClientID       string            `json:"clientId"`       //
	ClientSecret   string            `json:"clientSecret"`   //
	Scopes         []string          `json:"scopes"`         // extra scopes beyond openid, email, profile
	AllowedDomains []string          `json:"allowedDomains"` // if set, only these email domains may sign in
	AutoCreate     bool              `json:"autoCreate"`     // create a user on first sign-in
	Workspace      string            `json:"workspace"`      // slug new users join
	Role           string            `json:"role"`           // their role there, default viewer
	GroupsClaim    string            `json:"groupsClaim"`    // ID token claim with group names, like "groups"
	GroupRoles     map[string]string `json:"groupRoles"`     // group -> "workspace-slug:role", applied on each sign-in
	TrustEmail     bool              `json:"trustEmail"`     // treat emails as verified when the provider omits email_verified
}

const (
	ssoStateTTL    = 10 * time.Minute
	ssoExchangeTTL = time.Minute
)

type ssoClient struct {
	cfg      SSOProvider
	mu       sync.Mutex
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
}

// ssoRegistry discovers providers on first use, so a provider that is down
// at start-up does not stop the server.
type ssoRegistry struct {
	byID map[string]*ssoClient
	list []SSOProvider
}

func newSSORegistry(ps []SSOProvider) *ssoRegistry {
	r := &ssoRegistry{byID: map[string]*ssoClient{}}
	for _, p := range ps {
		if p.ID == "" || p.Issuer == "" || p.ClientID == "" {
			slog.Warn("skipping SSO provider without id, issuer or clientId", "id", p.ID)
			continue
		}
		if p.Name == "" {
			p.Name = p.ID
		}
		r.byID[p.ID] = &ssoClient{cfg: p}
		r.list = append(r.list, p)
	}
	return r
}

func (c *ssoClient) discover(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.provider != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, c.cfg.Issuer)
	if err != nil {
		return err // the next sign-in tries again
	}
	c.provider, c.verifier = p, p.Verifier(&oidc.Config{ClientID: c.cfg.ClientID})
	return nil
}

func (s *Server) oauthConfig(r *http.Request, c *ssoClient) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     c.cfg.ClientID,
		ClientSecret: c.cfg.ClientSecret,
		Endpoint:     c.provider.Endpoint(),
		RedirectURL:  s.publicURL(r) + "/api/v1/auth/oidc/" + url.PathEscape(c.cfg.ID) + "/callback",
		Scopes:       append([]string{oidc.ScopeOpenID, "email", "profile"}, c.cfg.Scopes...),
	}
}

// publicURL is the configured public address or, failing that, the one the
// request came in on.
func (s *Server) publicURL(r *http.Request) string {
	if s.opts.PublicURL != "" {
		return strings.TrimRight(s.opts.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// authProviders lists sign-in options for the sign-in page.
func (s *Server) authProviders(w http.ResponseWriter, r *http.Request) {
	out := []map[string]string{}
	for _, p := range s.sso.list {
		out = append(out, map[string]string{"id": p.ID, "name": p.Name})
	}
	signup, err := s.signupOpen(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": out, "signup": signup, "branding": s.branding(r.Context(), r.Host)})
}

func randomString() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// safeReturn keeps only same-site paths, so SSO cannot redirect elsewhere.
func safeReturn(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, `\`) {
		return "/"
	}
	return p
}

// ssoCookie ties a sign-in to the browser that started it: it holds the state
// on the way to the provider, and the code for the web app on the way back.
const ssoCookie = "signalsmesh_sso"

func (s *Server) setSSOCookie(w http.ResponseWriter, r *http.Request, value string, age time.Duration) {
	c := &http.Cookie{Name: ssoCookie, Value: value, Path: "/api/v1/auth/", MaxAge: int(age / time.Second), HttpOnly: true,
		// Lax, because the provider sends the browser back from its own site.
		SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.publicURL(r), "https://")}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func fromSameBrowser(r *http.Request, value string) bool {
	c, err := r.Cookie(ssoCookie)
	return err == nil && value != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(value)) == 1
}

func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sso.byID[r.PathValue("provider")]
	if !ok {
		writeError(w, http.StatusNotFound, "unknown sign-in provider")
		return
	}
	// The provider sends the browser back to the public address, where a
	// cookie set at another one is not seen. "again" stops a loop behind a
	// proxy that hides the address.
	q := r.URL.Query()
	if u, err := url.Parse(s.publicURL(r)); err == nil && !strings.EqualFold(u.Host, r.Host) && q.Get("again") == "" {
		q.Set("again", "1")
		http.Redirect(w, r, s.publicURL(r)+"/api/v1/auth/oidc/"+url.PathEscape(c.cfg.ID)+"/start?"+q.Encode(), http.StatusFound)
		return
	}
	if err := c.discover(r.Context()); err != nil {
		slog.Error("SSO discovery failed", "provider", c.cfg.ID, "err", err)
		s.ssoError(w, r, "the sign-in provider is not reachable")
		return
	}
	st := store.OIDCState{
		State: randomString(), Provider: c.cfg.ID, Nonce: randomString(),
		Verifier: oauth2.GenerateVerifier(), ReturnTo: safeReturn(q.Get("returnTo")),
	}
	if err := s.db.SaveOIDCState(r.Context(), st, ssoStateTTL); err != nil {
		s.fail(w, r, err)
		return
	}
	s.setSSOCookie(w, r, st.State, ssoStateTTL)
	u := s.oauthConfig(r, c).AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier))
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) ssoError(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/sign-in?error="+url.QueryEscape(msg), http.StatusFound)
}

type ssoClaims struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified *bool  `json:"email_verified"`
	Name          string `json:"name"`
}

func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, ok := s.sso.byID[r.PathValue("provider")]
	if !ok {
		writeError(w, http.StatusNotFound, "unknown sign-in provider")
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		s.ssoError(w, r, "sign-in was cancelled or refused: "+e)
		return
	}
	if !fromSameBrowser(r, q.Get("state")) {
		s.ssoError(w, r, "this sign-in was not started in this browser, or expired; try again")
		return
	}
	st, err := s.db.TakeOIDCState(ctx, q.Get("state"))
	if err != nil || st.Provider != c.cfg.ID {
		s.ssoError(w, r, "sign-in expired; try again")
		return
	}
	if err := c.discover(ctx); err != nil {
		s.ssoError(w, r, "the sign-in provider is not reachable")
		return
	}
	tok, err := s.oauthConfig(r, c).Exchange(ctx, q.Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		slog.Warn("SSO code exchange failed", "provider", c.cfg.ID, "err", err)
		s.ssoError(w, r, "the sign-in provider refused the sign-in")
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := c.verifier.Verify(ctx, raw)
	if err != nil || idt.Nonce != st.Nonce {
		slog.Warn("SSO ID token rejected", "provider", c.cfg.ID, "err", err)
		s.ssoError(w, r, "the sign-in could not be verified")
		return
	}
	var cl ssoClaims
	all := map[string]any{}
	if err := idt.Claims(&cl); err != nil || idt.Claims(&all) != nil {
		s.ssoError(w, r, "the sign-in could not be read")
		return
	}
	user, msg, err := s.ssoUser(ctx, c.cfg, cl, groupsFrom(all, c.cfg.GroupsClaim))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if msg != "" {
		s.ssoError(w, r, msg)
		return
	}
	code, err := s.db.CreateChallenge(ctx, user.ID, store.ChallengeSSO, ssoExchangeTTL)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, nil, "", "auth.sso", "user:"+user.ID, nil, map[string]any{"provider": c.cfg.ID})
	s.setSSOCookie(w, r, code, ssoExchangeTTL)
	http.Redirect(w, r, "/sign-in?sso="+url.QueryEscape(code)+"&next="+url.QueryEscape(st.ReturnTo), http.StatusFound)
}

func groupsFrom(claims map[string]any, claim string) []string {
	if claim == "" {
		return nil
	}
	var out []string
	switch v := claims[claim].(type) {
	case []any:
		for _, g := range v {
			if s, ok := g.(string); ok {
				out = append(out, s)
			}
		}
	case string:
		out = strings.Fields(strings.ReplaceAll(v, ",", " "))
	}
	return out
}

// ssoUser finds, links or creates the user for an SSO identity and applies
// workspace roles. A non-empty message is shown to the person instead.
func (s *Server) ssoUser(ctx context.Context, p SSOProvider, cl ssoClaims, groups []string) (store.User, string, error) {
	email := strings.ToLower(strings.TrimSpace(cl.Email))
	verified := (cl.EmailVerified != nil && *cl.EmailVerified) || (cl.EmailVerified == nil && p.TrustEmail)
	if len(p.AllowedDomains) > 0 {
		_, domain, _ := strings.Cut(email, "@")
		if !verified || !slices.Contains(p.AllowedDomains, domain) {
			return store.User{}, "your account is not allowed to sign in here", nil
		}
	}
	cr, err := s.db.UserByIdentity(ctx, p.ID, cl.Subject)
	created := false
	if errors.Is(err, store.ErrNotFound) {
		if email == "" || !verified {
			return store.User{}, "the provider did not share a verified email address", nil
		}
		cr, err = s.db.CredentialsByEmail(ctx, email)
		if errors.Is(err, store.ErrNotFound) {
			if !p.AutoCreate {
				return store.User{}, "no account exists for " + email + "; ask an admin to invite you", nil
			}
			var u store.User
			if u, err = s.db.CreateUser(ctx, store.User{Email: email, Name: cl.Name}); err != nil {
				return store.User{}, "", err
			}
			cr.User, created = u, true
		} else if err != nil {
			return store.User{}, "", err
		}
		if err := s.db.LinkIdentity(ctx, p.ID, cl.Subject, cr.ID); err != nil {
			return store.User{}, "", err
		}
	} else if err != nil {
		return store.User{}, "", err
	}
	if cr.Disabled {
		return store.User{}, "this account is disabled", nil
	}
	want := map[string]string{} // workspace slug -> role
	if created && p.Workspace != "" {
		want[p.Workspace] = cmpOr(p.Role, "viewer")
	}
	for _, g := range groups {
		if spec, ok := p.GroupRoles[g]; ok {
			slug, role, _ := strings.Cut(spec, ":")
			if roleRank[want[slug]] < roleRank[cmpOr(role, "viewer")] {
				want[slug] = cmpOr(role, "viewer")
			}
		}
	}
	if err := s.raiseRoles(ctx, cr.ID, want); err != nil {
		return store.User{}, "", err
	}
	return cr.User, "", nil
}

// raiseRoles gives the user at least the given roles. It never lowers a role.
func (s *Server) raiseRoles(ctx context.Context, userID string, want map[string]string) error {
	if len(want) == 0 {
		return nil
	}
	ms, err := s.db.Memberships(ctx, userID)
	if err != nil {
		return err
	}
	have := map[string]string{}
	for _, m := range ms {
		have[m.WorkspaceID] = m.Role
	}
	for slug, role := range want {
		if roleRank[role] == 0 {
			slog.Warn("SSO role mapping names an unknown role", "workspace", slug, "role", role)
			continue
		}
		ws, err := s.db.WorkspaceBySlug(ctx, slug)
		if errors.Is(err, store.ErrNotFound) {
			slog.Warn("SSO role mapping names an unknown workspace", "workspace", slug)
			continue
		} else if err != nil {
			return err
		}
		if roleRank[have[ws.ID]] >= roleRank[role] {
			continue
		}
		if err := s.db.SetMember(ctx, store.Membership{WorkspaceID: ws.ID, UserID: userID, Role: role}); err != nil {
			return fmt.Errorf("set SSO role: %w", err)
		}
	}
	return nil
}

func cmpOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// ssoExchange turns the one-time code from an SSO redirect into a session.
func (s *Server) ssoExchange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !fromSameBrowser(r, in.Code) {
		writeError(w, http.StatusUnauthorized, "this sign-in was not started in this browser, or expired; try again")
		return
	}
	s.setSSOCookie(w, r, "", 0)
	userID, err := s.db.UseChallenge(r.Context(), in.Code, store.ChallengeSSO, 1)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "sign-in expired; try again")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.db.DeleteChallenge(r.Context(), in.Code)
	cr, err := s.db.CredentialsByID(r.Context(), userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.startSession(w, r, cr.User, "sso")
}
