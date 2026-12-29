// Package wzdx reads and writes work zones as the Work Zone Data Exchange
// (WZDx), the GeoJSON feed that road agencies publish for navigation apps and
// each other. It writes version 4.2 and reads versions 4.0 to 4.2, and later
// feeds that keep the same structure.
package wzdx

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Version is what Encode writes.
const Version = "4.2"

const cc0 = "https://creativecommons.org/publicdomain/zero/1.0/"

// Publisher is who a feed is from.
type Publisher struct {
	ID           string // of the data source
	Name         string
	ContactName  string
	ContactEmail string
	PublicDomain bool // it says that anyone may use it for anything
	Every        time.Duration
}

type feed struct {
	Info     feedInfo  `json:"feed_info"`
	Type     string    `json:"type"`
	Features []feature `json:"features"`
}

type feedInfo struct {
	Publisher string    `json:"publisher"`
	Version   string    `json:"version"`
	License   string    `json:"license,omitempty"`
	Updated   time.Time `json:"update_date"`
	Every     int       `json:"update_frequency,omitempty"`
	Contact   string    `json:"contact_name,omitempty"`
	Email     string    `json:"contact_email,omitempty"`
	Sources   []source  `json:"data_sources"`
}

type source struct {
	ID           string    `json:"data_source_id"`
	Organization string    `json:"organization_name"`
	Updated      time.Time `json:"update_date"`
}

type feature struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	Properties properties `json:"properties"`
	Geometry   geometry   `json:"geometry"`
}

type geometry struct {
	Type        string       `json:"type"`
	Coordinates [][2]float64 `json:"coordinates"` // longitude first
}

type properties struct {
	Core          core       `json:"core_details"`
	From          string     `json:"beginning_cross_street,omitempty"`
	To            string     `json:"ending_cross_street,omitempty"`
	StartPosition bool       `json:"is_start_position_verified"`
	EndPosition   bool       `json:"is_end_position_verified"`
	Starts        time.Time  `json:"start_date"`
	Ends          time.Time  `json:"end_date"`
	StartKnown    bool       `json:"is_start_date_verified"`
	EndKnown      bool       `json:"is_end_date_verified"`
	Moves         string     `json:"work_zone_type,omitempty"`
	Located       string     `json:"location_method"`
	Impact        string     `json:"vehicle_impact"`
	Lanes         []lane     `json:"lanes,omitempty"`
	Work          []workType `json:"types_of_work,omitempty"`
	Workers       *workers   `json:"worker_presence,omitempty"`
	SpeedKPH      float64    `json:"reduced_speed_limit_kph,omitempty"`
}

type core struct {
	Event       string     `json:"event_type"`
	Source      string     `json:"data_source_id"`
	Name        string     `json:"name,omitempty"`
	Roads       []string   `json:"road_names"`
	Direction   string     `json:"direction"`
	Description string     `json:"description,omitempty"`
	Created     *time.Time `json:"creation_date,omitempty"`
	Updated     *time.Time `json:"update_date,omitempty"`
}

