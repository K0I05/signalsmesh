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
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/dnp3"
	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/modbus"
)

// forwardBatch is the most samples sent in one request.
const forwardBatch = 1000

// Agent runs an edge node.
type Agent struct {
	cfg  *Config
	http *http.Client
	log  *slog.Logger
	now  func() time.Time

	mu         sync.Mutex
	queues     map[string]*queueState // by device token, "events <token>" for the log of a signal, and "failures <token>"
	polls      map[string]*pollState  // by source name
	unreported *journal

	cameras   []*cameraState // fixed after New
	recorders []*recorder    // fixed after New
	rules     []*rule        // fixed after New, like the next
	boards    []*board
	winds     []*windRule
	windMu    sync.Mutex // held while their settings change

	app func() *Agent // the one with the devices from the app, if any
}

type queueState struct {
	name        string
	token       string
	path        string // on the server, where lines go that are not readings
	q           *Queue
	lastForward time.Time
	lastError   string
	retryAt     time.Time
	sent        int64
	dropped     int64
}

type pollState struct {
	src      Source
	lastPoll time.Time
	lastErr  string
	errors   int64

	// Of the outputs, kept by the one that reads them.
	outputs   string
	outputsAt time.Time

	attrs map[string][]byte // to report to the server
	told  map[string][]byte // what it has

	counters *counters // of its totals, if it has any

	tendErr string // so that the same trouble is logged once
}

// New prepares an agent; Run starts it.
func New(cfg *Config, log *slog.Logger) (*Agent, error) {
	if log == nil {
		log = slog.Default()
	}
	a := &Agent{cfg: cfg, http: &http.Client{Timeout: 30 * time.Second}, log: log, now: time.Now,
		queues: map[string]*queueState{}, polls: map[string]*pollState{}}
	var err error
	if a.unreported, err = openJournal(filepath.Join(cfg.DataDir, "commands.json"), a.now()); err != nil {
		log.Warn("could not read which commands were carried out; starting without", "err", err)
	}
	for _, src := range OpenSources(cfg) {
		if _, err := a.queue(src.Token(), src.Name()); err != nil {
			return nil, err
		}
		ps := &pollState{src: src}
		if t, ok := src.(totaller); ok && len(t.totals()) > 0 {
			if ps.counters, err = openCounters(cfg.DataDir, src.Name()); err != nil {
				return nil, err
			}
		}
		a.polls[src.Name()] = ps
		if err := a.openFailures(src.Token(), src.Name()); err != nil {
			return nil, err
		}
	}
	for i := range cfg.Cameras {
		c, err := openCamera(cfg, &cfg.Cameras[i])
		if err != nil {
			return nil, err
		}
		a.cameras = append(a.cameras, c)
	}
	if err := a.openRules(); err != nil {
		return nil, err
	}
	if err := a.openRecorders(); err != nil {
		return nil, err
	}
	if err := a.openWindWarnings(); err != nil {
		return nil, err
	}
	if cfg.Token != "" {
		if _, err := a.queue(cfg.Token, "edge"); err != nil {
			return nil, err
		}
	}
	if cfg.fromApp {
		return a, nil // no local devices post to it
	}
	// Reopen buffers left by local devices, so their data is sent even if
	// they never post again.
	ents, _ := os.ReadDir(filepath.Join(cfg.DataDir, "queue"))
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(cfg.DataDir, "queue", e.Name(), "token"))
		if err != nil {
			continue
		}
		if tok := strings.TrimSpace(string(b)); tok != "" {
			if _, err := a.queue(tok, localName(tok)); err != nil {
				return nil, err
			}
		}
	}
	return a, nil
}

// SetClock replaces the clock (for tests).
func (a *Agent) SetClock(now func() time.Time) {
	a.now = now
	for _, ps := range a.polls {
		if b, ok := ps.src.(*beaconSource); ok {
			b.now = now
		}
	}
}

