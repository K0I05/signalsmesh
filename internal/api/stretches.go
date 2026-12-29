package api

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/feeds"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/stretch"
	"github.com/K0I05/signalsmesh/internal/terrain"
)

const (
	stretchStream = "road_stretches" // what shares call the forecast of a road
	// stretchOld is how old a forecast may be to say something about now.
	stretchOld  = 4 * time.Hour
	roadFileMax = 32 << 20
)

// conditions are the states of a road in the order of their codes.
var conditions = []string{"dry", "moist", "wet", "slush", "snow", "frost", "ice"}

func credits(all ...[2]string) []map[string]string {
	out := make([]map[string]string, len(all))
	for i, c := range all {
		out[i] = map[string]string{"text": c[0], "url": c[1]}
	}
	return out
}

// lineCredits are whose data the forecasts of roads may rest on.
var lineCredits = func() []map[string]string {
	all := [][2]string{{geomet.Credit, geomet.CreditURL}}
	for _, f := range feeds.Forecasters {
		all = append(all, [2]string{f.Credit, f.CreditURL})
	}
	return credits(append(all, [2]string{terrain.Credit, terrain.CreditURL})...)
}()

type roadLineView struct {
	Enabled bool            `json:"enabled"`
	Setup   json.RawMessage `json:"setup,omitempty"`
	At      *time.Time      `json:"at,omitempty"` // the hour of the forecast
	Problem string          `json:"problem,omitempty"`
	Note    string          `json:"note,omitempty"`
	Soon    bool            `json:"soon"` // ice is likely within hours
}

func (s *Server) lineView(x *store.RoadLine) roadLineView {
	v := roadLineView{}
	if string(x.Setup) != "{}" {
		v.Setup = x.Setup
	}
	setup, err := stretch.ParseSetup(x.Setup)
	v.Enabled = setup.Enabled || err != nil
	if !v.Enabled {
		x.Stretches = nil
		return v
	}
	v.Problem, v.Note, v.Soon = x.Problem, x.Note, x.Soon
	if err != nil {
		v.Problem = err.Error()
	}
	if s.now().Sub(x.Hour) > stretchOld {
		x.Stretches = nil
		if v.Problem == "" && x.Hour.Unix() > 0 {
			v.Problem = "there is no new forecast since " + x.Hour.UTC().Format("2006-01-02 15:04") + " UTC"
		}
	}
	if len(x.Stretches) > 0 {
		v.At = &x.Hour
	}
	return v
}

