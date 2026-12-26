package camsim

import (
	_ "embed"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
)

//go:embed page.html
var pageHTML []byte

// Place is where clients find a camera.
type Place struct {
	ONVIF string `json:"onvif"`
	RTSP  string `json:"rtsp"`
}

// Web serves a page that shows the cameras and breaks them on request. With
// localOnly it answers only requests addressed to this computer, so that a
// web site can't reach it by pointing a name of its own here.
func Web(cameras []*Camera, places []Place, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		w.Write(pageHTML)
	})
	mux.HandleFunc("GET /api/cameras", func(w http.ResponseWriter, r *http.Request) {
		type entry struct {
			Name string `json:"name"`
			Place
		}
		list := []entry{}
		for i, c := range cameras {
			list = append(list, entry{c.Name(), places[i]})
		}
		reply(w, list)
	})
	each := func(pattern string, h func(http.ResponseWriter, *http.Request, *Camera)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			n, err := strconv.Atoi(r.PathValue("n"))
			if err != nil || n < 1 || n > len(cameras) {
				http.Error(w, "no such camera", http.StatusNotFound)
				return
			}
			h(w, r, cameras[n-1])
		})
	}
	// The state, and what was asked since the exchange numbered ?after=.
	each("GET /api/cameras/{n}", func(w http.ResponseWriter, r *http.Request, c *Camera) {
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		log := []Exchange{}
		c.mu.Lock()
		for _, e := range c.log {
			if e.Seq > after {
				log = append(log, e)
			}
		}
		c.mu.Unlock()
		reply(w, map[string]any{"state": c.State(), "log": log})
	})
	each("GET /api/cameras/{n}/picture.jpg", func(w http.ResponseWriter, r *http.Request, c *Camera) {
		b, err := c.Snapshot(profiles[0].token)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	each("POST /api/cameras/{n}/actions", func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var a Action
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
		if err == nil {
			err = json.Unmarshal(b, &a)
		}
		if err == nil {
			err = c.Do(a)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, map[string]any{"state": c.State(), "log": []Exchange{}})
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
