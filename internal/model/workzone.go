package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// WorkZone is a stretch of road where people work. It is a resource, so it is
// shared like a device.
type WorkZone struct {
	Resource
	Spec      WorkZoneSpec `json:"spec"`
	UpdatedAt time.Time    `json:"updatedAt"`
}

// WorkZoneSpec says where, when and how. The words for directions, lanes and
// so on are those of the Work Zone Data Exchange (WZDx) version 4.2.
type WorkZoneSpec struct {
	Description string `json:"description,omitempty"`
	// Roads are the names of the road, such as "Highway 102" and "NS-102".
	Roads     []string `json:"roads,omitempty"`
	Direction string   `json:"direction,omitempty"`
	// Path is [latitude, longitude] corners in the direction of travel.
	Path      [][2]float64 `json:"path"`
	Starts    time.Time    `json:"starts"`            // as planned
	Ends      time.Time    `json:"ends,omitzero"`     // as planned; zero only in feeds of others
	BeganAt   *time.Time   `json:"beganAt,omitempty"` // as someone confirmed
	EndedAt   *time.Time   `json:"endedAt,omitempty"`
	Cancelled bool         `json:"cancelled,omitempty"`
	Lanes     []WorkLane   `json:"lanes,omitempty"` // from the left edge of the road
	// Impact is what it does to traffic. Empty: what the lanes say.
	Impact string   `json:"impact,omitempty"`
	Moves  string   `json:"moves,omitempty"` // static, moving or planned-moving-area
	Work   []string `json:"work,omitempty"`
	// Workers is whether people are there, as someone said at WorkersAt.
	Workers   *bool      `json:"workers,omitempty"`
	WorkersAt *time.Time `json:"workersAt,omitempty"`
	SpeedKPH  float64    `json:"speedKph,omitempty"` // the limit while it is there
	From      string     `json:"from,omitempty"`     // cross streets or exits
	To        string     `json:"to,omitempty"`
	Devices   []string   `json:"devices,omitempty"` // signs, arrow boards and cameras of it
	Publish   bool       `json:"publish,omitempty"` // it is in the feed for others
}

// WorkLane is one lane.
type WorkLane struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

// The words of WZDx 4.2.
var (
	WorkDirections = []string{"northbound", "eastbound", "southbound", "westbound", "inner-loop", "outer-loop", "undefined", "unknown"}
	LaneTypes      = []string{"general", "exit-lane", "exit-ramp", "entrance-lane", "entrance-ramp", "sidewalk", "bike-lane", "shoulder", "parking", "median", "two-way-center-turn-lane"}
	LaneStatuses   = []string{"open", "closed", "shift-left", "shift-right", "merge-left", "merge-right", "alternating-flow"}
	WorkImpacts    = []string{"all-lanes-closed", "some-lanes-closed", "all-lanes-open", "alternating-one-way", "some-lanes-closed-merge-left", "some-lanes-closed-merge-right",
		"all-lanes-open-shift-left", "all-lanes-open-shift-right", "some-lanes-closed-split", "flagging", "temporary-traffic-signal", "unknown"}
	WorkMoves = []string{"static", "moving", "planned-moving-area"}
	WorkTypes = []string{"maintenance", "minor-road-defect-repair", "roadside-work", "overhead-work", "below-road-work", "barrier-work", "surface-work", "painting", "roadway-relocation", "roadway-creation"}
)

// States of a work zone.
const (
	WorkPlanned   = "planned"
	WorkActive    = "active"
	WorkOverdue   = "overdue" // it should have ended, and someone said that it began
	WorkEnded     = "ended"
	WorkCancelled = "cancelled"
)

// State tells how far it is. What someone confirmed counts before the plan:
// work that is known to have begun goes on until someone says it ended.
func (w WorkZoneSpec) State(now time.Time) string {
	switch {
	case w.Cancelled:
		return WorkCancelled
	case w.EndedAt != nil:
		return WorkEnded
	case !w.Ends.IsZero() && !now.Before(w.Ends):
		if w.BeganAt != nil {
			return WorkOverdue
		}
		return WorkEnded
	case w.BeganAt != nil || !now.Before(w.Starts):
		return WorkActive
	}
	return WorkPlanned
}