// PollAll reads every source once.
func (a *Agent) PollAll() {
	for _, ps := range a.polls {
		a.Poll(ps)
	}
}

// Close closes the buffers (Run does this itself when it ends).
func (a *Agent) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, qs := range a.queues {
		qs.q.Close()
	}
	for _, ps := range a.polls {
		ps.src.Close()
	}
}

// queue returns the buffer for a device token, opening it on first use.
func (a *Agent) queue(token, name string) (*queueState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if qs, ok := a.queues[token]; ok {
		return qs, nil
	}
	dir := QueueDir(a.cfg.DataDir, token)
	q, err := OpenQueue(dir)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte(token), 0o600); err != nil {
		return nil, err
	}
	qs := &queueState{name: name, token: token, q: q}
	a.queues[token] = qs
	return qs, nil
}

// openQueue opens a buffer that is not one of readings.
func (a *Agent) openQueue(key, dir string) (*queueState, error) {
	q, err := OpenQueue(dir)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	qs := &queueState{q: q}
	a.queues[key] = qs
	return qs, nil
}

// Run polls, forwards and serves until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	every := func(d time.Duration, fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(d)
			defer t.Stop()
			for {
				fn(ctx)
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
	}
	for _, ps := range a.polls {
		ps := ps
		if w, ok := ps.src.(Watcher); ok && w.Watching() {
			wg.Add(1)
			go func() {
				defer wg.Done()
				w.Watch(ctx, func(values map[string]any, errs []error) { a.record(ps, a.now(), values, errs) })
			}()
			continue
		}
		every(ps.src.Every(), func(context.Context) { a.Poll(ps) })
		if o, ok := ps.src.(outputReader); ok && o.OutputsEvery() > 0 {
			every(o.OutputsEvery(), func(context.Context) { a.PollOutputs(ps) })
		}
		if _, ok := ps.src.(Tender); ok {
			every(time.Second, func(context.Context) { a.Tend(ps) })
			every(a.cfg.CommandsEvery.or(5*time.Second), func(ctx context.Context) { a.commandsFor(ctx, a.target(ps)) })
		}
	}
	a.runRules(ctx, &wg)
	for _, w := range a.winds {
		w.run(ctx, &wg)
	}
	every(a.cfg.ForwardEvery.or(5*time.Second), func(ctx context.Context) {
		a.ForwardAttributes(ctx)
		a.Forward(ctx)
	})
	for _, c := range a.cameras {
		wg.Add(3)
		go func() { defer wg.Done(); a.captureEvery(ctx, c) }()
		go func() { defer wg.Done(); a.tendCamera(ctx, c) }()
		go func() { defer wg.Done(); a.follow(ctx, c) }()
	}
	for _, r := range a.recorders {
		wg.Add(1)
		go func() { defer wg.Done(); r.record(ctx, a) }()
	}
	if len(a.cameras) > 0 {
		every(a.cfg.ForwardEvery.or(5*time.Second), func(ctx context.Context) { a.ForwardImages(ctx) })
	}
	if len(a.polls) > 0 {
		every(a.cfg.CommandsEvery.or(5*time.Second), func(ctx context.Context) { a.Commands(ctx) })
	}
	if a.cfg.Token != "" {
		every(30*time.Second, func(context.Context) { a.reportSelf() })
	}
	var srv *http.Server
	errc := make(chan error, 1)
	if a.cfg.Listen != "" {
		srv = &http.Server{Addr: a.cfg.Listen, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
		a.log.Info("local ingest listening", "addr", a.cfg.Listen)
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	if srv != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		srv.Shutdown(sctx)
		cancel()
	}
	wg.Wait()
	a.mu.Lock()
	for _, qs := range a.queues {
		qs.q.Close()
	}
	a.mu.Unlock()
	for _, ps := range a.polls {
		ps.src.Close()
	}
	return err
}

