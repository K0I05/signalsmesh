package edge

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/onvif"
)

// PTZCommand moves a camera. Params are one of
//
//	{"pan": -1..1, "tilt": -1..1, "zoom": -1..1, "seconds": 5}  move at a speed, for at most so long
//	{"stop": true}
//	{"preset": "token or name"}                                 go to a stored position
//	{"home": true}
//	{"savePreset": "name"}                                      store where it points
//	{"deletePreset": "token or name"}
const PTZCommand = "ptz"

// CameraAttribute is the client attribute that says what a camera can do,
// and IntervalAttribute the shared one that sets how often it takes a
// picture: a duration like "30s", or "off".
const (
	CameraAttribute   = "camera"
	IntervalAttribute = "snapshot_every"
)

const (
	minInterval = time.Second
	maxInterval = 7 * 24 * time.Hour
	maxMove     = 30 * time.Second
)

// onvifCamera is what is known about a camera over ONVIF. It is learned on
// first use and again after something failed.
type onvifCamera struct {
	cfg    *Camera
	client *onvif.Client

	mu       sync.Mutex
	known    bool
	info     onvif.Info
	profiles []onvif.Profile
	picture  string // address of the still picture
	presets  []onvif.Preset
}

// learn connects to the camera if that was not done yet.
func (o *onvifCamera) learn(ctx context.Context) error {
	if o.known {
		return nil
	}
	if err := o.client.Connect(ctx); err != nil {
		return err
	}
	profiles, err := o.client.Profiles(ctx)
	if err != nil {
		return err
	}
	o.profiles, o.picture, o.presets = profiles, "", nil
	o.info, _ = o.client.Info(ctx) // good to have
	if p, ok := o.ptzProfile(); ok {
		o.presets, _ = o.client.Presets(ctx, p.Token)
	}
	o.known = true
	return nil
}

// forget has the camera asked again next time: it may have been replaced or
// set up differently.
func (o *onvifCamera) forget() {
	o.mu.Lock()
	o.known = false
	o.mu.Unlock()
}

func (o *onvifCamera) named(name string) (onvif.Profile, error) {
	var have []string
	for _, p := range o.profiles {
		if p.Token == name || strings.EqualFold(p.Name, name) {
			return p, nil
		}
		have = append(have, cmp.Or(p.Name, p.Token))
	}
	return onvif.Profile{}, fmt.Errorf("the camera has no profile %q; it has %s", name, strings.Join(have, ", "))
}

// liveProfile picks what to stream: what the settings name, or the largest
// H.264 picture that is easy on the network, since not every browser plays
// H.265.
func (o *onvifCamera) liveProfile() (onvif.Profile, error) {
	if o.cfg.LiveProfile != "" {
		return o.named(o.cfg.LiveProfile)
	}
	const wide = 1280
	var best onvif.Profile
	rank := func(p onvif.Profile) int { // higher is better
		r := 0
		if p.Encoding == "H264" {
			r = 1 << 30
		}
		if p.Width <= wide {
			return r + 1<<20 + p.Width
		}
		return r + 1<<20 - p.Width
	}
	for _, p := range o.profiles {
		if (p.Encoding == "H264" || p.Encoding == "H265") && (best.Token == "" || rank(p) > rank(best)) {
			best = p
		}
	}
	if best.Token == "" {
		return best, errors.New("the camera has no H.264 or H.265 video to stream; turn it on in the camera's own settings")
	}
	return best, nil
}

// ptzProfile is a profile that the camera can be moved with.
func (o *onvifCamera) ptzProfile() (onvif.Profile, bool) {
	if o.cfg.PTZ != nil && !*o.cfg.PTZ {
		return onvif.Profile{}, false
	}
	if p, err := o.liveProfile(); err == nil && p.PTZ {
		return p, true
	}
	for _, p := range o.profiles {
		if p.PTZ {
			return p, true
		}
	}
	return onvif.Profile{}, false
}

// snapshot fetches a still picture.
func (o *onvifCamera) snapshot(ctx context.Context) ([]byte, error) {
	for {
		address, fresh, err := o.pictureAddress(ctx)
		if err != nil {
			return nil, err
		}
		data, err := o.cfg.fetch(ctx, address)
		if err == nil {
			return data, nil
		}
		o.forget() // some cameras give out addresses that work for a while
		if fresh || ctx.Err() != nil {
			return nil, err
		}
	}
}

