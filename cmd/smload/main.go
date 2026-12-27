// Command smload measures how much one SignalsMesh install can take. It
// creates its own workspaces and devices, connects every device over MQTT
// and raises the message rate step by step until the server falls behind.
//
// Never point it at an install that matters: it fills the database.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const usage = `smload: load test a SignalsMesh server you can throw away.

  smload setup --server URL --token TOKEN [--workspaces 1] [--devices 1000] [--groups 100] [--prefix load] [-o load.json]
      create workspaces and devices (labels load=<prefix> and group=1, 2, ...) and save their tokens
  smload run -f load.json [--mqtt host:1883,...] [--rates 250,500,1000] [--step 15s] [--streams 3] [--subscribe]
      connect every device, then send at each rate (messages per second) in turn
      and stop after the first one the server cannot keep up with
  smload engine -f load.json --token TOKEN [--mqtt host:1883,...] [--flows 100] [--rules 100] [--changes 20000]
      create flows, alarm rules and a calculation, and measure how often each flow runs,
      how long an alarm takes and how many changes per second are worked out

With several servers on one database, --mqtt lists the address of each one.
`

// state is what setup leaves for run.
type state struct {
	Server     string   `json:"server"`
	Prefix     string   `json:"prefix"`
	Workspaces []string `json:"workspaces"`
	Devices    []device `json:"devices"`
}

type device struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	Workspace string `json:"workspace,omitempty"`
	Group     int    `json:"group,omitempty"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "setup":
		err = setup(os.Args[2:])
	case "run":
		err = run(os.Args[2:])
	case "engine":
		err = engine(os.Args[2:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "smload:", err)
		os.Exit(1)
	}
}

func post(url, token, contentType string, body []byte, out any) error {
	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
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
		return fmt.Errorf("%s: %s", res.Status, bytes.TrimSpace(b))
	}
	return json.Unmarshal(b, out)
}

func setup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	server := fs.String("server", "http://localhost:8080", "server address")
	token := fs.String("token", os.Getenv("SIGNALSMESH_TOKEN"), "API token of an install admin")
	workspaces := fs.Int("workspaces", 1, "top-level workspaces to spread the devices over")
	devices := fs.Int("devices", 1000, "devices in all")
	groups := fs.Int("groups", 100, "groups the devices of each workspace are divided into, by the label group")
	prefix := fs.String("prefix", "load", "start of every name")
	out := fs.String("o", "load.json", "file for the device tokens")
	_ = fs.Parse(args)
	if *workspaces < 1 || *devices < *workspaces || *groups < 1 {
		return errors.New("need at least one workspace, one group and one device in each workspace")
	}
	st := state{Server: strings.TrimRight(*server, "/"), Prefix: *prefix}
	for w := range *workspaces {
		slug := fmt.Sprintf("%s-%d", *prefix, w+1)
		var ws struct{ ID string }
		in, _ := json.Marshal(map[string]string{"name": slug, "slug": slug})
		if err := post(st.Server+"/api/v1/workspaces", *token, "application/json", in, &ws); err != nil {
			return fmt.Errorf("workspace %s: %w", slug, err)
		}
		st.Workspaces = append(st.Workspaces, ws.ID)
		n := *devices / *workspaces
		if w < *devices%*workspaces {
			n++
		}
		for from := 0; from < n; from += 5000 { // the most one import takes
			var csv bytes.Buffer
			csv.WriteString("name,label:load,label:group\n")
			for i := from; i < min(from+5000, n); i++ {
				fmt.Fprintf(&csv, "%s-%05d,%s,%d\n", slug, i+1, *prefix, i%*groups+1)
			}
			var res struct{ Created []device }
			if err := post(st.Server+"/api/v1/devices/import?workspace="+ws.ID, *token, "text/csv", csv.Bytes(), &res); err != nil {
				return fmt.Errorf("devices of %s: %w", slug, err)
			}
			for i, d := range res.Created {
				d.Workspace, d.Group = ws.ID, (from+i)%*groups+1
				st.Devices = append(st.Devices, d)
			}
		}
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	fmt.Printf("%d devices in %d workspaces, saved to %s\n", len(st.Devices), len(st.Workspaces), *out)
	return os.WriteFile(*out, b, 0o600)
}

// results collects acknowledgement times from every connection.
type results struct {
	mu   sync.Mutex
	lat  []time.Duration
	late int // answered after the step's sending time was over
	end  time.Time
}

func (r *results) add(d time.Duration) {
	now := time.Now()
	r.mu.Lock()
	r.lat = append(r.lat, d)
	if now.After(r.end) {
		r.late++
	}
	r.mu.Unlock()
}

