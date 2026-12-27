package api

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSecureHeaders(t *testing.T) {
	script := "\n document.title = 'x'\n"
	web := fstest.MapFS{"index.html": {Data: []byte(`<html><script>` + script + `</script><script type="module" src="/a.js"></script></html>`)}}
	get := func(path, tiles, frames string) http.Header {
		w := httptest.NewRecorder()
		secureHeaders(spa(web), web, tiles, frames).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Header()
	}
	h := get("/devices", "http://{s}.tiles.lan:8081/{z}/{x}/{y}.png", "")
	csp := h.Get("Content-Security-Policy")
	sum := sha256.Sum256([]byte(script))
	for _, want := range []string{"script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "';", "https: http://*.tiles.lan:8081;", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("%q is not in %s", want, csp)
		}
	}
	if h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("%v", h)
	}
	if csp := get("/api/v1/me", "", "").Get("Content-Security-Policy"); !strings.HasPrefix(csp, "default-src 'none'") {
		t.Error(csp)
	}
	// Named sites may frame the app, and can't add rules of their own.
	h = get("/", "", "https://intranet.example.com; script-src *")
	if h.Get("X-Frame-Options") != "" || strings.Count(h.Get("Content-Security-Policy"), "script-src *") != 1 ||
		!strings.HasSuffix(h.Get("Content-Security-Policy"), "frame-ancestors https://intranet.example.com  script-src *") {
		t.Errorf("%v", h)
	}
}

// A build on Windows can leave \r\n in index.html. Browsers hash the script
// with \n, so the policy must too, or they refuse to run it.
func TestPagePolicyLineEndings(t *testing.T) {
	page := "<html><script>\n a()\n b()\n</script></html>"
	want := pagePolicy(fstest.MapFS{"index.html": {Data: []byte(page)}}, "", "'none'")
	for _, ending := range []string{"\r\n", "\r"} {
		web := fstest.MapFS{"index.html": {Data: []byte(strings.ReplaceAll(page, "\n", ending))}}
		if got := pagePolicy(web, "", "'none'"); got != want {
			t.Errorf("with %q: %s, want %s", ending, got, want)
		}
	}
}
