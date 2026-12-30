package api

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/nexrad"
	"github.com/K0I05/signalsmesh/internal/radar"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/wxalert"
)

const (
	radarStream = "radar_watch" // what shares call the outlook of a place
	radarPast   = time.Hour     // of pictures on maps
	radarFresh  = time.Minute   // how long the list of pictures is good for
	radarBytes  = 64 << 20      // of tiles kept
	radarAtOnce = 6             // tiles asked for at the same time
	radarWait   = 20 * time.Second
	radarLate   = 20 * time.Minute // without new pictures of the United States, maps say so
)

// radarMaps passes radar tiles on to maps. Everybody sees the same ones, so
// the service is asked once for each, and it does not learn who looks.
type radarMaps struct {
	free chan struct{}

	mu     sync.Mutex
	tiles  map[string]*list.Element // of *radarTile
	order  *list.List               // the last used in front
	size   int
	list   geomet.Radar
	listAt time.Time
	failed error
	asking sync.Mutex // for the list

	us       time.Time // the newest picture of the United States that is known
	usAt     time.Time // when it was asked for
	usFailed error     // the last time
}

type radarTile struct {
	key  string
	done chan struct{} // closed when it is there
	b    []byte
	err  error
}

func newRadarMaps() *radarMaps {
	return &radarMaps{free: make(chan struct{}, radarAtOnce), tiles: map[string]*list.Element{}, order: list.New()}
}

// errBusy says that maps have to do without, so that warnings go on.
var errBusy = errors.New("radar maps rest until tomorrow, because this server has asked for as many as it may today")

func (s *Server) takeRadar(ctx context.Context, n int) error {
	ok, err := s.db.TakeWeatherRequests(ctx, s.now(), n, engine.RadarMapRequests)
	if err == nil && !ok {
		err = errBusy
	}
	return err
}

// radarList returns which pictures there are.
func (s *Server) radarList(ctx context.Context) (geomet.Radar, error) {
	m := s.radar
	get := func() (geomet.Radar, error, bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		age := s.now().Sub(m.listAt)
		return m.list, m.failed, age >= 0 && age < radarFresh
	}
	if l, err, ok := get(); ok {
		return l, err
	}
	m.asking.Lock()
	defer m.asking.Unlock()
	if l, err, ok := get(); ok { // someone else asked meanwhile
		return l, err
	}
	// Not with the context of the one who asks, who may leave.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), radarWait)
	defer cancel()
	err := s.takeRadar(ctx, geomet.RadarRequests)
	var l geomet.Radar
	if err == nil {
		l, err = s.eng.Weather.Radar(ctx)
	}
	if err != nil {
		slog.Warn("no radar for maps", "err", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list, m.failed, m.listAt = l, err, s.now()
	return l, err
}

// usRadar returns the time of the newest picture of the United States. If the
// service does not answer, the last one known still counts for a while.
func (s *Server) usRadar(ctx context.Context) (time.Time, error) {
	m := s.radar
	m.asking.Lock()
	defer m.asking.Unlock()
	m.mu.Lock()
	age := s.now().Sub(m.usAt)
	m.mu.Unlock()
	if age < 0 || age >= radarFresh {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), radarWait)
		defer cancel()
		newest, err := s.eng.Nexrad.Newest(ctx)
		if err != nil {
			slog.Warn("no US radar for maps", "err", err)
		}
		m.mu.Lock()
		if m.usAt, m.usFailed = s.now(), err; err == nil {
			m.us = newest
		}
		m.mu.Unlock()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usFailed != nil && s.now().Sub(m.us) > engine.RadarLost {
		return time.Time{}, m.usFailed
	}
	return m.us, nil
}

// usKnown is the newest picture of the United States as far as known, without
// asking.
func (m *radarMaps) usKnown() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.us
}

// radarSource is where the pictures come from that a workspace chose, or
// that a visitor's dashboard is in.
func (s *Server) radarSource(ctx context.Context, c *caller, ws string) (string, error) {
	if c.board != nil {
		ws = c.link.OwnerWorkspace
	} else if !c.visibleWorkspace(ws) {
		return wxalert.RadarCanada, nil
	}
	choices, err := s.db.WeatherChoices(ctx)
	return choices.Of(ws).Settings.Radar.Source, err
}

