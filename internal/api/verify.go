package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	verifyTTL         = 48 * time.Hour
	verifyResendAfter = time.Minute
)

func (s *Server) mailer() engine.Mailer {
	if s.eng != nil && s.eng.Mail != nil {
		return s.eng.Mail
	}
	return engine.SMTPMailer{}
}

// sendVerification emails a confirmation link to a new user.
func (s *Server) sendVerification(r *http.Request, u store.User) error {
	token, err := s.db.CreateChallenge(r.Context(), u.ID, store.ChallengeVerify, verifyTTL)
	if err != nil {
		return err
	}
	link := strings.TrimRight(s.opts.PublicURL, "/") + "/sign-in?verify=" + url.QueryEscape(token)
	name := s.branding(r.Context()).Name
	if name == "" {
		name = "SignalsMesh"
	}
	return s.mailer().Send(engine.Mail{
		To:      []string{u.Email},
		Subject: "Confirm your email for " + name,
		Text: "Welcome to " + name + ".\n\nConfirm your email address to finish signing up:\n\n" + link +
			"\n\nThe link works for 48 hours. If you did not sign up, ignore this email.\n",
	})
}

// verifyEmail confirms an email from the link and signs the user in.
func (s *Server) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	userID, err := s.db.UseChallenge(ctx, in.Token, store.ChallengeVerify, 5)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "this link has expired or was already used; sign in to get a new one")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.db.MarkVerified(ctx, userID); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.db.DeleteChallenge(ctx, in.Token)
	cr, err := s.db.CredentialsByID(ctx, userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, nil, "", "auth.email_verified", "user:"+userID, nil, nil)
	if cr.Disabled {
		writeError(w, http.StatusForbidden, "this account is disabled")
		return
	}
	if cr.TOTPEnabled {
		writeJSON(w, http.StatusOK, map[string]any{"verified": true})
		return
	}
	s.startSession(w, r, cr.User, "verify")
}

// resendVerification sends a new link. It always answers the same way so
// it does not reveal which emails have accounts.
func (s *Server) resendVerification(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cr, err := s.db.CredentialsByEmail(ctx, strings.TrimSpace(in.Email))
	if err == nil && !cr.Verified && !cr.Disabled && s.opts.PublicURL != "" {
		recent, err := s.db.RecentChallenge(ctx, cr.ID, store.ChallengeVerify, verifyTTL, verifyResendAfter)
		if err == nil && !recent {
			if err := s.sendVerification(r, cr.User); err != nil {
				s.fail(w, r, err)
				return
			}
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"sent": true})
}
