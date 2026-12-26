package dmssim

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"
)

//go:embed page.html
var pageHTML []byte

// Web serves a page that shows the signs and breaks them on request. With
// localOnly it answers only requests addressed to this computer, so that a
// web site can't reach it by pointing a name of its own here.
func Web(signs []*Sign, addresses []string, localOnly bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		w.Write(pageHTML)
	})
	mux.HandleFunc("GET /api/signs", func(w http.ResponseWriter, r *http.Request) {
		type entry struct {
			Name    string `json:"name"`
			Address string `json:"address"`
			Version int    `json:"version"`
		}
		list := []entry{}
		for i, s := range signs {
			list = append(list, entry{s.name(), addresses[i], s.cfg.Version})
		}
		reply(w, list)
	})
	sign := func(w http.ResponseWriter, r *http.Request) *Sign {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 1 || n > len(signs) {
			http.Error(w, "no such sign", http.StatusNotFound)
			return nil
		}
		return signs[n-1]
	}
	mux.HandleFunc("GET /api/signs/{n}", func(w http.ResponseWriter, r *http.Request) {
		if s := sign(w, r); s != nil {
			reply(w, s.State())
		}
	})
	mux.HandleFunc("GET /api/signs/{n}/events", func(w http.ResponseWriter, r *http.Request) {
		if s := sign(w, r); s != nil {
			s.stream(w, r)
		}
	})
	mux.HandleFunc("POST /api/signs/{n}/actions", func(w http.ResponseWriter, r *http.Request) {
		s := sign(w, r)
		if s == nil {
			return
		}
		var a Action
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
		if err == nil {
			err = json.Unmarshal(b, &a)
		}
		if err == nil {
			err = s.Do(a)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, s.State())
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

func (s *Sign) name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Name
}

// State is what the sign shows and how it is.
type State struct {
	Name          string   `json:"name"`
	Version       int      `json:"version"` // of NTCIP 1203
	Kind          string   `json:"kind"`
	Width         int      `json:"width"`
	Height        int      `json:"height"`
	CharWidth     int      `json:"charWidth"`
	CharHeight    int      `json:"charHeight"`
	Online        bool     `json:"online"`
	PowerOn       bool     `json:"powerOn"`
	Communicating bool     `json:"communicating"`
	Multi         string   `json:"multi"`
	Owner         string   `json:"owner"`
	Priority      int      `json:"priority"`
	Beacon        bool     `json:"beacon"`
	Pages         int      `json:"pages"`
	MinutesLeft   int      `json:"minutesLeft"` // -1 for no end
	Source        string   `json:"source"`
	TableSource   string   `json:"tableSource"`
	Mode          string   `json:"mode"`
	LocalSwitch   bool     `json:"localSwitch"`
	ActivateError string   `json:"activateError"`
	SyntaxError   string   `json:"syntaxError"`
	Errors        []string `json:"errors"` // shortErrorStatus
	Stored        int      `json:"stored"`
	Capacity      int      `json:"capacity"`
	Brightness    int      `json:"brightness"` // percent of full light
	Photocell     int      `json:"photocell"`  // percent of full daylight
	FailedPixels  int      `json:"failedPixels"`
	Door          bool     `json:"door"`
	Fan           bool     `json:"fan"`
	LinePower     bool     `json:"linePower"`
	PhotocellOK   bool     `json:"photocellOK"`
	ControllerOK  bool     `json:"controllerOK"`
	CabinetTemp   int      `json:"cabinetTemp"`
	Temperature   int      `json:"temperature"`
	Speed         int      `json:"speed"`
	SpeedSensor   string   `json:"speedSensor"` // none, ok or failed
	Loss          int      `json:"loss"`        // percent
	DelayMS       int      `json:"delayMs"`
	Clock         string   `json:"clock"`
}

var (
	shortErrors  = []string{"other", "communications", "power", "attached device", "lamp", "pixel", "photocell", "message", "controller", "temperature", "fan", "critical temperature", "drum", "door", "humidity"}
	speedSensors = []string{"none", "ok", "failed"}
	memoryNames  = []string{"", "other", "permanent", "changeable", "volatile", "currentBuffer", "schedule", "blank"}
)

// State returns the sign's state as it is now.
func (s *Sign) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance()
	return s.state()
}