// line turns a reading into a queue line.
func line(ts time.Time, values map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{"ts": ts.UTC().Format(time.RFC3339Nano), "values": values})
	return b
}

// ---- Modbus polling ----

// span is one read request covering several points.
type span struct {
	table  string
	start  int
	count  int
	points []*ModbusPoint
}

func width(p *ModbusPoint) int {
	if p.Type == "bool" {
		return 1
	}
	return modbus.Registers(p.Type)
}

// spans groups a device's points into as few reads as possible, joining
// neighbours of the same table across gaps of up to 8 addresses.
func spans(points []ModbusPoint) []span {
	ps := make([]*ModbusPoint, len(points))
	for i := range points {
		ps[i] = &points[i]
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Table != ps[j].Table {
			return ps[i].Table < ps[j].Table
		}
		return ps[i].Address < ps[j].Address
	})
	var out []span
	for _, p := range ps {
		limit := modbus.MaxReadRegisters
		if p.Type == "bool" {
			limit = modbus.MaxReadBits
		}
		end := p.Address + width(p)
		if n := len(out); n > 0 {
			s := &out[n-1]
			if s.table == p.Table && p.Address <= s.start+s.count+8 && end-s.start <= limit {
				if end > s.start+s.count {
					s.count = end - s.start
				}
				s.points = append(s.points, p)
				continue
			}
		}
		out = append(out, span{table: p.Table, start: p.Address, count: width(p), points: []*ModbusPoint{p}})
	}
	return out
}

var tableFn = map[string]byte{"holding": modbus.ReadHoldingRegisters, "input": modbus.ReadInputRegisters,
	"coil": modbus.ReadCoils, "discrete": modbus.ReadDiscreteInputs}

// Read reads every point of a device once.
func Read(c *modbus.Client, d *ModbusDevice) (map[string]any, []error) {
	values := map[string]any{}
	var errs []error
	for _, s := range spans(d.Points) {
		fn := tableFn[s.table]
		if s.table == "coil" || s.table == "discrete" {
			bits, err := c.ReadBits(byte(d.Unit), fn, uint16(s.start), uint16(s.count))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %d+%d: %w", s.table, s.start, s.count, err))
				continue
			}
			for _, p := range s.points {
				values[p.Stream] = bits[p.Address-s.start]
			}
			continue
		}
		regs, err := c.ReadRegisters(byte(d.Unit), fn, uint16(s.start), uint16(s.count))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s %d+%d: %w", s.table, s.start, s.count, err))
			continue
		}
		for _, p := range s.points {
			i := p.Address - s.start
			v, err := modbus.Decode(p.Type, regs[i:i+width(p)], p.WordSwap)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", p.Stream, err))
				continue
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				// JSON has no such number, and the whole reading would be lost.
				errs = append(errs, fmt.Errorf("%s: not a finite number", p.Stream))
				continue
			}
			p.put(values, p.Stream, v, p.Scale, p.Offset)
		}
	}
	return values, errs
}

// Poll reads one source and buffers what it got.
func (a *Agent) Poll(ps *pollState) {
	ts := a.now()
	var early []error
	if e, ok := ps.src.(Eventer); ok {
		err := e.Events(ts, func(readings []Reading) error { return a.keep(ps, readings) })
		var refused *dnp3.Error
		if err != nil && !errors.As(err, &refused) {
			a.record(ps, ts, nil, []error{fmt.Errorf("%s: %w", ps.src.Name(), err)})
			return // reading would only wait for an answer once more
		} else if err != nil {
			early = append(early, err)
		}
	}
	values, errs := ps.src.Read()
	errs = append(early, errs...)
	if d, ok := ps.src.(Describer); ok && len(errs) == 0 {
		attrs, err := d.Describe()
		if err != nil {
			errs = append(errs, err)
		}
		a.describe(ps, attrs)
	}
	if b, ok := ps.src.(Backlogger); ok && len(errs) == 0 {
		errs = a.catchUp(ps, b)
	}
	a.record(ps, ts, values, errs)
}