// Effect is what it does to traffic: what someone said, or what its lanes say.
func (w WorkZoneSpec) Effect() string {
	if w.Impact != "" {
		return w.Impact
	}
	n := map[string]int{}
	all := 0
	for _, l := range w.Lanes {
		// Whether a shoulder or a footpath is closed says nothing about traffic.
		if slices.Contains([]string{"general", "exit-lane", "exit-ramp", "entrance-lane", "entrance-ramp", "two-way-center-turn-lane"}, l.Type) {
			n[l.Status]++
			all++
		}
	}
	closed := n["closed"] + n["merge-left"] + n["merge-right"]
	switch {
	case all == 0:
		return "unknown"
	case n["closed"] == all:
		return "all-lanes-closed"
	case n["alternating-flow"] > 0:
		return "alternating-one-way"
	case closed > 0 && n["merge-left"] > 0 && n["merge-right"] == 0:
		return "some-lanes-closed-merge-left"
	case closed > 0 && n["merge-right"] > 0 && n["merge-left"] == 0:
		return "some-lanes-closed-merge-right"
	case closed > 0:
		return "some-lanes-closed"
	case n["shift-left"] > 0 && n["shift-right"] == 0:
		return "all-lanes-open-shift-left"
	case n["shift-right"] > 0 && n["shift-left"] == 0:
		return "all-lanes-open-shift-right"
	}
	return "all-lanes-open"
}

// Bounds are the south, west, north and east of its path.
func (w WorkZoneSpec) Bounds() (b [4]float64) {
	for i, p := range w.Path {
		if i == 0 {
			b = [4]float64{p[0], p[1], p[0], p[1]}
		}
		b = [4]float64{min(b[0], p[0]), min(b[1], p[1]), max(b[2], p[0]), max(b[3], p[1])}
	}
	return b
}

// MaxWorkPath is the most corners a path has.
const MaxWorkPath = 500

// Validate checks and tidies what a person entered.
func (w *WorkZoneSpec) Validate() error {
	word := func(what, v string, of []string) error {
		if v != "" && !slices.Contains(of, v) {
			return fmt.Errorf("%s is one of %s", what, strings.Join(of, ", "))
		}
		return nil
	}
	text := func(what string, v *string, most int) error {
		if *v = strings.TrimSpace(*v); len(*v) > most {
			return fmt.Errorf("%s is at most %d characters", what, most)
		}
		return nil
	}
	errs := []error{text("description", &w.Description, 2000), text("from", &w.From, 200), text("to", &w.To, 200),
		word("direction", w.Direction, WorkDirections), word("impact", w.Impact, WorkImpacts), word("moves", w.Moves, WorkMoves)}
	roads := []string{}
	for _, r := range w.Roads {
		if r = strings.TrimSpace(r); r != "" {
			errs = append(errs, text("a road's name", &r, 200))
			roads = append(roads, r)
		}
	}
	w.Roads = roads
	if len(roads) > 10 || len(w.Lanes) > 20 || len(w.Work) > len(WorkTypes) || len(w.Devices) > 200 {
		errs = append(errs, errors.New("at most 10 names of roads, 20 lanes and 200 devices"))
	}
	for _, l := range w.Lanes {
		if l.Type == "" || l.Status == "" {
			errs = append(errs, errors.New("a lane has a type and a status"))
		}
		errs = append(errs, word("a lane's type", l.Type, LaneTypes), word("a lane's status", l.Status, LaneStatuses))
	}
	for _, t := range w.Work {
		errs = append(errs, word("work", t, WorkTypes))
	}
	if len(w.Path) < 2 || len(w.Path) > MaxWorkPath {
		errs = append(errs, fmt.Errorf("path is 2 to %d corners, as [latitude, longitude]", MaxWorkPath))
	}
	for _, p := range w.Path {
		if !OnEarth(p[0], p[1]) {
			errs = append(errs, errors.New("a corner of the path is not on earth; corners are [latitude, longitude]"))
			break
		}
	}
	if w.Starts.IsZero() || !w.Ends.After(w.Starts) {
		errs = append(errs, errors.New("starts and ends are times, and it ends after it starts"))
	}
	if w.BeganAt != nil && w.EndedAt != nil && w.EndedAt.Before(*w.BeganAt) {
		errs = append(errs, errors.New("it cannot have ended before it began"))
	}
	if !(w.SpeedKPH >= 0 && w.SpeedKPH <= 200) {
		errs = append(errs, errors.New("speedKph is 0 to 200"))
	}
	if w.Publish && len(roads) == 0 {
		errs = append(errs, errors.New("a published work zone needs the name of the road"))
	}
	for _, err := range errs { // one at a time reads better
		if err != nil {
			return err
		}
	}
	return nil
}
