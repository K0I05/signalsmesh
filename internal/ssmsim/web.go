package ssmsim

import (
	_ "embed"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"time"
)

//go:embed page.html
var pageHTML []byte

// Web serves a page that shows the master and lets someone at its front
// panel set patterns. With localOnly it answers only requests addressed to
// this computer, so that a web site can't reach it by pointing a name of its
// own here.
func (m *Master) Web(localOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		w.Write(pageHTML)
	})
	state := func(w http.ResponseWriter) {
		m.mu.Lock()
		log := m.agent.Since(0)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"state": m.State(), "log": log})
	}
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { state(w) })
	mux.HandleFunc("POST /api/actions", func(w http.ResponseWriter, r *http.Request) {
		// manual: value is the pattern for a section, 0 to end it.
		// communications: on. skip: value is minutes for the clock.
		var a struct {
			Do      string `json:"do"`
			Section int    `json:"section"`
			Value   int    `json:"value"`
			On      bool   `json:"on"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch a.Do {
		case "manual":
			if err := m.Manual(a.Section, a.Value); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		case "communications":
			m.mu.Lock()
			m.silent = !a.On
			m.mu.Unlock()
		case "skip":
			if a.Value < 1 || a.Value > 1440 {
				http.Error(w, "skip 1 to 1440 minutes", http.StatusBadRequest)
				return
			}
			m.mu.Lock()
			m.clock += time.Duration(a.Value) * time.Minute
			m.mu.Unlock()
		default:
			http.Error(w, "no such action", http.StatusBadRequest)
			return
		}
		state(w)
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
