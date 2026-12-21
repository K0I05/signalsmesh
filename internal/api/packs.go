package api

import (
	"net/http"

	"github.com/K0I05/signalsmesh/internal/packs"
)

func (s *Server) listPacks(w http.ResponseWriter, r *http.Request, c *caller) {
	writeJSON(w, http.StatusOK, map[string]any{"items": packs.All})
}

func (s *Server) getPack(w http.ResponseWriter, r *http.Request, c *caller) {
	b, err := packs.Bundle(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	_, _ = w.Write(b)
}

// installPack applies a starter pack to a workspace (?dryRun=true to preview).
func (s *Server) installPack(w http.ResponseWriter, r *http.Request, c *caller) {
	ws := r.PathValue("id")
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	b, err := packs.Bundle(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.applyBundleText(w, r, c, ws, b, "pack.install")
}
