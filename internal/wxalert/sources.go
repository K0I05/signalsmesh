package wxalert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The services.
const (
	Canada = "eccc"
	US     = "nws"
)

const (
	agent    = "weather-alert-client/1.0"
	mostRead = 64 << 20
)

// Source is a service that issues alerts.
type Source struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Covers    string `json:"covers"`
	Languages string `json:"languages"`
	Credit    string `json:"credit"`
	CreditURL string `json:"creditUrl"`
	Page      string `json:"page"` // where people read them
}

// Sources are all there are.
var Sources = []*Source{
	{Canada, "Environment and Climate Change Canada", "Canada", "English and French",
		"Contains information licenced under the Data Server End-use Licence of Environment and Climate Change Canada", "https://eccc-msc.github.io/open-data/licence/readme_en",
		"https://weather.gc.ca/warnings/index_e.html"},
	{US, "US National Weather Service", "United States, its territories and the waters off them", "English",
		"National Weather Service", "https://www.weather.gov/disclaimer", "https://www.weather.gov/alerts"},
}

// Get returns a source by its ID, or nil.
func Get(id string) *Source {
	i := slices.IndexFunc(Sources, func(s *Source) bool { return s.ID == id })
	if i < 0 {
		return nil
	}
	return Sources[i]
}

// Client asks the services. It tells them nothing about who asks, apart from
// the states that alerts are wanted for.
type Client struct {
	HTTP      *http.Client
	CanadaURL string // https://api.weather.gc.ca if empty
	USURL     string // https://api.weather.gov if empty
}

// Requests is the most requests that Read makes.
const Requests = 2

// Read returns the alerts that a source has now. mark is what the last Read
// returned: while nothing changed there, changed is false and there is no
// list. Regions narrow down what is asked for, where the source can do so.
func (c *Client) Read(ctx context.Context, source string, regions []string, mark string) (list []Alert, newMark string, changed bool, err error) {
	switch source {
	case Canada:
		return c.readCanada(ctx, mark)
	case US:
		return c.readUS(ctx, regions, mark)
	}
	return nil, "", false, fmt.Errorf("there is no source of alerts %q", source)
}

func (c *Client) get(ctx context.Context, address string) ([]byte, int, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, err
	}
	host := r.URL.Host
	r.Header.Set("User-Agent", agent)
	r.Header.Set("Accept", "application/geo+json, application/json")
	resp, err := c.HTTP.Do(r)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // without the long address
		}
		return nil, 0, fmt.Errorf("%s cannot be reached: %w", host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("%s answers with status %d", host, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, mostRead+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%s broke off", host)
	}
	if len(b) > mostRead {
		return nil, resp.StatusCode, fmt.Errorf("%s sends more than expected", host)
	}
	return b, resp.StatusCode, nil
}

func markOf(lines []string) string {
	slices.Sort(lines)
	h := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(h[:])
}

type features struct {
	Matched  *int `json:"numberMatched"`
	Features *[]struct {
		ID         string          `json:"id"`
		Geometry   json.RawMessage `json:"geometry"`
		Properties json.RawMessage `json:"properties"`
	} `json:"features"`
}

func decode(raw []byte, from string) (features, error) {
	var f features
	// An answer without a list is an error and not the end of all alerts.
	if err := json.Unmarshal(raw, &f); err != nil || f.Features == nil {
		return f, fmt.Errorf("%s sends something that is not understood", from)
	}
	if f.Matched != nil && *f.Matched > len(*f.Features) {
		return f, fmt.Errorf("%s has more alerts than it sends", from)
	}
	return f, nil
}

// text reads a time that may be null.
type when struct{ time.Time }

func (w *when) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil || s == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		w.Time = t.UTC()
	}
	return nil
}

// ---- Canada ----

type canadian struct {
	Code       string  `json:"alert_code"`
	Type       string  `json:"alert_type"`
	NameEN     string  `json:"alert_name_en"`
	NameFR     string  `json:"alert_name_fr"`
	TextEN     string  `json:"alert_text_en"`
	TextFR     string  `json:"alert_text_fr"`
	AreaEN     string  `json:"feature_name_en"`
	AreaFR     string  `json:"feature_name_fr"`
	ColourEN   *string `json:"risk_colour_en"`
	ColourFR   *string `json:"risk_colour_fr"`
	Confidence *string `json:"confidence_en"`
	Province   string  `json:"province"`
	Status     string  `json:"status_en"`
	Published  when    `json:"publication_datetime"`
	Begins     when    `json:"validity_datetime"`
	Ends       when    `json:"event_end_datetime"`
	Expires    when    `json:"expiration_datetime"`
}

