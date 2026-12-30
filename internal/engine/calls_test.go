package engine

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/phone"
	"github.com/K0I05/signalsmesh/internal/phonesim"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	jo  = "+19025550101"
	sam = "+19025550102"
	our = "+19025550100"
)

type calls struct {
	*fixture
	sim  *phonesim.Server
	down bool
	list store.CallList
	fans []string
	rule store.AlarmRule
}

func newCalls(t *testing.T, name string, people string) *calls {
	c := &calls{fixture: newFixture(t, name), sim: phonesim.New()}
	c.sim.Now = func() time.Time { return c.now }
	h := c.sim.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	sealer, err := auth.NewSealer("MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	if err != nil {
		t.Fatal(err)
	}
	c.eng.Secrets = &secrets.Vault{DB: c.db, Sealer: sealer}
	c.must(c.db.PutPhoneService(c.ctx, c.ws, phone.Service{Account: "AC" + strings.Repeat("1", 32), From: our, URL: srv.URL}))
	c.must(c.eng.Secrets.Put(c.ctx, c.ws, phone.SecretName, "token"))
	c.list, err = c.db.SaveCallList(c.ctx, store.CallList{WorkspaceID: c.ws, Name: "Barn", Spec: json.RawMessage(`{"wait":"3m","rounds":2,"people":[` + people + `]}`)})
	c.must(err)
	for i := range 2 {
		c.fans = append(c.fans, c.device(fmt.Sprintf("Fan %d", i+1), map[string]string{"kind": "fan"}))
	}
	c.rule, err = c.db.CreateAlarmRule(c.ctx, store.AlarmRule{WorkspaceID: c.ws, Name: "Fan stopped", Enabled: true,
		Spec: json.RawMessage(`{"source":{"labels":{"kind":"fan"},"stream":"on"},"condition":{"op":"lt","value":1},"severity":"critical","notify":{"callList":"Barn"}}`)})
	c.must(err)
	return c
}

func (c *calls) must(err error) {
	c.t.Helper()
	if err != nil {
		c.t.Fatal(err)
	}
}

func (c *calls) fan(i int, on float64) {
	c.t.Helper()
	c.write(c.fans[i], "on", c.now, on)
	c.must(c.eng.RunAlarmRule(c.ctx, c.rule))
}

// pass lets time go by as a server would live it.
func (c *calls) pass(d time.Duration) {
	c.t.Helper()
	for end := c.now.Add(d); ; c.now = c.now.Add(5 * time.Second) {
		c.must(c.eng.Calls(c.ctx))
		if !c.now.Before(end) {
			return
		}
	}
}

// to returns what somebody got: calls as "call", texts as they are.
func (c *calls) to(number string) []string {
	var out []string
	for _, x := range c.sim.Items() {
		if x.To == number {
			out = append(out, map[bool]string{true: "call", false: x.Body}[x.Way == "call"])
		}
	}
	return out
}

func (c *calls) run() store.CallRun {
	c.t.Helper()
	runs, err := c.db.CallRuns(c.ctx, store.CallRunsFilter{List: c.list.ID, Limit: 10})
	c.must(err)
	if len(runs) == 0 {
		c.t.Fatal("no run")
	}
	return runs[0]
}

