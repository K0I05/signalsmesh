package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	maxFailedLogins    = 10
	lockoutFor         = 15 * time.Minute
	challengeTTL       = 5 * time.Minute
	challengeAttempts  = 5
	recoveryCodeCount  = 10
	defaultSessionTTL  = 12 * time.Hour
	totpIssuerFallback = "SignalsMesh"
)

// login checks an email and password. With two-factor on it returns a
// challenge to finish with /auth/login/verify; otherwise a session token.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cr, err := s.db.CredentialsByEmail(ctx, strings.TrimSpace(in.Email))
	if errors.Is(err, store.ErrNotFound) || (err == nil && cr.PasswordHash == "") {
		auth.DummyVerify(in.Password) // same cost as a real check, so timing does not reveal accounts
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if cr.LockedUntil != nil && cr.LockedUntil.After(s.now()) {
		auth.DummyVerify(in.Password)
		writeError(w, http.StatusTooManyRequests, "too many failed sign-ins; try again later")
		return
	}
	if !auth.VerifyPassword(cr.PasswordHash, in.Password) {
		if err := s.db.LoginFailed(ctx, cr.ID, maxFailedLogins, lockoutFor); err != nil {
			s.fail(w, r, err)
			return
		}
		s.audit(r, nil, "", "auth.login_failed", "user:"+cr.ID, nil, nil)
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}
	if cr.Disabled {
		writeError(w, http.StatusForbidden, "this account is disabled")
		return
	}
	if !cr.Verified {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "confirm your email first: use the link we sent you", "unverified": true})
		return
	}
	if cr.TOTPEnabled {
		// Failures are only forgotten once the second step is right too.
		ch, err := s.db.CreateChallenge(ctx, cr.ID, store.ChallengeMFA, challengeTTL)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"challenge": ch, "methods": []string{"totp", "recovery"}})
		return
	}
	if err := s.db.LoginSucceeded(ctx, cr.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.startSession(w, r, cr.User, "password")
}

// countSignIn counts an attempt to prove who one is, before it is checked.
// It writes the answer when there were too many.
func (s *Server) countSignIn(w http.ResponseWriter, r *http.Request, userID string) bool {
	ok, err := s.db.CountSignIn(r.Context(), userID, maxFailedLogins, lockoutFor)
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	if !ok {
		writeError(w, http.StatusTooManyRequests, "too many failed sign-ins; try again later")
	}
	return ok
}

// loginVerify finishes a two-factor sign-in with an authenticator or recovery code.
func (s *Server) loginVerify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	userID, err := s.db.UseChallenge(ctx, in.Challenge, store.ChallengeMFA, challengeAttempts)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "sign-in expired; start again")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	cr, err := s.db.CredentialsByID(ctx, userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if cr.Disabled {
		writeError(w, http.StatusForbidden, "this account is disabled")
		return
	}
	if !s.countSignIn(w, r, cr.ID) {
		return
	}
	ok, method, err := s.checkSecondFactor(r, cr, in.Code)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		s.audit(r, nil, "", "auth.2fa_failed", "user:"+cr.ID, nil, nil)
		writeError(w, http.StatusUnauthorized, "wrong code")
		return
	}
	_ = s.db.DeleteChallenge(ctx, in.Challenge)
	if err := s.db.LoginSucceeded(ctx, cr.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.startSession(w, r, cr.User, method)
}

// checkSecondFactor accepts a current authenticator code or an unused
// recovery code. Each works once.
func (s *Server) checkSecondFactor(r *http.Request, cr store.Credentials, code string) (bool, string, error) {
	ctx := r.Context()
	code = strings.ToLower(strings.TrimSpace(code))
	if strings.Contains(code, "-") {
		ok, err := s.db.UseRecoveryCode(ctx, cr.ID, store.HashToken(code))
		return ok, "recovery", err
	}
	secret, err := s.openTOTP(cr.ID, cr.TOTPSecret)
	if err != nil || secret == "" {
		return false, "", err
	}
	step, ok := auth.VerifyTOTP(secret, code, s.now(), cr.TOTPLastStep)
	if !ok {
		return false, "", nil
	}
	used, err := s.db.UseTOTPStep(ctx, cr.ID, step)
	return used, "totp", err
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User, method string) {
	ttl := s.opts.SessionTTL
	if ttl <= 0 {
		ttl = defaultSessionTTL
	}
	token, exp, err := s.db.CreateSession(r.Context(), u.ID, "sign-in ("+method+")", ttl)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, nil, "", "auth.login", "user:"+u.ID, nil, map[string]any{"method": method})
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expiresAt": exp, "user": u})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, c *caller) {
	if err := s.db.RevokeToken(r.Context(), c.token); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// account reports the caller's sign-in settings.
func (s *Server) account(w http.ResponseWriter, r *http.Request, c *caller) {
	cr, err := s.db.CredentialsByID(r.Context(), c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	left, err := s.db.RecoveryCodesLeft(r.Context(), c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": c.user, "hasPassword": cr.PasswordHash != "", "twoFactor": cr.TOTPEnabled, "recoveryCodesLeft": left,
	})
}

