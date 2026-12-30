package engine

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/geomet/geomettest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/roadcast"
	"github.com/K0I05/signalsmesh/internal/store"
)

// spring is air that is coldest at 9 UTC, 6 in the morning in Halifax, and
// mildest 12 hours later.
func spring(at time.Time, low, high float64) float64 {
	h := at.Sub(at.Truncate(24*time.Hour)).Hours() - 9
	return (low+high)/2 - (high-low)/2*math.Cos(h*math.Pi/12)
}

type fieldFixture struct {
	*roadFixture
	lowest func(at time.Time) float64 // of the weather forecast
}

func newFields(t *testing.T, name string) *fieldFixture {
	f := &fieldFixture{roadFixture: &roadFixture{fixture: newFixture(t, name)}, lowest: func(time.Time) float64 { return 2 }}
	f.now = time.Date(2026, 5, 20, 21, 5, 0, 0, time.UTC) // 18:05 in Halifax
	f.service = &geomettest.Service{
		Run: func() time.Time { return f.now.Add(-5 * time.Hour).Truncate(6 * time.Hour) },
		At: func(_, _ float64, at time.Time) roadcast.Weather {
			sun, sky := 0.0, 280.0
			return roadcast.Weather{Time: at, Air: spring(at, f.lowest(at), 14), Dew: -4, Wind: 1, Solar: &sun, Longwave: &sky}
		},
	}
	srv := httptest.NewServer(f.service)
	t.Cleanup(srv.Close)
	f.eng.Weather = &geomet.Client{HTTP: srv.Client(), URL: srv.URL}
	return f
}

func (f *fieldFixture) field(name, setup string) string {
	f.t.Helper()
	a, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: name, Labels: map[string]string{"kind": "field"}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.set(a.ID, map[string]string{farm.SetupKey: setup, farm.AreaKey: `[[45.10, -64.50], [45.10, -64.49], [45.11, -64.49], [45.11, -64.50]]`})
	return a.ID
}

func (f *fieldFixture) measure(id string, from, to time.Time, low float64) {
	f.t.Helper()
	var all []store.ResourceValues
	for at := from; !at.After(to); at = at.Add(10 * time.Minute) {
		all = append(all, store.ResourceValues{ResourceID: id, TS: at, Values: map[string]any{"drybulb": spring(at, low, 14), "humidity": 60.0, "wind_speed": 0.5}})
	}
	if err := f.db.WriteMany(f.ctx, all); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fieldFixture) run() {
	f.t.Helper()
	for range 2 { // the first finds the place, the second its weather
		f.roads()
		f.now = f.now.Add(time.Minute)
	}
}

