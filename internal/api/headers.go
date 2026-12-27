package api

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
var newlines = regexp.MustCompile(`\r\n?`)

// pagePolicy is the Content-Security-Policy of the web app: scripts only from
// its own files, plus the one in index.html that sets the theme. Pictures may
// come from any https address, for logos and maps, and from the tile server.
func pagePolicy(web fs.FS, tiles, frames string) string {
	scripts := "'self'"
	if web != nil {
		if b, err := fs.ReadFile(web, "index.html"); err == nil {
			for _, m := range inlineScript.FindAllSubmatch(b, -1) {
				// Browsers turn Windows line endings into \n before they hash.
				sum := sha256.Sum256(newlines.ReplaceAll(m[1], []byte("\n")))
				scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
			}
		}
	}
	images := "'self' data: blob: https:"
	// Tile addresses hold placeholders: {s} is one of several host names.
	if u, err := url.Parse(strings.NewReplacer("{s}", "*", "{", "", "}", "").Replace(tiles)); err == nil && u.Scheme == "http" && u.Host != "" {
		images += " http://" + u.Host
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src " + scripts,
		"style-src 'self' 'unsafe-inline'",
		"img-src " + images,
		"media-src 'self' blob:",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors " + frames,
	}, "; ")
}

// secureHeaders adds what tells browsers to refuse injected scripts, guessed
// content types and, unless frames names them, other sites that show the app
// inside a page of theirs.
func secureHeaders(next http.Handler, web fs.FS, tiles, frames string) http.Handler {
	if frames = strings.TrimSpace(strings.NewReplacer(";", " ", ",", " ", "\n", " ", "\r", " ").Replace(frames)); frames == "" {
		frames = "'none'"
	}
	page := pagePolicy(web, tiles, frames)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if frames == "'none'" {
			h.Set("X-Frame-Options", "DENY") // for browsers that don't know frame-ancestors
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		} else {
			h.Set("Content-Security-Policy", page)
		}
		next.ServeHTTP(w, r)
	})
}