func (s *Sign) state() State {
	st := State{Name: s.cfg.Name, Version: s.cfg.Version, Kind: s.cfg.Kind, Width: s.cfg.Width, Height: s.cfg.Height,
		CharWidth: s.marks.charWidth, CharHeight: s.marks.charHeight,
		Online: s.online(), PowerOn: !s.power.off, Communicating: !s.silent, Multi: latin(s.current.multi), Owner: s.current.owner,
		Priority: s.current.priority, Beacon: s.online() && s.current.beacon == 1, MinutesLeft: s.minutesLeft(),
		Source: sourceNames[s.sourceMode], Mode: modeNames[s.mode], LocalSwitch: s.localSwitch,
		TableSource:   fmt.Sprintf("%s %d", memoryNames[s.source[0]], int(s.source[1])<<8|int(s.source[2])),
		ActivateError: s.activateName(), SyntaxError: syntaxNames[s.syntax], Errors: []string{},
		Capacity: len(s.changeable), Brightness: s.light.output() * 100 / 65535, Photocell: s.light.photocell * 100 / maxPhotocell,
		FailedPixels: len(s.failedPixels), Door: s.faults.door, Fan: s.faults.fans != 0, LinePower: !s.faults.power,
		PhotocellOK: !s.faults.photocell, ControllerOK: !s.faults.controller, CabinetTemp: s.faults.cabinetTemp,
		Temperature: s.things.temperature, Speed: s.things.speed, SpeedSensor: speedSensors[s.things.speedSensor],
		Loss: s.drop, DelayMS: int(s.delay / time.Millisecond), Clock: s.plan.local(s.clock()).Format("2006-01-02 15:04:05")}
	if s.showing != nil {
		st.Pages = len(s.showing.pages)
	}
	if st.MinutesLeft == infinite {
		st.MinutesLeft = -1
	}
	if s.syntax != synNone {
		st.SyntaxError += fmt.Sprintf(" at character %d", s.syntaxPos+1)
	}
	for i, name := range shortErrors {
		if s.shortError()>>i&1 == 1 {
			st.Errors = append(st.Errors, name)
		}
	}
	for _, r := range s.changeable {
		if r.status != statusNotUsed {
			st.Stored++
		}
	}
	return st
}

func latin(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// Picture is what the face of the sign shows now: red, green and blue for
// each pixel, by rows from the top left; all 0 is dark.
func (s *Sign) Picture() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance()
	return colorBytes(s.picture())
}

func colorBytes(pix []rgb) []byte {
	out := make([]byte, 0, 3*len(pix))
	for _, c := range pix {
		out = append(out, byte(c>>16), byte(c>>8), byte(c))
	}
	return out
}

// Action is something a person does to the simulated sign, or that befalls
// it.
type Action struct {
	Do    string `json:"do"`
	On    bool   `json:"on"`
	Value int    `json:"value"`
	Text  string `json:"text"`
}

// Do carries out an action:
//
//	power, communications, linePower, photocellOK, controllerOK (on: working)
//	door, fan (on: open, failed)
//	local (on: the cabinet switch is on local), message (text, in MULTI, while on local)
//	reset, repair, skip (value: minutes)
//	pixels (value: how many more fail), daylight, loss (percent), delay (ms)
//	cabinetTemp, temperature (°C), speed (km/h), speedSensor (text: none, ok, failed)
func (s *Sign) Do(a Action) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advance()
	within := func(low, high int) error {
		if a.Value < low || a.Value > high {
			return fmt.Errorf("the value must be %d to %d", low, high)
		}
		return nil
	}
	var err error
	switch f := &s.faults; a.Do {
	case "power":
		s.setPower(a.On)
	case "communications":
		s.silent = !a.On
	case "linePower":
		f.power = !a.On
	case "photocellOK":
		f.photocell = !a.On
	case "controllerOK":
		if f.controller = !a.On; !a.On {
			s.watchdog++
		}
	case "door":
		f.door = a.On
	case "fan":
		if f.fans = 0; a.On {
			f.fans = 1 << 1
		}
		s.fanBits = f.fans
	case "local":
		if s.localSwitch, s.mode = a.On, modeCentral; a.On {
			s.mode = modeLocal
		}
	case "message":
		return s.showLocal(a.Text)
	case "reset":
		if s.online() {
			s.power.shutdown = s.clock()
		}
	case "repair":
		s.failedPixels = nil
	case "skip":
		if err = within(1, 1440*31); err == nil {
			s.skip += time.Duration(a.Value) * time.Minute
		}
	case "pixels":
		if err = within(1, 200); err == nil {
			s.breakPixels(a.Value)
		}
	case "daylight":
		if err = within(0, 100); err == nil {
			s.light.photocell = a.Value * maxPhotocell / 100
		}
	case "loss":
		if err = within(0, 100); err == nil {
			s.drop = a.Value
		}
	case "delay":
		if err = within(0, 60000); err == nil {
			s.delay = time.Duration(a.Value) * time.Millisecond
		}
	case "cabinetTemp":
		if err = within(-60, 100); err == nil {
			f.cabinetTemp = a.Value
		}
	case "temperature":
		if err = within(-60, 60); err == nil {
			s.things.temperature = a.Value
		}
	case "speed":
		if err = within(0, 255); err == nil {
			s.things.speed = a.Value
		}
	case "speedSensor":
		err = errors.New("the speed sensor is none, ok or failed")
		for i, n := range speedSensors {
			if n == a.Text {
				s.things.speedSensor, err = i, nil
			}
		}
	default:
		return fmt.Errorf("no such action: %q", a.Do)
	}
	s.advance()
	return err
}

