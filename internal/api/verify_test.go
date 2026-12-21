package api

import (
	"net/url"
	"regexp"
	"testing"
)

func TestEmailVerification(t *testing.T) {
	plain := newEnv(t, "api_verify_plain")
	plain.root.must(400, "PUT", "/api/v1/settings/signup", map[string]any{"enabled": true, "requireVerification": true})

	e := newEnvWith(t, "api_verify", Options{PublicURL: "https://iot.example.com/"})
	mail := &fakeMailer{}
	e.eng.Mail = mail
	anon := e.as("")
	e.root.must(200, "PUT", "/api/v1/settings/signup", map[string]any{"enabled": true, "requireVerification": true})
	body := map[string]any{"email": "New@Corp.example", "password": "long enough pass", "workspace": "Acme"}
	out := anon.must(202, "POST", "/api/v1/auth/signup", body)
	if out["verificationSent"] != true || out["token"] != nil {
		t.Fatalf("signup: %v", out)
	}
	if len(mail.sent) != 1 || mail.sent[0].To[0] != "new@corp.example" {
		t.Fatalf("mail: %v", mail.sent)
	}
	link := regexp.MustCompile(`https://iot\.example\.com/sign-in\?verify=\S+`).FindString(mail.sent[0].Text)
	if link == "" {
		t.Fatalf("no link in %q", mail.sent[0].Text)
	}
	u, _ := url.Parse(link)
	token := u.Query().Get("verify")

	// No sign-in until confirmed.
	res := anon.must(403, "POST", "/api/v1/auth/login", map[string]any{"email": "new@corp.example", "password": "long enough pass"})
	if res["unverified"] != true {
		t.Fatalf("login: %v", res)
	}
	// Resending is limited to once a minute and never reveals accounts.
	anon.must(202, "POST", "/api/v1/auth/verify/resend", map[string]any{"email": "new@corp.example"})
	anon.must(202, "POST", "/api/v1/auth/verify/resend", map[string]any{"email": "nobody@corp.example"})
	if len(mail.sent) != 1 {
		t.Fatalf("resent too soon: %d", len(mail.sent))
	}

	anon.must(400, "POST", "/api/v1/auth/verify", map[string]any{"token": "smc_wrong"})
	signed := anon.must(200, "POST", "/api/v1/auth/verify", map[string]any{"token": token})
	if signed["token"] == nil {
		t.Fatalf("verify: %v", signed)
	}
	anon.must(400, "POST", "/api/v1/auth/verify", map[string]any{"token": token}) // used
	anon.must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "new@corp.example", "password": "long enough pass"})

	// Users created by admins are confirmed already.
	e.root.must(201, "POST", "/api/v1/users", map[string]any{"email": "staff@corp.example", "password": "long enough pass"})
	anon.must(200, "POST", "/api/v1/auth/login", map[string]any{"email": "staff@corp.example", "password": "long enough pass"})
}
