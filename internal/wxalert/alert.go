// Package wxalert reads the official weather alerts of government services,
// and tells which of them matter to a workspace and which places they touch.
//
// The service that issued an alert is the authority on what it says. Its words
// are kept as they came. Only the level from 1 to 4 and the hazard are ours,
// so that alerts of different services can be filtered alike.
package wxalert

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Levels of an alert, from its colour or severity.
const (
	Minor    = 1
	Moderate = 2
	Severe   = 3
	Extreme  = 4
)

// LevelNames are the words for them; 0 is none.
var LevelNames = []string{"none", "minor", "moderate", "severe", "extreme"}

// Hazard is what an alert is about.
type Hazard struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	words []string
}

// Hazards are all kinds, in the order in which they are looked for: a word
// further up counts first, so that freezing rain is ice and not rain.
var Hazards = []Hazard{
	{"ice", "Freezing rain and ice", []string{"freezing rain", "freezing drizzle", "ice storm", "flash freeze", "ice accretion", "freezing spray"}},
	{"tornado", "Tornadoes and thunderstorms", []string{"tornado", "thunderstorm", "waterspout", "severe weather"}},
	{"tropical", "Hurricanes and tropical storms", []string{"hurricane", "tropical", "typhoon", "storm surge"}},
	{"snow", "Snow, blizzards and winter storms", []string{"snow", "blizzard", "winter", "sleet", "avalanche"}},
	{"fog", "Fog, dust and smoke", []string{"fog", "dust", "smoke", "ashfall"}},
	{"coast", "Coastal flooding, surf and tsunamis", []string{"coastal", "lakeshore", "surf", "rip current", "beach hazard", "tsunami", "high water", "seiche"}},
	{"sea", "At sea and on lakes", []string{"marine", "small craft", "gale", "hazardous seas", "storm warning", "storm watch", "brisk wind", "low water"}},
	{"wind", "Wind", []string{"wind", "suêtes"}},
	{"flood", "Rain and flooding", []string{"rain", "flood", "hydrologic", "debris flow"}},
	{"fire", "Fire weather", []string{"fire", "red flag"}},
	{"heat", "Heat", []string{"heat"}},
	{"cold", "Cold and frost", []string{"cold", "frost", "freeze", "wind chill"}},
	{"air", "Air quality", []string{"air quality", "air stagnation"}},
	{"other", "Anything else", nil},
}

// HazardOf finds the hazard in the English name of an alert.
func HazardOf(name string) string {
	name = strings.ToLower(name)
	// "Wind chill" and "extreme cold" are not wind, nor is a storm of snow a storm at sea.
	if strings.Contains(name, "wind chill") {
		return "cold"
	}
	for _, h := range Hazards {
		if slices.ContainsFunc(h.words, func(w string) bool { return strings.Contains(name, w) }) {
			return h.ID
		}
	}
	return "other"
}

// Words are what an alert says in one language, as its issuer wrote it.
type Words struct {
	Name        string `json:"name"` // such as "Freezing rain warning"
	Headline    string `json:"headline,omitempty"`
	Text        string `json:"text"`
	Instruction string `json:"instruction,omitempty"`
	Area        string `json:"area"`
	Severity    string `json:"severity,omitempty"` // the issuer's own word or colour
	Issuer      string `json:"issuer"`
}

// Alert is one alert for one area, or for several that it lists together.
type Alert struct {
	ID     string `json:"id"` // within its source; an update has another one
	Source string `json:"source"`
	// Key stays the same while an alert is updated, and is shared by the areas
	// that it was issued for.
	Key       string           `json:"key"`
	Level     int              `json:"level"`
	Hazard    string           `json:"hazard"`
	Certainty string           `json:"certainty,omitempty"`
	Regions   []string         `json:"regions"` // such as CA-NS or US-ME
	Words     map[string]Words `json:"words"`   // by language; en is always there
	URL       string           `json:"url,omitempty"`
	Sent      time.Time        `json:"sent"`
	Begins    time.Time        `json:"begins,omitzero"` // of the weather
	Ends      time.Time        `json:"ends,omitzero"`   // of the weather, if the issuer says so
	Expires   time.Time        `json:"expires,omitzero"`
	Zones     []string         `json:"zones,omitempty"` // whose shapes make up its area, if it has none itself
	Shape     Shape            `json:"-"`
}

// In returns the words in a language, or in English.
func (a Alert) In(language string) Words {
	if w, ok := a.Words[language]; ok {
		return w
	}
	return a.Words["en"]
}

// Until is when it is over if nothing more is heard of it.
func (a Alert) Until() time.Time {
	if a.Ends.After(a.Expires) {
		return a.Ends
	}
	return a.Expires
}

// Over reports whether its time is up.
func (a Alert) Over(now time.Time) bool { u := a.Until(); return !u.IsZero() && !now.Before(u) }

// Compare puts the one that matters more first.
func Compare(a, b Alert) int {
	return cmp.Or(cmp.Compare(b.Level, a.Level), a.Begins.Compare(b.Begins), b.Sent.Compare(a.Sent), cmp.Compare(a.ID, b.ID))
}
