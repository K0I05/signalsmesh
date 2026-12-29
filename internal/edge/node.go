package edge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/bacnet"
	"github.com/K0I05/signalsmesh/internal/onvif"
)

// Version is set at build time.
var Version = ""

func version() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				return s.Value[:7]
			}
		}
	}
	return "dev"
}

const (
	setupPath = "/api/v1/device/edge" // on the server

	reportEvery = 15 * time.Second
	hurryFor    = 2 * time.Minute // after a test, as another one often follows
	jobTime     = 50 * time.Second
	maxJobs     = 4 // at a time
	maxSetup    = 32 << 20
	maxFile     = 3 << 20 // what the server gets to see of the file
	maxResults  = 1000

	// settleTime is how long a new setup has to run before it counts as good,
	// and maxStarts how often the edge node may start with it until then.
	settleTime = 30 * time.Second
	maxStarts  = 3
)

// Run runs an edge node until ctx ends: what its configuration file has, and
// with app in there also the devices that are set up in the web app. Those run
// on their own, so that a change in the app does not disturb the others. How
// the edge node reaches the server is only in the file: nothing that is set up
// in the app can cut it off.
func Run(ctx context.Context, cfg *Config, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	main, err := New(cfg, log)
	if err != nil {
		return err
	}
	if cfg.App == nil {
		return main.Run(ctx)
	}
	n := newNode(cfg, main, log)
	main.app = n.agent
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	n.begin(ctx) // first, so that the file's agent knows what it does not read
	go func() { defer wg.Done(); n.run(ctx) }()
	err = main.Run(ctx)
	cancel()
	wg.Wait()
	return err
}

// node looks after the devices that are set up in the app.
type node struct {
	cfg  *Config
	main *Agent
	http *http.Client
	log  *slog.Logger
	path string // of the state

	mu       sync.Mutex
	cur      *Agent
	stop     func()
	setup    Setup // in use
	problems map[string]string
	problem  string // with the setup as a whole

	state   nodeState
	refused string    // a setup that is not tried again
	since   time.Time // the one in use runs

	jobs    map[string]bool
	jobsMu  sync.Mutex
	hurry   time.Time
	reports time.Time // when the last one went out
	last    []byte    // what it said, without times
	old     bool      // the server knows nothing of this

	file      []FileDevice // what the server gets to see of the file
	fileRev   string       // of that
	fileRules [][]string   // which rules use its devices
	sendFile  bool         // the server asked for it
	noFile    time.Time    // it could not be sent; not again before then
	flashing  string       // which beacons did not go off when they were taken over
}

// Setup is what the server has for an edge node.
type Setup struct {
	Revision string        `json:"revision"`
	Devices  []SetupDevice `json:"devices"`
	// Taken has the keys of the devices of the file that the app has taken
	// over, paused ones too, and their names in the app.
	Taken map[string]string `json:"taken,omitempty"`
}

// nodeState is kept on disk, so that the edge node starts without the server.
type nodeState struct {
	Good Setup `json:"good"`
	// Next is a setup that has not proved itself yet. An edge node that dies
	// of it goes back to Good.
	Next   *Setup `json:"next,omitempty"`
	Starts int    `json:"starts,omitempty"` // with Next
}

func newNode(cfg *Config, main *Agent, log *slog.Logger) *node {
	n := &node{cfg: cfg, main: main, log: log, http: main.http, path: filepath.Join(cfg.DataDir, "app", "setup.json"), jobs: map[string]bool{}}
	cfg.windUses = main.windUses
	n.readFile()
	return n
}

// readFile notes what the server gets to see of the file. Which rules use a
// device can change while it runs.
func (n *node) readFile() {
	rules := make([][]string, len(n.cfg.file))
	for i := range n.cfg.file {
		rules[i] = n.cfg.rulesOf(&n.cfg.file[i])
	}
	if n.fileRev != "" && reflect.DeepEqual(rules, n.fileRules) {
		return
	}
	n.fileRules = rules
	n.file = slices.Clone(n.cfg.file)
	for i := range n.file {
		n.file[i].Rules = rules[i]
	}
	b, _ := json.Marshal(n.file)
	if len(b) > maxFile {
		for i := range n.file {
			n.file[i].Spec, n.file[i].Reason = json.RawMessage("{}"), "the configuration file is too long to show here"
		}
		b, _ = json.Marshal(n.file)
	}
	n.fileRev = tokenKey(string(b))
}

