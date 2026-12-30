package wxalert

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/radar"
)

// Settings are what a workspace chose about the weather. A workspace without
// any has those of the one above it.
type Settings struct {
	Alerts AlertSettings `json:"alerts"`
	Radar  RadarSettings `json:"radar"`
}

// AlertSettings say which official alerts count and what happens with them.
type AlertSettings struct {
	Enabled  bool     `json:"enabled"`
	Sources  []string `json:"sources,omitempty"`  // IDs of Sources
	Regions  []string `json:"regions,omitempty"`  // provinces and states; all if empty
	Skip     []string `json:"skip,omitempty"`     // hazards that do not matter
	From     int      `json:"from,omitempty"`     // the lowest level that counts, 1 if 0
	Within   float64  `json:"within,omitempty"`   // km around an area that count too
	Language string   `json:"language,omitempty"` // en or fr, where the issuer has both
	Places   Places   `json:"places"`
	// Begun has an alert act only once its weather begins, and not when it is
	// issued, which can be a day earlier.
	Begun  bool       `json:"begun,omitempty"`
	Alarm  AlarmFrom  `json:"alarm"`
	Notify NotifyFrom `json:"notify"`
}

// Places are those that an alert acts for: they get its streams, alarms and
// emails. The map and the list of alerts look at all places.
type Places struct {
	Assets  bool              `json:"assets"`
	Devices bool              `json:"devices"`
	Labels  map[string]string `json:"labels,omitempty"`
}

// AlarmFrom raises an alarm at each place from a level on; 0 is never.
type AlarmFrom struct {
	From int `json:"from,omitempty"`
}

// NotifyFrom sends an email for each alert from a level on.
type NotifyFrom struct {
	From   int      `json:"from,omitempty"`
	Emails []string `json:"emails,omitempty"`
	Ended  bool     `json:"ended,omitempty"` // also when it is over
}

// RadarSettings are about the radar.
type RadarSettings struct {
	Source string  `json:"source,omitempty"` // of the pictures on maps: RadarCanada if empty
	Within float64 `json:"within,omitempty"` // what places use that say nothing themselves
	From   string  `json:"from,omitempty"`
}

// Sources of radar pictures.
const (
	RadarCanada = "eccc"
	RadarUS     = "nexrad"
	RadarOff    = "off" // no pictures and no warnings
)

// Defaults are the settings of a workspace that chose none.
func Defaults() Settings {
	return Settings{Alerts: AlertSettings{Sources: []string{Canada}, From: Minor, Language: "en", Places: Places{Assets: true}}, Radar: RadarSettings{Source: RadarCanada}}
}

// ParseSettings reads settings, checks them and fills in what is left out.
func ParseSettings(raw []byte) (Settings, error) {
	var s Settings
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, fmt.Errorf("the weather settings cannot be read: %w", err)
	}
	return s, s.Validate()
}

// Validate checks settings and fills in what is left out.
func (s *Settings) Validate() error {
	a := &s.Alerts
	if a.From == 0 {
		a.From = Minor
	}
	if a.Language == "" {
		a.Language = "en"
	}
	for _, list := range []*[]string{&a.Sources, &a.Regions, &a.Skip, &a.Notify.Emails} {
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	for _, id := range a.Sources {
		if Get(id) == nil {
			return fmt.Errorf("there is no source of alerts %q", id)
		}
	}
	if a.Enabled && len(a.Sources) == 0 {
		return errors.New("choose at least one source of alerts")
	}
	for _, r := range a.Regions {
		if !slices.ContainsFunc(Regions, func(x Region) bool { return x.ID == r }) {
			return fmt.Errorf("there is no region %q", r)
		}
	}
	for _, h := range a.Skip {
		if !slices.ContainsFunc(Hazards, func(x Hazard) bool { return x.ID == h }) {
			return fmt.Errorf("there is no kind of alert %q", h)
		}
	}
	for _, n := range []int{a.From, a.Alarm.From, a.Notify.From} {
		if n < 0 || n > Extreme {
			return errors.New("a level is from 1, minor, to 4, extreme")
		}
	}
	if !(a.Within >= 0 && a.Within <= 100) {
		return errors.New("alerts can count up to 100 km around")
	}
	if a.Language != "en" && a.Language != "fr" {
		return errors.New("the language is en or fr")
	}
	for k, v := range a.Places.Labels {
		if k == "" || v == "" {
			return errors.New("a label needs a name and a value")
		}
	}
	if len(a.Notify.Emails) > 20 {
		return errors.New("at most 20 email addresses")
	}
	for _, m := range a.Notify.Emails {
		if x, err := mail.ParseAddress(m); err != nil || x.Address != m {
			return fmt.Errorf("%q is not a plain email address", m)
		}
	}
	if a.Notify.From > 0 && len(a.Notify.Emails) == 0 {
		return errors.New("say who gets the emails")
	}
	r := &s.Radar
	if r.Source == "" {
		r.Source = RadarCanada
	}
	if !slices.Contains([]string{RadarCanada, RadarUS, RadarOff}, r.Source) {
		return fmt.Errorf("there is no radar source %q", r.Source)
	}
	return radar.Setup{Within: r.Within, From: r.From}.Check()
}

// Wants reports whether an alert passes the filters.
func (a AlertSettings) Wants(x Alert) bool {
	if !a.Enabled || x.Level < a.From || !slices.Contains(a.Sources, x.Source) || slices.Contains(a.Skip, x.Hazard) {
		return false
	}
	return len(a.Regions) == 0 || slices.ContainsFunc(x.Regions, func(r string) bool { return slices.Contains(a.Regions, r) })
}

// ActsNow reports whether an alert that touches a place does something there.
func (a AlertSettings) ActsNow(x Alert, now time.Time) bool { return !a.Begun || !x.Begins.After(now) }

// Chooses reports whether something with these labels is one of the places.
func (p Places) Chooses(asset bool, labels map[string]string) bool {
	if asset && !p.Assets || !asset && !p.Devices {
		return false
	}
	for k, v := range p.Labels {
		if labels[k] != v {
			return false
		}
	}
	return true
}