func (s *Server) hasRadar() bool { return s.eng != nil && s.eng.Weather != nil }

type radarStep struct {
	Color string  `json:"color"`
	From  float64 `json:"from,omitempty"`
	Kind  string  `json:"kind,omitempty"`
}

// radarScales are the colours of the pictures, for legends.
var radarScales = func() map[geomet.Picture][]radarStep {
	hex := func(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	out := map[geomet.Picture][]radarStep{}
	for p, scale := range geomet.Scales {
		for _, x := range scale {
			if p == geomet.Kind {
				out[p] = append(out[p], radarStep{Color: hex(x.Color), Kind: radar.Kinds[geomet.Fall(x.From)]})
			} else {
				out[p] = append(out[p], radarStep{Color: hex(x.Color), From: x.From})
			}
		}
	}
	for _, x := range nexrad.Scale {
		out[reflectivity] = append(out[reflectivity], radarStep{Color: hex(x.Color), From: x.From})
	}
	return out
}()

// reflectivity is the picture of the United States: how strong the echo is.
const reflectivity geomet.Picture = "reflectivity"

// radarFrames tells a map which pictures it can show.
func (s *Server) radarFrames(w http.ResponseWriter, r *http.Request, c *caller) {
	type frame struct {
		ID    string    `json:"id"` // for the address of its tiles
		Time  time.Time `json:"time"`
		Ahead bool      `json:"ahead,omitempty"` // not seen yet, but where it is going
		Plain bool      `json:"plain,omitempty"` // it does not tell rain from snow
	}
	out := struct {
		Enabled   bool                           `json:"enabled"`
		Source    string                         `json:"source"`
		Pictures  []geomet.Picture               `json:"pictures"` // to choose from
		Problem   string                         `json:"problem,omitempty"`
		Frames    []frame                        `json:"frames"`
		Scales    map[geomet.Picture][]radarStep `json:"scales"`
		MaxZoom   int                            `json:"maxZoom"`
		Credit    string                         `json:"credit"`
		CreditURL string                         `json:"creditUrl"`
	}{Enabled: s.hasRadar() && radarAllowed(c), Frames: []frame{}, Scales: radarScales, MaxZoom: geomet.MaxTileZoom, Credit: geomet.Credit, CreditURL: geomet.CreditURL}
	if !out.Enabled {
		writeJSON(w, http.StatusOK, out)
		return
	}
	var err error
	if out.Source, err = s.radarSource(r.Context(), c, r.URL.Query().Get("workspace")); err != nil {
		s.fail(w, r, err)
		return
	}
	switch out.Source {
	case wxalert.RadarOff:
		out.Enabled = false
		writeJSON(w, http.StatusOK, out)
		return
	case wxalert.RadarUS:
		out.Pictures, out.MaxZoom, out.Credit, out.CreditURL = []geomet.Picture{reflectivity}, nexrad.MaxTileZoom, nexrad.Credit, nexrad.CreditURL
		if s.eng.Nexrad == nil {
			out.Problem = "this server has no radar pictures of the United States"
			writeJSON(w, http.StatusOK, out)
			return
		}
		newest, err := s.usRadar(r.Context())
		if err != nil {
			out.Problem = err.Error()
			writeJSON(w, http.StatusOK, out)
			return
		}
		if s.now().Sub(newest) > engine.RadarLost {
			out.Problem = "the radar service has no new pictures; these are old"
		} else if s.now().Sub(newest) > radarLate {
			out.Problem = "newer pictures of the US radars have not come yet"
		}
		for at := newest.Add(-radarPast); !at.After(newest); at = at.Add(nexrad.Every) {
			out.Frames = append(out.Frames, frame{ID: strconv.FormatInt(at.Unix(), 10), Time: at})
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Pictures = []geomet.Picture{geomet.Kind, geomet.Rain, geomet.Snow}
	l, err := s.radarList(r.Context())
	if err != nil {
		out.Problem = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	if s.now().Sub(l.Newest) > engine.RadarLost {
		out.Problem = "the radar service has no new pictures; these are old"
	}
	for at := l.Newest.Add(-radarPast); !at.After(l.Newest); at = at.Add(geomet.RadarEvery) {
		out.Frames = append(out.Frames, frame{ID: strconv.FormatInt(at.Unix(), 10), Time: at, Plain: at.After(l.Typed)})
	}
	if !l.Run.IsZero() {
		for at := l.Newest.Add(geomet.RadarEvery); !at.After(l.Until); at = at.Add(geomet.RadarEvery) {
			out.Frames = append(out.Frames, frame{ID: fmt.Sprintf("%d-%d", at.Unix(), l.Run.Unix()), Time: at, Ahead: true, Plain: true})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// radarAllowed reports whether a visitor's link shows a map with radar. Who
// is signed in may always see it.
func radarAllowed(c *caller) bool { return c.link == nil || boardMapHas(c, "radar") }

// boardMapHas reports whether a map on a visitor's dashboard has an option on.
func boardMapHas(c *caller, option string) bool {
	if c.board == nil {
		return false
	}
	for _, x := range c.board.spec.Widgets {
		if on, _ := x.Options[option].(bool); on && x.Type == model.WidgetMap {
			return true
		}
	}
	return false
}

func parseRadarFrame(id string) (geomet.Frame, bool) {
	at, run, ahead := strings.Cut(id, "-")
	n, err := strconv.ParseInt(at, 10, 64)
	f := geomet.Frame{Time: time.Unix(n, 0).UTC()}
	if ahead && err == nil {
		n, err = strconv.ParseInt(run, 10, 64)
		f.Run = time.Unix(n, 0).UTC()
	}
	return f, err == nil
}

// radarTile sends one square of a radar picture.
func (s *Server) radarTile(w http.ResponseWriter, r *http.Request, c *caller) {
	p := geomet.Picture(r.PathValue("picture"))
	f, ok := parseRadarFrame(r.PathValue("frame"))
	z, err1 := strconv.Atoi(r.PathValue("z"))
	x, err2 := strconv.Atoi(r.PathValue("x"))
	y, err3 := strconv.Atoi(r.PathValue("y"))
	most := geomet.MaxTileZoom
	if p == reflectivity {
		most = nexrad.MaxTileZoom
	}
	if !ok || radarScales[p] == nil || errors.Join(err1, err2, err3) != nil || z < 0 || z >= most || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		writeError(w, http.StatusBadRequest, "there is no such radar tile")
		return
	}
	if !s.hasRadar() || !radarAllowed(c) {
		writeError(w, http.StatusNotFound, "there is no radar here")
		return
	}
	var err error
	if p == reflectivity {
		err = s.hasUSFrame(r.Context(), f)
	} else {
		var l geomet.Radar
		if l, err = s.radarList(r.Context()); err == nil && !l.Has(f) {
			err = geomet.ErrNoFrame
		}
	}
	var b []byte
	if err == nil {
		b, err = s.radarTileOf(r.Context(), p, f, z, x, y)
	}
	switch {
	case r.Context().Err() != nil:
		return
	case errors.Is(err, geomet.ErrNoFrame):
		writeError(w, http.StatusNotFound, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=3600") // it never changes
	_, _ = w.Write(b)
}

// hasUSFrame says what is wrong with asking for a picture, if anything.
func (s *Server) hasUSFrame(ctx context.Context, f geomet.Frame) error {
	if s.eng.Nexrad == nil {
		return geomet.ErrNoFrame
	}
	newest := s.radar.usKnown()
	if f.Time.After(newest) || newest.Sub(f.Time) > radarPast {
		var err error
		if newest, err = s.usRadar(ctx); err != nil {
			return err
		}
	}
	// Maps that opened a little earlier still show the one before the oldest.
	if !f.Run.IsZero() || f.Time.After(newest) || newest.Sub(f.Time) > radarPast+3*nexrad.Every || !f.Time.Equal(f.Time.Truncate(nexrad.Every)) {
		return geomet.ErrNoFrame
	}
	return nil
}

func (s *Server) radarTileOf(ctx context.Context, p geomet.Picture, f geomet.Frame, z, x, y int) ([]byte, error) {
	m := s.radar
	key := fmt.Sprintf("%s/%d/%d/%d/%d/%d", p, f.Time.Unix(), f.Run.Unix(), z, x, y)
	m.mu.Lock()
	el, found := m.tiles[key]
	if found {
		m.order.MoveToFront(el)
	} else {
		el = m.order.PushFront(&radarTile{key: key, done: make(chan struct{})})
		m.tiles[key] = el
	}
	t := el.Value.(*radarTile)
	m.mu.Unlock()
	if !found {
		// On its own, so that others get it even if this one leaves.
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), radarWait)
			defer cancel()
			var b []byte
			var err error
			select {
			case m.free <- struct{}{}:
				if p == reflectivity {
					b, err = s.eng.Nexrad.Tile(ctx, f.Time, z, x, y)
				} else if err = s.takeRadar(ctx, 1); err == nil {
					b, err = s.eng.Weather.RadarTile(ctx, p, f, z, x, y)
				}
				<-m.free
			case <-ctx.Done():
				err = errors.New("the radar service is too slow right now")
			}
			m.mu.Lock()
			t.b, t.err = b, err
			if t.err != nil {
				m.drop(el) // the next one tries again
			} else {
				m.size += len(t.b)
				for back := m.order.Back(); m.size > radarBytes && back != nil && back != el; {
					before := back.Prev()
					if len(back.Value.(*radarTile).b) > 0 { // those on their way stay
						m.drop(back)
					}
					back = before
				}
			}
			m.mu.Unlock()
			close(t.done)
		}()
	}
	select {
	case <-t.done:
		return t.b, t.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// drop forgets a tile; mu is held.
func (m *radarMaps) drop(el *list.Element) {
	t := el.Value.(*radarTile)
	if m.tiles[t.key] != el {
		return
	}
	delete(m.tiles, t.key)
	m.order.Remove(el)
	if t.err == nil {
		m.size -= len(t.b)
	}
}

// radarWatch tells what the radar has for one device or asset.
func (s *Server) radarWatch(w http.ResponseWriter, r *http.Request, c *caller) {
	d, _, ok := s.loadResource(w, r, c, access.PermReadData, radarStream)
	if !ok {
		return
	}
	out := struct {
		Available bool           `json:"available"`     // this server uses the radar
		Off       bool           `json:"off,omitempty"` // the workspace does not
		Usual     radar.Setup    `json:"usual"`         // limits of the workspace, for what the setup leaves out
		Enabled   bool           `json:"enabled"`
		Setup     any            `json:"setup,omitempty"`
		At        *time.Time     `json:"at,omitempty"` // of the radar picture
		Problem   string         `json:"problem,omitempty"`
		Soon      bool           `json:"soon"`
		Freezing  bool           `json:"freezing"`
		Outlook   *radar.Outlook `json:"outlook,omitempty"`
		Credit    string         `json:"credit"`
		CreditURL string         `json:"creditUrl"`
	}{Available: s.hasRadar(), Credit: geomet.Credit, CreditURL: geomet.CreditURL}
	choices, err := s.db.WeatherChoices(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	usual := choices.Of(d.OwnerWorkspace).Settings.Radar
	out.Off, out.Usual = usual.Source == wxalert.RadarOff, radar.Setup{Within: usual.Within, From: usual.From}
	if out.Off {
		writeJSON(w, http.StatusOK, out)
		return
	}
	x, err := s.db.RadarWatch(r.Context(), d.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, out)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	setup, err := radar.ParseSetup(x.Setup)
	out.Setup, out.Enabled = x.Setup, setup.Enabled
	if err != nil {
		out.Enabled, out.Problem = true, err.Error()
	} else if setup.Enabled {
		out.Problem, out.Soon, out.Freezing, out.Outlook = x.Problem, x.Soon, x.Freezing, x.Outlook
		if x.At.Unix() > 0 {
			out.At = &x.At
		}
		if state, err := s.db.RadarState(r.Context()); err != nil {
			s.fail(w, r, err)
			return
		} else if out.Problem == "" && state.Problem != "" {
			out.Problem = state.Problem
		}
		if s.now().Sub(x.At) > engine.RadarLost && x.At.Unix() > 0 {
			// An old picture says nothing about the next hour.
			out.Soon, out.Freezing, out.Outlook = false, false, nil
			if out.Problem == "" {
				out.Problem = "there is no new radar picture"
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