// taken has the devices of the file that a setup takes over, by their names
// there. Those that a rule of the file uses stay.
func (n *node) taken(s Setup) map[string]string {
	out := map[string]string{}
	for key, name := range s.Taken {
		if f := n.cfg.byKey(key); f != nil && len(n.cfg.rulesOf(f)) == 0 {
			out[f.Name] = name
		}
	}
	return out
}

func (n *node) agent() *Agent {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cur
}

func (n *node) save() {
	b, _ := json.Marshal(n.state)
	if err := saveFile(n.path, b); err != nil {
		n.log.Error("could not save the setup from the app", "err", err)
	}
}

func (n *node) run(ctx context.Context) {
	defer n.halt()
	usual := n.cfg.CommandsEvery.or(5 * time.Second)
	for {
		n.settle()
		n.sync(ctx)
		wait := usual
		if time.Now().Before(n.hurry) {
			wait = min(wait, time.Second)
		} else if n.old {
			wait = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// begin starts with what was in use before.
func (n *node) begin(ctx context.Context) {
	if b, err := os.ReadFile(n.path); err == nil {
		if err := json.Unmarshal(b, &n.state); err != nil {
			n.log.Warn("could not read the setup from the app; asking the server", "err", err)
			n.state = nodeState{}
		}
	}
	use := n.state.Good
	if next := n.state.Next; next != nil {
		if n.state.Starts >= maxStarts {
			n.refused = next.Revision
			n.setProblem("The edge node kept stopping with the newest settings, so it went back to those before.")
			n.log.Error("went back to the earlier setup from the app: the newest one made the edge node stop", "revision", next.Revision)
			n.state.Next, n.state.Starts = nil, 0
		} else {
			n.state.Starts++
			use = *next
		}
		n.save()
	}
	if use.Revision == "" {
		return
	}
	if err := n.start(ctx, use); err != nil {
		n.setProblem("The edge node can't start with these settings: " + err.Error())
		n.log.Error("could not start with the setup from the app", "err", err)
	}
}

func (n *node) setProblem(text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.problem = text
}

// settle notes that a new setup is good once it has run for a while.
func (n *node) settle() {
	if n.state.Next != nil && time.Since(n.since) > settleTime {
		n.state = nodeState{Good: *n.state.Next}
		n.save()
	}
}

// start runs a setup. Nothing may run before.
func (n *node) start(ctx context.Context, s Setup) error {
	n.main.windMu.Lock() // no rule may choose a device while the app takes it
	flashing := n.main.leave(n.taken(s))
	cfg, problems := n.cfg.build(s.Devices)
	n.main.describeWinds()
	n.main.windMu.Unlock()
	a, err := New(cfg, n.log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = a.Run(ctx) // fails only when it listens, which this one does not
	}()
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cur, n.setup, n.problems, n.since = a, s, problems, time.Now()
	n.stop = func() { cancel(); <-done }
	for id, p := range problems {
		n.log.Warn("a device from the app can't be used", "device", nameIn(s, id), "err", p)
	}
	if len(flashing) > 0 {
		n.flashing = mayFlash(flashing)
	}
	n.log.Info("reading the devices from the app", "devices", len(s.Devices)-len(problems), "revision", s.Revision)
	return nil
}

func nameIn(s Setup, id string) string {
	for _, d := range s.Devices {
		if d.ID == id {
			return d.Name
		}
	}
	return id
}

// halt stops what runs.
func (n *node) halt() *Agent {
	n.mu.Lock()
	stop, a := n.stop, n.cur
	n.stop, n.cur = nil, nil
	n.mu.Unlock()
	if stop != nil {
		stop()
	}
	return a
}

// use changes to a new setup, or stays with the one before if that fails.
func (n *node) use(ctx context.Context, next Setup) {
	before := n.setup
	old := n.halt()
	left := n.retire(old, next)
	n.state.Next, n.state.Starts = &next, 1
	if n.state.Good.Revision == "" {
		n.state.Good = before
	}
	n.save()
	if err := n.start(ctx, next); err != nil {
		n.refused = next.Revision
		n.state.Next, n.state.Starts = nil, 0
		n.save()
		n.setProblem("The edge node can't use the newest settings and stays with those before: " + err.Error())
		n.log.Error("can't use the new setup from the app; staying with the one before", "err", err)
		if before.Revision == "" {
			n.main.leave(nil)
		} else {
			if err := n.start(ctx, before); err != nil {
				n.log.Error("could not start with the setup before either", "err", err)
			}
		}
		return
	}
	n.setProblem(cmp.Or(left, n.flashing))
	n.flashing = ""
	n.forget(before, next)
}

// retire switches off the beacons that the edge node would no longer look
// after, or would no longer reach. Otherwise they would flash on.
func (n *node) retire(old *Agent, next Setup) string {
	if old == nil {
		return ""
	}
	cfg, _ := n.cfg.build(next.Devices)
	stays := map[string]*Beacon{}
	for i := range cfg.Beacons {
		stays[cfg.Beacons[i].Token] = &cfg.Beacons[i]
	}
	var failed []string
	for _, ps := range old.polls {
		s, ok := ps.src.(*beaconSource)
		if !ok {
			continue
		}
		d := stays[s.dev.Token]
		if d != nil && d.Writable && reflect.DeepEqual(d.SwitchOn, s.dev.SwitchOn) && reflect.DeepEqual(d.SwitchOff, s.dev.SwitchOff) {
			continue
		}
		if err := s.retire(); err != nil {
			n.log.Error("a beacon may still flash: it did not go off when its settings changed", "device", s.dev.Name, "err", err)
			failed = append(failed, s.dev.Name)
		}
	}
	if len(failed) == 0 {
		return ""
	}
	return mayFlash(failed)
}

func mayFlash(names []string) string {
	return "May still flash, because it did not go off when its settings changed: " + strings.Join(names, ", ")
}

// retire switches the beacon off if the edge node has it flash.
func (s *beaconSource) retire() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dev.Writable || len(s.state.Until) == 0 && !s.state.TurnOff {
		return nil
	}
	s.state.Until = map[string]time.Time{}
	return s.turnOff()
}

// forget removes the buffers of devices that are no longer read. The server
// takes nothing more for them from this edge node.
func (n *node) forget(before, now Setup) {
	stays := map[string]bool{}
	for _, d := range now.Devices {
		stays[d.ID] = true
	}
	for _, d := range before.Devices {
		if stays[d.ID] || d.ID == "" {
			continue
		}
		base := filepath.Base(QueueDir("", d.ID))
		for _, part := range []string{"queue", "failures", "images", "signal-events"} {
			os.RemoveAll(filepath.Join(n.cfg.DataDir, "app", part, base))
		}
		os.Remove(filepath.Join(n.cfg.DataDir, "app", "backlog", base+".json"))
	}
}

// ---- talking to the server ----

// Report is what an edge node says about itself.
type Report struct {
	Version     string `json:"version"`
	Revision    string `json:"revision"` // of the setup in use
	AllowWrites bool   `json:"allowWrites"`
	Problem     string `json:"problem,omitempty"`
	// Devices has those from the app, by ID, and File the others.
	Devices map[string]DeviceReport `json:"devices"`
	File    []PollStatus            `json:"file"`
	Rules   []string                `json:"rules,omitempty"` // that the file has
}

// DeviceReport is how one device does.
type DeviceReport struct {
	Problem      string     `json:"problem,omitempty"` // with its settings
	LastPoll     *time.Time `json:"lastPoll,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
	BacklogBytes int64      `json:"backlogBytes,omitempty"`
}

// Job is something the server asks for once: to try settings, or to look for
// devices on the network.
type Job struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Section string          `json:"section,omitempty"`
	Spec    json.RawMessage `json:"spec,omitempty"`
	Error   string          `json:"error,omitempty"`
	File    string          `json:"file,omitempty"` // as of SetupDevice
}

// Jobs that an edge node takes.
const (
	JobTest       = "test"
	JobFindBACnet = "find-bacnet"
	JobFindONVIF  = "find-onvif"
)

// JobResult is what came of it.
type JobResult struct {
	Values map[string]any `json:"values,omitempty"`
	Lines  []string       `json:"lines,omitempty"` // about a camera
	Errors []string       `json:"errors,omitempty"`
	Found  []Found        `json:"found,omitempty"`
}

// Found is a device on the network, with the settings that reach it.
type Found struct {
	Name string         `json:"name"`
	Spec map[string]any `json:"spec"`
}

func (n *node) report() Report {
	n.mu.Lock()
	cur, setup, problems, problem := n.cur, n.setup, n.problems, n.problem
	n.mu.Unlock()
	r := Report{Version: version(), Revision: setup.Revision, AllowWrites: n.cfg.App.AllowWrites, Problem: problem, Devices: map[string]DeviceReport{}}
	polls, waiting := map[string]PollStatus{}, map[string]int64{}
	if cur != nil {
		st := cur.Status()
		for _, p := range st.Sources {
			polls[p.Name] = p
		}
		for _, b := range st.Buffers {
			waiting[b.Name] += b.BacklogBytes
		}
	}
	for _, d := range setup.Devices {
		p := polls[d.Name]
		r.Devices[d.ID] = DeviceReport{Problem: problems[d.ID], LastPoll: p.LastPoll, LastError: p.LastError, BacklogBytes: waiting[d.Name]}
	}
	r.File = n.main.own()
	for _, x := range n.main.rules {
		r.Rules = append(r.Rules, x.cfg.Name)
	}
	for _, x := range n.main.winds {
		r.Rules = append(r.Rules, x.file.Name)
	}
	return r
}

// sync tells the server how things are, and does what it says.
func (n *node) sync(ctx context.Context) {
	n.readFile()
	r := n.report()
	in := struct {
		Revision string  `json:"revision"`
		Report   *Report `json:"report,omitempty"`
		// So that the file is only sent when the server does not have it.
		FileRevision string        `json:"fileRevision"`
		File         *[]FileDevice `json:"file,omitempty"`
	}{Revision: r.Revision, FileRevision: n.fileRev}
	if n.sendFile {
		in.File = &n.file
	}
	if n.refused != "" {
		in.Revision = n.refused // not again
	}
	brief := gist(r)
	if !bytes.Equal(brief, n.last) || time.Since(n.reports) >= reportEvery {
		in.Report = &r
	}
	body, _ := json.Marshal(in)
	b, status, err := n.call(ctx, setupPath, body)
	switch {
	case err != nil:
		return // offline: go on with what there is
	case status == http.StatusNotFound:
		if !n.old {
			n.log.Warn("devices can't be set up in the app: the server is too old for it, or this token is not that of an edge node")
		}
		n.old = true
		return
	case status != http.StatusOK:
		if n.sendFile {
			n.sendFile, n.noFile = false, time.Now().Add(time.Hour)
		}
		n.log.Warn("could not ask for the setup from the app", "status", status, "err", errorIn(b))
		return
	}
	n.old = false
	if in.Report != nil {
		n.last, n.reports = brief, time.Now()
	}
	var out struct {
		Setup *Setup `json:"setup"` // only if it differs
		Jobs  []Job  `json:"jobs"`
		// WantFile: it does not know what the file has now.
		WantFile bool `json:"wantFile"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		n.log.Warn("could not read the setup from the app", "err", err)
		return
	}
	if n.sendFile = out.WantFile && time.Now().After(n.noFile); n.sendFile {
		n.hurry = time.Now().Add(3 * time.Second)
	}
	for _, j := range out.Jobs {
		n.hurry = time.Now().Add(hurryFor)
		n.take(ctx, j)
	}
	if s := out.Setup; s != nil && s.Revision != "" && s.Revision != n.refused {
		n.refused = ""
		if s.Revision != r.Revision {
			n.use(ctx, *s)
			n.reports = time.Time{}
		}
	}
}

// gist is a report without what changes all the time.
func gist(r Report) []byte {
	r.File = slices.Clone(r.File)
	for i := range r.File {
		r.File[i].LastPoll, r.File[i].Errors = nil, 0
	}
	devices := map[string]DeviceReport{}
	for id, d := range r.Devices {
		if d.LastPoll != nil {
			d.LastPoll = &time.Time{}
		}
		d.BacklogBytes = 0
		devices[id] = d
	}
	r.Devices = devices
	b, _ := json.Marshal(r)
	return b
}

func errorIn(b []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return e.Error
	}
	return brief(b)
}