type lane struct {
	Order  int    `json:"order"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

type workType struct {
	Name string `json:"type_name"`
}

type workers struct {
	Present   bool       `json:"are_workers_present"`
	Confirmed *time.Time `json:"worker_presence_last_confirmed_date,omitempty"`
}

// Encode writes the feed of those zones that are published and not over.
func Encode(p Publisher, zones []model.WorkZone, now time.Time) ([]byte, error) {
	now = now.UTC().Truncate(time.Second)
	at := func(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }
	f := feed{Type: "FeatureCollection", Features: []feature{}, Info: feedInfo{Publisher: p.Name, Version: Version, Updated: now, Every: int(p.Every.Seconds()),
		Contact: p.ContactName, Email: p.ContactEmail, Sources: []source{{ID: p.ID, Organization: p.Name, Updated: now}}}}
	if p.PublicDomain {
		f.Info.License = cc0
	}
	for _, z := range zones {
		s := z.Spec
		state := s.State(now)
		if !s.Publish || state == model.WorkEnded || state == model.WorkCancelled || len(s.Path) < 2 || len(s.Roads) == 0 {
			continue
		}
		created, updated := at(z.CreatedAt), at(z.UpdatedAt)
		q := properties{Core: core{Event: "work-zone", Source: p.ID, Name: z.Name, Roads: s.Roads, Direction: or(s.Direction, "unknown"), Description: s.Description, Created: &created, Updated: &updated},
			From: s.From, To: s.To, Starts: at(s.Starts), Ends: at(s.Ends), Moves: s.Moves, Located: "unknown", Impact: s.Effect(), SpeedKPH: s.SpeedKPH}
		if s.BeganAt != nil {
			q.Starts, q.StartKnown = at(*s.BeganAt), true
		}
		if state == model.WorkOverdue {
			// Readers drop what has ended by its date, and this has not. Nobody
			// knows when it will, so it says soon, and not verified.
			q.Ends = now.Truncate(time.Hour).Add(2 * time.Hour)
		}
		for i, l := range s.Lanes {
			q.Lanes = append(q.Lanes, lane{Order: i + 1, Type: l.Type, Status: l.Status})
		}
		for _, w := range s.Work {
			q.Work = append(q.Work, workType{w})
		}
		if s.Workers != nil {
			q.Workers = &workers{Present: *s.Workers}
			if s.WorkersAt != nil {
				t := at(*s.WorkersAt)
				q.Workers.Confirmed = &t
			}
		}
		g := geometry{Type: "LineString"}
		for _, c := range s.Path {
			g.Coordinates = append(g.Coordinates, [2]float64{c[1], c[0]})
		}
		f.Features = append(f.Features, feature{ID: z.ID, Type: "Feature", Properties: q, Geometry: g})
	}
	return json.Marshal(f)
}

func or(v, other string) string {
	if v == "" {
		return other
	}
	return v
}

// Feed is what was read.
type Feed struct {
	Publisher string
	Version   string
	Zones     []Zone
	Skipped   int // work zones that could not be read
}

// Zone is a work zone of others.
type Zone struct {
	Ref  string
	Name string
	Spec model.WorkZoneSpec
}

// loose reads what it can of a value, because feeds differ in small things: a
// value of another type counts as missing, and the rest is still read.
type loose map[string]json.RawMessage

func (l loose) into(key string, to any) bool {
	return l[key] != nil && json.Unmarshal(l[key], to) == nil
}
func (l loose) text(key string, most int) string {
	var v string
	l.into(key, &v)
	return cut(strings.TrimSpace(v), most)
}
func (l loose) time(key string) (t time.Time) {
	v := l.text(key, 40)
	for _, form := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(form, v); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
func (l loose) word(key string, of []string) string {
	if v := l.text(key, 100); slices.Contains(of, v) {
		return v
	}
	return ""
}

func cut(s string, most int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "") // Postgres takes neither
	if len(s) <= most {
		return s
	}
	return strings.ToValidUTF8(s[:most], "")
}

// Decode reads a feed. It leaves out what is over by now, and what is not a
// work zone.
func Decode(raw []byte, now time.Time) (Feed, error) {
	var f struct {
		Info     loose             `json:"feed_info"`
		Old      loose             `json:"road_event_feed_info"` // before version 4
		Features []json.RawMessage `json:"features"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return Feed{}, errors.New("this is not JSON of a WZDx feed")
	}
	if f.Info == nil {
		if f.Old != nil {
			return Feed{}, fmt.Errorf("this feed has version %s of WZDx, and only version 4 or later can be read", or(f.Old.text("version", 20), "3 or earlier"))
		}
		return Feed{}, errors.New("this is not a WZDx feed: it has no feed_info")
	}
	out := Feed{Publisher: f.Info.text("publisher", 200), Version: f.Info.text("version", 20)}
	seen := map[string]bool{}
	for _, x := range f.Features {
		z, ours, ok := zoneOf(x)
		if !ours {
			continue
		}
		if !ok || seen[z.Ref] {
			out.Skipped++
			continue
		}
		seen[z.Ref] = true
		if st := z.Spec.State(now); st != model.WorkEnded {
			out.Zones = append(out.Zones, z)
		}
	}
	return out, nil
}

