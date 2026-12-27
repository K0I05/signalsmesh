package beaconsim

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

//go:embed page.html
var pageHTML []byte

const realm = "simulated beacon"

func random() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// allowed checks the sign-in of a request.
func (b *Beacon) allowed(r *http.Request) bool {
	header := r.Header.Get("Authorization")
	kind, rest, _ := strings.Cut(header, " ")
	switch b.cfg.SignIn {
	case "basic":
		user, password, ok := r.BasicAuth()
		return ok && same(user, b.cfg.Username) && same(password, b.cfg.Password)
	case "bearer":
		return strings.EqualFold(kind, "bearer") && same(rest, b.cfg.Password)
	case "digest":
		if !strings.EqualFold(kind, "digest") {
			return false
		}
		f := map[string]string{}
		for part := range strings.SplitSeq(rest, ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
			f[k] = strings.Trim(v, `"`)
		}
		// An address with a comma in it would be cut short; this has none.
		h := func(parts ...string) string { return fmt.Sprintf("%x", md5.Sum([]byte(strings.Join(parts, ":")))) }
		want := h(h(b.cfg.Username, realm, b.cfg.Password), b.nonce, f["nc"], f["cnonce"], "auth", h(r.Method, r.RequestURI))
		return f["uri"] == r.RequestURI && f["nonce"] == b.nonce && f["qop"] == "auth" && same(f["username"], b.cfg.Username) && same(f["response"], want)
	}
	return true
}

func (b *Beacon) challenge() string {
	switch b.cfg.SignIn {
	case "digest":
		return fmt.Sprintf(`Digest realm="%s", qop="auth", nonce="%s", algorithm=MD5`, realm, b.nonce)
	case "bearer":
		return fmt.Sprintf(`Bearer realm="%s"`, realm)
	}
	return fmt.Sprintf(`Basic realm="%s"`, realm)
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Handler is the beacon's own interface:
//
//	GET  /api/beacon                         {"beacon": {"state": "flashing", ...}, "power": {"battery": 12.9}}
//	POST /api/beacon {"state": "on", "seconds": 600}
//	GET  /state.xml, /state.json             the relay: <relay1>1</relay1>
//	GET  /state.xml?relay1=1                 on; 0 for off
//	GET  /state.xml?pulseTime1=600&relay1=2  on for 600 seconds
//
// The first says what the lamps do, the relay only what the relay does.
func (b *Beacon) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/beacon", b.report)
	mux.HandleFunc("POST /api/beacon", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			State   string `json:"state"`
			Seconds int    `json:"seconds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.State != "on" && in.State != "off" || in.Seconds < 0 {
			http.Error(w, `{"error": "send {\"state\": \"on\" or \"off\", \"seconds\": 600}"}`, http.StatusBadRequest)
			return
		}
		b.command(in.State == "on", in.Seconds)
		b.report(w, r)
	})
	mux.HandleFunc("GET /state.xml", func(w http.ResponseWriter, r *http.Request) {
		if b.relay(w, r) {
			w.Header().Set("Content-Type", "text/xml")
			s := b.State()
			fmt.Fprintf(w, "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<datavalues>\n<relay1>%d</relay1>\n<vin>%.1f</vin>\n</datavalues>\n", bit(s.On), s.Battery)
		}
	})
	mux.HandleFunc("GET /state.json", func(w http.ResponseWriter, r *http.Request) {
		if b.relay(w, r) {
			s := b.State()
			reply(w, map[string]string{"relay1": strconv.Itoa(bit(s.On)), "vin": fmt.Sprintf("%.1f", s.Battery)})
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		from, _, _ := net.SplitHostPort(r.RemoteAddr)
		e := Exchange{From: from, Request: r.Method + " " + r.RequestURI, Body: string(body), Changes: r.Method != http.MethodGet || r.URL.RawQuery != ""}
		b.mu.Lock()
		silent, refuses, delay := b.silent, b.refuses, b.delay
		b.mu.Unlock()
		if silent {
			b.note(e)
			<-r.Context().Done() // until the other side gives up
			panic(http.ErrAbortHandler)
		}
		time.Sleep(delay)
		out := &recorder{w, http.StatusOK}
		switch {
		case refuses:
			http.Error(out, "out of order", http.StatusServiceUnavailable)
		case !b.allowed(r):
			out.Header().Set("WWW-Authenticate", b.challenge())
			http.Error(out, "sign in", http.StatusUnauthorized)
		default:
			mux.ServeHTTP(out, r)
		}
		e.Status = out.status
		b.note(e)
	})
}

func (b *Beacon) report(w http.ResponseWriter, r *http.Request) {
	s := b.State()
	state := "dark"
	if s.Flashing {
		state = "flashing"
	}
	reply(w, map[string]any{"beacon": map[string]any{"state": state, "commanded": s.On, "secondsLeft": s.SecondsLeft}, "power": map[string]any{"battery": s.Battery}})
}

// relay does what the query asks and reports whether it could.
func (b *Beacon) relay(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	switch q.Get("relay1") {
	case "":
	case "0":
		b.command(false, 0)
	case "1":
		b.command(true, 0)
	case "2":
		seconds, err := strconv.Atoi(q.Get("pulseTime1"))
		if err != nil || seconds < 1 {
			seconds = 1
		}
		b.command(true, seconds)
	default:
		http.Error(w, "relay1 is 0, 1 or 2", http.StatusBadRequest)
		return false
	}
	return true
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

// Web serves a page that shows the beacons and breaks them on request. With
// localOnly it answers only requests addressed to this computer, so that a
// web site can't reach it by pointing a name of its own here.
func Web(beacons []*Beacon, addresses []string, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		w.Write(pageHTML)
	})
	mux.HandleFunc("GET /api/beacons", func(w http.ResponseWriter, r *http.Request) {
		list := []map[string]string{}
		for i, b := range beacons {
			list = append(list, map[string]string{"name": b.Name(), "address": addresses[i]})
		}
		reply(w, list)
	})
	each := func(pattern string, h func(http.ResponseWriter, *http.Request, *Beacon)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			n, err := strconv.Atoi(r.PathValue("n"))
			if err != nil || n < 1 || n > len(beacons) {
				http.Error(w, "no such beacon", http.StatusNotFound)
				return
			}
			h(w, r, beacons[n-1])
		})
	}
	// The state, and what was asked since the request numbered ?after=.
	each("GET /api/beacons/{n}", func(w http.ResponseWriter, r *http.Request, b *Beacon) {
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		reply(w, map[string]any{"state": b.State(), "log": b.Log(after)})
	})
	each("POST /api/beacons/{n}/actions", func(w http.ResponseWriter, r *http.Request, b *Beacon) {
		var a Action
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&a)
		if err == nil {
			err = b.Do(a)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, map[string]any{"state": b.State(), "log": []Exchange{}})
	})
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if localOnly && !isLocal(r.Host) {
			http.Error(w, "open this page by localhost or 127.0.0.1", http.StatusForbidden)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

func isLocal(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	a, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && a.IsLoopback() || host == "[::1]"
}