// keep buffers readings from the past.
func (a *Agent) keep(ps *pollState, readings []Reading) error {
	qs, err := a.queue(ps.src.Token(), ps.src.Name())
	if err != nil || len(readings) == 0 {
		return err
	}
	var lines [][]byte
	for _, r := range readings {
		lines = append(lines, line(r.Time, r.Values))
	}
	if err := qs.q.Append(lines...); err != nil {
		return fmt.Errorf("buffering failed: %w", err)
	}
	return nil
}

// catchUp buffers what a source kept for us. What has been read is only
// noted once it is in the buffer, so that nothing gets lost; at worst some
// is sent twice, which changes nothing. Rules don't see it: it is history.
func (a *Agent) catchUp(ps *pollState, b Backlogger) []error {
	path := filepath.Join(a.cfg.DataDir, "backlog", filepath.Base(QueueDir(a.cfg.DataDir, ps.src.Token()))+".json")
	state, _ := os.ReadFile(path)
	for {
		readings, next, more, errs := b.Backlog(state)
		if next == nil {
			return errs
		}
		// There may be none: files with nothing new in them, so that only the
		// state changed.
		if err := a.keep(ps, readings); err != nil {
			return append(errs, err)
		}
		if bytes.Equal(next, state) {
			return errs // no progress
		}
		if err := saveFile(path, next); err != nil {
			return append(errs, err)
		}
		if state = next; !more || len(errs) > 0 {
			return errs
		}
	}
}

// saveFile replaces a file, so that a power cut leaves the old or the new.
func saveFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// outputReader is a Source with states that change too fast for its usual
// interval: the outputs of a vehicle detector.
type outputReader interface {
	OutputsEvery() time.Duration // 0 for none
	ReadOutputs() (map[string]any, []error)
}

// PollOutputs reads a detector's outputs for the rules. The server gets
// changes, and otherwise the state once a minute.
func (a *Agent) PollOutputs(ps *pollState) {
	ts := a.now()
	values, errs := ps.src.(outputReader).ReadOutputs()
	b, _ := json.Marshal(values)
	if now := fmt.Sprint(string(b), errs); now != ps.outputs || ts.Sub(ps.outputsAt) >= time.Minute {
		ps.outputs, ps.outputsAt = now, ts
		a.record(ps, ts, values, errs)
		return
	}
	a.observe(ps, ts, values)
}

// observe shows a reading to the rules.
func (a *Agent) observe(ps *pollState, ts time.Time, values map[string]any) {
	for _, r := range a.rules {
		r.observe(ps.src.Name(), ts, values)
	}
}

// describe keeps attributes until they are sent. Only the latest matter,
// so they don't go through the buffer.
func (a *Agent) describe(ps *pollState, attrs map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, v := range attrs {
		b, err := json.Marshal(v)
		if err != nil {
			continue
		}
		if ps.attrs == nil {
			ps.attrs, ps.told = map[string][]byte{}, map[string][]byte{}
		}
		if delete(ps.attrs, k); !bytes.Equal(b, ps.told[k]) {
			ps.attrs[k] = b
		}
	}
}

// ForwardAttributes sends what sources and rules say about themselves.
func (a *Agent) ForwardAttributes(ctx context.Context) {
	for _, ps := range a.polls {
		if !a.forwardAttributes(ctx, ps, ps.src.Name(), ps.src.Token()) {
			return // offline; try again next round
		}
	}
	for _, w := range a.winds {
		if !a.forwardAttributes(ctx, w.info, w.file.Name, w.file.Token) {
			return
		}
	}
}