// showLocal shows a message typed at the cabinet.
func (s *Sign) showLocal(text string) error {
	if s.mode != modeLocal {
		return errors.New("switch the sign to local control first")
	}
	if !s.online() {
		return errors.New("the sign is off")
	}
	b := []byte{}
	for _, r := range text {
		if r > 0xff {
			return fmt.Errorf("signs have no character %q", string(r))
		}
		b = append(b, byte(r))
	}
	if len(b) > maxMulti {
		return errors.New("the message is too long")
	}
	m, bad := s.markup().parse(b)
	if bad != nil {
		return fmt.Errorf("the message has an error: %s at character %d", syntaxNames[bad.code], bad.pos+1)
	}
	r := &s.volatile[len(s.volatile)-1]
	*r = row{multi: b, owner: "local", priority: 128, status: statusValid}
	r.crc = r.checksum()
	s.source, s.followsTable, s.until = messageCode(memVolatile, len(s.volatile), r.crc), false, time.Time{}
	s.activateError, s.requester = actNone, [4]byte{}
	s.setSyntax(nil)
	s.display(*r, m, sourceLocal)
	return nil
}

func (s *Sign) breakPixels(n int) {
	broken := map[[2]int]bool{}
	for _, f := range s.failedPixels {
		broken[[2]int{f.x, f.y}] = true
	}
	for ; n > 0 && len(broken) < s.cfg.Width*s.cfg.Height; n-- {
		p := [2]int{rand.IntN(s.cfg.Width) + 1, rand.IntN(s.cfg.Height) + 1}
		if broken[p] {
			n++
			continue
		}
		broken[p] = true
		f := pixelFault{x: p[0], y: p[1]} // stuck off, which version 1 has no bit for
		if s.cfg.Version > 1 {
			f.status = 1 << 4
		}
		if rand.IntN(5) == 0 {
			f.status = 1 // stuck on
		}
		// The sign notices while it shows a message.
		s.failedPixels = append(s.failedPixels, f)
		s.pixelRows = append(s.pixelRows, pixelRow{kind: 3, pixelFault: f})
	}
	s.stale = true
}

// stream sends the picture when it changes, new exchanges, and the state
// every second, as server-sent events.
func (s *Sign) stream(w http.ResponseWriter, r *http.Request) {
	out := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	last, seq := "", 0
	var lastState []byte
	for {
		s.mu.Lock()
		s.advance()
		pic := base64.StdEncoding.EncodeToString(colorBytes(s.picture()))
		log := []Exchange{}
		for _, e := range s.log {
			if e.Seq > seq {
				log = append(log, e)
			}
		}
		state, _ := json.Marshal(s.state())
		s.mu.Unlock()
		msg := map[string]any{}
		if pic != last {
			msg["picture"], last = pic, pic
		}
		if len(log) > 0 {
			msg["log"], seq = log, log[len(log)-1].Seq
		}
		if string(state) != string(lastState) {
			msg["state"], lastState = json.RawMessage(state), state
		}
		if len(msg) > 0 {
			b, _ := json.Marshal(msg)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			if out.Flush() != nil {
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