// roadStretches returns the forecast of one road.
func (s *Server) roadStretches(w http.ResponseWriter, r *http.Request, c *caller) {
	d, dec, ok := s.loadResource(w, r, c, access.PermReadData, stretchStream)
	if !ok {
		return
	}
	if d.Kind != model.KindAsset {
		writeError(w, http.StatusBadRequest, "only assets, such as roads, are forecast by stretches")
		return
	}
	x, err := s.db.RoadLine(r.Context(), d.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := s.lineView(&x)
	if v.At != nil && v.At.Before(dec.DataFrom) {
		x.Stretches, v.At = nil, nil
	}
	if x.Stretches == nil {
		x.Stretches = []stretch.Stretch{}
	}
	writeJSON(w, http.StatusOK, struct {
		roadLineView
		Stretches []stretch.Stretch   `json:"stretches"`
		SureKm    float64             `json:"sureKm"`
		Credits   []map[string]string `json:"credits"`
	}{v, x.Stretches, stretch.SureKm, lineCredits})
}

// listStretches returns the forecast of all roads for a map.
func (s *Server) listStretches(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx := r.Context()
	type piece struct {
		From   float64      `json:"from"`
		To     float64      `json:"to"`
		Line   [][2]float64 `json:"line"`
		Bridge bool         `json:"bridge,omitempty"`
		Unsure bool         `json:"unsure,omitempty"`
		// Codes has a digit for each hour, the place in conditions.
		Codes string    `json:"codes"`
		Road  []float64 `json:"road"`
		Ice   []float64 `json:"ice"`
	}
	type road struct {
		roadLineView
		ID          string  `json:"id"`
		Name        string  `json:"name"`
		WorkspaceID string  `json:"workspaceId"`
		Stretches   []piece `json:"stretches"`
	}
	list, _, err := s.visible(ctx, c, model.KindAsset, nil, r.URL.Query().Get("workspace"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	by := map[string]model.Resource{}
	ids := make([]string, len(list))
	for i, d := range list {
		ids[i], by[d.ID] = d.ID, d
	}
	lines, err := s.db.RoadLines(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := []road{}
	gate := s.gate(c)
	for i := range lines {
		x := &lines[i]
		d := by[x.ID]
		ts := x.Hour
		if ts.Unix() <= 0 {
			ts = s.now()
		}
		if ok, err := gate.allowed(ctx, d, stretchStream, ts); err != nil {
			s.fail(w, r, err)
			return
		} else if !ok {
			continue
		}
		y := road{roadLineView: s.lineView(x), ID: d.ID, Name: d.Name, WorkspaceID: d.OwnerWorkspace, Stretches: make([]piece, len(x.Stretches))}
		y.Setup = nil
		for k, p := range x.Stretches {
			codes := make([]byte, len(p.Condition))
			for h, name := range p.Condition {
				codes[h] = '0' + byte(max(slices.Index(conditions, name), 0))
			}
			y.Stretches[k] = piece{From: p.From, To: p.To, Line: p.Line, Bridge: p.Bridge, Unsure: p.Unsure(), Codes: string(codes), Road: p.Road, Ice: p.Ice}
		}
		out = append(out, y)
	}
	slices.SortFunc(out, func(a, b road) int { return strings.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"roads": out, "conditions": conditions, "sureKm": stretch.SureKm, "credits": lineCredits})
}

// importRoads makes assets of the roads in a GeoJSON file. ?dryRun=true only
// tells what it would make.
func (s *Server) importRoads(w http.ResponseWriter, r *http.Request, c *caller) {
	ctx, ws, q := r.Context(), r.PathValue("id"), r.URL.Query()
	if !c.can(ws, "editor") {
		writeError(w, http.StatusForbidden, "you need the editor role on this workspace")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, roadFileMax))
	if err != nil {
		writeError(w, http.StatusBadRequest, "the file is over 32 MiB; take out the roads that you do not look after")
		return
	}
	roads, nameless, err := stretch.Read(body, q.Get("name"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	type item struct {
		Name    string  `json:"name"`
		Km      float64 `json:"km"`
		Bridges int     `json:"bridges"`
		ID      string  `json:"id,omitempty"`
		Skipped string  `json:"skipped,omitempty"`
	}
	out := struct {
		DryRun   bool   `json:"dryRun"`
		Roads    []item `json:"roads"`
		Nameless int    `json:"nameless"` // lines without a name, left out
		Created  int    `json:"created"`
	}{DryRun: q.Get("dryRun") == "true", Nameless: nameless}
	only := map[string]bool{}
	for _, n := range q["only"] {
		only[n] = true
	}
	have, err := s.db.ResourcesIn(ctx, []string{ws}, model.KindAsset)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	taken := map[string]bool{}
	for _, d := range have {
		taken[d.Name] = true
	}
	if !out.DryRun {
		n := 0
		for _, x := range roads {
			if len(only) == 0 || only[x.Name] {
				n++
			}
		}
		if n > stretch.MostRoads {
			writeError(w, http.StatusBadRequest, "that is more than 500 roads; choose fewer")
			return
		}
	}
	for _, x := range roads {
		if len(only) > 0 && !only[x.Name] {
			continue
		}
		it := item{Name: x.Name, Km: math.Round(x.M/100) / 10}
		for _, p := range x.Parts {
			if p.Bridge {
				it.Bridges++
			}
		}
		if taken[x.Name] {
			it.Skipped = "an asset with this name already exists"
		} else if !out.DryRun {
			path := make([][2]float64, len(x.Line))
			for i, p := range x.Line {
				path[i] = [2]float64{p.Lat, p.Lon}
			}
			line, err1 := json.Marshal(path)
			setup, err2 := json.Marshal(stretch.Setup{Enabled: true, Parts: x.Parts})
			if err := errors.Join(err1, err2); err != nil {
				s.fail(w, r, err)
				return
			}
			a, err := s.db.CreateAsset(ctx, model.Resource{OwnerWorkspace: ws, Name: x.Name, Labels: map[string]string{"kind": "road-segment"}})
			if errors.Is(err, store.ErrConflict) {
				it.Skipped = "an asset with this name already exists"
			} else if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusBadRequest, "workspace not found")
				return
			} else if err != nil {
				s.fail(w, r, err)
				return
			} else {
				if !s.saveAttributes(w, r, a.ID, store.ScopeServer, map[string]json.RawMessage{model.PathAttribute: line, stretch.SetupKey: setup}) {
					return
				}
				it.ID = a.ID
				out.Created++
			}
		}
		out.Roads = append(out.Roads, it)
	}
	if out.Created > 0 {
		s.audit(r, c, ws, "asset.import_roads", "assets", nil, map[string]any{"created": out.Created})
	}
	writeJSON(w, http.StatusOK, out)
}
