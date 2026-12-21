package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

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

	mu     sync.Mutex
	queues map[string]*queueState // by device token
	polls  map[string]*pollState  // by Modbus device name
}

type queueState struct {
	name        string
	q           *Queue
	lastForward time.Time
	lastError   string
	retryAt     time.Time
	sent        int64
	dropped     int64
}

type pollState struct {
	dev      *ModbusDevice
	client   *modbus.Client
	lastPoll time.Time
	lastErr  string
	errors   int64
}

// New prepares an agent; Run starts it.
func New(cfg *Config, log *slog.Logger) (*Agent, error) {
	if log == nil {
		log = slog.Default()
	}
	a := &Agent{cfg: cfg, http: &http.Client{Timeout: 30 * time.Second}, log: log, now: time.Now,
		queues: map[string]*queueState{}, polls: map[string]*pollState{}}
	for i := range cfg.Modbus {
		d := &cfg.Modbus[i]
		if _, err := a.queue(d.Token, d.Name); err != nil {
			return nil, err
		}
		a.polls[d.Name] = &pollState{dev: d, client: modbus.NewClient(d.Address)}
	}
	if cfg.Token != "" {
		if _, err := a.queue(cfg.Token, "edge"); err != nil {
			return nil, err
		}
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
func (a *Agent) SetClock(now func() time.Time) { a.now = now }

// PollAll reads every Modbus device once.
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
		ps.client.Close()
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
	qs := &queueState{name: name, q: q}
	a.queues[token] = qs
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
		every(ps.dev.Every.or(10*time.Second), func(context.Context) { a.Poll(ps) })
	}
	every(a.cfg.ForwardEvery.or(5*time.Second), func(ctx context.Context) { a.Forward(ctx) })
	if len(a.cfg.Modbus) > 0 {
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
		ps.client.Close()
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
			values[p.Stream] = v*p.Scale + p.Offset
		}
	}
	return values, errs
}