// forwardAttributes sends those of one device, one at a time and the longest
// names first: the parts before the whole that names them. It is false when
// the server can't be reached.
func (a *Agent) forwardAttributes(ctx context.Context, ps *pollState, name, token string) bool {
	a.mu.Lock()
	pending := maps.Clone(ps.attrs)
	a.mu.Unlock()
	keys := slices.SortedFunc(maps.Keys(pending), func(x, y string) int { return cmp.Or(len(y)-len(x), strings.Compare(x, y)) })
	for _, k := range keys {
		body, _ := json.Marshal(map[string]json.RawMessage{k: pending[k]})
		status, msg, err := a.post(ctx, "/api/v1/device/attributes", token, body)
		if err != nil {
			return false
		}
		if status != http.StatusNoContent && status != http.StatusBadRequest {
			a.log.Warn("could not report attributes", "device", name, "status", status, "err", msg)
			break
		}
		if status == http.StatusBadRequest { // it never will be taken
			a.log.Warn("server refused an attribute", "device", name, "attribute", k, "err", msg)
		}
		a.mu.Lock()
		ps.told[k] = pending[k]
		if bytes.Equal(ps.attrs[k], pending[k]) {
			delete(ps.attrs, k)
		}
		a.mu.Unlock()
	}
	return true
}

// record buffers a reading (from a poll or a subscription) and notes errors.
func (a *Agent) record(ps *pollState, ts time.Time, values map[string]any, errs []error) {
	a.mu.Lock()
	ps.lastPoll = ts
	ps.lastErr = ""
	if len(errs) > 0 {
		ps.errors++
		ps.lastErr = errors.Join(errs...).Error()
	}
	a.mu.Unlock()
	if len(errs) > 0 {
		a.log.Warn("read failed", "kind", ps.src.Kind(), "device", ps.src.Name(), "err", errors.Join(errs...))
	}
	if len(errs) > 0 {
		a.addFailure(ps.src.Token(), ts, failureText(len(values) > 0, errs))
	}
	if len(values) == 0 {
		return
	}
	if ps.counters != nil {
		longest := max(5*ps.src.Every(), time.Minute)
		if err := ps.counters.add(ts, values, ps.src.(totaller).totals(), longest); err != nil {
			a.log.Error("could not save the totals", "device", ps.src.Name(), "err", err)
		}
	}
	// Before buffering, so that a full disk does not stop the rules.
	a.observe(ps, ts, values)
	qs, err := a.queue(ps.src.Token(), ps.src.Name())
	if err == nil {
		err = qs.q.Append(line(ts, values))
	}
	if err != nil {
		a.log.Error("buffering failed", "device", ps.src.Name(), "err", err)
	}
}

// ---- forwarding ----

// Forward sends buffered data for every device, oldest first, then trims
// the buffer to its cap.
func (a *Agent) Forward(ctx context.Context) {
	a.mu.Lock()
	tokens := make([]string, 0, len(a.queues))
	for t := range a.queues {
		tokens = append(tokens, t)
	}
	a.mu.Unlock()
	for _, t := range tokens {
		a.forwardOne(ctx, t)
	}
	a.trim()
}

