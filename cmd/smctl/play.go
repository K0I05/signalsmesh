package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/building"
)

// stage is a made-up place with its things, and what they send over time.
type stage struct {
	mark      string // label of all its things: mark=simulated
	place     string // the thing that goes on the map
	things    []townThing
	relations [][4]string // from, kind, to and what flows
	play      func(time.Time) map[string]map[string]any
	history   time.Duration           // sent first
	step      time.Duration           // between the readings of history
	past      map[string]func() []any // more readings of a device to send first
	say       string                  // once it is set up

	// Of devices in old that are new to the workspace, so many days before
	// history are sent too, a reading every half hour.
	old     []string
	oldStep func(name string, t time.Time) time.Duration // half an hour if nil
	oldDays int
	// setups are server attributes for things that have none of that name.
	setups func(ids map[string]string) map[string]map[string]any
	// floors are those of buildings that have none.
	floors func(ids map[string]string) map[string][]playFloor
	// tenants are those of buildings that have none.
	tenants func(ids map[string]string) map[string][]building.Tenant
	// Devices in takes get write commands, which set carries out.
	takes []string
	set   func(name, stream string, value json.RawMessage, t time.Time) error
}

func with(m map[string]string, k, v string) map[string]string {
	m = maps.Clone(m)
	m[k] = v
	return m
}

// playFloor is a floor of a made-up building with its drawing, a PNG.
type playFloor struct {
	floor   building.Floor
	drawing []byte
}

// unfinished is a label of new things until everything about them is sent, so
// that a run after one that was stopped halfway does the rest.
const unfinished = "setup"