// Poll reads one Modbus device and buffers what it got.
func (a *Agent) Poll(ps *pollState) {
	ts := a.now()
	values, errs := Read(ps.client, ps.dev)
	a.mu.Lock()
	ps.lastPoll = ts
	ps.lastErr = ""
	if len(errs) > 0 {
		ps.errors++
		ps.lastErr = errors.Join(errs...).Error()
	}
	a.mu.Unlock()
	if len(errs) > 0 {
		a.log.Warn("modbus read failed", "device", ps.dev.Name, "err", errors.Join(errs...))
	}
	if len(values) == 0 {
		return
	}
	qs, err := a.queue(ps.dev.Token, ps.dev.Name)
	if err == nil {
		err = qs.q.Append(line(ts, values))
	}
	if err != nil {
		a.log.Error("buffering failed", "device", ps.dev.Name, "err", err)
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

func (a *Agent) forwardOne(ctx context.Context, token string) {
	a.mu.Lock()
	qs := a.queues[token]
	wait := a.now().Before(qs.retryAt)
	a.mu.Unlock()
	if wait {
		return
	}
	for i := 0; i < 50 && ctx.Err() == nil; i++ { // at most 50 batches a round per device
		lines, mark, err := qs.q.Peek(forwardBatch)
		if err != nil || len(lines) == 0 {
			return
		}
		body := append([]byte{'['}, bytes.Join(lines, []byte{','})...)
		body = append(body, ']')
		status, msg, err := a.post(ctx, "/api/v1/ingest", token, body)
		a.mu.Lock()
		switch {
		case err == nil && status == http.StatusAccepted:
			qs.q.Ack(mark)
			qs.sent += int64(len(lines))
			qs.lastForward, qs.lastError = a.now(), ""
		case err == nil && status == http.StatusBadRequest:
			// The server will never take this batch; keeping it would block
			// everything behind it.
			qs.q.Ack(mark)
			qs.dropped += int64(len(lines))
			qs.lastError = "dropped a batch the server refused: " + msg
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
// point. Params: {"stream": "setpoint", "value": 21.5}.
const WriteCommand = "modbus_write"

type command struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Params json.RawMessage `json:"params"`
}

// Commands fetches and carries out pending commands for every Modbus device.
func (a *Agent) Commands(ctx context.Context) {
	for _, ps := range a.polls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.Server+"/api/v1/device/commands", nil)
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Device "+ps.dev.Token)
		res, err := a.http.Do(req)
		if err != nil {
			return // offline; try again next round
		}
		var out struct {
			Items []command `json:"items"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			continue
		}
		for _, c := range out.Items {
			result := map[string]any{"ok": true}
			if err := a.execute(ps, c); err != nil {
				result = map[string]any{"ok": false, "error": err.Error()}
			}
			b, _ := json.Marshal(result)
			if _, msg, err := a.post(ctx, "/api/v1/device/commands/"+c.ID, ps.dev.Token, b); err != nil {
				a.log.Warn("could not report a command result", "device", ps.dev.Name, "err", err, "msg", msg)
			}
		}
	}
}

func (a *Agent) execute(ps *pollState, c command) error {
	if c.Name != WriteCommand {
		return fmt.Errorf("this edge node only handles %s", WriteCommand)
	}
	var p struct {
		Stream string          `json:"stream"`
		Value  json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(c.Params, &p); err != nil {
		return errors.New(`params must be {"stream": ..., "value": ...}`)
	}
	var pt *ModbusPoint
	for i := range ps.dev.Points {
		if ps.dev.Points[i].Stream == p.Stream {
			pt = &ps.dev.Points[i]
		}
	}
	if pt == nil || !pt.Writable {
		return fmt.Errorf("%q is not a writable point on %s", p.Stream, ps.dev.Name)
	}
	unit := byte(ps.dev.Unit)
	if pt.Table == "coil" {
		var on bool
		if err := json.Unmarshal(p.Value, &on); err != nil {
			return errors.New("a coil takes true or false")
		}
		return ps.client.WriteCoil(unit, uint16(pt.Address), on)
	}
	var v float64
	if err := json.Unmarshal(p.Value, &v); err != nil {
		return errors.New("a register takes a number")
	}
	regs, err := modbus.Encode(pt.Type, (v-pt.Offset)/pt.Scale, pt.WordSwap)
	if err != nil {
		return err
	}
	if err := ps.client.WriteRegisters(unit, uint16(pt.Address), regs); err != nil {
		return err
	}
	a.log.Info("wrote point", "device", ps.dev.Name, "stream", pt.Stream, "value", v)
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
		fail(http.StatusRequestEntityTooLarge, "payload too large or unreadable")
		return
	}
	samples, err := ingest.ParseMany(body, a.now())
	if err != nil {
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

// Status describes the buffers and pollers.
type Status struct {
	Buffers []BufferStatus `json:"buffers"`
	Modbus  []PollStatus   `json:"modbus"`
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

func (a *Agent) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	var s Status
	for _, qs := range a.queues {
		s.Buffers = append(s.Buffers, BufferStatus{Name: qs.name, BacklogBytes: qs.q.Size(), Sent: qs.sent,
			Dropped: qs.dropped, LastForward: timePtr(qs.lastForward), LastError: qs.lastError})
	}
	for _, ps := range a.polls {
		s.Modbus = append(s.Modbus, PollStatus{Name: ps.dev.Name, Address: ps.dev.Address,
			LastPoll: timePtr(ps.lastPoll), LastError: ps.lastErr, Errors: ps.errors})
	}
	sort.Slice(s.Buffers, func(i, j int) bool { return s.Buffers[i].Name < s.Buffers[j].Name })
	sort.Slice(s.Modbus, func(i, j int) bool { return s.Modbus[i].Name < s.Modbus[j].Name })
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
	for _, p := range st.Modbus {
		pollErrors += p.Errors
	}
	qs, err := a.queue(a.cfg.Token, "edge")
	if err != nil {
		return
	}
	qs.q.Append(line(a.now(), map[string]any{"edge.backlog_bytes": backlog, "edge.dropped_samples": dropped,
		"edge.poll_errors": pollErrors}))
}
