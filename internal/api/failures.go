package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// deviceFailures takes what an edge node could not read from a device: a JSON
// object with ts and reason on each line.
func (s *Server) deviceFailures(w http.ResponseWriter, r *http.Request, d model.Resource) {
	var all []store.Failure
	lines := bufio.NewScanner(http.MaxBytesReader(w, r.Body, ingest.MaxBatch))
	for lines.Scan() {
		if len(lines.Bytes()) == 0 {
			continue
		}
		var in struct {
			TS     time.Time `json:"ts"`
			Reason string    `json:"reason"`
		}
		if err := json.Unmarshal(lines.Bytes(), &in); err != nil || in.TS.IsZero() || in.Reason == "" {
			writeError(w, http.StatusBadRequest, `each line must be {"ts": "2026-01-02T15:04:05Z", "reason": "..."}`)
			return
		}
		all = append(all, store.Failure{TS: in.TS, Reason: in.Reason})
	}
	var tooLarge *http.MaxBytesError
	if err := lines.Err(); errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "too much at once; send it in parts")
		return
	} else if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the lines: "+err.Error())
		return
	}
	var invalid *store.InvalidError
	if err := s.db.AddFailures(r.Context(), d.ID, all); errors.As(err, &invalid) {
		writeError(w, http.StatusBadRequest, invalid.Msg)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": len(all)})
}