// zoneOf reads one entry. ours is whether it is a work zone.
func zoneOf(raw json.RawMessage) (z Zone, ours, ok bool) {
	var f struct {
		ID         any   `json:"id"`
		Properties loose `json:"properties"`
		Geometry   struct {
			Type        string          `json:"type"`
			Coordinates json.RawMessage `json:"coordinates"`
		} `json:"geometry"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return z, true, false
	}
	p, c := f.Properties, loose{}
	if !p.into("core_details", &c) {
		return z, true, false
	}
	if e := c.text("event_type", 50); e != "" && e != "work-zone" {
		return z, false, false
	}
	switch id := f.ID.(type) {
	case string:
		z.Ref = cut(id, 300)
	case float64:
		z.Ref = strconv.FormatFloat(id, 'f', -1, 64)
	}
	s := &z.Spec
	s.Path = path(f.Geometry.Type, f.Geometry.Coordinates)
	s.Starts, s.Ends = p.time("start_date"), p.time("end_date")
	if z.Ref == "" || len(s.Path) == 0 || s.Starts.IsZero() {
		return z, true, false
	}
	var roads []string
	c.into("road_names", &roads)
	for _, r := range roads {
		if r = cut(strings.TrimSpace(r), 200); r != "" && len(s.Roads) < 10 {
			s.Roads = append(s.Roads, r)
		}
	}
	s.Direction, s.Description = c.word("direction", model.WorkDirections), c.text("description", 2000)
	s.From, s.To = p.text("beginning_cross_street", 200), p.text("ending_cross_street", 200)
	s.Moves, s.Impact = p.word("work_zone_type", model.WorkMoves), p.word("vehicle_impact", model.WorkImpacts)
	var lanes []loose
	p.into("lanes", &lanes)
	type ordered struct {
		order float64
		model.WorkLane
	}
	var list []ordered
	for i, l := range lanes {
		o := ordered{float64(i), model.WorkLane{Type: l.word("type", model.LaneTypes), Status: l.word("status", model.LaneStatuses)}}
		l.into("order", &o.order)
		if o.Status != "" && len(list) < 20 {
			o.Type = or(o.Type, "general")
			list = append(list, o)
		}
	}
	slices.SortStableFunc(list, func(a, b ordered) int {
		if a.order < b.order {
			return -1
		} else if a.order > b.order {
			return 1
		}
		return 0
	})
	for _, l := range list {
		s.Lanes = append(s.Lanes, l.WorkLane)
	}
	if s.Impact == "unknown" && len(s.Lanes) > 0 {
		s.Impact = "" // the lanes say more
	}
	var work []loose
	p.into("types_of_work", &work)
	for _, w := range work {
		if t := w.word("type_name", model.WorkTypes); t != "" && !slices.Contains(s.Work, t) {
			s.Work = append(s.Work, t)
		}
	}
	presence := loose{}
	if p.into("worker_presence", &presence) {
		var there bool
		if presence.into("are_workers_present", &there) {
			s.Workers = &there
			if t := presence.time("worker_presence_last_confirmed_date"); !t.IsZero() {
				s.WorkersAt = &t
			}
		}
	}
	if p.into("reduced_speed_limit_kph", &s.SpeedKPH); !(s.SpeedKPH > 0 && s.SpeedKPH <= 200) {
		s.SpeedKPH = 0
	}
	z.Name = c.text("name", 200)
	if z.Name == "" {
		z.Name = strings.TrimSpace(strings.Join(s.Roads, " / ") + " " + s.Direction)
	}
	z.Name = or(z.Name, "Work zone "+z.Ref)
	return z, true, true
}

// path reads the place, as [latitude, longitude] corners. A long line is
// thinned out.
func path(kind string, raw json.RawMessage) [][2]float64 {
	var at [][]float64
	switch kind {
	case "LineString", "MultiPoint":
		if json.Unmarshal(raw, &at) != nil {
			return nil
		}
	case "Point":
		var p []float64
		if json.Unmarshal(raw, &p) != nil {
			return nil
		}
		at = [][]float64{p}
	}
	step := max(1, (len(at)+model.MaxWorkPath-3)/(model.MaxWorkPath-1))
	var out [][2]float64
	for i, p := range at {
		if len(p) < 2 || !model.OnEarth(p[1], p[0]) {
			return nil
		}
		if i%step == 0 || i == len(at)-1 {
			out = append(out, [2]float64{p[1], p[0]})
		}
	}
	return out
}