// changePassword sets the caller's password. If one is set already the
// current one is required. Other sessions are ended.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cr, err := s.db.CredentialsByID(ctx, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if cr.PasswordHash != "" {
		if !s.countSignIn(w, r, cr.ID) {
			return
		}
		if !auth.VerifyPassword(cr.PasswordHash, in.Current) {
			writeError(w, http.StatusForbidden, "current password is wrong")
			return
		}
		if err := s.db.LoginSucceeded(ctx, cr.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if !s.setPassword(w, r, c.user.ID, in.New) {
		return
	}
	if err := s.db.RevokeSessions(ctx, c.user.ID, c.token); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "auth.password_change", "user:"+c.user.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// adminSetPassword lets an install admin set or clear a user's password.
func (s *Server) adminSetPassword(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can set passwords")
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if in.Password == "" {
		if err := s.db.SetPassword(r.Context(), id, ""); errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
	} else if !s.setPassword(w, r, id, in.Password) {
		return
	}
	_ = s.db.RevokeSessions(r.Context(), id, "")
	s.audit(r, c, "", "user.password_set", "user:"+id, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// adminSetDisabled lets an install admin turn a user's sign-in off or on.
func (s *Server) adminSetDisabled(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can disable users")
		return
	}
	var in struct {
		Disabled bool `json:"disabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if id == c.user.ID {
		writeError(w, http.StatusBadRequest, "you cannot disable yourself")
		return
	}
	if err := s.db.SetUserDisabled(r.Context(), id, in.Disabled); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "user.disabled", "user:"+id, nil, map[string]any{"disabled": in.Disabled})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setPassword(w http.ResponseWriter, r *http.Request, userID, pw string) bool {
	if err := auth.CheckPasswordRules(pw); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	if err := s.db.SetPassword(r.Context(), userID, hash); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return false
	} else if err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}

// totpSetup starts two-factor setup with a fresh secret. It is not on until
// /me/totp/enable confirms a code from the authenticator app.
func (s *Server) totpSetup(w http.ResponseWriter, r *http.Request, c *caller) {
	cr, err := s.db.CredentialsByID(r.Context(), c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if cr.TOTPEnabled {
		writeError(w, http.StatusConflict, "two-factor sign-in is already on; turn it off first")
		return
	}
	secret := auth.NewTOTPSecret()
	stored, err := s.sealTOTP(c.user.ID, secret)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.db.SetTOTP(r.Context(), c.user.ID, stored, false); err != nil {
		s.fail(w, r, err)
		return
	}
	issuer := s.brandName(r)
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "url": auth.TOTPURL(issuer, c.user.Email, secret)})
}

// totpEnable confirms setup with a code and returns recovery codes once.
func (s *Server) totpEnable(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cr, err := s.db.CredentialsByID(ctx, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if cr.TOTPEnabled || cr.TOTPSecret == "" {
		writeError(w, http.StatusConflict, "start setup first")
		return
	}
	ok, _, err := s.checkSecondFactor(r, cr, in.Code)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "wrong code; check the time on your phone")
		return
	}
	if err := s.db.SetTOTP(ctx, c.user.ID, cr.TOTPSecret, true); err != nil {
		s.fail(w, r, err)
		return
	}
	codes, err := s.newRecoveryCodes(r, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "auth.2fa_enabled", "user:"+c.user.ID, nil, nil)
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// totpDisable turns two-factor off. It needs a current code or the password.
func (s *Server) totpDisable(w http.ResponseWriter, r *http.Request, c *caller) {
	var in struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cr, err := s.db.CredentialsByID(ctx, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.countSignIn(w, r, cr.ID) {
		return
	}
	ok := cr.PasswordHash != "" && in.Password != "" && auth.VerifyPassword(cr.PasswordHash, in.Password)
	if !ok && in.Code != "" {
		if ok, _, err = s.checkSecondFactor(r, cr, in.Code); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if !ok {
		writeError(w, http.StatusForbidden, "a current code or your password is required")
		return
	}
	if err := s.db.LoginSucceeded(ctx, cr.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.db.SetTOTP(ctx, c.user.ID, "", false); err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, c, "", "auth.2fa_disabled", "user:"+c.user.ID, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// recoveryCodes replaces the caller's recovery codes.
func (s *Server) recoveryCodes(w http.ResponseWriter, r *http.Request, c *caller) {
	cr, err := s.db.CredentialsByID(r.Context(), c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !cr.TOTPEnabled {
		writeError(w, http.StatusConflict, "two-factor sign-in is off")
		return
	}
	codes, err := s.newRecoveryCodes(r, c.user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

func (s *Server) newRecoveryCodes(r *http.Request, userID string) ([]string, error) {
	codes := auth.NewRecoveryCodes(recoveryCodeCount)
	hashes := make([][]byte, len(codes))
	for i, code := range codes {
		hashes[i] = store.HashToken(code)
	}
	return codes, s.db.ReplaceRecoveryCodes(r.Context(), userID, hashes)
}

// sealTOTP encrypts a TOTP secret when a server key is set. Without one it
// is stored as is, like a password reset link would be.
func (s *Server) sealTOTP(userID, secret string) (string, error) {
	if !s.opts.Sealer.Enabled() {
		return secret, nil
	}
	return s.opts.Sealer.Seal(secret, "totp:"+userID)
}

func (s *Server) openTOTP(userID, stored string) (string, error) {
	if !strings.HasPrefix(stored, "v1:") {
		return stored, nil
	}
	return s.opts.Sealer.Open(stored, "totp:"+userID)
}

// listUsers lets install admins see every user.
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, c *caller) {
	if !c.user.IsAdmin {
		writeError(w, http.StatusForbidden, "only install admins can list users")
		return
	}
	xs, err := s.db.ListUsers(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": xs})
}
