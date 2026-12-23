package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/store"
)

// SignupSettings control self-registration. It is off unless an install
// admin turns it on.
type SignupSettings struct {
	Enabled        bool        `json:"enabled"`
	AllowedDomains []string    `json:"allowedDomains"` // if set, only these email domains may sign up
	Quota          store.Quota `json:"quota"`          // applied to each new workspace
	// RequireVerification makes new users confirm their email through a
	// link before they can sign in. It needs SIGNALSMESH_PUBLIC_URL for the link.
	RequireVerification bool `json:"requireVerification"`
}

// Branding is the white-label look of the web app. Hosts overrides it per
// domain name, so one install can serve several brands.
type Branding struct {
	Name         string              `json:"name"`
	LogoURL      string              `json:"logoUrl"`
	PrimaryColor string              `json:"primaryColor"`
	SupportEmail string              `json:"supportEmail"`
	Footer       string              `json:"footer"`
	Hosts        map[string]Branding `json:"hosts,omitempty"`
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Server) signupSettings(ctx context.Context) (SignupSettings, error) {
	var v SignupSettings
	err := s.db.GetSetting(ctx, "signup", &v)
	return v, err
}

func (s *Server) signupOpen(ctx context.Context) (bool, error) {
	v, err := s.signupSettings(ctx)
	return v.Enabled, err
}

// branding resolves the brand for the request's host.
func (s *Server) branding(ctx context.Context, host ...string) Branding {
	var b Branding
	if err := s.db.GetSetting(ctx, "branding", &b); err != nil {
		slog.Error("read branding", "err", err)
	}
	if len(host) > 0 {
		h := strings.ToLower(host[0])
		if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.Contains(h[i:], "]") {
			h = h[:i]
		}
		if o, ok := b.Hosts[h]; ok {
			if o.Name != "" {
				b.Name = o.Name
			}
			if o.LogoURL != "" {
				b.LogoURL = o.LogoURL
			}
			if o.PrimaryColor != "" {
				b.PrimaryColor = o.PrimaryColor
			}
			if o.SupportEmail != "" {
				b.SupportEmail = o.SupportEmail
			}
			if o.Footer != "" {
				b.Footer = o.Footer
			}
		}
	}
	b.Hosts = nil
	if b.Name == "" {
		b.Name = totpIssuerFallback
	}
	return b
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can see settings")
		return
	}
	su, err := s.signupSettings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var b Branding
	if err := s.db.GetSetting(r.Context(), "branding", &b); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"signup": su, "branding": b, "secretsEnabled": s.opts.Sealer.Enabled()})
}

func (s *Server) putSignup(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can change settings")
		return
	}
	var in SignupSettings
	if !decode(w, r, &in) {
		return
	}
	for i, d := range in.AllowedDomains {
		in.AllowedDomains[i] = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(d, "@")))
	}
	if in.RequireVerification && s.opts.PublicURL == "" {
		// Links built from the request's Host header could point elsewhere.
		writeError(w, http.StatusBadRequest, "email verification needs SIGNALSMESH_PUBLIC_URL, for the link in the email")
		return
	}
	if err := s.db.PutSetting(r.Context(), "signup", in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "settings.signup", "settings:signup", nil, in)
	writeJSON(w, http.StatusOK, in)
}

func validBrand(b Branding) string {
	switch {
	case len(b.Name) > 60:
		return "name is at most 60 characters"
	case b.PrimaryColor != "" && !colorRe.MatchString(b.PrimaryColor):
		return "primaryColor must look like #1f6feb"
	case b.LogoURL != "" && !strings.HasPrefix(b.LogoURL, "https://") && !strings.HasPrefix(b.LogoURL, "/") &&
		!strings.HasPrefix(b.LogoURL, "data:image/"):
		return "logoUrl must be https://, a path, or a data:image URL"
	case len(b.LogoURL) > 200_000:
		return "logo is too large (max about 150 KB)"
	case len(b.Footer) > 500:
		return "footer is at most 500 characters"
	}
	return ""
}

func (s *Server) putBranding(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can change settings")
		return
	}
	var in Branding
	if !decode(w, r, &in) {
		return
	}
	if msg := validBrand(in); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	for h, b := range in.Hosts {
		if msg := validBrand(b); msg != "" || len(b.Hosts) > 0 {
			writeError(w, http.StatusBadRequest, "hosts."+h+": "+cmpOr(msg, "hosts cannot nest"))
			return
		}
	}
	if err := s.db.PutSetting(r.Context(), "branding", in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "settings.branding", "settings:branding", nil, nil)
	writeJSON(w, http.StatusOK, in)
}