func (a *Agent) forwardOne(ctx context.Context, key string) {
	a.mu.Lock()
	qs := a.queues[key]
	wait := a.now().Before(qs.retryAt)
	a.mu.Unlock()
	if wait {
		return
	}
	size := forwardBatch
	for i := 0; i < 50 && ctx.Err() == nil; i++ { // at most 50 batches a round per device
		lines, mark, err := qs.q.Peek(size)
		if err != nil || len(lines) == 0 {
			return
		}
		body := append([]byte{'['}, bytes.Join(lines, []byte{','})...)
		body = append(body, ']')
		path := "/api/v1/ingest"
		if qs.path != "" {
			path, body = qs.path, bytes.Join(lines, []byte{'\n'})
		}
		status, msg, err := a.post(ctx, path, qs.token, body)
		refused := status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge
		if err == nil && refused && len(lines) > 1 {
			size = len(lines) / 2 // find the reading it refuses, to lose no other
			continue
		}
		size = min(2*size, forwardBatch)
		a.mu.Lock()
		switch {
		case err == nil && status == http.StatusAccepted:
			qs.q.Ack(mark)
			qs.sent += int64(len(lines))
			qs.lastForward, qs.lastError = a.now(), ""
		case err == nil && refused:
			// The server will never take this reading; keeping it would block
			// everything behind it.
			size = 1 // the next may be no better
			qs.q.Ack(mark)
			qs.dropped += int64(len(lines))
			qs.lastError = "dropped a reading the server refused: " + msg
			a.log.Warn("server refused buffered data; dropped", "device", qs.name, "samples", len(lines), "err", msg)
		default:
			if err != nil {
				msg = err.Error()
			} else {
				msg = fmt.Sprintf("%d %s", status, msg)
			}
			qs.lastError = msg
			backoff := 0 * time.Second
			if status == http.StatusUnauthorized || status == http.StatusTooManyRequests {
				backoff = time.Minute
			} else if status == http.StatusNotFound && qs.path != "" {
				backoff = time.Hour // a server that is older than this program
			}
			qs.retryAt = a.now().Add(backoff)
			a.mu.Unlock()
			a.log.Warn("forward failed; keeping data", "device", qs.name, "err", msg)
			return
		}
		a.mu.Unlock()
	}
}

func (a *Agent) post(ctx context.Context, path, token string, body []byte) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Server+path, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Device "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return res.StatusCode, e.Error, nil
	}
	return res.StatusCode, strings.TrimSpace(string(b)), nil
}

// trim drops the oldest data of the biggest buffers until all fit the cap.
func (a *Agent) trim() {
	limit := int64(a.cfg.MaxBufferMB) << 20
	a.mu.Lock()
	defer a.mu.Unlock()
	for {
		var total int64
		var biggest *queueState
		var bsize int64
		for _, qs := range a.queues {
			n := qs.q.Size()
			total += n
			if n > bsize {
				biggest, bsize = qs, n
			}
		}
		if total <= limit || biggest == nil {
			return
		}
		freed := biggest.q.DropOldest()
		if freed == 0 {
			return
		}
		biggest.lastError = "buffer full: dropped the oldest data"
		a.log.Warn("buffer full; dropped oldest data", "device", biggest.name, "bytes", freed)
	}
}

// ---- commands ----

// WriteCommand is what the edge node does with commands: set a writable
// point on a PLC, an RTU or a Modbus, OPC UA or BACnet source, or the message, a font or a
// graphic on a sign.
// Params: {"stream": "setpoint", "value": 21.5}. The older name modbus_write is still taken.
const WriteCommand = "write"

const legacyWriteCommand = "modbus_write"

type command struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Params json.RawMessage `json:"params"`
}

// Tend looks after a source between readings.
func (a *Agent) Tend(ps *pollState) {
	did, err := ps.src.(Tender).Tend()
	text := ""
	if err != nil {
		text = err.Error()
	}
	if did && text != ps.tendErr {
		if ps.tendErr = text; err != nil {
			a.log.Warn("could not switch it off; trying again", "kind", ps.src.Kind(), "device", ps.src.Name(), "err", err)
		}
	}
	if did {
		a.Poll(ps)
	}
}

func (a *Agent) target(ps *pollState) target {
	return target{ps.src.Name(), ps.src.Token(), func(c command) error { return a.execute(ps, c) }}
}

// Commands fetches and carries out pending commands for every source but
// those that get them on their own.
func (a *Agent) Commands(ctx context.Context) {
	var targets []target
	for _, ps := range a.polls {
		if _, own := ps.src.(Tender); !own {
			targets = append(targets, a.target(ps))
		}
	}
	for _, r := range a.rules {
		targets = append(targets, target{r.cfg.Name, r.cfg.Token, r.execute})
	}
	for _, w := range a.winds {
		targets = append(targets, target{w.file.Name, w.file.Token, w.execute})
	}
	for _, tg := range targets {
		if !a.commandsFor(ctx, tg) {
			return // offline; try again next round
		}
	}
	for _, c := range a.cameras {
		a.cameraCommands(ctx, c)
	}
}

