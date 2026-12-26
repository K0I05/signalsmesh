package simagent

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
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

//go:embed common.css
var commonCSS []byte

//go:embed common.js
var commonJS []byte

// Action is something a person does to a simulated device, or that befalls
// it.
type Action struct {
	Do    string `json:"do"`
	On    bool   `json:"on"`
	Value int    `json:"value"`
	Index int    `json:"index"` // which part, from 1
	Text  string `json:"text"`
}

// Within checks an action's value.
func (a Action) Within(low, high int) error {
	if a.Value < low || a.Value > high {
		return fmt.Errorf("the value must be %d to %d", low, high)
	}
	return nil
}

// Device is a simulated device. State and Act are called while its agent's
// Mu is held.
type Device interface {
	Agent() *Agent
	Name() string
	State() any
	Act(Action) error
}

// Link is how well the device talks, which every device's state has.
type Link struct {
	Communicating bool `json:"communicating"`
	Loss          int  `json:"loss"` // percent
	DelayMS       int  `json:"delayMs"`
}

func (a *Agent) Link() Link {
	return Link{!a.silent, a.loss, int(a.delay / time.Millisecond)}
}

// Do carries out an action. These are for any device:
// communications (on: working), loss (percent), delay (ms).
func Do(d Device, act Action) error {
	a := d.Agent()
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Update()
	var err error
	switch act.Do {
	case "communications":
		a.silent = !act.On
	case "loss":
		if err = act.Within(0, 100); err == nil {
			a.loss = act.Value
		}
	case "delay":
		if err = act.Within(0, 60000); err == nil {
			a.delay = time.Duration(act.Value) * time.Millisecond
		}
	default:
		err = d.Act(act)
	}
	a.Update()
	return err
}

// State is what the device's page shows.
func State(d Device) any {
	a := d.Agent()
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Update()
	return d.State()
}

// Web serves a page that shows the devices and breaks them on request. With
// localOnly it answers only requests addressed to this computer, so that a
// web site can't reach it by pointing a name of its own here.
func Web(page []byte, devices []Device, addresses []string, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	file := func(path, kind string, b []byte) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", kind+"; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
			w.Write(b)
		})
	}
	file("/{$}", "text/html", page)
	file("/common.css", "text/css", commonCSS)
	file("/common.js", "text/javascript", commonJS)
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, r *http.Request) {
		type entry struct {
			Name    string `json:"name"`
			Address string `json:"address"`
		}
		list := []entry{}
		for i, d := range devices {
			list = append(list, entry{d.Name(), addresses[i]})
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
			reply(w, State(d))
		}
	})
	mux.HandleFunc("GET /api/devices/{n}/events", func(w http.ResponseWriter, r *http.Request) {
		if d := device(w, r); d != nil {
			stream(w, r, d)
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
			err = Do(d, a)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, State(d))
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

// stream sends the state when it changes, and new exchanges, as server-sent
// events.
func stream(w http.ResponseWriter, r *http.Request, d Device) {
	out := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	a, seq, last := d.Agent(), 0, ""
	for {
		a.Mu.Lock()
		a.Update()
		log := []Exchange{}
		for _, e := range a.log {
			if e.Seq > seq {
				log = append(log, e)
			}
		}
		state, _ := json.Marshal(d.State())
		a.Mu.Unlock()
		msg := map[string]any{}
		if len(log) > 0 {
			msg["log"], seq = log, log[len(log)-1].Seq
		}
		if string(state) != last {
			msg["state"], last = json.RawMessage(state), string(state)
		}
		if len(msg) > 0 {
			b, _ := json.Marshal(msg)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil || out.Flush() != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

// Options says where simulated devices answer.
type Options struct {
	Listen string // UDP address of the first one
	Web    string // address of the page; empty for none
	Count  int    // how many devices, on ports one after another
	What   string // such as "simulated lighting controller"
	Page   []byte
}

// Run serves devices until the program is interrupted. Make gets the number
// of a device, from 1.
func Run(o Options, make func(n int) (Device, error)) error {
	if o.Count < 1 || o.Count > 5000 {
		return errors.New("count must be 1 to 5000")
	}
	host, port, err := net.SplitHostPort(o.Listen)
	if err != nil {
		return err
	}
	first, err := strconv.Atoi(port)
	if err != nil || first < 1 || first+o.Count-1 > 65535 {
		return fmt.Errorf("not enough ports from %q on", port)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var devices []Device
	var addresses []string
	for i := range o.Count {
		d, err := make(i + 1)
		if err != nil {
			return err
		}
		conn, err := net.ListenPacket("udp", net.JoinHostPort(host, strconv.Itoa(first+i)))
		if err != nil {
			return err
		}
		go d.Agent().Serve(ctx, conn)
		devices, addresses = append(devices, d), append(addresses, conn.LocalAddr().String())
	}
	if o.Count == 1 {
		fmt.Printf("%s on UDP %s\n", o.What, addresses[0])
	} else {
		fmt.Printf("%d times: %s, on UDP %s to %s\n", o.Count, o.What, addresses[0], addresses[o.Count-1])
	}
	if o.Web == "" {
		<-ctx.Done()
		return nil
	}
	l, err := net.Listen("tcp", o.Web)
	if err != nil {
		return err
	}
	local := l.Addr().(*net.TCPAddr).IP.IsLoopback()
	fmt.Printf("web page on http://%s (Ctrl-C to stop)\n", o.Web)
	srv := &http.Server{Handler: Web(o.Page, devices, addresses, local), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