// publicBranding serves the brand for the sign-in page and app shell.
func (s *Server) publicBranding(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.branding(r.Context(), r.Host))
}

var slugJunk = regexp.MustCompile(`[^a-z0-9]+`)

// signup registers a user with their own top-level workspace, when an
// install admin has turned self-registration on.
func (s *Server) signup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email     string `json:"email"`
		Name      string `json:"name"`
		Password  string `json:"password"`
		Workspace string `json:"workspace"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	set, err := s.signupSettings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !set.Enabled {
		writeError(w, http.StatusForbidden, "sign-up is closed; ask an admin for an account")
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if !emailRe.MatchString(in.Email) {
		writeError(w, http.StatusBadRequest, "a valid email is required")
		return
	}
	if _, domain, _ := strings.Cut(in.Email, "@"); len(set.AllowedDomains) > 0 && !slices.Contains(set.AllowedDomains, domain) {
		writeError(w, http.StatusForbidden, "sign-up is not open to that email domain")
		return
	}
	if err := auth.CheckPasswordRules(in.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Workspace = strings.TrimSpace(in.Workspace)
	if in.Workspace == "" || len(in.Workspace) > 200 {
		writeError(w, http.StatusBadRequest, "a workspace name is required (max 200 characters)")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	base := strings.Trim(slugJunk.ReplaceAllString(strings.ToLower(in.Workspace), "-"), "-")
	if len(base) > 40 {
		base = strings.Trim(base[:40], "-")
	}
	if base == "" {
		base = "ws"
	}
	slug := base + "-" + strings.ToLower(randomString()[:6])
	slug = slugJunk.ReplaceAllString(slug, "x")
	verify := set.RequireVerification && s.opts.PublicURL != ""
	u, wsID, err := s.db.SignUp(ctx, in.Email, strings.TrimSpace(in.Name), hash, in.Workspace, slug, set.Quota, !verify)
	if errors.Is(err, store.ErrConflict) {
		// Do not confirm which emails have accounts beyond what sign-in shows.
		writeError(w, http.StatusConflict, "that email cannot be used; try signing in")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, nil, wsID, "auth.signup", "user:"+u.ID, nil, map[string]any{"email": u.Email})
	if verify {
		if err := s.sendVerification(r, u); err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"verificationSent": true, "email": u.Email})
		return
	}
	s.startSession(w, r, u, "signup")
}

// quota shows a workspace's top-level quota and current use to its members.
func (s *Server) getQuota(w http.ResponseWriter, r *http.Request, c *caller) {
	id := r.PathValue("id")
	if !c.visibleWorkspace(id) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	ctx := r.Context()
	top, err := s.db.TopWorkspace(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q, err := s.db.GetQuota(ctx, top)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	used := map[string]int{}
	for _, k := range []string{"device", "dashboard", "flow"} {
		if used[k], err = s.db.CountInTree(ctx, top, k); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	imageBytes, err := s.db.ImageBytesInTree(ctx, top)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	days := 30
	if d, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && d > 0 && d <= 366 {
		days = d
	}
	usage, err := s.db.Usage(ctx, top, days)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if usage == nil {
		usage = []store.UsageDay{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"topWorkspaceId": top, "quota": q,
		"used": map[string]int64{"devices": int64(used["device"]), "dashboards": int64(used["dashboard"]), "flows": int64(used["flow"]),
			"imageMB": (imageBytes + 999_999) / 1_000_000},
		"usage": usage,
	})
}

// putQuota lets an install admin set a top-level workspace's limits.
func (s *Server) putQuota(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can set quotas")
		return
	}
	var in store.Quota
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	ws, err := s.db.GetWorkspace(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if ws.ParentID != nil {
		writeError(w, http.StatusBadRequest, "quotas are set on top-level workspaces")
		return
	}
	in.WorkspaceID = id
	if err := s.db.SetQuota(r.Context(), in); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, id, "workspace.quota", "workspace:"+id, nil, in)
	writeJSON(w, http.StatusOK, in)
}

// checkCapacity writes a 403 and returns false if adding n resources of kind
// under ws would pass its quota.
func (s *Server) checkCapacity(w http.ResponseWriter, r *http.Request, ws, kind string, n int) bool {
	err := s.db.CheckCapacity(r.Context(), ws, kind, n)
	var qe *store.QuotaError
	if errors.As(err, &qe) {
		writeError(w, http.StatusForbidden, qe.Msg)
		return false
	} else if err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}