func (c *Client) readCanada(ctx context.Context, mark string) ([]Alert, string, bool, error) {
	base := c.CanadaURL
	if base == "" {
		base = "https://api.weather.gc.ca"
	}
	base += "/collections/weather-alerts/items?f=json&limit=2000"
	from := "the Canadian weather service"
	// First only what tells whether anything changed: the areas are a megabyte.
	raw, _, err := c.get(ctx, base+"&skipGeometry=true&properties=status_en,publication_datetime")
	if err != nil {
		return nil, "", false, err
	}
	f, err := decode(raw, from)
	if err != nil {
		return nil, "", false, err
	}
	if now := markFeatures(f); now == mark {
		return nil, mark, false, nil
	}
	if raw, _, err = c.get(ctx, base); err != nil {
		return nil, "", false, err
	}
	if f, err = decode(raw, from); err != nil {
		return nil, "", false, err
	}
	list := []Alert{}
	for _, x := range *f.Features {
		var p canadian
		if err := json.Unmarshal(x.Properties, &p); err != nil || p.NameEN == "" {
			return nil, "", false, fmt.Errorf("%s sends an alert that is not understood", from)
		}
		if strings.EqualFold(p.Status, "ended") {
			continue
		}
		shape, err := ParseShape(x.Geometry)
		if err != nil || len(shape) == 0 {
			return nil, "", false, fmt.Errorf("%s sends an alert without an area", from)
		}
		colour := func(c *string) string {
			if c == nil {
				return ""
			}
			return *c
		}
		a := Alert{ID: x.ID, Source: Canada, Level: canadaLevel(p.Type, colour(p.ColourEN)), Hazard: HazardOf(p.NameEN), Regions: []string{"CA-" + p.Province},
			Key: Canada + "|" + p.Province + "|" + p.Code + "|" + strings.ToLower(p.NameEN), URL: Get(Canada).Page, Sent: p.Published.Time, Begins: p.Begins.Time,
			Ends: p.Ends.Time, Expires: p.Expires.Time, Shape: shape, Words: map[string]Words{
				"en": {Name: capital(p.NameEN), Text: p.TextEN, Area: p.AreaEN, Severity: colour(p.ColourEN), Issuer: "Environment and Climate Change Canada"},
				"fr": {Name: capital(p.NameFR), Text: p.TextFR, Area: p.AreaFR, Severity: colour(p.ColourFR), Issuer: "Environnement et Changement climatique Canada"},
			}}
		if p.Confidence != nil {
			a.Certainty = *p.Confidence
		}
		list = append(list, a)
	}
	return list, markFeatures(f), true, nil
}

func markFeatures(f features) string {
	var lines []string
	for _, x := range *f.Features {
		var p struct {
			Status    string `json:"status_en"`
			Published string `json:"publication_datetime"`
		}
		_ = json.Unmarshal(x.Properties, &p)
		lines = append(lines, x.ID+" "+p.Status+" "+p.Published)
	}
	return markOf(lines)
}

// canadaLevel goes by the colour that the service gives most alerts, and by
// the type of those without one.
func canadaLevel(kind, colour string) int {
	switch strings.ToLower(colour) {
	case "red":
		return Extreme
	case "orange":
		return Severe
	case "yellow":
		return Moderate
	}
	if strings.EqualFold(kind, "warning") {
		return Moderate
	}
	return Minor
}

func capital(s string) string {
	for i, r := range s {
		return strings.ToUpper(string(r)) + s[i+len(string(r)):]
	}
	return s
}

// ---- United States ----

type american struct {
	AreaDesc string `json:"areaDesc"`
	Geocode  struct {
		UGC []string `json:"UGC"`
	} `json:"geocode"`
	Zones       []string `json:"affectedZones"`
	Sent        when     `json:"sent"`
	Effective   when     `json:"effective"`
	Onset       when     `json:"onset"`
	Expires     when     `json:"expires"`
	Ends        when     `json:"ends"`
	Status      string   `json:"status"`
	MessageType string   `json:"messageType"`
	Severity    string   `json:"severity"`
	Certainty   string   `json:"certainty"`
	Event       string   `json:"event"`
	Sender      string   `json:"senderName"`
	Headline    string   `json:"headline"`
	Description string   `json:"description"`
	Instruction string   `json:"instruction"`
	Parameters  struct {
		VTEC []string `json:"VTEC"`
	} `json:"parameters"`
}

func (c *Client) usBase() string {
	if c.USURL != "" {
		return c.USURL
	}
	return "https://api.weather.gov"
}