// target is a device whose commands this node carries out.
type target struct {
	name, token string
	execute     func(command) error
}

// commandsFor carries out what waits for one device. It is false when the
// server can't be reached.
func (a *Agent) commandsFor(ctx context.Context, tg target) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.Server+"/api/v1/device/commands", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Device "+tg.token)
	res, err := a.http.Do(req)
	if err != nil {
		return false
	}
	var out struct {
		Items []command `json:"items"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK {
		return true
	}
	for _, c := range out.Items {
		b, done := a.unreported.get(c.ID)
		if !done {
			if err := a.unreported.put(c.ID, interrupted, a.now()); err != nil {
				a.log.Warn("could not note a command before carrying it out", "device", tg.name, "err", err)
			}
			result := map[string]any{"ok": true}
			if err := tg.execute(c); err != nil {
				result = map[string]any{"ok": false, "error": err.Error()}
			}
			b, _ = json.Marshal(result)
			if err := a.unreported.put(c.ID, b, a.now()); err != nil {
				a.log.Warn("could not note a command result", "device", tg.name, "err", err)
			}
		}
		status, msg, err := a.post(ctx, "/api/v1/device/commands/"+c.ID, tg.token, b)
		if err != nil || status >= 500 {
			a.log.Warn("could not report a command result", "device", tg.name, "status", status, "err", err, "msg", msg)
		} else if err := a.unreported.done(c.ID); err != nil {
			a.log.Warn("could not note that a command result was reported", "device", tg.name, "err", err)
		}
	}
	return true
}

// writeParams reads what a write command sets.
func writeParams(c command) (stream string, value json.RawMessage, err error) {
	if c.Name != WriteCommand && c.Name != legacyWriteCommand {
		return "", nil, fmt.Errorf("this edge node only handles %s", WriteCommand)
	}
	var p struct {
		Stream string          `json:"stream"`
		Value  json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(c.Params, &p); err != nil || len(p.Value) == 0 {
		return "", nil, errors.New(`params must be {"stream": ..., "value": ...}`)
	}
	return p.Stream, p.Value, nil
}

// brief is a value for the log. Fonts and pictures are long.
func brief(b []byte) string {
	if len(b) > 200 {
		return fmt.Sprintf("%s... (%d bytes)", strings.ToValidUTF8(string(b[:200]), ""), len(b))
	}
	return string(b)
}

func (a *Agent) execute(ps *pollState, c command) error {
	stream, value, err := writeParams(c)
	if err != nil {
		return err
	}
	if err := ps.src.Write(stream, value); err != nil {
		if _, ok := ps.src.(Tender); ok {
			a.Poll(ps) // it may have changed all the same
		}
		return err
	}
	a.log.Info("wrote point", "kind", ps.src.Kind(), "device", ps.src.Name(), "stream", stream, "value", brief(value))
	if _, ok := ps.src.(Describer); ok {
		// Show what came of it without waiting for the next reading.
		a.Poll(ps)
	}
	return nil
}

// ---- local ingest and status ----

// Handler serves POST /api/v1/ingest (same format and device tokens as the
// server) and GET /status.
func (a *Agent) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/ingest", a.localIngest)
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(a.Status())
	})
	return mux
}

func (a *Agent) localIngest(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Device ")
	if !ok || token == "" {
		fail(http.StatusUnauthorized, "missing device token (Authorization: Device <token>)")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ingest.MaxBatch))
	if err != nil {
		a.refused(token, "payload too large or unreadable")
		fail(http.StatusRequestEntityTooLarge, "payload too large or unreadable")
		return
	}
	samples, err := ingest.ParseMany(body, a.now())
	if err != nil {
		a.refused(token, err.Error())
		fail(http.StatusBadRequest, err.Error())
		return
	}
	qs, err := a.queue(token, localName(token))
	if err != nil {
		fail(http.StatusInternalServerError, "could not open the buffer")
		return
	}
	lines := make([][]byte, len(samples))
	for i, s := range samples {
		lines[i] = line(s.TS, s.Values)
	}
	if err := qs.q.Append(lines...); err != nil {
		fail(http.StatusInternalServerError, "could not buffer the data")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]any{"buffered": len(samples)})
}

func localName(token string) string {
	if len(token) > 8 {
		return "local " + token[:8] + "…"
	}
	return "local"
}

// Status describes the buffers and sources.
type Status struct {
	Buffers []BufferStatus `json:"buffers"`
	Sources []PollStatus   `json:"sources"`
	Rules   []RuleStatus   `json:"rules,omitempty"`
}

type BufferStatus struct {
	Name         string     `json:"name"`
	BacklogBytes int64      `json:"backlogBytes"`
	Sent         int64      `json:"sent"`
	Dropped      int64      `json:"dropped"`
	LastForward  *time.Time `json:"lastForward,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
}