func (c *calls) want(what string, got []string, want ...string) {
	c.t.Helper()
	ok := len(got) == len(want)
	for i := range want {
		ok = ok && strings.Contains(got[i], want[i])
	}
	if !ok {
		c.t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

const both = `{"name":"Jo","phone":"+1 902 555-0101","text":true,"call":true},{"name":"Sam","phone":"+19025550102","text":true}`

func TestCallsPassOn(t *testing.T) {
	c := newCalls(t, "engine_calls", both)
	c.fan(0, 0)
	c.pass(10 * time.Second)
	c.want("Jo", c.to(jo), "Alarm at Plant: Fan stopped on Fan 1. Reply 1", "call")
	c.want("Sam", c.to(sam))
	c.pass(3 * time.Minute)
	c.want("Sam", c.to(sam), "lasted 3 minutes. Reply 1")

	c.sim.Write(sam, our, "who is this")
	c.pass(10 * time.Second)
	if r := c.run(); r.State != store.RunCalling {
		t.Fatalf("%+v", r)
	}
	c.sim.Write(sam, our, "1")
	c.pass(10 * time.Second)
	if r := c.run(); r.State != store.RunTaken || r.TakenBy != "Sam" {
		t.Fatalf("%+v", r)
	}
	open, _ := c.db.OpenAlarms(c.ctx, c.rule.ID)
	if a := open[c.fans[0]]; a.AckedAt == nil || a.AckedByName != "Sam" || a.AckNote != "Answered by text message" {
		t.Errorf("%+v", a)
	}
	c.pass(20 * time.Minute)
	c.want("Jo", c.to(jo), "Alarm", "call", "Sam takes care of it: Fan stopped on Fan 1.")
	c.want("Sam", c.to(sam), "lasted", "Thank you")

	c.fan(0, 1)
	c.pass(time.Minute)
	c.want("Jo", c.to(jo), "Alarm", "call", "Sam", "It is over: Fan stopped on Fan 1.")
	if r := c.run(); r.State != store.RunOver || r.TakenBy != "Sam" || r.EndedAt == nil {
		t.Errorf("%+v", r)
	}

	// The old answer is not one to the next alarm.
	c.fan(0, 0)
	c.pass(time.Minute)
	if r := c.run(); r.State != store.RunCalling || r.Turn != 1 {
		t.Errorf("%+v", r)
	}
}

func TestCallsNobody(t *testing.T) {
	c := newCalls(t, "engine_calls_nobody", both)
	c.fan(0, 0)
	c.pass(13 * time.Minute)
	r := c.run()
	if r.State != store.RunNobody || r.EndedAt != nil {
		t.Fatalf("%+v", r)
	}
	c.want("Jo", c.to(jo), "Alarm", "call", "lasted 6 minutes", "call")
	c.want("Sam", c.to(sam), "lasted 3 minutes", "lasted 9 minutes")
	// Late is better than never.
	c.pass(time.Hour)
	c.sim.Write(jo, our, "OK, going")
	c.pass(time.Minute)
	if r = c.run(); r.State != store.RunTaken || r.TakenBy != "Jo" {
		t.Errorf("%+v", r)
	}
}

func TestCallsJoinAlarms(t *testing.T) {
	c := newCalls(t, "engine_calls_join", both)
	c.fan(0, 0)
	c.pass(30 * time.Second)
	c.fan(1, 0)
	c.pass(30 * time.Second)
	c.want("Jo", c.to(jo), "Alarm", "call", "Also: Alarm at Plant: Fan stopped on Fan 2.")
	c.pass(3 * time.Minute)
	c.want("Sam", c.to(sam), "2 alarms at Plant: Fan stopped on Fan 1, Fan stopped on Fan 2.")
	// One of them is over: the other still needs somebody.
	c.fan(0, 1)
	c.pass(10 * time.Second)
	if r := c.run(); r.State != store.RunCalling {
		t.Fatalf("%+v", r)
	}
	// Acknowledged in the app.
	u, err := c.db.CreateUser(c.ctx, store.User{Email: "pat@example.com"})
	c.must(err)
	open, _ := c.db.OpenAlarms(c.ctx, c.rule.ID)
	_, err = c.db.AckAlarm(c.ctx, open[c.fans[1]].ID, u.ID, "", c.now)
	c.must(err)
	c.pass(10 * time.Second)
	if r := c.run(); r.State != store.RunTaken || r.TakenBy != "pat@example.com" {
		t.Errorf("%+v", r)
	}
	if got := c.to(sam); !strings.HasPrefix(got[len(got)-1], "pat@example.com takes care of it") {
		t.Errorf("%q", got)
	}
}

// Nobody loses their turn while the service cannot be reached.
func TestCallsServiceDown(t *testing.T) {
	c := newCalls(t, "engine_calls_down", both)
	c.down = true
	c.fan(0, 0)
	c.pass(30 * time.Minute)
	if r := c.run(); r.State != store.RunCalling || r.Turn != 1 || r.Note == "" {
		t.Fatalf("%+v", r)
	}
	c.down = false
	c.pass(time.Minute)
	c.want("Jo", c.to(jo), "Alarm", "call")
	c.want("Sam", c.to(sam))
	if r := c.run(); r.Note != "" {
		t.Errorf("%+v", r)
	}
	c.pass(3 * time.Minute)
	if len(c.to(sam)) != 1 {
		t.Errorf("%q", c.to(sam))
	}
}

// Who cannot be reached is passed over at once.
func TestCallsMissed(t *testing.T) {
	c := newCalls(t, "engine_calls_missed", `{"name":"Jo","phone":"+19025550101","call":true},{"name":"Sam","phone":"+19025550102","call":true}`)
	c.fan(0, 0)
	c.pass(10 * time.Second)
	c.must(c.sim.Act(c.sim.Items()[0].SID, "decline"))
	c.pass(10 * time.Second)
	c.want("Sam", c.to(sam), "call")
}

func TestCallsLimit(t *testing.T) {
	c := newCalls(t, "engine_calls_limit", both)
	c.list.Spec = json.RawMessage(`{"wait":"1m","rounds":10,"perHour":5,"people":[` + both + `]}`)
	_, err := c.db.SaveCallList(c.ctx, c.list)
	c.must(err)
	c.fan(0, 0)
	c.pass(30 * time.Minute)
	if n := len(c.sim.Items()); n > 6 {
		t.Errorf("%d sent", n)
	}
	if r := c.run(); r.State != store.RunCalling || !strings.Contains(r.Note, "limit of 5") {
		t.Errorf("%+v", r)
	}
	n := len(c.sim.Items())
	c.pass(40 * time.Minute)
	if len(c.sim.Items()) <= n {
		t.Error("it did not go on")
	}
}

func TestCallTest(t *testing.T) {
	c := newCalls(t, "engine_calls_test", both)
	_, err := c.db.StartCallTest(c.ctx, c.list.ID, sam, c.now)
	c.must(err)
	c.pass(10 * time.Second)
	c.want("Sam", c.to(sam), "This is a test")
	c.want("Jo", c.to(jo))
	c.sim.Write(sam, our, "1")
	c.pass(time.Minute)
	c.want("Sam", c.to(sam), "This is a test", "The test worked")
	if r := c.run(); r.State != store.RunTaken || r.EndedAt == nil {
		t.Errorf("%+v", r)
	}
}

func TestCallListCheck(t *testing.T) {
	for in, want := range map[string]string{
		`{}`: "1 to 20 people",
		`{"people":[{"name":"Jo","phone":"9025550101","text":true}]}`: "country code",
		`{"people":[{"name":"Jo","phone":"+19025550101"}]}`:           "choose a text message",
		`{"people":[` + both + `],"wait":"5s"}`:                       "1 minute",
	} {
		if _, err := DecodeCallList(json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", in, err)
		}
	}
}