func (f *fieldFixture) read(id string) store.Field {
	f.t.Helper()
	x, err := f.db.FieldOf(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return x
}

func (f *fieldFixture) stream(id, name string) any {
	f.t.Helper()
	all, err := f.db.LatestOf(f.ctx, []string{id}, []string{name})
	if err != nil {
		f.t.Fatal(err)
	}
	p, ok := all[id][name]
	if !ok {
		return nil
	}
	return p.Value()
}

func TestFields(t *testing.T) {
	f := newFields(t, "fields")
	station := f.device("Orchard station", nil)
	f.measure(station, f.now.AddDate(0, 0, -12), f.now, 0) // 2 °C colder than the forecast
	id := f.field("North block", `{"enabled": true, "crop": "apple", "stage": "full-bloom", "station": "`+station+`", "tz": "America/Halifax", "since": "2026-05-10", "low": 2.5}`)
	alone := f.field("No station", `{"enabled": true, "crop": "strawberry", "stage": "bloom", "tz": "America/Halifax"}`)
	corn := f.field("Corn", `{"enabled": true, "crop": "corn", "stage": "sown", "station": "`+station+`"}`)
	f.run()

	x := f.read(id)
	if x.Problem != "" || x.Outlook == nil || x.Now == nil || x.Outlook.Source != roadcast.Public {
		t.Fatalf("%+v", x)
	}
	if o := x.Outlook; o.Raw != 2 || o.Low >= 2 || o.Level != farm.Advisory || o.Limits.Some == nil || *o.Limits.Some != -2.2 {
		t.Errorf("%+v", o)
	}
	if f.stream(id, "frost.level") != 1.0 || f.stream(id, "frost.level_name") != "advisory" || f.stream(id, "frost.limit") != -2.2 || f.stream(id, "air.vpd") == nil {
		t.Error(f.stream(id, "frost.level"), f.stream(id, "frost.level_name"))
	}
	if x := f.read(alone); x.Outlook == nil || x.Now != nil || x.Outlook.Level != farm.None && x.Outlook.Level != farm.Advisory || x.Outlook.Low != 2 {
		t.Errorf("%+v", x)
	}
	if x := f.read(corn); x.Outlook == nil || x.Outlook.Level != farm.None || f.stream(corn, "frost.limit") != nil {
		t.Errorf("%+v", x)
	}
	// 0 and 14 °C over a base of 5 °C are 2 degree days, from 10 May on. The
	// last day is not over.
	days, err := f.db.FieldHistory(f.ctx, id, "2026-05-10")
	if err != nil || len(days) != 12 || days[11].Day != "2026-05-21" || days[11].Said == nil || *days[11].Raw != 2 {
		t.Fatalf("%+v, %v", days, err)
	}
	if d := days[3]; d.Low == nil || math.Abs(*d.Low) > 0.1 || math.Abs(*d.High-14) > 0.1 || d.Hours != 24 || math.Abs(*d.Night) > 0.1 || d.Said != nil {
		t.Errorf("%+v", d)
	}
	if v, _ := f.stream(id, "gdd.total").(float64); math.Abs(v-22) > 0.5 {
		t.Error("degree days", f.stream(id, "gdd.total"))
	}

	// Night comes, and it gets colder than anybody said. The measured
	// temperature turns the advisory into a warning at once.
	f.now = time.Date(2026, 5, 21, 6, 31, 0, 0, time.UTC)
	f.measure(station, time.Date(2026, 5, 20, 21, 10, 0, 0, time.UTC), f.now, -4)
	f.run()
	x = f.read(id)
	if x.Now == nil || x.Now.Air > 0 || x.Now.Low >= x.Now.Air-1 || x.Now.Level < farm.Warning || x.Due.Sub(f.now) > time.Minute {
		t.Errorf("%+v, due %v", x.Now, x.Due)
	}
	if v := f.stream(id, "frost.level"); v != 2.0 && v != 3.0 {
		t.Error(v)
	}

	// The next evening knows how the night went, and learned from it.
	f.now = time.Date(2026, 5, 21, 21, 5, 0, 0, time.UTC)
	f.measure(station, time.Date(2026, 5, 21, 6, 40, 0, 0, time.UTC), f.now, -4)
	f.run()
	days, _ = f.db.FieldHistory(f.ctx, id, "2026-05-21")
	if len(days) != 2 || days[0].Night == nil || math.Abs(*days[0].Night+4) > 0.1 || days[0].Under == nil || *days[0].Under < 2 || *days[0].Under > 8 || days[0].Wet == nil || *days[0].Wet >= -4 {
		t.Errorf("%+v", days)
	}
	if g := farm.ScoreOf(days, "2026-05-22"); g == nil || g.Raw != 6 || g.Off != 6 {
		t.Errorf("%+v", g)
	}
	if x = f.read(id); x.Outlook.Learned != -2 { // -6 of one night and two of no knowledge
		t.Errorf("%+v", x.Outlook)
	}

	// A quiet station leaves the forecast alone, and a field that needs no
	// watch any more ends its warning.
	f.now = f.now.Add(3 * time.Hour)
	f.run()
	if x = f.read(id); x.Now != nil || !strings.Contains(x.Note, "sent no temperature since") {
		t.Errorf("%+v", x)
	}
	f.set(id, map[string]string{farm.SetupKey: `{"enabled": true, "crop": "apple", "stage": "after"}`})
	f.run()
	if v := f.stream(id, "frost.level"); v != 0.0 {
		t.Error(v)
	}
}

func TestFieldProblems(t *testing.T) {
	f := newFields(t, "field_problems")
	other, err := f.db.CreateWorkspace(f.ctx, model.Workspace{Name: "Neighbour", Slug: "neighbour"})
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := f.db.CreateDevice(f.ctx, model.Resource{OwnerWorkspace: other.ID, Name: "Theirs"})
	if err != nil {
		t.Fatal(err)
	}
	theirs := f.field("Theirs", `{"enabled": true, "station": "`+d.ID+`"}`)
	a, err := f.db.CreateAsset(f.ctx, model.Resource{OwnerWorkspace: f.ws, Name: "Nowhere"})
	if err != nil {
		t.Fatal(err)
	}
	f.set(a.ID, map[string]string{farm.SetupKey: `{"enabled": true}`})
	f.run()
	if x := f.read(theirs); x.Outlook == nil || !strings.Contains(x.Note, "another workspace") {
		t.Errorf("%+v", x)
	}
	if x := f.read(a.ID); !strings.Contains(x.Problem, "draw the field") {
		t.Errorf("%+v", x)
	}

	// Without any weather there is no outlook; a forecast that somebody sends
	// for the field is one.
	f.eng.Weather = nil
	id := f.field("Alone", `{"enabled": true, "some": -1}`)
	f.now = f.now.Add(time.Hour)
	f.run()
	if x := f.read(id); x.Outlook != nil || x.Problem == "" {
		t.Errorf("%+v", x)
	}
	var hours []roadcast.Weather
	for h := range 30 {
		hours = append(hours, roadcast.Weather{Time: f.now.Truncate(time.Hour).Add(time.Duration(h) * time.Hour), Air: -2, Dew: -5})
	}
	if err := f.db.SetForecastPoint(f.ctx, store.ForecastPoint{Source: roadcast.Own, Cell: id, Due: f.now, Issued: &f.now, Weather: hours}, false); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	f.run()
	if x := f.read(id); x.Outlook == nil || x.Outlook.Source != roadcast.Own || x.Outlook.Level != farm.Warning {
		b, _ := json.Marshal(x)
		t.Errorf("%s", b)
	}
}
