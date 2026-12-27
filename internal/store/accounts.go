package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Credentials is what sign-in needs to know about a user.
type Credentials struct {
	User
	PasswordHash string
	TOTPSecret   string
	TOTPEnabled  bool
	TOTPLastStep int64
	FailedLogins int
	LockedUntil  *time.Time
	Disabled     bool
	Verified     bool // email confirmed (or never needed confirming)
}

const credCols = `id, email, name, is_admin, created_at, coalesce(password_hash, ''), coalesce(totp_secret, ''),
	totp_enabled, totp_last_step, failed_logins, locked_until, disabled, email_verified_at IS NOT NULL`

func scanCreds(row interface{ Scan(...any) error }) (Credentials, error) {
	var c Credentials
	err := row.Scan(&c.ID, &c.Email, &c.Name, &c.IsAdmin, &c.CreatedAt, &c.PasswordHash, &c.TOTPSecret,
		&c.TOTPEnabled, &c.TOTPLastStep, &c.FailedLogins, &c.LockedUntil, &c.Disabled, &c.Verified)
	return c, mapErr(err)
}

// CredentialsByEmail loads a user's sign-in state by email.
func (s *Store) CredentialsByEmail(ctx context.Context, email string) (Credentials, error) {
	return scanCreds(s.db.QueryRow(ctx, `SELECT `+credCols+` FROM users WHERE email = lower($1)`, email))
}

// CredentialsByID loads a user's sign-in state by ID.
func (s *Store) CredentialsByID(ctx context.Context, id string) (Credentials, error) {
	return scanCreds(s.db.QueryRow(ctx, `SELECT `+credCols+` FROM users WHERE id = $1`, id))
}

// SetPassword stores a password hash and clears any lockout.
func (s *Store) SetPassword(ctx context.Context, userID, hash string) error {
	tag, err := s.db.Exec(ctx, `UPDATE users SET password_hash = nullif($2, ''), failed_logins = 0, locked_until = NULL WHERE id = $1`, userID, hash)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// SetUserDisabled turns sign-in off or on for a user. Disabling also ends
// their sessions; API tokens stop working while disabled.
func (s *Store) SetUserDisabled(ctx context.Context, userID string, disabled bool) error {
	tag, err := s.db.Exec(ctx, `UPDATE users SET disabled = $2 WHERE id = $1`, userID, disabled)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err == nil && disabled {
		_, err = s.db.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1 AND kind = 'session' AND revoked_at IS NULL`, userID)
	}
	return mapErr(err)
}

// LoginFailed counts a failed sign-in and locks the account for lockFor once
// max failures in a row are reached.
func (s *Store) LoginFailed(ctx context.Context, userID string, max int, lockFor time.Duration) error {
	_, err := s.db.Exec(ctx, `
		UPDATE users SET failed_logins = failed_logins + 1,
			locked_until = CASE WHEN failed_logins + 1 >= $2 THEN now() + $3::interval ELSE locked_until END
		WHERE id = $1`, userID, max, lockFor.String())
	return err
}

// CountSignIn counts an attempt before it is checked, so that many at once
// can't get past the limit. It returns false when the account is locked, and
// locks it for lockFor with the attempt that reaches max. LoginSucceeded
// clears the count when the attempt was good.
func (s *Store) CountSignIn(ctx context.Context, userID string, max int, lockFor time.Duration) (bool, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE users SET failed_logins = failed_logins + 1,
			locked_until = CASE WHEN failed_logins + 1 >= $2 THEN now() + $3::interval ELSE locked_until END
		WHERE id = $1 AND (locked_until IS NULL OR locked_until <= now())`, userID, max, lockFor.String())
	return tag.RowsAffected() == 1, mapErr(err)
}

// LoginSucceeded clears the failure count.
func (s *Store) LoginSucceeded(ctx context.Context, userID string) error {
	_, err := s.db.Exec(ctx, `UPDATE users SET failed_logins = 0, locked_until = NULL WHERE id = $1`, userID)
	return err
}

// CreateSession issues a sign-in session token that expires after ttl.
func (s *Store) CreateSession(ctx context.Context, userID, name string, ttl time.Duration) (string, time.Time, error) {
	token, hash := NewToken("smu_")
	var exp time.Time
	err := s.db.QueryRow(ctx, `
		INSERT INTO api_tokens (user_id, name, token_hash, kind, expires_at)
		VALUES ($1, $2, $3, 'session', now() + $4::interval) RETURNING expires_at`,
		userID, name, hash, ttl.String()).Scan(&exp)
	return token, exp, mapErr(err)
}

// RevokeToken revokes the given token, whichever kind it is.
func (s *Store) RevokeToken(ctx context.Context, token string) error {
	_, err := s.db.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`, HashToken(token))
	return err
}

// TokenRow is one of a user's API tokens or sign-ins, without its secret.
type TokenRow struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"` // api or session
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	Current    bool       `json:"current"` // the one this was asked with
}

// Tokens lists a user's live API tokens and sign-ins, newest first.
func (s *Store) Tokens(ctx context.Context, userID, current string) ([]TokenRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id::text, name, kind, created_at, last_used_at, expires_at, token_hash = $2 FROM api_tokens
		WHERE user_id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
		ORDER BY created_at DESC LIMIT 500`, userID, HashToken(current))
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TokenRow, error) {
		var t TokenRow
		return t, r.Scan(&t.ID, &t.Name, &t.Kind, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt, &t.Current)
	})
}

// RevokeTokenByID ends one of a user's own API tokens or sign-ins.
func (s *Store) RevokeTokenByID(ctx context.Context, userID, id string) (TokenRow, error) {
	var t TokenRow
	err := s.db.QueryRow(ctx, `UPDATE api_tokens SET revoked_at = now()
		WHERE id::text = $1 AND user_id = $2 AND revoked_at IS NULL RETURNING id::text, name, kind, created_at`, id, userID).
		Scan(&t.ID, &t.Name, &t.Kind, &t.CreatedAt)
	return t, mapErr(err)
}

// RevokeSessions ends every sign-in session of a user except keep (may be "").
func (s *Store) RevokeSessions(ctx context.Context, userID, keep string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE api_tokens SET revoked_at = now()
		WHERE user_id = $1 AND kind = 'session' AND revoked_at IS NULL AND token_hash <> $2`, userID, HashToken(keep))
	return err
}

