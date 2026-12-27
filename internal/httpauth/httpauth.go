// Package httpauth answers the sign-in that cameras and other devices ask for
// over HTTP: Basic or Digest (RFC 7616).
package httpauth

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var field = regexp.MustCompile(`([a-zA-Z]+)=(?:"([^"]*)"|([^\s,"]+))`)

// Answer makes the Authorization header for a request, given the
// WWW-Authenticate challenges it was refused with. It prefers Digest to
// Basic, which sends the password as it is.
func Answer(challenges []string, method, uri, username, password string) (string, error) {
	basic := false
	for _, ch := range challenges {
		scheme, rest, _ := strings.Cut(ch, " ")
		switch strings.ToLower(scheme) {
		case "basic":
			basic = true
		case "digest":
			f := map[string]string{}
			for _, m := range field.FindAllStringSubmatch(rest, -1) {
				f[strings.ToLower(m[1])] = m[2] + m[3]
			}
			if a := digest(f, method, uri, username, password); a != "" {
				return a, nil
			}
		}
	}
	if !basic {
		return "", errors.New("the device asks for a kind of sign-in that is not supported")
	}
	req := http.Request{Header: http.Header{}}
	req.SetBasicAuth(username, password)
	return req.Header.Get("Authorization"), nil
}

// digest answers a Digest challenge, or "" if it cannot.
func digest(f map[string]string, method, uri, username, password string) string {
	var newHash func() hash.Hash
	switch strings.ToUpper(f["algorithm"]) {
	case "", "MD5":
		newHash = md5.New
	case "SHA-256":
		newHash = sha256.New
	default:
		return ""
	}
	h := func(parts ...string) string {
		x := newHash()
		io.WriteString(x, strings.Join(parts, ":"))
		return hex.EncodeToString(x.Sum(nil))
	}
	ha1, ha2 := h(username, f["realm"], password), h(method, uri)
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s"`, username, f["realm"], f["nonce"], uri)
	if f["qop"] == "" {
		out += fmt.Sprintf(`, response="%s"`, h(ha1, f["nonce"], ha2))
	} else {
		var auth bool
		for q := range strings.SplitSeq(f["qop"], ",") {
			auth = auth || strings.TrimSpace(q) == "auth"
		}
		if !auth {
			return ""
		}
		b := make([]byte, 8)
		rand.Read(b)
		cnonce := hex.EncodeToString(b)
		out += fmt.Sprintf(`, qop=auth, nc=00000001, cnonce="%s", response="%s"`, cnonce, h(ha1, f["nonce"], "00000001", cnonce, "auth", ha2))
	}
	if f["algorithm"] != "" {
		out += ", algorithm=" + f["algorithm"]
	}
	if f["opaque"] != "" {
		out += fmt.Sprintf(`, opaque="%s"`, f["opaque"])
	}
	return out
}