func (o *onvifCamera) pictureAddress(ctx context.Context) (address string, fresh bool, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.known && o.picture != "" {
		return o.picture, false, nil
	}
	if err := o.learn(ctx); err != nil {
		return "", true, err
	}
	p := o.profiles[0]
	if o.cfg.Profile != "" {
		if p, err = o.named(o.cfg.Profile); err != nil {
			return "", true, err
		}
	}
	u, err := o.client.SnapshotURI(ctx, p.Token)
	if err != nil {
		var refused *onvif.Fault
		if errors.As(err, &refused) {
			err = fmt.Errorf("the camera gives no address for still pictures (%s); set url to it if there is one", refused.Reason)
		}
		o.known = false
		return "", true, err
	}
	o.picture = u.String()
	return o.picture, true, nil
}

// streamAddress is where the live video is.
func (o *onvifCamera) streamAddress(ctx context.Context) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cfg.Live != nil && !*o.cfg.Live {
		return "", errors.New("live video is turned off for this camera")
	}
	if err := o.learn(ctx); err != nil {
		return "", err
	}
	p, err := o.liveProfile()
	if err != nil {
		return "", err
	}
	u, err := o.client.StreamURI(ctx, p.Token)
	if err != nil {
		o.known = false
		return "", err
	}
	return u.String(), nil
}

// move carries out a ptz command. It reports whether the presets changed.
func (o *onvifCamera) move(ctx context.Context, params json.RawMessage) (bool, error) {
	var in struct {
		Pan, Tilt, Zoom, Seconds float64
		Stop, Home               bool
		Preset                   string
		SavePreset               string
		DeletePreset             string
	}
	if len(params) == 0 || json.Unmarshal(params, &in) != nil {
		return false, errors.New(`params must be {"pan": ..., "tilt": ..., "zoom": ...}, or stop, home, preset, savePreset or deletePreset`)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.learn(ctx); err != nil {
		return false, err
	}
	p, ok := o.ptzProfile()
	if !ok {
		return false, errors.New("this camera can't be moved")
	}
	preset := func(name string) (string, error) {
		for i := range 2 {
			for _, s := range o.presets {
				if s.Token == name || strings.EqualFold(s.Name, name) {
					return s.Token, nil
				}
			}
			if i == 0 { // it may be new
				if list, err := o.client.Presets(ctx, p.Token); err == nil {
					o.presets = list
				}
			}
		}
		return "", fmt.Errorf("the camera has no preset %q", name)
	}
	var err error
	changed := false
	switch {
	case in.Stop:
		err = o.client.Stop(ctx, p.Token)
	case in.Home:
		err = o.client.Home(ctx, p.Token)
	case in.Preset != "":
		var token string
		if token, err = preset(in.Preset); err == nil {
			err = o.client.GotoPreset(ctx, p.Token, token)
		}
	case in.SavePreset != "":
		err, changed = o.client.SavePreset(ctx, p.Token, in.SavePreset), true
	case in.DeletePreset != "":
		var token string
		if token, err = preset(in.DeletePreset); err == nil {
			err, changed = o.client.RemovePreset(ctx, p.Token, token), true
		}
	default:
		for _, v := range []float64{in.Pan, in.Tilt, in.Zoom} {
			if math.Abs(v) > 1 {
				return false, errors.New("pan, tilt and zoom are speeds from -1 to 1")
			}
		}
		if in.Pan == 0 && in.Tilt == 0 && in.Zoom == 0 {
			return false, errors.New("say which way to move, or stop")
		}
		d := time.Duration(in.Seconds * float64(time.Second))
		if d <= 0 {
			d = 5 * time.Second
		}
		err = o.client.Move(ctx, p.Token, in.Pan, in.Tilt, in.Zoom, min(d, maxMove))
	}
	var refused *onvif.Fault
	if err != nil && !errors.As(err, &refused) {
		o.known = false
	}
	if changed && err == nil {
		o.presets, err = o.client.Presets(ctx, p.Token)
	}
	return changed, err
}

// describe says what the camera can do, for the app.
func (o *onvifCamera) describe(ctx context.Context) (map[string]any, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.learn(ctx); err != nil {
		return nil, err
	}
	type profile struct {
		Name     string  `json:"name"`
		Encoding string  `json:"encoding"`
		Width    int     `json:"width"`
		Height   int     `json:"height"`
		FPS      float64 `json:"fps,omitempty"`
	}
	var profiles []profile
	for _, p := range o.profiles {
		profiles = append(profiles, profile{cmp.Or(p.Name, p.Token), p.Encoding, p.Width, p.Height, p.FPS})
	}
	out := map[string]any{"onvif": true, "manufacturer": o.info.Manufacturer, "model": o.info.Model,
		"firmware": o.info.FirmwareVersion, "profiles": profiles}
	if p, err := o.liveProfile(); err == nil && (o.cfg.Live == nil || *o.cfg.Live) {
		out["live"] = cmp.Or(p.Name, p.Token)
	}
	if p, ok := o.ptzProfile(); ok {
		if list, err := o.client.Presets(ctx, p.Token); err == nil {
			o.presets = list
		}
		out["ptz"], out["presets"] = true, append([]onvif.Preset{}, o.presets...)
	}
	return out, nil
}

// ---- the camera and the server ----

// interval is the time between pictures; 0 takes them only when asked.
func (c *cameraState) interval() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.set != nil {
		return *c.set
	}
	if c.dev.Snapshots != nil && !*c.dev.Snapshots {
		return 0
	}
	return c.dev.Every.or(5 * time.Minute)
}