type PollStatus struct {
	Kind      string     `json:"kind"`
	Name      string     `json:"name"`
	Address   string     `json:"address"`
	LastPoll  *time.Time `json:"lastPoll,omitempty"`
	LastError string     `json:"lastError,omitempty"`
	Errors    int64      `json:"errors"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// own describes the sources of this agent alone.
func (a *Agent) own() []PollStatus {
	b := Agent{polls: a.polls, cameras: a.cameras}
	a.mu.Lock()
	defer a.mu.Unlock()
	return b.Status().Sources
}

func (a *Agent) Status() Status {
	var s Status
	for _, r := range a.rules {
		s.Rules = append(s.Rules, r.status(a.now()))
	}
	for _, w := range a.winds {
		s.Rules = append(s.Rules, w.status(a.now()))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, qs := range a.queues {
		s.Buffers = append(s.Buffers, BufferStatus{Name: qs.name, BacklogBytes: qs.q.Size(), Sent: qs.sent,
			Dropped: qs.dropped, LastForward: timePtr(qs.lastForward), LastError: qs.lastError})
	}
	for _, ps := range a.polls {
		s.Sources = append(s.Sources, PollStatus{Kind: ps.src.Kind(), Name: ps.src.Name(), Address: ps.src.Address(),
			LastPoll: timePtr(ps.lastPoll), LastError: ps.lastErr, Errors: ps.errors})
	}
	for _, c := range a.cameras {
		b, p := c.status()
		s.Buffers, s.Sources = append(s.Buffers, b), append(s.Sources, p)
	}
	if a.app != nil {
		if b := a.app(); b != nil {
			more := b.Status()
			s.Buffers, s.Sources = append(s.Buffers, more.Buffers...), append(s.Sources, more.Sources...)
		}
	}
	sort.Slice(s.Buffers, func(i, j int) bool { return s.Buffers[i].Name < s.Buffers[j].Name })
	sort.Slice(s.Sources, func(i, j int) bool { return s.Sources[i].Name < s.Sources[j].Name })
	return s
}

// reportSelf buffers the edge node's own health under its token.
func (a *Agent) reportSelf() {
	st := a.Status()
	var backlog, dropped, pollErrors int64
	for _, b := range st.Buffers {
		backlog += b.BacklogBytes
		dropped += b.Dropped
	}
	for _, p := range st.Sources {
		pollErrors += p.Errors
	}
	qs, err := a.queue(a.cfg.Token, "edge")
	if err != nil {
		return
	}
	qs.q.Append(line(a.now(), map[string]any{"edge.backlog_bytes": backlog, "edge.dropped_samples": dropped,
		"edge.poll_errors": pollErrors}))
}
