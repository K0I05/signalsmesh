package engine

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/geomet"
	"github.com/K0I05/signalsmesh/internal/geomet/geomettest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// newRadar has a front that moves east with one degree an hour and reaches
// 63.6 W at 21:00, with what fall says behind it.
func newRadar(t *testing.T, name string, fall geomet.Fall, rate float64) *roadFixture {
	f := newRoads(t, name)
	f.now = time.Date(2026, 12, 28, 19, 5, 0, 0, time.UTC)
	arrival := time.Date(2026, 12, 28, 21, 0, 0, 0, time.UTC)
	f.service.Radar = func() time.Time { return f.now.Add(-5 * time.Minute).Truncate(6 * time.Minute) }
	f.service.Echo = func(lat, lon float64, at time.Time) geomettest.Echo {
		if lat > 60 {
			return geomettest.Echo{Unseen: true}
		}
		if front := -63.6 + at.Sub(arrival).Hours(); lon < front && lon > front-1 {
			return geomettest.Echo{Fall: fall, Rate: rate}
		}
		return geomettest.Echo{}
	}
	return f
}

func (f *roadFixture) road(name, path, setup string) string {
	f.t.Helper()
	a, err := f.db.CreateAsset(f.ctx, model.Resource{Kind: model.KindAsset, OwnerWorkspace: f.ws, Name: name, Labels: map[string]string{"kind": "road-segment"}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.set(a.ID, map[string]string{"path": path, "radar_watch": setup})
	return a.ID
}

func (f *roadFixture) look() {
	f.t.Helper()
	if err := f.eng.RunRadar(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *roadFixture) watch(id string) store.RadarWatch {
	f.t.Helper()
	x, err := f.db.RadarWatch(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return x
}

func (f *roadFixture) value(id, stream string) any {
	f.t.Helper()
	all, err := f.db.Latest(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return all[stream].Value
}

const roadPath = `[[44.6, -63.6], [44.9, -63.5]]`

func TestRadarWarnsBeforeItRains(t *testing.T) {
	f := newRadar(t, "radar", geomet.RainFall, 4)
	f.look()
	if n := f.service.Requests.Load(); n != 0 {
		t.Fatal("asked for nobody", n)
	}
	id := f.road("Highway", roadPath, `{"enabled": true}`)
	off := f.road("Lane", roadPath, `{"enabled": false}`)
	north := f.road("Ice road", `[[63, -100], [63.2, -100]]`, `{"enabled": true}`)
	long := f.road("Trans-Canada", `[[45, -60], [49, -120]]`, `{"enabled": true}`)
	rule := `{"source": {"labels": {"kind": "road-segment"}, "stream": "radar.soon"}, "assets": true, "condition": {"op": "eq", "value": 1}, "severity": "warning"}`
	r, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "Rain soon", Spec: json.RawMessage(rule), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	alarms := func() int {
		t.Helper()
		if err := f.eng.RunAlarms(f.ctx); err != nil {
			t.Fatal(err)
		}
		list, err := f.db.OpenAlarms(f.ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}

	f.look() // two hours before
	x := f.watch(id)
	if x.Soon || x.Problem != "" || x.Outlook == nil || x.Outlook.Kind != "none" || len(x.Outlook.Moments) != 7 || x.Outlook.Since != nil || alarms() != 0 {
		t.Fatalf("%+v %+v", x, x.Outlook)
	}
	if x := f.watch(north); x.Problem == "" || x.Outlook != nil {
		t.Fatalf("%+v", x)
	}
	if x := f.watch(long); x.Problem == "" {
		t.Fatalf("%+v", x)
	}
	if x := f.watch(off); !x.At.Equal(time.Unix(0, 0)) {
		t.Fatalf("%+v", x)
	}
	n := f.service.Requests.Load()
	f.now = f.now.Add(2 * time.Minute)
	f.look()
	if got := f.service.Requests.Load(); got != n {
		t.Fatal("asked again without a new picture", got-n)
	}

	f.now = time.Date(2026, 12, 28, 20, 17, 0, 0, time.UTC)
	f.look()
	x = f.watch(id)
	if !x.Soon || x.Outlook.Now || x.Outlook.Since == nil || f.value(id, "radar.soon") != 1.0 || f.value(id, "radar.strength_1h") != 3.0 || f.value(id, "radar.precipitation") != "none" || alarms() != 1 {
		t.Fatalf("%+v %+v", x, x.Outlook)
	}
	// The front is 5 km away from the road at about 20:55.
	if at := x.Outlook.Since.Format("15:04"); at != "21:00" {
		t.Fatal(at)
	}

	// One picture without it does not end the warning; two do.
	echo := f.service.Echo
	f.service.Echo = func(float64, float64, time.Time) geomettest.Echo { return geomettest.Echo{} }
	f.now = f.now.Add(6 * time.Minute)
	f.look()
	if x = f.watch(id); !x.Soon || x.Misses != 1 {
		t.Fatalf("%+v", x)
	}
	f.now = f.now.Add(6 * time.Minute)
	f.look()
	if x = f.watch(id); x.Soon || alarms() != 0 {
		t.Fatalf("%+v", x)
	}
	f.service.Echo = echo

	f.now = time.Date(2026, 12, 28, 21, 17, 0, 0, time.UTC)
	f.look()
	if x = f.watch(id); x.Soon || !x.Outlook.Now || f.value(id, "radar.precipitation") != "rain" || alarms() != 0 {
		t.Fatalf("%+v %+v", x, x.Outlook)
	}
}

// The picture that tells rain from snow comes some minutes after the others.
func TestRadarWaitsForAllPictures(t *testing.T) {
	f := newRadar(t, "radar_late", geomet.RainFall, 4)
	id := f.road("Highway", roadPath, `{"enabled": true}`)
	f.look()
	first := f.watch(id).At
	state := func() store.RadarState {
		t.Helper()
		x, err := f.db.RadarState(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	f.service.TypeLate = geomet.RadarEvery
	f.now = f.now.Add(6 * time.Minute)
	f.look()
	if x := state(); x.Problem != "" || !f.watch(id).At.Equal(first) {
		t.Fatalf("%+v", x)
	}
	f.service.TypeLate = 0
	f.now = f.now.Add(time.Minute)
	f.look()
	if x := f.watch(id); state().Problem != "" || !x.At.Equal(first.Add(geomet.RadarEvery)) {
		t.Fatalf("%+v", x)
	}
	// If it stays away, that is a problem.
	f.service.TypeLate = 2 * time.Hour
	f.now = f.now.Add(30 * time.Minute)
	f.look()
	if state().Problem == "" {
		t.Fatal("it does not say that something is missing")
	}
}

func TestRadarFreezingRainAndOutage(t *testing.T) {
	f := newRadar(t, "radar_freezing", geomet.FreezingRain, 0.1)
	id := f.road("Highway", roadPath, `{"enabled": true, "from": "heavy"}`)
	sign := f.device("Sign", nil)
	f.set(sign, map[string]string{"latitude": "44.7", "longitude": "-63.55", "radar_watch": `{"enabled": true}`})
	quiet := f.device("Never sent", nil)
	f.set(quiet, map[string]string{"latitude": "44.7", "longitude": "-63.55", "radar_watch": `{"enabled": true}`})
	f.now = time.Date(2026, 12, 28, 20, 17, 0, 0, time.UTC)
	sent := f.now.Add(-3 * time.Hour)
	if err := f.db.WriteMany(f.ctx, []store.ResourceValues{{ResourceID: sign, TS: sent, Values: map[string]any{"volts": 12.0}}}); err != nil {
		t.Fatal(err)
	}
	f.look()
	if f.value(id, "radar.freezing_rain") != 1.0 || f.value(id, "radar.soon") != 1.0 {
		t.Fatalf("%+v", f.watch(id))
	}
	latest, err := f.db.Latest(f.ctx, sign)
	if err != nil || latest["radar.freezing_rain"].Value != 1.0 || !latest["radar.freezing_rain"].TS.Equal(sent) {
		t.Fatal(latest, err)
	}
	if x := f.watch(quiet); x.Problem == "" || f.value(quiet, "radar.soon") != nil {
		t.Fatalf("%+v", x)
	}

	// Without the service it stays for a while and then ends.
	f.service.Down.Store(true)
	f.now = f.now.Add(20 * time.Minute)
	f.look()
	if state, err := f.db.RadarState(f.ctx); err != nil || state.Problem == "" || !f.watch(id).Freezing {
		t.Fatal(state, err)
	}
	f.now = f.now.Add(40 * time.Minute)
	f.look()
	if f.watch(id).Freezing || f.value(id, "radar.freezing_rain") != 0.0 || f.value(sign, "radar.soon") != 0.0 {
		t.Fatalf("%+v", f.watch(id))
	}

	// Switched off or taken away, it says nothing any more.
	f.service.Down.Store(false)
	f.now = time.Date(2026, 12, 28, 20, 29, 0, 0, time.UTC).Add(24 * time.Hour)
	arrival := f.service.Echo
	f.service.Echo = func(lat, lon float64, at time.Time) geomettest.Echo { return arrival(lat, lon, at.Add(-24*time.Hour)) }
	f.look()
	if !f.watch(id).Soon || !f.watch(sign).Soon {
		t.Fatalf("%+v", f.watch(id))
	}
	f.set(id, map[string]string{"radar_watch": `{"enabled": false}`})
	if err := f.db.DeleteAttribute(f.ctx, sign, store.ScopeServer, "radar_watch"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Minute)
	f.look()
	if f.value(id, "radar.soon") != 0.0 || f.value(sign, "radar.soon") != 0.0 {
		t.Fatal("still says so")
	}
}

func TestWeatherRequestsAreCountedByDay(t *testing.T) {
	f := newFixture(t, "weather_requests")
	day := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	for _, x := range []struct {
		at   time.Time
		n    int
		most int
		want bool
	}{{day, 60, 100, true}, {day, 60, 100, false}, {day, 60, 130, true}, {day, 1, 100, false}, {day.Add(2 * time.Hour), 60, 100, true}, {day.Add(2 * time.Hour), 60, 100, false}} {
		if ok, err := f.db.TakeWeatherRequests(f.ctx, x.at, x.n, x.most); err != nil || ok != x.want {
			t.Fatal(x, ok, err)
		}
	}
}
