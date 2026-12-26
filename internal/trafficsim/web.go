package trafficsim

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"
)

// Device is a simulated device.
type Device interface {
	Serve(ctx context.Context, conn net.PacketConn) error
	State() State
	Do(Action) error
	SetClock(now func() time.Time)
}

// State describes a device to the web page, which knows nothing of the
// kinds there are: what to show, and what can be changed.
type State struct {
	Name     string      `json:"name"`
	Title    string      `json:"title"`
	Clock    string      `json:"clock"`
	Lights   []Light     `json:"lights"`
	Facts    [][2]string `json:"facts"`
	Tables   []Table     `json:"tables"`
	Controls []Control   `json:"controls"`
	Log      []Exchange  `json:"log"`
}

// Light is something to see from afar: a zone with a vehicle on it, a
// signal, an output.
type Light struct {
	Label string `json:"label"`
	Color string `json:"color"` // off, on, red, yellow or green
	Text  string `json:"text"`
}

// Table is a table to show.
type Table struct {
	Title string     `json:"title"`
	Head  []string   `json:"head"`
	Rows  [][]string `json:"rows"`
}

// Control is something that a person can change, by sending the action Do.
type Control struct {
	Group   string   `json:"group"`
	Label   string   `json:"label"`
	Do      string   `json:"do"`
	N       int      `json:"n"`
	Type    string   `json:"type"` // toggle, number, select or button
	Value   any      `json:"value"`
	Options []string `json:"options,omitempty"`
	Min     int      `json:"min"`
	Max     int      `json:"max"`
	Unit    string   `json:"unit"`
}

// Action is something a person does to the device, or that befalls it.
type Action struct {
	Do    string `json:"do"`
	N     int    `json:"n"`
	On    bool   `json:"on"`
	Value int    `json:"value"`
	Text  string `json:"text"`
}

func (d *device) state(title string) State {
	return State{Name: d.cfg.Name, Title: title, Lights: []Light{}, Facts: [][2]string{}, Tables: []Table{}, Log: slices.Clone(d.log),
		Clock: time.Unix(int64(d.local(d.clock())), 0).UTC().Format("2006-01-02 15:04:05")}
}

func laneControls(lanes []*lane) []Control {
	out := []Control{{Group: "Traffic", Label: "All lanes", Do: "traffic", Type: "select", Value: sameLevel(lanes), Options: levelNames()}}
	for i, l := range lanes {
		out = append(out, Control{Group: "Traffic", Label: fmt.Sprintf("Lane %d", i+1), Do: "traffic", N: i + 1, Type: "select", Value: l.levelName(), Options: levelNames()},
			Control{Group: "Traffic", Label: "", Do: "flow", N: i + 1, Type: "number", Value: l.Flow, Max: 2400, Unit: "vehicles/h"},
			Control{Group: "Traffic", Label: "", Do: "speed", N: i + 1, Type: "number", Value: l.Speed, Max: 200, Unit: "km/h"})
	}
	return out
}

func sameLevel(lanes []*lane) string {
	for _, l := range lanes {
		if l.levelName() != lanes[0].levelName() {
			return ""
		}
	}
	return lanes[0].levelName()
}

// doLanes carries out an action on the traffic, if it is one.
func doLanes(lanes []*lane, now time.Time, a Action) (bool, error) {
	if a.Do != "traffic" && a.Do != "flow" && a.Do != "speed" {
		return false, nil
	}
	if a.N < 0 || a.N > len(lanes) {
		return true, errors.New("no such lane")
	}
	if limit := map[string]int{"traffic": 0, "flow": 2400, "speed": 200}[a.Do]; a.Value < 0 || a.Value > limit {
		return true, fmt.Errorf("the %s is 0 to %d", a.Do, limit)
	}
	for i, l := range lanes {
		if a.N != 0 && a.N != i+1 {
			continue
		}
		switch a.Do {
		case "traffic":
			if err := l.level(now, a.Text); err != nil {
				return true, err
			}
		case "flow":
			l.set(now, a.Value, l.Speed, false)
		case "speed":
			l.set(now, l.Flow, a.Value, false)
		}
	}
	return true, nil
}

func (d *device) commonControls() []Control {
	const group = "Network and clock"
	return []Control{
		{Group: group, Label: "Answers the network", Do: "communications", Type: "toggle", Value: !d.silent},
		{Group: group, Label: "Requests lost", Do: "loss", Type: "number", Value: d.loss, Max: 100, Unit: "%"},
		{Group: group, Label: "Slow to answer", Do: "delay", Type: "number", Value: int(d.delay / time.Millisecond), Max: 60000, Unit: "ms"},
		{Group: group, Label: "Move the clock on", Do: "skip", Type: "button", Value: 1, Unit: "1 min"},
		{Group: group, Label: "", Do: "skip", Type: "button", Value: 15, Unit: "15 min"},
		{Group: group, Label: "", Do: "skip", Type: "button", Value: 60, Unit: "1 hour"},
	}
}

func (d *device) do(a Action) error {
	within := func(low, high int) error {
		if a.Value < low || a.Value > high {
			return fmt.Errorf("the value must be %d to %d", low, high)
		}
		return nil
	}
	var err error
	switch a.Do {
	case "communications":
		d.silent = !a.On
	case "loss":
		if err = within(0, 100); err == nil {
			d.loss = a.Value
		}
	case "delay":
		if err = within(0, 60000); err == nil {
			d.delay = time.Duration(a.Value) * time.Millisecond
		}
	case "skip":
		if err = within(1, 1440); err == nil {
			d.skip += time.Duration(a.Value) * time.Minute
		}
	default:
		err = fmt.Errorf("no such action: %q", a.Do)
	}
	return err
}

//go:embed page.html
var pageHTML []byte

// Web serves a page that shows the devices and breaks them on request. With
// localOnly it answers only requests addressed to this computer, so that a
// web site can't reach it by pointing a name of its own here.
func Web(devices []Device, addresses []string, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		w.Write(pageHTML)
	})
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, r *http.Request) {
		list := []map[string]string{}
		for i, d := range devices {
			list = append(list, map[string]string{"name": d.State().Name, "address": addresses[i]})
		}
		reply(w, list)
	})
	device := func(w http.ResponseWriter, r *http.Request) Device {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 1 || n > len(devices) {
			http.Error(w, "no such device", http.StatusNotFound)
			return nil
		}
		return devices[n-1]
	}
	mux.HandleFunc("GET /api/devices/{n}", func(w http.ResponseWriter, r *http.Request) {
		if d := device(w, r); d != nil {
			reply(w, d.State())
		}
	})
	mux.HandleFunc("POST /api/devices/{n}/actions", func(w http.ResponseWriter, r *http.Request) {
		d := device(w, r)
		if d == nil {
			return
		}
		var a Action
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
		if err == nil {
			err = json.Unmarshal(b, &a)
		}
		if err == nil {
			err = d.Do(a)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, d.State())
	})
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if localOnly && !isLocal(r.Host) {
			http.Error(w, "open this page by localhost or 127.0.0.1", http.StatusForbidden)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

func isLocal(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	a, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && a.IsLoopback() || host == "[::1]"
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