// Challenge purposes.
const (
	ChallengeMFA    = "mfa"    // right password, waiting for a second factor
	ChallengeSSO    = "sso"    // single sign-on done, waiting for the web app to collect it
	ChallengeVerify = "verify" // email confirmation link sent at sign-up
)

// CreateChallenge records a sign-in step in progress.
func (s *Store) CreateChallenge(ctx context.Context, userID, purpose string, ttl time.Duration) (string, error) {
	token, hash := NewToken("smc_")
	_, err := s.db.Exec(ctx, `DELETE FROM login_challenges WHERE expires_at < now()`)
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO login_challenges (user_id, purpose, token_hash, expires_at) VALUES ($1, $2, $3, now() + $4::interval)`,
		userID, purpose, hash, ttl.String())
	return token, mapErr(err)
}

// UseChallenge counts an attempt on a live challenge of the given purpose and
// returns its user. A challenge allows maxAttempts tries.
func (s *Store) UseChallenge(ctx context.Context, token, purpose string, maxAttempts int) (string, error) {
	var userID string
	err := s.db.QueryRow(ctx, `
		UPDATE login_challenges SET attempts = attempts + 1
		WHERE token_hash = $1 AND purpose = $2 AND expires_at > now() AND attempts < $3
		RETURNING user_id`, HashToken(token), purpose, maxAttempts).Scan(&userID)
	return userID, mapErr(err)
}

// DeleteChallenge removes a challenge once it has been used.
func (s *Store) DeleteChallenge(ctx context.Context, token string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM login_challenges WHERE token_hash = $1`, HashToken(token))
	return err
}

// SetTOTP stores a (sealed) secret and whether two-factor is on.
// An empty secret turns two-factor off and removes recovery codes.
func (s *Store) SetTOTP(ctx context.Context, userID, secret string, enabled bool) error {
	return pgx.BeginFunc(ctx, s.db, func(q pgx.Tx) error {
		if _, err := q.Exec(ctx, `UPDATE users SET totp_secret = nullif($2, ''), totp_enabled = $3,
			totp_last_step = CASE WHEN totp_secret IS DISTINCT FROM nullif($2, '') THEN 0 ELSE totp_last_step END
			WHERE id = $1`,
			userID, secret, enabled); err != nil {
			return err
		}
		if secret == "" {
			_, err := q.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = $1`, userID)
			return err
		}
		return nil
	})
}

// UseTOTPStep records that a code for step was used. It returns false when
// that step, or a later one, was already used, so a code works only once.
func (s *Store) UseTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE users SET totp_last_step = $2 WHERE id = $1 AND totp_last_step < $2`, userID, step)
	return tag.RowsAffected() == 1, err
}

// ReplaceRecoveryCodes stores new recovery code hashes, dropping the old ones.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes [][]byte) error {
	return pgx.BeginFunc(ctx, s.db, func(q pgx.Tx) error {
		if _, err := q.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = $1`, userID); err != nil {
			return err
		}
		for _, h := range hashes {
			if _, err := q.Exec(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES ($1, $2)`, userID, h); err != nil {
				return err
			}
		}
		return nil
	})
}

