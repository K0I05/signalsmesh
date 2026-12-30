package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"time"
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
	oldDays int
	// setups are server attributes for things that have none of that name.
	setups func(ids map[string]string) map[string]map[string]any
}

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
	ids := map[string]string{}
	for _, list := range []string{"/api/v1/devices?label=" + s.mark + "%3Dsimulated", "/api/v1/assets?label=" + s.mark + "%3Dsimulated"} {
		var have struct {
			Items []struct{ ID, Name, OwnerWorkspace string }
		}
		if err := c.getJSON(list, &have); err != nil {
			return err
		}
		for _, x := range have.Items {
			if x.OwnerWorkspace == ws {
				ids[x.Name] = x.ID
			}
		}
	}
	had := maps.Clone(ids)
	tokens := map[string]string{}
	for _, t := range s.things {
		t.labels[s.mark] = "simulated"
		in := map[string]any{"workspaceId": ws, "name": t.name, "labels": t.labels}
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
		if had[r[0]] == "" || had[r[2]] == "" {
			if err := send("POST", "/api/v1/relations", "", map[string]any{"from": ids[r[0]], "kind": r[1], "to": ids[r[2]], "medium": r[3]}, nil); err != nil {
				return fmt.Errorf("%s %s %s: %w", r[0], r[1], r[2], err)
			}
		}
	}

	now := time.Now()
	sample := func(name string, t time.Time) map[string]any {
		return map[string]any{"ts": t.UnixMilli(), "values": s.play(t)[name]}
	}
	for _, name := range s.old {
		if had[name] != "" {
			continue
		}
		var batch []any
		end := now.Add(-s.history).Truncate(s.step)
		for t := end.AddDate(0, 0, -s.oldDays).Truncate(30 * time.Minute); t.Before(end); t = t.Add(30 * time.Minute) {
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
	fmt.Fprint(stdout, s.say)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for n := 1; ; n++ {
		t := time.Now()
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
