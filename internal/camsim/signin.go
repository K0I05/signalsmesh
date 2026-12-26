package camsim

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// realm is what the camera calls itself when it asks for a sign-in.
const realm = "simulated camera"

func (c *Camera) challenge() string {
	return fmt.Sprintf(`Digest realm="%s", qop="auth", nonce="%s", algorithm=MD5`, realm, c.nonce)
}

// digestOK checks an HTTP or RTSP Authorization header.
func (c *Camera) digestOK(method, header string) bool {
	if c.cfg.Password == "" {
		return true
	}
	kind, rest, _ := strings.Cut(header, " ")
	if !strings.EqualFold(kind, "digest") {
		return false
	}
	f := map[string]string{}
	for rest != "" {
		var key, value string
		key, rest, _ = strings.Cut(rest, "=")
		if strings.HasPrefix(rest, `"`) {
			value, rest, _ = strings.Cut(rest[1:], `"`)
			_, rest, _ = strings.Cut(rest, ",")
		} else {
			value, rest, _ = strings.Cut(rest, ",")
		}
		f[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
	}
	h := func(parts ...string) string {
		return fmt.Sprintf("%x", md5.Sum([]byte(strings.Join(parts, ":"))))
	}
	ha1, ha2 := h(c.cfg.Username, realm, c.cfg.Password), h(method, f["uri"])
	want := h(ha1, c.nonce, ha2)
	if f["qop"] == "auth" {
		want = h(ha1, c.nonce, f["nc"], f["cnonce"], "auth", ha2)
	}
	return f["username"] == c.cfg.Username && f["nonce"] == c.nonce && same(f["response"], want)
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// clockSlack is how far the time in a sign-in may be from the camera's.
const clockSlack = 30 * time.Second

// tokenOK checks a WS-Security user name token: the digest of a nonce, the
// time and the password. Its time must fit the camera's own clock.
func (c *Camera) tokenOK(t *node) bool {
	user, pass, nonce, created := t.child(nsWSSE, "Username"), t.child(nsWSSE, "Password"), t.child(nsWSSE, "Nonce"), t.child(nsWSU, "Created")
	if user == nil || pass == nil || nonce == nil || created == nil || !strings.HasSuffix(pass.attr("Type"), "#PasswordDigest") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(nonce.text())
	if err != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, created.text())
	if err != nil {
		return false
	}
	c.mu.Lock()
	off := c.now().Sub(at)
	c.mu.Unlock()
	sum := sha1.Sum([]byte(string(raw) + created.text() + c.cfg.Password))
	return off.Abs() <= clockSlack && user.text() == c.cfg.Username && same(pass.text(), base64.StdEncoding.EncodeToString(sum[:]))
}
