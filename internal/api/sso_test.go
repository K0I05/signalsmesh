package api

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// fakeIdP is a minimal OpenID Connect provider for tests.
type fakeIdP struct {
	t      *testing.T
	srv    *httptest.Server
	key    *rsa.PrivateKey
	mu     sync.Mutex
	nonce  string
	chal   string
	claims map[string]any
	http   *http.Client // the browser
}

func newFakeIdP(t *testing.T) *fakeIdP {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	f := &fakeIdP{t: t, key: key, http: newBrowser()}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize", "token_endpoint": f.srv.URL + "/token",
			"jwks_uri": f.srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Form.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != f.chal {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		claims := map[string]any{"iss": f.srv.URL, "aud": "client-1", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": f.nonce}
		for k, v := range f.claims {
			claims[k] = v
		}
		signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		payload, _ := json.Marshal(claims)
		jws, _ := signer.Sign(payload)
		idt, _ := jws.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": idt})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// newBrowser keeps cookies and does not follow redirects.
func newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// exchange has the web app in a browser collect its session.
func (f *fakeIdP) exchange(b *http.Client, base, code string) (int, map[string]any) {
	f.t.Helper()
	res, err := b.Post(base+"/api/v1/auth/sso/exchange", "application/json", strings.NewReader(stringify(map[string]any{"code": code})))
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// signIn runs the browser side of an SSO sign-in and returns where the
// server finally sends the browser.
func (f *fakeIdP) signIn(base string, claims map[string]any) *url.URL {
	f.t.Helper()
	res, err := f.http.Get(base + "/api/v1/auth/oidc/corp/start?returnTo=/devices")
	if err != nil || res.StatusCode != 302 {
		f.t.Fatalf("start: %v %v", res.StatusCode, err)
	}
	auth, _ := url.Parse(res.Header.Get("Location"))
	q := auth.Query()
	if !strings.HasPrefix(auth.String(), f.srv.URL+"/authorize") || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "client-1" {
		f.t.Fatalf("authorize URL %s", auth)
	}
	f.mu.Lock()
	f.nonce, f.chal, f.claims = q.Get("nonce"), q.Get("code_challenge"), claims
	f.mu.Unlock()
	cb := q.Get("redirect_uri") + "?code=good-code&state=" + url.QueryEscape(q.Get("state"))
	// Another browser can't finish what this one started.
	if other, _ := newBrowser().Get(cb); !strings.Contains(other.Header.Get("Location"), "error=") {
		f.t.Fatalf("callback in another browser: %s", other.Header.Get("Location"))
	}
	res, err = f.http.Get(cb)
	if err != nil || res.StatusCode != 302 {
		f.t.Fatalf("callback: %v %v", res.StatusCode, err)
	}
	loc, _ := url.Parse(res.Header.Get("Location"))
	// Replaying the callback fails: state works once.
	again, _ := f.http.Get(cb)
	if l := again.Header.Get("Location"); !strings.Contains(l, "error=") {
		f.t.Fatalf("replayed callback: %s", l)
	}
	return loc
}

func TestSingleSignOn(t *testing.T) {
	idp := newFakeIdP(t)
	e := newEnvWith(t, "api_sso", Options{SSO: []SSOProvider{{
		ID: "corp", Name: "Corp login", Issuer: idp.srv.URL, ClientID: "client-1", ClientSecret: "shh", AutoCreate: true,
		AllowedDomains: []string{"corp.example"}, Workspace: "plant", Role: "viewer",
		GroupsClaim: "groups", GroupRoles: map[string]string{"plant-engineers": "plant:editor"},
	}}})
	plant := e.workspace("Plant", "plant")

	p := e.as("").must(200, "GET", "/api/v1/auth/providers", nil)
	if !strings.Contains(stringify(p), `"name":"Corp login"`) {
		t.Fatal(p)
	}

	loc := idp.signIn(e.srv.URL, map[string]any{"sub": "u-1", "email": "Eve@corp.example", "email_verified": true, "name": "Eve"})
	code := loc.Query().Get("sso")
	if loc.Path != "/sign-in" || code == "" || loc.Query().Get("next") != "/devices" {
		t.Fatalf("redirect %s", loc)
	}
	anon := e.as("")
	anon.must(401, "POST", "/api/v1/auth/sso/exchange", map[string]any{"code": code}) // another browser
	n, out := idp.exchange(idp.http, e.srv.URL, code)
	if n != 200 {
		t.Fatalf("exchange: %d %v", n, out)
	}
	if n, _ := idp.exchange(idp.http, e.srv.URL, code); n != 401 { // one use
		t.Fatalf("second exchange: %d", n)
	}
	// An SSO code is not a two-factor challenge and vice versa.
	anon.must(401, "POST", "/api/v1/auth/login/verify", map[string]any{"challenge": code, "code": "123456"})
	me := e.as("Bearer "+out["token"].(string)).must(200, "GET", "/api/v1/me", nil)
	if me["user"].(map[string]any)["email"] != "eve@corp.example" || !strings.Contains(stringify(me["memberships"]), `"role":"viewer"`) {
		t.Fatalf("me: %v", me)
	}

	// Group mapping raises the role on a later sign-in, and never lowers it.
	loc = idp.signIn(e.srv.URL, map[string]any{"sub": "u-1", "email": "eve@corp.example", "email_verified": true, "groups": []string{"plant-engineers"}})
	if n, out = idp.exchange(idp.http, e.srv.URL, loc.Query().Get("sso")); n != 200 {
		t.Fatalf("exchange: %d %v", n, out)
	}
	ms := e.as("Bearer "+out["token"].(string)).must(200, "GET", "/api/v1/me", nil)["memberships"]
	if !strings.Contains(stringify(ms), `"role":"editor"`) || !strings.Contains(stringify(ms), plant) {
		t.Fatalf("memberships: %v", ms)
	}

	// Wrong domain, unverified email, and disabled users are turned away.
	loc = idp.signIn(e.srv.URL, map[string]any{"sub": "u-2", "email": "mallory@evil.example", "email_verified": true})
	if !strings.Contains(loc.Query().Get("error"), "not allowed") {
		t.Fatalf("other domain: %s", loc)
	}
	loc = idp.signIn(e.srv.URL, map[string]any{"sub": "u-3", "email": "bob@corp.example"})
	if loc.Query().Get("error") == "" {
		t.Fatalf("unverified email: %s", loc)
	}
	uid := me["user"].(map[string]any)["id"].(string)
	e.root.must(204, "POST", "/api/v1/users/"+uid+"/disabled", map[string]any{"disabled": true})
	loc = idp.signIn(e.srv.URL, map[string]any{"sub": "u-1", "email": "eve@corp.example", "email_verified": true})
	if !strings.Contains(loc.Query().Get("error"), "disabled") {
		t.Fatalf("disabled: %s", loc)
	}
	if safeReturn("//evil.example") != "/" || safeReturn("https://evil.example") != "/" || safeReturn("/ok") != "/ok" {
		t.Fatal("safeReturn")
	}
}

// TestSSOPublicAddress: someone who opened the server at another address is
// sent to the public one first, where the cookie must be, and only once.
func TestSSOPublicAddress(t *testing.T) {
	idp := newFakeIdP(t)
	e := newEnvWith(t, "api_sso_public", Options{PublicURL: "https://signals.example", SSO: []SSOProvider{{
		ID: "corp", Issuer: idp.srv.URL, ClientID: "client-1"}}})
	res, err := idp.http.Get(e.srv.URL + "/api/v1/auth/oidc/corp/start?returnTo=/devices")
	if err != nil {
		t.Fatal(err)
	}
	if l := res.Header.Get("Location"); l != "https://signals.example/api/v1/auth/oidc/corp/start?again=1&returnTo=%2Fdevices" {
		t.Fatalf("location %s", l)
	}
	res, _ = idp.http.Get(e.srv.URL + "/api/v1/auth/oidc/corp/start?again=1&returnTo=/devices") // behind a proxy that hides the address
	if l := res.Header.Get("Location"); !strings.HasPrefix(l, idp.srv.URL+"/authorize") {
		t.Fatalf("location %s", l)
	}
	if c := res.Cookies(); len(c) != 1 || !c[0].Secure || !c[0].HttpOnly || c[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie %v", c)
	}
}
