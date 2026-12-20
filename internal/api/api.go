// Package api serves the SignalsMesh REST API and the web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"regexp"
	"strings"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Workspaces is the storage the API needs; *store.Store satisfies it.
type Workspaces interface {
	Ping(ctx context.Context) error
	CreateWorkspace(ctx context.Context, w model.Workspace) (model.Workspace, error)
	ListWorkspaces(ctx context.Context) ([]model.Workspace, error)
	GetWorkspace(ctx context.Context, id string) (model.Workspace, error)
}

// Version is set at build time.
var Version = "dev"

var slugRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)

// New returns the HTTP handler. web may be nil when the UI is not embedded.
func New(ws Workspaces, web fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		status, code := "ok", http.StatusOK
		if err := ws.Ping(r.Context()); err != nil {
			status, code = "database unavailable", http.StatusServiceUnavailable
		}
		writeJSON(w, code, map[string]string{"status": status, "version": Version})
	})
	mux.HandleFunc("GET /api/v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		list, err := ws.ListWorkspaces(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list workspaces")
			return
		}
		if list == nil {
			list = []model.Workspace{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": list})
	})
	mux.HandleFunc("GET /api/v1/workspaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		got, err := ws.GetWorkspace(r.Context(), r.PathValue("id"))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "workspace not found")
			return
		} else if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load workspace")
			return
		}
		writeJSON(w, http.StatusOK, got)
	})
	mux.HandleFunc("POST /api/v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		var in model.Workspace
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || len(in.Name) > 200 {
			writeError(w, http.StatusBadRequest, "name is required (max 200 characters)")
			return
		}
		if !slugRe.MatchString(in.Slug) {
			writeError(w, http.StatusBadRequest, "slug must be lowercase letters, digits and dashes")
			return
		}
		out, err := ws.CreateWorkspace(r.Context(), in)
		switch {
		case errors.Is(err, store.ErrConflict):
			writeError(w, http.StatusConflict, "slug already in use")
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusBadRequest, "parent workspace not found")
		case err != nil:
			writeError(w, http.StatusInternalServerError, "could not create workspace")
		default:
			writeJSON(w, http.StatusCreated, out)
		}
	})
	if web != nil {
		mux.Handle("/", spa(web))
	}
	return mux
}

// spa serves static files and falls back to index.html for client routes.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(web, p); err != nil {
				r = r.Clone(r.Context())
				r.URL.Path = "/"
			}
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