func (n *node) call(ctx context.Context, path string, body []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.cfg.Server+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Device "+n.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := n.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxSetup))
	return b, res.StatusCode, err
}

// ---- jobs ----

// take does a job beside everything else, and sends what came of it.
func (n *node) take(ctx context.Context, j Job) {
	n.jobsMu.Lock()
	defer n.jobsMu.Unlock()
	if n.jobs[j.ID] || len(n.jobs) >= maxJobs {
		return // it is asked for again
	}
	n.jobs[j.ID] = true
	go func() {
		defer func() {
			n.jobsMu.Lock()
			delete(n.jobs, j.ID)
			n.jobsMu.Unlock()
		}()
		b, err := json.Marshal(n.do(ctx, j))
		if err != nil {
			b, _ = json.Marshal(JobResult{Errors: []string{err.Error()}})
		}
		if _, status, err := n.call(ctx, setupPath+"/jobs/"+j.ID, b); err != nil || status >= 300 {
			n.log.Warn("could not send the result of a test", "status", status, "err", err)
		}
	}()
}

func (n *node) do(ctx context.Context, j Job) JobResult {
	ctx, cancel := context.WithTimeout(ctx, jobTime)
	defer cancel()
	done := make(chan JobResult, 1)
	go func() {
		defer func() { // settings that nobody has checked on equipment yet
			if p := recover(); p != nil {
				n.log.Error("a test failed badly", "err", p, "stack", string(debug.Stack()))
				done <- JobResult{Errors: []string{"the test failed because of a fault in the edge node; its log says more"}}
			}
		}()
		done <- n.job(ctx, j)
	}()
	select {
	case r := <-done:
		return r
	case <-ctx.Done():
		return JobResult{Errors: []string{"no answer in time"}}
	}
}