// UseRecoveryCode marks an unused code as used. It returns false if none matched.
func (s *Store) UseRecoveryCode(ctx context.Context, userID string, hash []byte) (bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE recovery_codes SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`, userID, hash)
	return tag.RowsAffected() == 1, err
}

// RecoveryCodesLeft counts unused recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM recovery_codes WHERE user_id = $1 AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

// UserByIdentity finds the user linked to an identity at an SSO provider.
func (s *Store) UserByIdentity(ctx context.Context, provider, subject string) (Credentials, error) {
	return scanCreds(s.db.QueryRow(ctx, `SELECT `+credCols+` FROM users
		WHERE id = (SELECT user_id FROM user_identities WHERE provider = $1 AND subject = $2)`, provider, subject))
}

// LinkIdentity ties an SSO identity to a user.
func (s *Store) LinkIdentity(ctx context.Context, provider, subject, userID string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO user_identities (provider, subject, user_id) VALUES ($1, $2, $3)`, provider, subject, userID)
	return mapErr(err)
}

// OIDCState is an SSO sign-in in flight.
type OIDCState struct {
	State, Provider, Nonce, Verifier, ReturnTo string
}

// SaveOIDCState stores an SSO sign-in in flight for ttl.
func (s *Store) SaveOIDCState(ctx context.Context, st OIDCState, ttl time.Duration) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM oidc_states WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `INSERT INTO oidc_states (state, provider, nonce, verifier, return_to, expires_at)
		VALUES ($1, $2, $3, $4, $5, now() + $6::interval)`, st.State, st.Provider, st.Nonce, st.Verifier, st.ReturnTo, ttl.String())
	return mapErr(err)
}

// TakeOIDCState returns and deletes a live SSO state, so each works once.
func (s *Store) TakeOIDCState(ctx context.Context, state string) (OIDCState, error) {
	var st OIDCState
	err := s.db.QueryRow(ctx, `DELETE FROM oidc_states WHERE state = $1 AND expires_at > now()
		RETURNING state, provider, nonce, verifier, return_to`, state).
		Scan(&st.State, &st.Provider, &st.Nonce, &st.Verifier, &st.ReturnTo)
	return st, mapErr(err)
}

// SignUp creates a user with a password, their own top-level workspace where
// they are owner, and that workspace's quota, all at once.
func (s *Store) SignUp(ctx context.Context, email, name, passwordHash, wsName, wsSlug string, q Quota, verified bool) (User, string, error) {
	u := User{Email: email, Name: name}
	var wsID string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO users (email, name, password_hash, email_verified_at)
			VALUES (lower($1), $2, $3, CASE WHEN $4 THEN now() END)
			RETURNING id, email, created_at`, email, name, passwordHash, verified).Scan(&u.ID, &u.Email, &u.CreatedAt); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO workspaces (name, slug) VALUES ($1, $2) RETURNING id`, wsName, wsSlug).Scan(&wsID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (workspace_id, user_id, role) VALUES ($1, $2, 'owner')`, wsID, u.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO workspace_quotas (workspace_id, max_devices, max_dashboards, max_flows, max_points_per_day, max_image_mb)
			VALUES ($1, $2, $3, $4, $5, $6)`, wsID, q.MaxDevices, q.MaxDashboards, q.MaxFlows, q.MaxPointsPerDay, q.MaxImageMB)
		return err
	})
	return u, wsID, mapErr(err)
}

// UserRow is a user as install admins see them.
type UserRow struct {
	User
	HasPassword bool       `json:"hasPassword"`
	TwoFactor   bool       `json:"twoFactor"`
	Disabled    bool       `json:"disabled"`
	LastSeenAt  *time.Time `json:"lastSeenAt"`
}

// ListUsers returns every user, newest first.
func (s *Store) ListUsers(ctx context.Context) ([]UserRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id, u.email, u.name, u.is_admin, u.created_at, u.password_hash IS NOT NULL, u.totp_enabled, u.disabled,
			(SELECT max(last_used_at) FROM api_tokens t WHERE t.user_id = u.id)
		FROM users u ORDER BY u.created_at DESC LIMIT 5000`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (UserRow, error) {
		var x UserRow
		return x, r.Scan(&x.ID, &x.Email, &x.Name, &x.IsAdmin, &x.CreatedAt, &x.HasPassword, &x.TwoFactor, &x.Disabled, &x.LastSeenAt)
	})
}

// MarkVerified records that a user confirmed their email.
func (s *Store) MarkVerified(ctx context.Context, userID string) error {
	_, err := s.db.Exec(ctx, `UPDATE users SET email_verified_at = coalesce(email_verified_at, now()) WHERE id = $1`, userID)
	return mapErr(err)
}

// RecentChallenge reports whether a challenge of the purpose was made for
// the user within the last d, to limit how often emails are sent.
func (s *Store) RecentChallenge(ctx context.Context, userID, purpose string, ttl, d time.Duration) (bool, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM login_challenges WHERE user_id = $1 AND purpose = $2
		AND expires_at > now() + $3::interval - $4::interval`, userID, purpose, ttl.String(), d.String()).Scan(&n)
	return n > 0, mapErr(err)
}
