package engine

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/packs"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/wxalert"
	"github.com/K0I05/signalsmesh/internal/wxalert/wxalerttest"
)

type alertFixture struct {
	*roadFixture
	alerts *wxalerttest.Service
	box    *mailbox
}

func newAlerts(t *testing.T, name string) *alertFixture {
	f := &alertFixture{roadFixture: newRoads(t, name), box: &mailbox{}}
	f.now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	f.alerts, f.eng.Alerts = wxalerttest.New(t)
	f.eng.Mail = f.box
	return f
}

func (f *alertFixture) choose(ws string, change func(*wxalert.Settings)) {
	f.t.Helper()
	s := wxalert.Defaults()
	s.Alerts.Enabled, s.Alerts.Alarm.From, s.Alerts.Notify = true, 2, wxalert.NotifyFrom{From: 2, Emails: []string{"duty@example.com"}, Ended: true}
	if change != nil {
		change(&s)
	}
	if err := s.Validate(); err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.SetWeather(f.ctx, ws, &s); err != nil {
		f.t.Fatal(err)
	}
}

// pass lets time go by and works the alerts out.
func (f *alertFixture) pass(d time.Duration) {
	f.t.Helper()
	f.now = f.now.Add(d)
	if err := f.eng.RunWeatherAlerts(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *alertFixture) alarms() []store.Alarm {
	f.t.Helper()
	list, err := f.db.Alarms(f.ctx, store.AlarmFilter{Workspace: f.ws, OpenOnly: true, Limit: 100})
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}

func (f *alertFixture) mails(want ...string) {
	f.t.Helper()
	var got []string
	for _, m := range f.box.got {
		got = append(got, m.Subject)
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("mails %q, want %q", got, want)
	}
	f.box.got = nil
}

var ice = wxalerttest.Alert{ID: "ice-1", Name: "freezing rain warning", Region: "NS", Colour: "yellow", Text: "Freezing rain is expected.\nTake care.", Area: [4]float64{-64, 44, -63, 45}}

func TestWeatherAlerts(t *testing.T) {
	f := newAlerts(t, "alerts")
	f.pass(0)
	if n := len(f.alerts.Requests()); n != 0 {
		t.Fatal("asked for nobody", n)
	}
	road := f.road("Highway", roadPath, `{"enabled": false}`)
	far := f.road("Far road", `[[50, -100], [50.2, -100]]`, `{"enabled": false}`)
	station := f.station("Station", `{"enabled": false}`) // inside, but devices are not chosen
	ice := ice
	ice.Sent, ice.Begins, ice.Ends = f.now, f.now.Add(3*time.Hour), f.now.Add(12*time.Hour)
	f.alerts.Canada(ice)
	f.choose(f.ws, nil)
	f.pass(time.Minute)

	if v := f.value(road, "weather_alert.level"); v != 2.0 {
		t.Fatal(v)
	}
	if f.value(road, "weather_alert.name") != "Freezing rain warning" || f.value(road, "weather_alert.hazards") != "ice" || f.value(road, "weather_alert.count") != 1.0 || f.value(road, "weather_alert.issuer") != "Environment and Climate Change Canada" {
		t.Error("streams of the road")
	}
	if f.value(far, "weather_alert.level") != 0.0 || f.value(far, "weather_alert.name") != "none" || f.value(station, "weather_alert.level") != nil {
		t.Error("streams of others", f.value(far, "weather_alert.level"), f.value(station, "weather_alert.level"))
	}
	places, err := f.db.AlertPlaces(f.ctx, []string{station})
	if err != nil || len(places) != 1 || places[0].Acts {
		t.Error("the station is touched, without more", places, err)
	}
	open := f.alarms()
	if len(open) != 1 || open[0].ResourceID != road || open[0].Severity != "warning" || open[0].RuleName != "Freezing rain warning" || open[0].About == nil ||
		open[0].About.Text != ice.Text || open[0].About.Issuer == "" || open[0].About.AlertID != "ice-1" {
		t.Fatalf("%+v", open)
	}
	if len(f.box.got) != 1 {
		t.Fatal(f.box.got)
	}
	if text := f.box.got[0].Text; !strings.Contains(text, ice.Text) || !strings.Contains(text, "- Highway") || !strings.Contains(text, "Severity: yellow") || !strings.Contains(text, "Issued by: Environment and Climate Change Canada") || strings.Contains(text, "Far road") {
		t.Error(text)
	}
	f.mails("Freezing rain warning (Environment and Climate Change Canada)")

	// The rule behind it is not one that people edit, and others may have its name.
	if rules, err := f.db.AlarmRules(f.ctx, f.ws); err != nil || len(rules) != 0 {
		t.Error(rules, err)
	}
	if err := f.db.DeleteAlarmRule(f.ctx, open[0].RuleID); !errors.Is(err, store.ErrNotFound) {
		t.Error("deleted the rule", err)
	}
	if _, err := f.db.CreateAlarmRule(f.ctx, store.AlarmRule{WorkspaceID: f.ws, Name: "Freezing rain warning", Spec: []byte(`{}`)}); err != nil {
		t.Error(err)
	}
	if err := f.eng.RunAlarms(f.ctx); err != nil || len(f.alarms()) != 1 {
		t.Error("the other engine took it away", err)
	}

	// An update with new words is the same alarm, and no other email.
	ice.ID, ice.Text, ice.Sent = "ice-2", "Now until midnight.", f.now
	f.alerts.Canada(ice)
	f.pass(time.Minute)
	if now := f.alarms(); len(now) != 1 || now[0].ID != open[0].ID || now[0].About.Text != "Now until midnight." || now[0].About.AlertID != "ice-2" {
		t.Errorf("%+v", now)
	}
	f.mails()

	// Worse: another alarm, and people hear of it.
	ice.ID, ice.Colour = "ice-3", "red"
	f.alerts.Canada(ice)
	f.pass(time.Minute)
	if now := f.alarms(); len(now) != 1 || now[0].Severity != "critical" {
		t.Errorf("%+v", now)
	}
	f.mails("Now more severe: Freezing rain warning (Environment and Climate Change Canada)")

	// The service is down: what it said stays, and it is noted.
	f.alerts.Down(true)
	f.pass(20 * time.Minute)
	states, err := f.db.WeatherSources(f.ctx)
	if err != nil || states["eccc"].Problem == "" || !AlertsLate(states["eccc"], f.now) || len(f.alarms()) != 1 || f.value(road, "weather_alert.level") != 4.0 {
		t.Error("lost what it said", states, err)
	}
	f.alerts.Down(false)

	// It is over.
	f.alerts.Canada()
	f.pass(time.Minute)
	if f.value(road, "weather_alert.level") != 0.0 || len(f.alarms()) != 0 {
		t.Error("not over")
	}
	f.mails()
	f.pass(2 * time.Minute)
	f.mails()
	f.pass(4 * time.Minute)
	f.mails("Over: Freezing rain warning")
	f.pass(time.Minute)
	f.mails()
}

// Alerts end at their time even if the service is never heard of again, and
// the streams are written again now and then until that.
func TestWeatherAlertsEndByThemselves(t *testing.T) {
	f := newAlerts(t, "alerts_end")
	road := f.road("Highway", roadPath, `{"enabled": false}`)
	ice := ice
	ice.Sent, ice.Begins, ice.Ends = f.now, f.now.Add(time.Hour), f.now.Add(2*time.Hour)
	f.alerts.Canada(ice)
	f.choose(f.ws, func(s *wxalert.Settings) { s.Alerts.Begun = true })
	f.pass(time.Minute)
	if f.value(road, "weather_alert.level") != 0.0 || len(f.alarms()) != 0 {
		t.Error("acts before it begins")
	}
	f.mails()
	f.pass(time.Hour)
	if f.value(road, "weather_alert.level") != 2.0 || len(f.alarms()) != 1 {
		t.Error("does not act once it begins")
	}
	f.alerts.Down(true)
	began := f.now
	f.pass(11 * time.Minute)
	latest, err := f.db.Latest(f.ctx, road)
	if err != nil || !latest["weather_alert.level"].TS.After(began) {
		t.Error("not written again", err)
	}
	f.pass(time.Hour)
	if f.value(road, "weather_alert.level") != 0.0 || len(f.alarms()) != 0 {
		t.Error("goes on after its end")
	}
}

func TestWeatherAlertsUS(t *testing.T) {
	f := newAlerts(t, "alerts_us")
	road := f.road("Route 1", `[[45.4, -68.6], [45.6, -68.4]]`, `{"enabled": false}`)
	f.alerts.US(wxalerttest.Alert{ID: "urn:1", Name: "Ice Storm Warning", Region: "ME", Severity: "Severe", Zones: []string{"forecast/MEZ001", "forecast/MEZ002"}, Text: "Ice.", Sent: f.now, Ends: f.now.Add(5 * time.Hour)})
	f.alerts.Zone("forecast/MEZ001", [4]float64{-69, 45, -68, 46})
	f.choose(f.ws, func(s *wxalert.Settings) {
		s.Alerts.Sources, s.Alerts.Regions = []string{wxalert.US}, []string{"US-ME"}
	})
	f.pass(time.Minute)
	if f.value(road, "weather_alert.level") != 3.0 || len(f.alarms()) != 1 || f.alarms()[0].Severity != "major" {
		t.Fatal(f.value(road, "weather_alert.level"))
	}
	if got := f.alerts.Requests(); len(got) != 3 || !strings.HasSuffix(got[0], "?area=ME") {
		t.Error(got)
	}
	// Areas are read once, also the one that does not exist.
	f.pass(time.Minute)
	if got := f.alerts.Requests(); len(got) != 1 {
		t.Error(got)
	}
}

// Workspaces inside go by the settings above them, or by their own.
func TestWeatherAlertsInside(t *testing.T) {
	f := newAlerts(t, "alerts_inside")
	inner, err := f.db.CreateWorkspace(f.ctx, model.Workspace{Name: "Depot", Slug: "depot", ParentID: &f.ws})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.db.CreateAsset(f.ctx, model.Resource{Kind: model.KindAsset, OwnerWorkspace: inner.ID, Name: "Lane"})
	if err != nil {
		t.Fatal(err)
	}
	f.set(a.ID, map[string]string{"path": roadPath})
	ice := ice
	ice.Sent, ice.Ends = f.now, f.now.Add(12*time.Hour)
	f.alerts.Canada(ice)
	f.choose(f.ws, nil)
	f.pass(time.Minute)
	if f.value(a.ID, "weather_alert.level") != 2.0 || len(f.alarms()) != 1 {
		t.Fatal("not for those inside")
	}
	f.choose(inner.ID, func(s *wxalert.Settings) { s.Alerts.Enabled = false })
	f.pass(time.Second)
	if f.value(a.ID, "weather_alert.level") != 0.0 || len(f.alarms()) != 0 {
		t.Error("its own settings do not count")
	}
	// Without any settings, all is cleared, and nobody is asked any more.
	if err := f.db.SetWeather(f.ctx, inner.ID, nil); err != nil {
		t.Fatal(err)
	}
	f.pass(time.Minute)
	if len(f.alarms()) != 1 {
		t.Error("no alarm again")
	}
	f.box.got = nil
	if err := f.db.SetWeather(f.ctx, f.ws, nil); err != nil {
		t.Fatal(err)
	}
	f.pass(time.Second)
	if f.value(a.ID, "weather_alert.level") != 0.0 || len(f.alarms()) != 0 {
		t.Error("goes on without settings")
	}
	f.mails()
	f.alerts.Requests()
	f.pass(time.Hour)
	if got := f.alerts.Requests(); len(got) != 0 {
		t.Error(got)
	}
}

type brokenMail struct{ mailbox }

func (*brokenMail) Send(Mail) error { return errors.New("no route") }

func TestWeatherAlertMailIsTriedAgain(t *testing.T) {
	f := newAlerts(t, "alerts_mail")
	f.road("Highway", roadPath, `{"enabled": false}`)
	ice := ice
	ice.Sent, ice.Ends = f.now, f.now.Add(12*time.Hour)
	f.alerts.Canada(ice)
	f.choose(f.ws, nil)
	f.eng.Mail = &brokenMail{}
	f.pass(time.Minute)
	problem := func() string {
		c, err := f.db.WeatherChoices(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return c.By[f.ws].MailProblem
	}
	if problem() != "no route" {
		t.Error(problem())
	}
	f.eng.Mail = f.box
	f.pass(time.Minute)
	f.mails("Freezing rain warning (Environment and Climate Change Canada)")
	if problem() != "" {
		t.Error(problem())
	}
}

// What a workspace chose for the radar counts where a place says nothing.
func TestRadarSettingsOfWorkspace(t *testing.T) {
	f := newAlerts(t, "alerts_radar")
	f.road("Highway", roadPath, `{"enabled": true}`)
	own := f.road("Other", roadPath, `{"enabled": true, "within": 3}`)
	sites := func() map[string][2]any {
		t.Helper()
		list, err := f.db.RadarWatches(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.eng.radarSites(f.ctx, list)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][2]any{}
		for _, x := range got {
			key := "usual"
			if x.ID == own {
				key = "own"
			}
			out[key] = [2]any{x.place.Setup.Within, x.place.Setup.From}
		}
		return out
	}
	if got := sites(); got["usual"] != [2]any{0.0, ""} {
		t.Error(got)
	}
	f.choose(f.ws, func(s *wxalert.Settings) { s.Radar.Within, s.Radar.From = 20, "heavy" })
	if got := sites(); got["usual"] != [2]any{20.0, "heavy"} || got["own"] != [2]any{3.0, "heavy"} {
		t.Error(got)
	}
	f.choose(f.ws, func(s *wxalert.Settings) { s.Radar.Source = wxalert.RadarOff })
	if got := sites(); len(got) != 0 {
		t.Error(got)
	}
}

// The starter pack proposes a message, which waits for an operator.
func TestWeatherAlertSignsPack(t *testing.T) {
	f := newAlerts(t, "alerts_pack")
	bundle, err := packs.Bundle("weather-alert-signs")
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		SystemTemplates []struct {
			Name   string
			Design model.SystemDesign
		}
	}
	if err := yaml.Unmarshal(bundle, &b); err != nil {
		t.Fatal(err)
	}
	d := b.SystemTemplates[0].Design
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	road := f.road("Highway", roadPath, `{"enabled": false}`)
	if _, err := f.db.UpdateResource(f.ctx, model.Resource{ID: road, Name: "Highway", Labels: map[string]string{"kind": "road-segment", "site": "a"}}); err != nil {
		t.Fatal(err)
	}
	f.device("sign", map[string]string{"kind": "message-sign", "site": "a"})
	tpl, err := f.db.CreateSystemTemplate(f.ctx, model.SystemTemplate{Resource: model.Resource{OwnerWorkspace: f.ws, Name: "Signs"}, Design: d})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.CreateSystem(f.ctx, model.System{Resource: model.Resource{OwnerWorkspace: f.ws, Name: "Pass"}, TemplateID: &tpl.ID, Spec: model.SystemSpec{Site: map[string]string{"site": "a"}, WarningMode: model.WarningOn}}); err != nil {
		t.Fatal(err)
	}
	ice := ice
	ice.Sent, ice.Ends = f.now, f.now.Add(12*time.Hour)
	f.alerts.Canada(ice)
	f.choose(f.ws, nil)
	for range 4 {
		f.pass(time.Minute)
		if err := f.eng.RunWarnings(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.drain()
		if _, err := f.eng.RunDue(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	list, err := f.db.Approvals(f.ctx, []string{f.ws}, true, f.now, 50)
	if err != nil || len(list) != 1 || !strings.Contains(string(mustJSON(t, list[0])), "ICY ROADS") {
		t.Fatalf("%+v %v", list, err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