// playPlace sets up a stage in a workspace and plays it until Ctrl-C.
func playPlace(c *client, slug string, s stage, place map[string]any, every time.Duration, count int, stdout io.Writer) error {
	ws, err := c.workspaceID(slug)
	if err != nil {
		return err
	}
	send := func(method, path, auth string, in, out any) error {
		body, err := json.Marshal(in)
		if err != nil {
			return err
		}
		b, err := c.call(method, path, auth, bytes.NewReader(body), "application/json")
		if err != nil || out == nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	// What an earlier run made is used again.
	ids, had := map[string]string{}, map[string]bool{}
	for _, list := range []string{"/api/v1/devices?label=" + s.mark + "%3Dsimulated", "/api/v1/assets?label=" + s.mark + "%3Dsimulated"} {
		var have struct {
			Items []struct {
				ID, Name, OwnerWorkspace string
				Labels                   map[string]string
			}
		}
		if err := c.getJSON(list, &have); err != nil {
			return err
		}
		for _, x := range have.Items {
			if x.OwnerWorkspace == ws {
				ids[x.Name] = x.ID
				had[x.Name] = x.Labels[unfinished] == ""
			}
		}
	}
	tokens := map[string]string{}
	for _, t := range s.things {
		t.labels[s.mark] = "simulated"
		in := map[string]any{"workspaceId": ws, "name": t.name, "labels": with(t.labels, unfinished, "unfinished")}
		switch id := ids[t.name]; {
		case t.device && id != "":
			var got struct{ Token string }
			if err = send("POST", "/api/v1/devices/"+id+"/token", "", struct{}{}, &got); err == nil {
				tokens[t.name] = got.Token
			}
		case t.device:
			var made struct {
				Device struct{ ID string }
				Token  string
			}
			err = send("POST", "/api/v1/devices", "", in, &made)
			ids[t.name], tokens[t.name] = made.Device.ID, made.Token
		case id == "":
			var made struct{ ID string }
			err = send("POST", "/api/v1/assets", "", in, &made)
			ids[t.name] = made.ID
		}
		if err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
	}
	if place != nil {
		if err := send("PUT", "/api/v1/resources/"+ids[s.place]+"/attributes/server", "", place, nil); err != nil {
			return err
		}
	}
	for _, r := range s.relations {
		// Later runs leave them as they were set up since.
		if !had[r[0]] || !had[r[2]] {
			err := send("POST", "/api/v1/relations", "", map[string]any{"from": ids[r[0]], "kind": r[1], "to": ids[r[2]], "medium": r[3]}, nil)
			var there *apiError
			if err != nil && !(errors.As(err, &there) && there.Status == http.StatusConflict) {
				return fmt.Errorf("%s %s %s: %w", r[0], r[1], r[2], err)
			}
		}
	}

	now := time.Now()
	sample := func(name string, t time.Time) map[string]any {
		return map[string]any{"ts": t.UnixMilli(), "values": s.play(t)[name]}
	}
	step := s.oldStep
	if step == nil {
		step = func(string, time.Time) time.Duration { return 30 * time.Minute }
	}
	for _, name := range s.old {
		if had[name] {
			continue
		}
		var batch []any
		end := now.Add(-s.history).Truncate(s.step)
		for t := end.AddDate(0, 0, -s.oldDays).Truncate(30 * time.Minute); t.Before(end); t = t.Add(step(name, t)) {
			batch = append(batch, sample(name, t))
		}
		for part := range slices.Chunk(batch, 500) {
			if err := send("POST", "/api/v1/ingest", "Device "+tokens[name], part, nil); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	for name, token := range tokens {
		var batch []any
		if f := s.past[name]; f != nil {
			batch = f()
		}
		for t := now.Add(-s.history).Truncate(s.step); t.Before(now); t = t.Add(s.step) {
			batch = append(batch, sample(name, t))
		}
		if err := send("POST", "/api/v1/ingest", "Device "+token, batch, nil); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	// Last, as the server works out the past of a building once.
	if s.setups != nil {
		for name, values := range s.setups(ids) {
			var have struct{ Items []struct{ Key string } }
			path := "/api/v1/resources/" + ids[name] + "/attributes"
			if err := c.getJSON(path+"?scope=server", &have); err != nil {
				return err
			}
			for _, a := range have.Items {
				delete(values, a.Key)
			}
			if len(values) > 0 {
				if err := send("PUT", path+"/server", "", values, nil); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
			}
		}
	}
	if s.floors != nil {
		for name, floors := range s.floors(ids) {
			var have struct{ Items []any }
			path := "/api/v1/buildings/" + ids[name] + "/floors"
			if err := c.getJSON(path, &have); err != nil {
				return err
			}
			if len(have.Items) > 0 {
				continue
			}
			for _, f := range floors {
				var made struct{ ID string }
				if err := send("POST", path, "", f.floor, &made); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				if _, err := c.call("PUT", path+"/"+made.ID+"/picture", "", bytes.NewReader(f.drawing), "image/png"); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
			}
		}
	}
	if s.tenants != nil {
		for name, tenants := range s.tenants(ids) {
			var have struct {
				Items   []any
				CanEdit bool
			}
			path := "/api/v1/buildings/" + ids[name] + "/tenants"
			if err := c.getJSON(path, &have); err != nil {
				return err
			}
			if len(have.Items) > 0 {
				continue
			}
			if !have.CanEdit {
				fmt.Fprintln(stdout, name+" gets no tenants: only an admin of the workspace can add them.")
				continue
			}
			for _, t := range tenants {
				if err := send("POST", path, "", t, nil); err != nil {
					return fmt.Errorf("%s: %w", t.Name, err)
				}
			}
		}
	}
	for _, t := range s.things {
		if !had[t.name] {
			if err := send("PATCH", "/api/v1/devices/"+ids[t.name], "", map[string]any{"labels": t.labels}, nil); err != nil {
				return fmt.Errorf("%s: %w", t.name, err)
			}
		}
	}
	fmt.Fprint(stdout, s.say)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	obey := func(name string, t time.Time) error {
		auth := "Device " + tokens[name]
		b, err := c.call("GET", "/api/v1/device/commands", auth, nil, "")
		var got struct {
			Items []struct {
				ID     string
				Name   string
				Params struct {
					Stream string
					Value  json.RawMessage
				}
			}
		}
		if err == nil {
			err = json.Unmarshal(b, &got)
		}
		if err != nil {
			return err
		}
		for _, x := range got.Items {
			answer := map[string]any{"ok": true}
			if x.Name != "write" || x.Params.Value == nil {
				answer = map[string]any{"ok": false, "error": "it only takes values to write"}
			} else if err := s.set(name, x.Params.Stream, x.Params.Value, t); err != nil {
				answer = map[string]any{"ok": false, "error": err.Error()}
			} else {
				fmt.Fprintf(stdout, "%s: %s is set to %s\n", name, x.Params.Stream, x.Params.Value)
			}
			if err := send("POST", "/api/v1/device/commands/"+x.ID, auth, answer, nil); err != nil {
				return err
			}
		}
		return nil
	}
	for n := 1; ; n++ {
		t := time.Now()
		for _, name := range s.takes {
			if err := obey(name, t); err != nil {
				fmt.Fprintln(stdout, "no commands:", err)
				break
			}
		}
		for name, token := range tokens {
			if err := send("POST", "/api/v1/ingest", "Device "+token, sample(name, t), nil); err != nil {
				fmt.Fprintln(stdout, "not sent:", err) // the server may be back soon
				break
			}
		}
		if count > 0 && n >= count {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