func (r *results) reset(end time.Time) {
	r.mu.Lock()
	r.lat, r.late, r.end = nil, 0, end
	r.mu.Unlock()
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[min(int(p*float64(len(sorted))), len(sorted)-1)].Round(100 * time.Microsecond)
}

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	file := fs.String("f", "load.json", "file written by setup")
	addr := fs.String("mqtt", "localhost:1883", "MQTT address, or one for each server with commas between")
	rates := fs.String("rates", "250,500,1000,2000,4000,8000", "messages per second, one step each")
	step := fs.Duration("step", 15*time.Second, "length of a step")
	streams := fs.Int("streams", 3, "values in each message")
	subscribe := fs.Bool("subscribe", false, "also listen for commands and attributes, as real devices do")
	limit := fs.Duration("max-p95", 2*time.Second, "a step fails when 5% of answers take longer than this")
	sources := fs.Int("source-ips", 1, "spread connections over this many 127.0.0.x addresses, for more than 28,000 to a local server")
	_ = fs.Parse(args)
	var steps []int
	for _, s := range strings.Split(*rates, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 1 {
			return fmt.Errorf("bad rate %q", s)
		}
		steps = append(steps, n)
	}
	st, err := load(*file)
	if err != nil {
		return err
	}
	res := &results{}
	conns, err := connect(st, strings.Split(*addr, ","), *sources, *subscribe, res)
	if err != nil {
		return err
	}
	conns = slices.DeleteFunc(conns, func(c *conn) bool { return c == nil })
	rand.Shuffle(len(conns), func(i, j int) { conns[i], conns[j] = conns[j], conns[i] })

	fmt.Printf("%10s %10s %10s %9s %9s %9s %10s\n", "sent/s", "stored/s", "values/s", "p50", "p95", "p99", "no answer")
	next := 0
	for _, rate := range steps {
		end := time.Now().Add(*step)
		res.reset(end)
		sent, errs := send(conns, &next, rate, *step, *streams)
		time.Sleep(time.Until(end.Add(*limit + time.Second)))
		lost := 0
		for _, c := range conns {
			lost += c.forget()
		}
		res.mu.Lock()
		lat, late := slices.Clone(res.lat), res.late
		res.mu.Unlock()
		slices.Sort(lat)
		secs := step.Seconds()
		stored := float64(len(lat)-late) / secs
		p95 := percentile(lat, .95)
		fmt.Printf("%10.0f %10.0f %10.0f %9s %9s %9s %10d\n", float64(sent)/secs, stored, stored*float64(*streams),
			percentile(lat, .5), p95, percentile(lat, .99), lost)
		if errs > 0 {
			fmt.Printf("%d messages could not be sent: connections closed\n", errs)
		}
		if float64(sent) < .95*float64(rate)*secs {
			fmt.Println("this computer could not send that fast, so the server's limit was not reached")
			return nil
		}
		if lost > 0 || errs > 0 || p95 > *limit || stored < .95*float64(sent)/secs {
			fmt.Printf("the server fell behind at %d messages per second\n", rate)
			return nil
		}
	}
	return nil
}

func load(file string) (state, error) {
	var st state
	b, err := os.ReadFile(file)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, err
	}
	if len(st.Devices) == 0 {
		return st, errors.New("no devices in " + file)
	}
	return st, nil
}

// connect opens a connection for every device, spread over the servers. One
// that could not be opened is nil.
func connect(st state, addrs []string, sources int, subscribe bool, res *results) ([]*conn, error) {
	conns := make([]*conn, len(st.Devices))
	began := time.Now()
	var failed atomic.Int64
	var firstErr atomic.Value
	each(len(conns), 64, func(i int) {
		d := &net.Dialer{Timeout: 30 * time.Second}
		if sources > 1 {
			d.LocalAddr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, byte(1+i%sources))}
		}
		c, r, err := dial(d, addrs[i%len(addrs)], st.Devices[i].ID, st.Devices[i].Token)
		if err == nil && subscribe {
			if err = c.subscribe("sm/v1/commands/" + st.Devices[i].ID); err == nil {
				err = c.subscribe("sm/v1/attributes/" + st.Devices[i].ID)
			}
		}
		if err != nil {
			failed.Add(1)
			firstErr.CompareAndSwap(nil, err.Error())
			return
		}
		conns[i] = c
		go c.read(r, res.add)
	})
	n := len(conns) - int(failed.Load())
	took := time.Since(began)
	fmt.Printf("%d devices connected in %s (%.0f per second)\n", n, took.Round(100*time.Millisecond), float64(n)/took.Seconds())
	if n := failed.Load(); n > 0 {
		fmt.Printf("%d devices could not connect: %v\n", n, firstErr.Load())
	}
	if n == 0 {
		return nil, errors.New("nothing connected")
	}
	return conns, nil
}

// each calls f for 0 to n-1 from a number of workers.
func each(n, workers int, f func(int)) {
	var i atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				k := int(i.Add(1)) - 1
				if k >= n {
					return
				}
				f(k)
			}
		})
	}
	wg.Wait()
}

// send publishes at a steady rate whether or not the server answers, the
// way devices do, taking the connections in turn.
func send(conns []*conn, next *int, rate int, d time.Duration, streams int) (sent, errs int64) {
	start := time.Now()
	total := int(float64(rate) * d.Seconds())
	jobs := make(chan *conn, 1024)
	var ok, bad atomic.Int64
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			for c := range jobs {
				if err := c.publish("sm/v1/streams", sample(streams)); err != nil {
					bad.Add(1)
				} else {
					ok.Add(1)
				}
			}
		})
	}
	for n := 0; n < total && time.Since(start) < d; {
		due := min(int(time.Since(start).Seconds()*float64(rate))+1, total)
		for ; n < due; n++ {
			jobs <- conns[*next%len(conns)]
			*next++
		}
		time.Sleep(time.Millisecond)
	}
	close(jobs)
	wg.Wait()
	return ok.Load(), bad.Load()
}

var names = []string{"temperature", "humidity", "battery"}

func sample(streams int) []byte {
	b := []byte{'{'}
	for i := range streams {
		if i > 0 {
			b = append(b, ',')
		}
		name := "value" + strconv.Itoa(i)
		if i < len(names) {
			name = names[i]
		}
		b = strconv.AppendQuote(b, name)
		b = append(b, ':')
		b = strconv.AppendFloat(b, 20+rand.Float64()*10, 'f', 2, 64)
	}
	return append(b, '}')
}