// captureEvery takes pictures at the interval, which may change meanwhile.
func (a *Agent) captureEvery(ctx context.Context, c *cameraState) {
	a.readSettings(ctx, c) // so that the first picture is not one too many
	var last time.Time
	for ctx.Err() == nil {
		var due <-chan time.Time
		var t *time.Timer
		if d := c.interval(); d > 0 {
			t = time.NewTimer(time.Until(last.Add(d)))
			due = t.C
		}
		select {
		case <-ctx.Done():
		case <-c.changed:
		case <-due:
			last = time.Now()
			a.capture(ctx, c)
		}
		if t != nil {
			t.Stop()
		}
	}
}

// readSettings learns from the server how often to take a picture.
func (a *Agent) readSettings(ctx context.Context, c *cameraState) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.Server+"/api/v1/device/attributes", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Device "+c.dev.Token)
	res, err := a.http.Do(req)
	if err != nil {
		return // offline; keep what was set
	}
	defer res.Body.Close()
	var out struct {
		Shared map[string]json.RawMessage `json:"shared"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&out) != nil {
		return
	}
	var set *time.Duration
	if v, ok := out.Shared[IntervalAttribute]; ok {
		d, err := parseInterval(v)
		if err != nil {
			a.log.Warn("ignoring the time between pictures set on the server", "device", c.dev.Name, "err", err)
		} else {
			set = &d
		}
	}
	before := c.interval()
	c.mu.Lock()
	c.set = set
	c.mu.Unlock()
	if c.interval() != before {
		select {
		case c.changed <- struct{}{}:
		default:
		}
	}
}

// parseInterval reads "30s" or "off".
func parseInterval(b json.RawMessage) (time.Duration, error) {
	var s string
	if json.Unmarshal(b, &s) == nil {
		if s == "off" {
			return 0, nil
		}
		if d, err := time.ParseDuration(s); err == nil && d >= minInterval && d <= maxInterval {
			return d, nil
		}
	}
	return 0, fmt.Errorf(`%s must be a time from 1s to 168h, like "30s", or "off"`, IntervalAttribute)
}

// report tells the server what the camera can do, if that is news.
func (a *Agent) report(ctx context.Context, c *cameraState) {
	about := map[string]any{}
	if c.dev.link != nil {
		var err error
		if about, err = c.dev.link.describe(ctx); err != nil {
			c.mu.Lock()
			c.lastErr = err.Error()
			c.mu.Unlock()
			a.log.Warn("camera does not answer", "device", c.dev.Name, "err", err)
			return
		}
	}
	about["every"] = "off"
	if d := c.interval(); d > 0 {
		about["every"] = d.String()
	}
	b, err := json.Marshal(map[string]any{CameraAttribute: about})
	c.mu.Lock()
	same := bytes.Equal(b, c.told)
	c.mu.Unlock()
	if err != nil || same {
		return
	}
	status, msg, err := a.post(ctx, "/api/v1/device/attributes", c.dev.Token, b)
	if err != nil {
		return // offline; next time
	}
	if status != http.StatusNoContent {
		a.log.Warn("could not report what the camera can do", "device", c.dev.Name, "status", status, "err", msg)
		return
	}
	c.mu.Lock()
	c.told = b
	c.mu.Unlock()
}

// tendCamera looks after one camera: it carries out commands and keeps settings
// in step, at once when the server says there is something (see follow) and
// otherwise every so often.
func (a *Agent) tendCamera(ctx context.Context, c *cameraState) {
	poll := time.NewTicker(a.cfg.CommandsEvery.or(5 * time.Second))
	defer poll.Stop()
	const settle = time.Minute
	var looked time.Time
	for ctx.Err() == nil {
		woken := false
		if time.Since(looked) > settle {
			looked = time.Now()
			a.readSettings(ctx, c)
			a.report(ctx, c)
		}
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
			woken = true
		case <-poll.C:
		}
		a.cameraCommands(ctx, c)
		if woken {
			a.readSettings(ctx, c)
			a.reportInterval(ctx, c)
		}
	}
}

// reportInterval reports again when the time between pictures changed.
func (a *Agent) reportInterval(ctx context.Context, c *cameraState) {
	every := "off"
	if d := c.interval(); d > 0 {
		every = d.String()
	}
	c.mu.Lock()
	same := bytes.Contains(c.told, []byte(`"every":"`+every+`"`))
	c.mu.Unlock()
	if !same {
		a.report(ctx, c)
	}
}

// cameraCommands carries out the commands that wait for a camera.
func (a *Agent) cameraCommands(ctx context.Context, c *cameraState) {
	c.acting.Lock()
	defer c.acting.Unlock()
	a.commandsFor(ctx, target{c.dev.Name, c.dev.Token, func(cmd command) error {
		switch cmd.Name {
		case SnapshotCommand:
			return a.capture(ctx, c)
		case PTZCommand:
			if c.dev.link == nil {
				return errors.New("only cameras set up with onvif can be moved")
			}
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			changed, err := c.dev.link.move(ctx, cmd.Params)
			if changed && err == nil {
				a.report(ctx, c)
			}
			return err
		}
		return fmt.Errorf("a camera only handles %s and %s", SnapshotCommand, PTZCommand)
	}})
}

// follow keeps a connection open on which the server says when there is
// something to do, so that a camera moves when its buttons are pressed and
// live video starts when somebody opens it. Without it, as with older
// servers, commands are still fetched every few seconds.
func (a *Agent) follow(ctx context.Context, c *cameraState) {
	client := &http.Client{} // no time limit: the answer goes on
	pause := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := a.followOnce(ctx, client, c)
		if time.Since(start) > time.Minute {
			pause = time.Second
		}
		if errors.Is(err, errNoEvents) {
			pause = 10 * time.Minute
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		pause = min(2*pause, time.Minute)
	}
}

var errNoEvents = errors.New("the server has no events for devices")

// followSilence is how long the server may say nothing at all; it sends
// something every 25 seconds.
const followSilence = time.Minute

func (a *Agent) followOnce(whole context.Context, client *http.Client, c *cameraState) error {
	ctx, cancel := context.WithCancel(whole)
	defer cancel()
	silence := time.AfterFunc(followSilence, cancel)
	defer silence.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.cfg.Server+"/api/v1/device/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Device "+c.dev.Token)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode >= 500 {
			return fmt.Errorf("the server answered %s", res.Status)
		}
		return errNoEvents
	}
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() {
		silence.Reset(followSilence)
		event, ok := strings.CutPrefix(lines.Text(), "event: ")
		if !ok {
			continue
		}
		if event == "video" {
			a.startVideo(whole, c) // which goes on when this connection breaks
			continue
		}
		select { // "ready", "commands", "attributes"
		case c.wake <- struct{}{}:
		default:
		}
	}
	return lines.Err()
}

// CheckCamera connects to a camera and says what it offers: lines to print,
// and whether anything is wrong.
func CheckCamera(ctx context.Context, c *Camera) (lines []string, err error) {
	say := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	if c.link != nil {
		if _, err := c.link.describe(ctx); err != nil {
			return nil, err
		}
		i := c.link.info
		say("%-24s %s", "model", strings.TrimSpace(i.Manufacturer+" "+i.Model+" "+i.FirmwareVersion))
		for _, p := range c.link.profiles {
			say("%-24s %s, %d x %d", "profile "+cmp.Or(p.Name, p.Token), cmp.Or(p.Encoding, "no video"), p.Width, p.Height)
		}
		if c.Live == nil || *c.Live {
			p, err := c.link.liveProfile()
			if err != nil {
				return lines, err
			}
			if _, err := c.link.streamAddress(ctx); err != nil {
				return lines, err
			}
			say("%-24s %s", "live video", cmp.Or(p.Name, p.Token))
		}
		if _, ok := c.link.ptzProfile(); ok {
			var names []string
			for _, p := range c.link.presets {
				names = append(names, p.Name)
			}
			say("%-24s yes, presets: %s", "pan, tilt and zoom", cmp.Or(strings.Join(names, ", "), "none"))
		}
	}
	data, err := c.Snapshot(ctx)
	if err != nil {
		return lines, err
	}
	say("%-24s %d KB", "picture", len(data)/1000)
	return lines, nil
}