func (n *node) job(ctx context.Context, j Job) JobResult {
	fail := func(err error) JobResult { return JobResult{Errors: []string{err.Error()}} }
	if j.Error != "" {
		return fail(errors.New(j.Error))
	}
	switch j.Kind {
	case JobTest:
		cfg, err := n.cfg.device(SetupDevice{ID: "test", Section: j.Section, Name: "test", Spec: j.Spec, File: j.File})
		if err != nil {
			return fail(err)
		}
		cfg.lock() // a test only reads
		return testDevice(ctx, cfg)
	case JobFindBACnet:
		found, err := bacnet.WhoIs(":47808", "255.255.255.255", -1, -1, 3*time.Second)
		if err != nil { // something else has the port
			found, err = bacnet.WhoIs(":0", "255.255.255.255", -1, -1, 3*time.Second)
		}
		if err != nil {
			return fail(err)
		}
		slices.SortFunc(found, func(a, b bacnet.IAm) int { return cmp.Compare(a.Device, b.Device) })
		out := JobResult{}
		for _, d := range found {
			spec := map[string]any{"address": d.Address}
			if d.Network > 0 {
				spec["network"], spec["mac"] = d.Network, d.MAC
			}
			out.Found = append(out.Found, Found{Name: fmt.Sprintf("Device %d", d.Device), Spec: spec})
		}
		return out
	case JobFindONVIF:
		found, err := onvif.Discover(ctx, 4*time.Second)
		if err != nil {
			return fail(err)
		}
		out := JobResult{}
		for _, d := range found {
			out.Found = append(out.Found, Found{Name: strings.TrimSpace(d.Name + " " + d.Model), Spec: map[string]any{"onvif": d.Address}})
		}
		return out
	}
	return fail(errors.New("this edge node is too old for that; update smedge"))
}

// testDevice reads everything once.
func testDevice(ctx context.Context, cfg *Config) JobResult {
	var out JobResult
	for i := range cfg.Cameras {
		lines, err := CheckCamera(ctx, &cfg.Cameras[i])
		out.Lines = append(out.Lines, lines...)
		if err != nil {
			out.Errors = append(out.Errors, err.Error())
		}
	}
	for _, src := range OpenSources(cfg) {
		values, errs := src.Read()
		src.Close()
		if len(values) > 0 {
			out.Values = map[string]any{}
		}
		for k, v := range values {
			if len(out.Values) < maxResults {
				out.Values[k] = v
			}
		}
		if len(values) == 0 && len(errs) == 0 {
			out.Errors = append(out.Errors, "nothing came in during the test; equipment that only sends by itself may need longer")
		}
		for _, err := range errs[:min(len(errs), 50)] {
			out.Errors = append(out.Errors, strings.TrimPrefix(err.Error(), "test: ")) // its name here
		}
	}
	return out
}
