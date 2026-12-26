// Package camsim is a simulated network camera, fixed or with pan, tilt and
// zoom, for testing software that uses cameras. It speaks ONVIF (Profile S,
// and T's media service) with RTSP video in H.264 and JPEG snapshots, and
// can be found with WS-Discovery. It shares no protocol code with the rest
// of SignalsMesh on purpose, so that a misreading of a standard in one shows
// up against the other.
package camsim

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"strconv"
	"sync"
	"time"
)

// Config describes a camera.
type Config struct {
	Name     string
	Fixed    bool // no pan, tilt or zoom
	Media2   bool // also offer the media service of Profile T
	Username string
	Password string // empty lets everyone in
	FPS      int    // frames a second, default 10
	RTSPPort int    // to tell clients
	Clock    func() time.Time
}

// Camera is one simulated camera.
type Camera struct {
	cfg  Config
	uuid string

	mu      sync.Mutex
	pos     [3]float64 // pan and tilt in degrees, zoom as a factor
	speed   [3]float64 // from -1 to 1
	until   time.Time  // when the move ends
	target  *[3]float64
	moved   time.Time // when pos was worked out
	presets []preset
	nextID  int
	home    [3]float64
	faults  faults
	nonce   string // for Digest sign-ins
	log     []Exchange
	seq     int
	casts   map[string]*cast
	viewers map[string]int // by profile
}

type preset struct {
	token, name string
	pos         [3]float64
}

// Limits of the movement.
const (
	maxPan   = 170.0
	minTilt  = -60.0
	maxTilt  = 20.0
	maxZoom  = 20.0
	panSpeed = 50.0 // degrees a second at full speed, without zoom
)

type faults struct {
	offline     bool
	noVideo     bool
	noSnapshot  bool
	motorStuck  bool
	badAddress  bool // gives out addresses that lead nowhere, as behind NAT
	clockOffset time.Duration
}

// profile is a way the camera offers its picture.
type profile struct {
	token, name   string
	width, height int
	kbps          int
}

var profiles = []profile{{"Profile_1", "mainStream", 1280, 720, 4096}, {"Profile_2", "subStream", 640, 360, 1024}}

func findProfile(token string) *profile {
	for i := range profiles {
		if profiles[i].token == token {
			return &profiles[i]
		}
	}
	return nil
}

