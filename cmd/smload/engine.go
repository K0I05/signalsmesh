package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	tripLimit = 500
	tripValue = 1000
)

func get(url, token string, out any) error {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s: %s", res.Status, b)
	}
	return json.Unmarshal(b, out)
}

// engine measures what servers do with data after storing it.
func engine(args []string) error {
	fs := flag.NewFlagSet("engine", flag.ExitOnError)
	file := fs.String("f", "load.json", "file written by setup")
	token := fs.String("token", os.Getenv("SIGNALSMESH_TOKEN"), "API token of an install admin")
	server := fs.String("server", "", "address of the server to ask; the one of setup if left out")
	addr := fs.String("mqtt", "localhost:1883", "MQTT address, or one for each server with commas between")
	flows := fs.Int("flows", 100, "flows, each over one group of devices")
	rules := fs.Int("rules", 100, "alarm rules, each over one group of devices")
	rate := fs.Int("rate", 500, "messages per second while flows and alarms are measured")
	length := fs.Duration("time", 20*time.Second, "how long to watch the flows")
	changes := fs.Int("changes", 20000, "messages for the calculation to work through; 0 leaves it out")
	_ = fs.Parse(args)
	st, err := load(*file)
	if err != nil {
		return err
	}
	if *server == "" {
		*server = st.Server
	}
	api := strings.TrimRight(*server, "/") + "/api/v1"
	groups := map[string][]int{} // devices by workspace and group
	most := 0
	for i, d := range st.Devices {
		if d.Group == 0 {
			return errors.New(*file + " was made by an older smload; run setup again")
		}
		k := d.Workspace + "/" + strconv.Itoa(d.Group)
		groups[k] = append(groups[k], i)
		most = max(most, d.Group)
	}
	place := func(i int) (ws string, group int) {
		return st.Workspaces[i%len(st.Workspaces)], i/len(st.Workspaces)%most + 1
	}
	create := func(ws, kind, name string, spec any) (string, error) {
		in, _ := json.Marshal(map[string]any{"name": name, "spec": spec})
		var out struct{ ID string }
		err := post(api+"/workspaces/"+ws+"/"+kind, *token, "application/json", in, &out)
		if err != nil {
			err = fmt.Errorf("%s: %w", name, err)
		}
		return out.ID, err
	}
	run := strconv.FormatInt(time.Now().Unix(), 36) // so that it can be run again
	for i := range *flows {
		ws, group := place(i)
		if _, err := create(ws, "flows", fmt.Sprintf("load %s flow %d", run, i+1), map[string]any{
			"source":    map[string]any{"labels": map[string]string{"group": strconv.Itoa(group)}, "stream": "temperature"},
			"aggregate": map[string]any{"fn": "avg", "window": "10s", "grace": "1s"},
			"output":    map[string]any{"stream": fmt.Sprintf("avg_%s_%d", run, i+1)},
		}); err != nil {
			return err
		}
	}
	trips := map[string]trip{} // by rule ID
	for i := range *rules {
		ws, group := place(i)
		devs := groups[ws+"/"+strconv.Itoa(group)]
		if len(devs) == 0 {
			return errors.New("more groups than devices")
		}
		id, err := create(ws, "alarm-rules", fmt.Sprintf("load %s rule %d", run, i+1), map[string]any{
			"source":    map[string]any{"labels": map[string]string{"group": strconv.Itoa(group)}, "stream": tripStream(run, i)},
			"condition": map[string]any{"op": "gt", "value": tripLimit}})
		if err != nil {
			return err
		}
		trips[id] = trip{device: devs[i/len(st.Workspaces)/most%len(devs)], stream: tripStream(run, i)}
	}
	conns, err := connect(st, strings.Split(*addr, ","), 1, false, &results{end: time.Now().Add(time.Hour)})
	if err != nil {
		return err
	}
	up := slices.DeleteFunc(slices.Clone(conns), func(c *conn) bool { return c == nil })
	if len(up) < len(conns) {
		return errors.New("not every device is connected")
	}

	background := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		defer close(background)
		for next := 0; ; {
			select {
			case <-stop:
				return
			default:
				send(up, &next, *rate, time.Second, 3)
			}
		}
	}()
	if *flows > 0 {
		time.Sleep(3 * time.Second)
		if err := watchFlows(api, *token, st.Workspaces, "load "+run+" ", *flows, *length); err != nil {
			return err
		}
	}
	if *rules > 0 {
		if err := tripRules(api, *token, st.Workspaces, conns, trips, *length); err != nil {
			return err
		}
	}
	close(stop)
	<-background
	if *changes == 0 {
		return nil
	}
	for _, ws := range st.Workspaces {
		if _, err := create(ws, "calculations", "load "+run, map[string]any{
			"source":  map[string]any{"labels": map[string]string{"load": st.Prefix}},
			"outputs": []map[string]any{{"stream": "fahrenheit", "expr": "temperature * 1.8 + 32"}}}); err != nil {
			return err
		}
	}
	return drain(api, *token, st.Workspaces, up, *changes)
}