func (c *Client) readUS(ctx context.Context, regions []string, mark string) ([]Alert, string, bool, error) {
	address := c.usBase() + "/alerts/active"
	var areas []string
	for _, r := range regions {
		if code, ok := strings.CutPrefix(r, "US-"); ok && r != USSea {
			areas = append(areas, code)
		} else if ok {
			areas = append(areas, seaCodes...)
		}
	}
	if len(areas) > 0 {
		slices.Sort(areas)
		address += "?area=" + strings.Join(slices.Compact(areas), ",")
	}
	raw, _, err := c.get(ctx, address)
	if err != nil {
		return nil, "", false, err
	}
	from := "the US weather service"
	f, err := decode(raw, from)
	if err != nil {
		return nil, "", false, err
	}
	lines := []string{address}
	for _, x := range *f.Features {
		lines = append(lines, x.ID)
	}
	now := markOf(lines)
	if now == mark {
		return nil, mark, false, nil
	}
	list := []Alert{}
	for _, x := range *f.Features {
		var p american
		if err := json.Unmarshal(x.Properties, &p); err != nil || p.Event == "" {
			return nil, "", false, fmt.Errorf("%s sends an alert that is not understood", from)
		}
		if p.Status != "Actual" || p.MessageType == "Cancel" { // tests and drills
			continue
		}
		shape, err := ParseShape(x.Geometry)
		if err != nil {
			shape = nil // it still has its zones
		}
		id := x.ID
		if i := strings.LastIndex(id, "/"); i >= 0 {
			id = id[i+1:]
		}
		a := Alert{ID: id, Source: US, Level: usLevel(p.Severity), Hazard: HazardOf(p.Event), Certainty: p.Certainty, URL: Get(US).Page,
			Sent: p.Sent.Time, Begins: p.Onset.Time, Ends: p.Ends.Time, Expires: p.Expires.Time, Shape: shape, Key: usKey(p), Regions: []string{},
			Words: map[string]Words{"en": {Name: p.Event, Headline: p.Headline, Text: p.Description, Instruction: p.Instruction, Area: p.AreaDesc, Severity: p.Severity, Issuer: p.Sender}}}
		if a.Begins.IsZero() {
			a.Begins = p.Effective.Time
		}
		for _, z := range p.Geocode.UGC {
			if len(z) < 2 {
				continue
			}
			r := "US-" + z[:2]
			if slices.Contains(seaCodes, z[:2]) {
				r = USSea
			}
			if !slices.Contains(a.Regions, r) {
				a.Regions = append(a.Regions, r)
			}
		}
		if len(shape) == 0 {
			for _, z := range p.Zones {
				if _, name, ok := strings.Cut(z, "/zones/"); ok && zoneName.MatchString(name) {
					a.Zones = append(a.Zones, name)
				}
			}
		}
		list = append(list, a)
	}
	return list, now, true, nil
}

var zoneName = regexp.MustCompile(`^[a-z]+/[A-Z0-9]{6}$`)

// usKey names the event. The code that the service gives most of them has the
// office, the kind and a number that stay the same in all updates.
func usKey(p american) string {
	for _, v := range p.Parameters.VTEC {
		// /O.EXT.KEKA.FA.Y.0024.000000T0000Z-261230T0300Z/
		if part := strings.Split(strings.Trim(v, "/"), "."); len(part) >= 6 {
			return US + "|" + strings.Join(part[2:6], ".")
		}
	}
	return US + "|" + p.Sender + "|" + p.Event
}

func usLevel(s string) int {
	switch s {
	case "Extreme":
		return Extreme
	case "Severe":
		return Severe
	case "Moderate":
		return Moderate
	}
	return Minor
}

// ErrNoZone is that the service does not know a zone.
var ErrNoZone = errors.New("the US weather service has no area for this zone")

// Zone reads the area of a zone of the US service, such as forecast/CAZ101.
func (c *Client) Zone(ctx context.Context, name string) (Shape, error) {
	if !zoneName.MatchString(name) {
		return nil, ErrNoZone
	}
	raw, status, err := c.get(ctx, c.usBase()+"/zones/"+name)
	if status == http.StatusNotFound {
		return nil, ErrNoZone
	} else if err != nil {
		return nil, err
	}
	var f struct {
		Geometry json.RawMessage `json:"geometry"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, errors.New("the US weather service sends an area that is not understood")
	}
	s, err := ParseShape(f.Geometry)
	if err != nil || len(s) == 0 {
		return nil, ErrNoZone
	}
	return s, nil
}