// New makes a camera.
func New(cfg Config) (*Camera, error) {
	if cfg.FPS == 0 {
		cfg.FPS = 10
	}
	if cfg.FPS < 1 || cfg.FPS > 30 {
		return nil, errors.New("frames a second must be 1 to 30")
	}
	if cfg.Name == "" {
		cfg.Name = "camera"
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	c := &Camera{cfg: cfg, uuid: uuidFor(cfg.Name, cfg.RTSPPort), nonce: uuidFor(cfg.Name+rand.Text(), 0),
		casts: map[string]*cast{}, viewers: map[string]int{}}
	c.home = [3]float64{12, -8, 1}
	c.pos, c.moved = c.home, cfg.Clock()
	if !cfg.Fixed {
		for _, p := range []preset{{name: "Northbound", pos: [3]float64{9, -5, 3}}, {name: "Southbound", pos: [3]float64{168, -6, 2.5}}, {name: "Depot", pos: [3]float64{-110, 1.5, 2.2}}} {
			c.nextID++
			p.token = strconv.Itoa(c.nextID)
			c.presets = append(c.presets, p)
		}
	}
	return c, nil
}

// Name is the camera's name.
func (c *Camera) Name() string { return c.cfg.Name }

// advance works out where the camera points now.
func (c *Camera) advance() {
	now := c.cfg.Clock()
	from := c.moved
	c.moved = now
	if c.cfg.Fixed || c.faults.motorStuck {
		c.speed, c.target = [3]float64{}, nil
		return
	}
	if c.target != nil {
		dt := now.Sub(from).Seconds()
		there := true
		for i, rate := range [3]float64{100, 60, 8} {
			d := c.target[i] - c.pos[i]
			if step := rate * dt; math.Abs(d) > step {
				c.pos[i] += math.Copysign(step, d)
				there = false
			} else {
				c.pos[i] = c.target[i]
			}
		}
		if there {
			c.target = nil
		}
		return
	}
	if c.speed == [3]float64{} {
		return
	}
	end := now
	if c.until.Before(now) {
		end = c.until
	}
	if dt := end.Sub(from).Seconds(); dt > 0 {
		slow := panSpeed / math.Sqrt(c.pos[2])
		c.pos[0] = min(max(c.pos[0]+c.speed[0]*slow*dt, -maxPan), maxPan)
		c.pos[1] = min(max(c.pos[1]+c.speed[1]*slow*0.6*dt, minTilt), maxTilt)
		c.pos[2] = min(max(c.pos[2]*math.Exp(c.speed[2]*dt), 1), maxZoom)
	}
	if !c.until.After(now) {
		c.speed = [3]float64{}
	}
}

func (c *Camera) moving() bool { return c.target != nil || c.speed != [3]float64{} }

// normal gives a position in ONVIF's generic space, and back.
func normal(p [3]float64) [3]float64 {
	return [3]float64{p[0] / maxPan, (p[1]-minTilt)/(maxTilt-minTilt)*2 - 1, (p[2] - 1) / (maxZoom - 1)}
}

func fromNormal(n [3]float64) [3]float64 {
	return [3]float64{n[0] * maxPan, (n[1]+1)/2*(maxTilt-minTilt) + minTilt, n[2]*(maxZoom-1) + 1}
}

// frame draws what the camera sees now.
func (c *Camera) frame(p *profile, img *image.YCbCr) {
	c.mu.Lock()
	c.advance()
	pos, now, dark := c.pos, c.now(), c.faults.noVideo
	c.mu.Unlock()
	v := &view{img: img, w: p.width, h: p.height, pan: pos[0], tilt: pos[1], scale: float64(p.width) / wideView * pos[2]}
	if dark {
		for y := range v.h {
			v.span(y, 0, v.w, rgb(20, 20, 24))
		}
		size := float64(v.h / 60)
		v.text("NO VIDEO", (float64(v.w)-textWidth("NO VIDEO", size))/2, float64(v.h)/2-3*size, size, rgb(230, 230, 230))
	} else {
		v.draw(now)
	}
	where := ""
	if !c.cfg.Fixed {
		where = fmt.Sprintf("PAN %.0f TILT %.0f ZOOM %.1fx", pos[0], pos[1], pos[2])
	}
	v.overlay(c.cfg.Name, where, now)
}

// now is the time on the camera's clock.
func (c *Camera) now() time.Time { return c.cfg.Clock().Add(c.faults.clockOffset) }

func newImage(p *profile) *image.YCbCr {
	return image.NewYCbCr(image.Rect(0, 0, p.width, p.height), image.YCbCrSubsampleRatio420)
}

// Snapshot is the picture now, as JPEG.
func (c *Camera) Snapshot(token string) ([]byte, error) {
	p := findProfile(token)
	if p == nil {
		return nil, errors.New("no such profile")
	}
	img := newImage(p)
	c.frame(p, img)
	var b bytes.Buffer
	err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80})
	return b.Bytes(), err
}

// Exchange is a request the camera answered.
type Exchange struct {
	Seq    int       `json:"seq"`
	Time   time.Time `json:"time"`
	From   string    `json:"from"`
	What   string    `json:"what"`
	Detail string    `json:"detail,omitempty"`
	Result string    `json:"result"`
}

func (c *Camera) note(from, what, detail, result string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	c.log = append(c.log, Exchange{c.seq, c.cfg.Clock(), from, what, detail, result})
	if len(c.log) > 300 {
		c.log = c.log[len(c.log)-200:]
	}
}

// State is how the camera is, for the web page.
type State struct {
	Name        string         `json:"name"`
	Fixed       bool           `json:"fixed"`
	Pan         float64        `json:"pan"`
	Tilt        float64        `json:"tilt"`
	Zoom        float64        `json:"zoom"`
	Moving      bool           `json:"moving"`
	Presets     []string       `json:"presets"`
	Viewers     map[string]int `json:"viewers"` // streams being played, by profile name
	Online      bool           `json:"online"`
	Video       bool           `json:"video"`
	Snapshots   bool           `json:"snapshots"`
	Motor       bool           `json:"motor"`
	GoodAddress bool           `json:"goodAddress"`
	ClockOffset int            `json:"clockOffset"` // seconds
	Clock       string         `json:"clock"`
	SignIn      string         `json:"signIn"` // the user name, or "" when open
}

