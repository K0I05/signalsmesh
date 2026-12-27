package api

import (
	"math"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/auth"
)

func TestPasswordAndTwoFactor(t *testing.T) {
	e := newEnv(t, "api_auth")
	anon := e.as("")

	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "Ada@Example.com", "password": "correct horse battery"})
	uid := u["user"].(map[string]any)["id"].(string)

	// Wrong password and unknown email look the same.
	anon.must(401, "POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": "nope nope nope"})
	anon.must(401, "POST", "/api/v1/auth/login", map[string]any{"email": "who@example.com", "password": "nope nope nope"})

	out := anon.must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "ADA@example.com", "password": "correct horse battery"})
	sess := e.as("Bearer " + out["token"].(string))
	sess.must(200, "GET", "/api/v1/me", nil)
	acct := sess.must(200, "GET", "/api/v1/me/account", nil)
	if acct["hasPassword"] != true || acct["twoFactor"] != false {
		t.Fatalf("account: %v", acct)
	}

	// Weak passwords are refused; a change needs the current one.
	sess.must(400, "POST", "/api/v1/me/password", map[string]any{"current": "correct horse battery", "new": "short"})
	sess.must(403, "POST", "/api/v1/me/password", map[string]any{"current": "wrong", "new": "a much better passphrase"})

	// Two-factor setup: a wrong code does not turn it on.
	setup := sess.must(200, "POST", "/api/v1/me/totp/setup", nil)
	secret := setup["secret"].(string)
	sess.must(400, "POST", "/api/v1/me/totp/enable", map[string]any{"code": "000000"})
	code, _ := auth.TOTPCode(secret, time.Now().Unix()/30)
	en := sess.must(200, "POST", "/api/v1/me/totp/enable", map[string]any{"code": code})
	recovery := en["recoveryCodes"].([]any)
	if len(recovery) != 10 {
		t.Fatalf("recovery codes: %v", en)
	}

	// Now sign-in needs a second step.
	ch := anon.must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": "correct horse battery"})
	if ch["token"] != nil || ch["challenge"] == nil {
		t.Fatalf("expected a challenge: %v", ch)
	}
	// The code used to enable cannot be used again.
	anon.must(401, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": ch["challenge"], "code": code})
	// A recovery code works once.
	rc := recovery[0].(string)
	anon.must(200, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": ch["challenge"], "code": rc})
	anon.must(401, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": ch["challenge"], "code": recovery[1]})
	ch2 := anon.must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": "correct horse battery"})
	anon.must(401, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": ch2["challenge"], "code": rc})
	// A challenge allows only a few tries.
	for range 4 {
		anon.do("POST", "/api/v1/auth/login/verify", map[string]any{"challenge": ch2["challenge"], "code": "111111"})
	}
	anon.must(401, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": ch2["challenge"], "code": recovery[2]})
	if left := sess.must(200, "GET", "/api/v1/me/account", nil)["recoveryCodesLeft"]; left != float64(9) {
		t.Fatalf("codes left %v", left)
	}

	// Logging out ends the session.
	sess.must(204, "POST", "/api/v1/auth/logout", nil)
	sess.must(401, "GET", "/api/v1/me", nil)

	// Lockout after repeated failures, even with the right password.
	for range maxFailedLogins {
		anon.do("POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": "bad bad bad bad"})
	}
	anon.must(429, "POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": "correct horse battery"})
	// An admin reset clears the lock.
	e.root.must(204, "POST", "/api/v1/users/"+uid+"/password", map[string]any{"password": "a fresh passphrase"})
	anon.must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": "a fresh passphrase"})

	// Disabled users cannot use API tokens or sign in.
	tok := e.as("Bearer " + u["token"].(string))
	tok.must(200, "GET", "/api/v1/me", nil)
	e.root.must(204, "POST", "/api/v1/users/"+uid+"/disabled", map[string]any{"disabled": true})
	tok.must(401, "GET", "/api/v1/me", nil)
}

func TestListUsers(t *testing.T) {
	e := newEnv(t, "api_users")
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "z@x.example", "password": "a good passphrase"})
	list := items(e.root.must(200, "GET", "/api/v1/users", nil))
	if len(list) != 2 || list[0]["email"] != "z@x.example" || list[0]["hasPassword"] != true {
		t.Fatalf("users: %v", list)
	}
	e.as("Bearer "+u["token"].(string)).must(403, "GET", "/api/v1/users", nil)
}

