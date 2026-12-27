// Package beaconsim is a simulated roadside flashing beacon that is switched
// with HTTP requests, for testing software that runs beacons. It shares no
// code with the client in internal/edge.
//
// Real beacons have no common protocol, so it answers in two ways that stand
// for many: a JSON interface of its own, and the addresses of a network relay
// (state.xml and state.json, as ControlByWeb documents them for its relays).
package beaconsim

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Config is what a beacon is like.
type Config struct {
	Name string
	// SignIn is none, basic, digest or bearer. A bearer token is the Password.
	SignIn             string
	Username, Password string
}

// What the lamps can be like.
const (
	LampsWork  = "work"
	LampsOut   = "out"   // switched on, but dark; the beacon notices
	LampsStuck = "stuck" // they flash whatever it is told
)

// Beacon is one simulated beacon.
type Beacon struct {
	cfg   Config
	nonce string

	mu      sync.Mutex
	now     func() time.Time
	on      bool
	until   time.Time // when it goes off by itself; zero for never
	lamps   string
	silent  bool // does not answer the network
	refuses bool // answers 503 to everything
	ignores bool // says yes to commands and does nothing
	delay   time.Duration
	battery float64
	seq     int
	log     []Exchange
}

// Exchange is a request and what came of it.
type Exchange struct {
	Seq     int       `json:"seq"`
	Time    time.Time `json:"time"`
	From    string    `json:"from"`
	Request string    `json:"request"`
	Body    string    `json:"body,omitempty"`
	Status  int       `json:"status"` // 0 when it did not answer
	Changes bool      `json:"changes"`
}

// New makes a beacon that is dark.
func New(c Config) (*Beacon, error) {
	switch c.SignIn {
	case "", "none":
		c.SignIn = "none"
	case "basic", "digest", "bearer":
		if c.Password == "" {
			return nil, errors.New("a sign-in needs a password")
		}
	default:
		return nil, errors.New("the sign-in is none, basic, digest or bearer")
	}
	return &Beacon{cfg: c, nonce: random(), now: time.Now, lamps: LampsWork, battery: 12.9}, nil
}

// Name is what the beacon is called.
func (b *Beacon) Name() string { return b.cfg.Name }

// State is what the page shows.
type State struct {
	On          bool    `json:"on"`          // the relay
	Flashing    bool    `json:"flashing"`    // the lamps
	SecondsLeft int     `json:"secondsLeft"` // 0 when it does not go off by itself
	Lamps       string  `json:"lamps"`
	Answers     bool    `json:"answers"`
	Refuses     bool    `json:"refuses"`
	Ignores     bool    `json:"ignores"`
	DelayMS     int     `json:"delayMs"`
	Battery     float64 `json:"battery"`
	SignIn      string  `json:"signIn"`
}

// State returns the state now.
func (b *Beacon) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state()
}

func (b *Beacon) state() State {
	now := b.now()
	if b.on && !b.until.IsZero() && !now.Before(b.until) {
		b.on, b.until = false, time.Time{}
	}
	s := State{On: b.on, Flashing: b.on && b.lamps == LampsWork || b.lamps == LampsStuck, Lamps: b.lamps, Answers: !b.silent, Refuses: b.refuses,
		Ignores: b.ignores, DelayMS: int(b.delay / time.Millisecond), Battery: b.battery, SignIn: b.cfg.SignIn}
	if b.on && !b.until.IsZero() {
		s.SecondsLeft = int((b.until.Sub(now) + time.Second - 1) / time.Second)
	}
	return s
}

// command does what a request asks, for some seconds or, with 0, until it is
// told otherwise.
func (b *Beacon) command(on bool, seconds int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.ignores {
		b.set(on, seconds)
	}
}

func (b *Beacon) set(on bool, seconds int) {
	b.on, b.until = on, time.Time{}
	if on && seconds > 0 {
		b.until = b.now().Add(time.Duration(seconds) * time.Second)
	}
}

// Action is something a person does to the beacon, or that befalls it.
type Action struct {
	Do    string  `json:"do"`
	On    bool    `json:"on"`
	Value float64 `json:"value"`
	Text  string  `json:"text"`
}

// Do carries out an action.
func (b *Beacon) Do(a Action) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch a.Do {
	case "switch": // by hand, at the cabinet
		b.set(a.On, 0)
	case "restart": // the power fails for a moment
		b.set(false, 0)
	case "lamps":
		if a.Text != LampsWork && a.Text != LampsOut && a.Text != LampsStuck {
			return errors.New("lamps work, are out or are stuck")
		}
		b.lamps = a.Text
	case "answers":
		b.silent = !a.On
	case "refuses":
		b.refuses = a.On
	case "ignores":
		b.ignores = a.On
	case "delay":
		if a.Value < 0 || a.Value > 60000 {
			return errors.New("the delay is 0 to 60000 ms")
		}
		b.delay = time.Duration(a.Value) * time.Millisecond
	case "battery":
		if a.Value < 0 || a.Value > 30 {
			return errors.New("the battery has 0 to 30 V")
		}
		b.battery = a.Value
	default:
		return fmt.Errorf("unknown action %q", a.Do)
	}
	return nil
}

// Log returns the requests after one with that number.
func (b *Beacon) Log(after int) []Exchange {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []Exchange{}
	for _, e := range b.log {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out
}

func (b *Beacon) note(e Exchange) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e.Seq, e.Time = b.seq, b.now()
	if b.log = append(b.log, e); len(b.log) > 300 {
		b.log = b.log[len(b.log)-300:]
	}
}