// State returns the camera's state now.
func (c *Camera) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advance()
	round := func(v float64) float64 { return math.Round(v*10) / 10 }
	s := State{Name: c.cfg.Name, Fixed: c.cfg.Fixed, Pan: round(c.pos[0]), Tilt: round(c.pos[1]), Zoom: round(c.pos[2]), Moving: c.moving(),
		Presets: []string{}, Viewers: map[string]int{}, Online: !c.faults.offline, Video: !c.faults.noVideo, Snapshots: !c.faults.noSnapshot,
		Motor: !c.faults.motorStuck, GoodAddress: !c.faults.badAddress, ClockOffset: int(c.faults.clockOffset / time.Second),
		Clock: c.now().Format("2006-01-02 15:04:05")}
	if c.cfg.Password != "" {
		s.SignIn = c.cfg.Username
	}
	for _, p := range c.presets {
		s.Presets = append(s.Presets, p.token+" "+p.name)
	}
	for _, p := range profiles {
		s.Viewers[p.name] = c.viewers[p.token]
	}
	return s
}

// Action is something a person does to the simulated camera.
type Action struct {
	Do    string `json:"do"`
	On    bool   `json:"on"`
	Value int    `json:"value"`
}

// Do carries out an action: online, video, snapshots, motor or goodAddress
// (on: working), or clockOffset (value: seconds).
func (c *Camera) Do(a Action) error {
	c.mu.Lock()
	c.advance()
	f := &c.faults
	hangUp := false
	switch a.Do {
	case "online":
		f.offline, hangUp = !a.On, !a.On
	case "video":
		f.noVideo = !a.On
	case "snapshots":
		f.noSnapshot = !a.On
	case "motor":
		f.motorStuck = !a.On
	case "goodAddress":
		f.badAddress = !a.On
	case "clockOffset":
		if a.Value < -1e8 || a.Value > 1e8 {
			c.mu.Unlock()
			return errors.New("the clock can be off by three years at most")
		}
		f.clockOffset = time.Duration(a.Value) * time.Second
	default:
		c.mu.Unlock()
		return fmt.Errorf("no such action: %q", a.Do)
	}
	var casts []*cast
	if hangUp {
		for _, k := range c.casts {
			casts = append(casts, k)
		}
	}
	c.mu.Unlock()
	for _, k := range casts {
		k.hangUp()
	}
	return nil
}

func (c *Camera) offline() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.faults.offline
}

// cast encodes one profile while someone watches it.
type cast struct {
	c       *Camera
	p       *profile
	mu      sync.Mutex
	watch   map[chan []byte]bool
	running bool
	key     bool // someone new needs a key frame
	sps     []byte
	pps     []byte
}

func (c *Camera) cast(p *profile) *cast {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := c.casts[p.token]
	if k == nil {
		e := newEncoder(p.width, p.height, 30)
		k = &cast{c: c, p: p, watch: map[chan []byte]bool{}, sps: e.sps, pps: e.pps}
		c.casts[p.token] = k
	}
	return k
}

// join returns a channel of coded pictures that starts with a key frame. It
// is closed when the camera hangs up or the reader falls behind.
func (k *cast) join() chan []byte {
	ch := make(chan []byte, 30)
	k.mu.Lock()
	k.watch[ch], k.key = true, true
	if !k.running {
		k.running = true
		go k.run()
	}
	k.count()
	k.mu.Unlock()
	return ch
}

func (k *cast) leave(ch chan []byte) {
	k.mu.Lock()
	delete(k.watch, ch)
	k.count()
	k.mu.Unlock()
}

func (k *cast) count() {
	k.c.mu.Lock()
	k.c.viewers[k.p.token] = len(k.watch)
	k.c.mu.Unlock()
}

func (k *cast) hangUp() {
	k.mu.Lock()
	for ch := range k.watch {
		close(ch)
		delete(k.watch, ch)
	}
	k.count()
	k.mu.Unlock()
}

func (k *cast) run() {
	fps := k.c.cfg.FPS
	e, img := newEncoder(k.p.width, k.p.height, 30), newImage(k.p)
	tick := time.NewTicker(time.Second / time.Duration(fps))
	defer tick.Stop()
	for n := 0; ; n++ {
		k.mu.Lock()
		if len(k.watch) == 0 {
			k.running = false
			k.mu.Unlock()
			return
		}
		key := k.key || n%(2*fps) == 0
		k.key = false
		k.mu.Unlock()
		if key {
			n = 0
		}
		k.c.frame(k.p, img)
		nal := e.encode(img, key)
		k.mu.Lock()
		for ch := range k.watch {
			select {
			case ch <- nal:
			default:
				close(ch)
				delete(k.watch, ch)
			}
		}
		k.count()
		k.mu.Unlock()
		<-tick.C
	}
}