// TestSecondFactorLimit: starting over does not give more guesses at the
// second step, and a right password alone does not clear the count.
func TestSecondFactorLimit(t *testing.T) {
	e := newEnv(t, "api_2fa_limit")
	anon := e.as("")
	const pw = "correct horse battery"
	e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ada@example.com", "password": pw})
	login := func(want int) map[string]any {
		t.Helper()
		return anon.must(want, "POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": pw})
	}
	sess := e.as("Bearer " + login(200)["token"].(string))
	secret := sess.must(200, "POST", "/api/v1/me/totp/setup", nil)["secret"].(string)
	code, _ := auth.TOTPCode(secret, time.Now().Unix()/30)
	recovery := sess.must(200, "POST", "/api/v1/me/totp/enable", map[string]any{"code": code})["recoveryCodes"].([]any)

	verify := func(want int, code any) {
		t.Helper()
		anon.must(want, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": login(200)["challenge"], "code": code})
	}
	for range maxFailedLogins - 1 {
		verify(401, "aaaa-aaaa")
	}
	verify(200, recovery[0]) // the last try is still good, and clears the count
	for range maxFailedLogins - 1 {
		verify(401, "aaaa-aaaa")
	}
	ch := login(200)["challenge"]
	verify(401, "aaaa-aaaa")
	login(429)
	anon.must(429, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": ch, "code": recovery[1]})
	// Nor can someone at a signed-in browser guess on.
	sess.must(429, "POST", "/api/v1/me/totp/disable", map[string]any{"password": pw})
	sess.must(429, "POST", "/api/v1/me/password", map[string]any{"current": pw, "new": "another good passphrase"})
}

func TestTokens(t *testing.T) {
	e := newEnv(t, "api_tokens")
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ada@example.com", "password": "correct horse battery"})
	sess := e.as("Bearer " + e.as("").must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "ada@example.com", "password": "correct horse battery"})["token"].(string))
	ci := e.as("Bearer " + sess.must(201, "POST", "/api/v1/me/tokens", map[string]any{"name": "CI"})["token"].(string))
	list := items(sess.must(200, "GET", "/api/v1/me/tokens", nil))
	if len(list) != 3 || list[0]["name"] != "CI" || list[0]["current"] != false || list[1]["kind"] != "session" || list[1]["current"] != true {
		t.Fatalf("tokens: %v", list)
	}
	id := list[0]["id"].(string)
	e.root.must(404, "DELETE", "/api/v1/me/tokens/"+id, nil) // only one's own
	ci.must(200, "GET", "/api/v1/me", nil)
	sess.must(204, "DELETE", "/api/v1/me/tokens/"+id, nil)
	ci.must(401, "GET", "/api/v1/me", nil)
	sess.must(404, "DELETE", "/api/v1/me/tokens/"+id, nil)
	e.as("Bearer "+u["token"].(string)).must(200, "GET", "/api/v1/me", nil) // the others work on
}

// API tokens last a year, or as long as the person says.
func TestTokensEnd(t *testing.T) {
	e := newEnv(t, "api_tokens_end")
	u := e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "ada@example.com"})
	ada := e.as("Bearer " + u["token"].(string))
	lasts := func(body map[string]any, days float64) string {
		t.Helper()
		out := ada.must(201, "POST", "/api/v1/me/tokens", body)
		if days == 0 {
			if out["expiresAt"] != nil {
				t.Errorf("%v ends at %v", body, out["expiresAt"])
			}
		} else if at, err := time.Parse(time.RFC3339, out["expiresAt"].(string)); err != nil || math.Abs(time.Until(at).Hours()/24-days) > 0.1 {
			t.Errorf("%v ends at %v", body, out["expiresAt"])
		}
		return out["token"].(string)
	}
	lasts(map[string]any{"name": "usual"}, 365)
	lasts(map[string]any{"name": "for good", "days": 0}, 0)
	short := e.as("Bearer " + lasts(map[string]any{"name": "short", "days": 30}, 30))
	ada.must(400, "POST", "/api/v1/me/tokens", map[string]any{"name": "x", "days": -1})
	ada.must(400, "POST", "/api/v1/me/tokens", map[string]any{"name": "x", "days": 3651})
	short.must(200, "GET", "/api/v1/me", nil)
	if _, err := e.db.Pool().Exec(t.Context(), `UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE name = 'short'`); err != nil {
		t.Fatal(err)
	}
	short.must(401, "GET", "/api/v1/me", nil)
	if n := len(items(ada.must(200, "GET", "/api/v1/me/tokens", nil))); n != 3 {
		t.Errorf("%d tokens listed", n)
	}
}