// watchFlows counts how often each flow runs.
func watchFlows(api, token string, workspaces []string, prefix string, n int, d time.Duration) error {
	last, runs := map[string]string{}, 0
	began := time.Now()
	for time.Since(began) < d {
		for _, ws := range workspaces {
			var list struct {
				Items []struct{ ID, Name, LastRunAt, LastError string }
			}
			if err := get(api+"/workspaces/"+ws+"/flows", token, &list); err != nil {
				return err
			}
			for _, f := range list.Items {
				if !strings.HasPrefix(f.Name, prefix) {
					continue
				}
				if f.LastError != "" {
					return fmt.Errorf("%s: %s", f.Name, f.LastError)
				}
				if old, seen := last[f.ID]; seen && old != f.LastRunAt {
					runs++
				}
				last[f.ID] = f.LastRunAt
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	perSecond := float64(runs) / time.Since(began).Seconds()
	fmt.Printf("flows: %.0f runs per second, so each of the %d ran every %.1f s\n", perSecond, n, float64(n)/perSecond)
	return nil
}

// trip is a device going over the limit of a rule.
type trip struct {
	rule, stream string
	device       int
	at           time.Duration
}

func tripStream(run string, rule int) string { return "trip_" + run + "_" + strconv.Itoa(rule+1) }

// tripRules sends one device of each rule over the limit, spread over some
// seconds, and measures how long the alarm takes.
func tripRules(api, token string, workspaces []string, conns []*conn, rules map[string]trip, d time.Duration) error {
	var trips []trip
	for id, t := range rules {
		t.rule, t.at = id, rand.N(d/2)
		trips = append(trips, t)
	}
	slices.SortFunc(trips, func(a, b trip) int { return int(a.at - b.at) })
	sent := map[string]time.Time{}
	var took []time.Duration
	began := time.Now()
	raised := map[string]bool{}
	for next := 0; len(raised) < len(rules) && time.Since(began) < 4*d; {
		for ; next < len(trips) && trips[next].at <= time.Since(began); next++ {
			t := trips[next]
			sent[t.rule] = time.Now()
			if err := conns[t.device].publish("sm/v1/streams", fmt.Appendf(nil, `{"%s":%d}`, t.stream, tripValue)); err != nil {
				return err
			}
		}
		for _, ws := range workspaces {
			var list struct{ Items []struct{ RuleID string } }
			if err := get(api+"/workspaces/"+ws+"/alarms?open=true&limit=1000", token, &list); err != nil {
				return err
			}
			for _, a := range list.Items {
				if at, ok := sent[a.RuleID]; ok && !raised[a.RuleID] {
					raised[a.RuleID] = true
					took = append(took, time.Since(at))
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	slices.Sort(took)
	fmt.Printf("alarms: %d of %d raised, half within %s, 95%% within %s, the last after %s\n", len(took), len(rules),
		percentile(took, .5), percentile(took, .95), percentile(took, 1))
	return nil
}

// drain sends messages as fast as they are taken and waits until every one
// is worked out.
func drain(api, token string, workspaces []string, conns []*conn, n int) error {
	began := time.Now()
	next := 0
	const rate = 4000
	sent, errs := send(conns, &next, rate, time.Duration(n)*time.Second/rate, 3)
	if errs > 0 {
		return errors.New("connections closed")
	}
	stored := time.Since(began)
	for {
		waiting := 0
		for _, ws := range workspaces {
			var p struct{ Waiting int }
			if err := get(api+"/workspaces/"+ws+"/processing", token, &p); err != nil {
				return err
			}
			waiting += p.Waiting
		}
		lost := 0
		for _, c := range conns {
			lost += c.waiting()
		}
		if waiting == 0 && lost == 0 {
			break
		}
		if time.Since(began) > 10*time.Minute {
			return fmt.Errorf("%d changes still wait after 10 minutes", waiting)
		}
		time.Sleep(100 * time.Millisecond)
	}
	took := time.Since(began)
	fmt.Printf("calculations: %d changes sent in %s and worked out in %s, %.0f per second\n", sent,
		stored.Round(100*time.Millisecond), took.Round(100*time.Millisecond), float64(sent)/took.Seconds())
	return nil
}
