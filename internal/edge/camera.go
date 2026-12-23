package edge

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/images"
)

// SnapshotCommand has a camera take a picture now.
const SnapshotCommand = "snapshot"

// Camera is a network camera that serves its picture at an address, mapped
// to one SignalsMesh device.
type Camera struct {
	Name string `json:"name"`
	// URL is where the camera serves a still picture (JPEG or PNG), like
	// http://192.168.1.60/snapshot.jpg.
	URL   string   `json:"url"`
	Token string   `json:"token"`
	Every Duration `json:"every"` // default 5m
	// Username and Password sign in to the camera, by Basic or Digest,
	// whichever it asks for. Password may be written as ${ENV_NAME}.
	Username string `json:"username"`
	Password string `json:"password"`
	// SkipTLSVerify accepts the self-signed certificate of an https camera.
	SkipTLSVerify bool `json:"skipTLSVerify"`
}

func (c *Config) checkCameras(names map[string]bool) error {
	for i := range c.Cameras {
		d := &c.Cameras[i]
		where := fmt.Sprintf("cameras[%d] %s", i, d.Name)
		if d.Name == "" || names[d.Name] {
			return fmt.Errorf("%s: each camera needs a unique name", where)
		}
		names[d.Name] = true
		u, err := url.Parse(d.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || d.Token == "" {
			return fmt.Errorf("%s: url (http or https) and token are required", where)
		}
		if u.User != nil { // out of the address, so it does not end up in messages
			if d.Username == "" {
				d.Username = u.User.Username()
				d.Password, _ = u.User.Password()
			}
			u.User = nil
			d.URL = u.String()
		}
		if m := envRef.FindStringSubmatch(d.Password); m != nil {
			d.Password = os.Getenv(m[1])
		}
		if d.Every > 0 && time.Duration(d.Every) < time.Second {
			return fmt.Errorf("%s: every is at least 1s", where)
		}
	}
	return nil
}

// Snapshot fetches one picture from the camera.
func (d *Camera) Snapshot(ctx context.Context) ([]byte, error) {
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: d.SkipTLSVerify}, DisableKeepAlives: true}
	client := &http.Client{Timeout: 20 * time.Second, Transport: tr,
		// Following a redirect could hand the password to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(authorization string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
		if err != nil {
			return nil, errors.New("bad url")
		}
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := client.Do(req)
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the address, which may hold a password
		}
		return res, err
	}
	res, err := get("")
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusUnauthorized && d.Username != "" {
		res.Body.Close()
		authorization, err := d.answer(res.Header.Values("WWW-Authenticate"))
		if err != nil {
			return nil, err
		}
		if res, err = get(authorization); err != nil {
			return nil, err
		}
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return nil, errors.New("the camera refused the username and password")
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the camera answered %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, images.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("the picture did not arrive whole: %w", err)
	}
	if len(data) > images.MaxBytes {
		return nil, fmt.Errorf("the picture is larger than %d MiB", images.MaxBytes>>20)
	}
	if kind := http.DetectContentType(data); kind != "image/jpeg" && kind != "image/png" {
		return nil, fmt.Errorf("the address serves %s, not a JPEG or PNG picture", kind)
	}
	return data, nil
}

var digestField = regexp.MustCompile(`([a-zA-Z]+)=(?:"([^"]*)"|([^\s,"]+))`)

// answer makes the Authorization header for a camera's challenges,
// preferring Digest to Basic, which sends the password as it is.
func (d *Camera) answer(challenges []string) (string, error) {
	basic := false
	for _, ch := range challenges {
		scheme, rest, _ := strings.Cut(ch, " ")
		switch strings.ToLower(scheme) {
		case "basic":
			basic = true
		case "digest":
			f := map[string]string{}
			for _, m := range digestField.FindAllStringSubmatch(rest, -1) {
				f[strings.ToLower(m[1])] = m[2] + m[3]
			}
			if a := d.digest(f); a != "" {
				return a, nil
			}
		}
	}
	if !basic {
		return "", errors.New("the camera asks for a kind of sign-in that is not supported")
	}
	req := http.Request{Header: http.Header{}}
	req.SetBasicAuth(d.Username, d.Password)
	return req.Header.Get("Authorization"), nil
}

// digest answers a Digest challenge (RFC 7616), or "" if it cannot.
func (d *Camera) digest(f map[string]string) string {
	var newHash func() hash.Hash
	switch strings.ToUpper(f["algorithm"]) {
	case "", "MD5":
		newHash = md5.New
	case "SHA-256":
		newHash = sha256.New
	default:
		return ""
	}
	h := func(parts ...string) string {
		x := newHash()
		io.WriteString(x, strings.Join(parts, ":"))
		return hex.EncodeToString(x.Sum(nil))
	}
	u, err := url.Parse(d.URL)
	if err != nil {
		return ""
	}
	uri := u.RequestURI()
	ha1, ha2 := h(d.Username, f["realm"], d.Password), h(http.MethodGet, uri)
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s"`, d.Username, f["realm"], f["nonce"], uri)
	if f["qop"] == "" {
		out += fmt.Sprintf(`, response="%s"`, h(ha1, f["nonce"], ha2))
	} else {
		var auth bool
		for q := range strings.SplitSeq(f["qop"], ",") {
			auth = auth || strings.TrimSpace(q) == "auth"
		}
		if !auth {
			return ""
		}
		b := make([]byte, 8)
		rand.Read(b)
		cnonce := hex.EncodeToString(b)
		out += fmt.Sprintf(`, qop=auth, nc=00000001, cnonce="%s", response="%s"`, cnonce, h(ha1, f["nonce"], "00000001", cnonce, "auth", ha2))
	}
	if f["algorithm"] != "" {
		out += ", algorithm=" + f["algorithm"]
	}
	if f["opaque"] != "" {
		out += fmt.Sprintf(`, opaque="%s"`, f["opaque"])
	}
	return out
}

// cameraState is a camera and the pictures of it that wait on disk, one
// file each, named by when it was taken.
type cameraState struct {
	dev *Camera
	dir string

	mu          sync.Mutex
	lastPoll    time.Time
	lastErr     string
	errors      int64
	sent        int64
	dropped     int64
	lastForward time.Time
	forwardErr  string
	retryAt     time.Time
}

func openCamera(cfg *Config, d *Camera) (*cameraState, error) {
	c := &cameraState{dev: d, dir: filepath.Join(cfg.DataDir, "images", filepath.Base(QueueDir("", d.Token)))}
	return c, os.MkdirAll(c.dir, 0o700)
}

type waiting struct {
	path string
	at   time.Time
	size int64
}

// waiting lists the pictures not sent yet, oldest first.
func (c *cameraState) waiting() []waiting {
	ents, _ := os.ReadDir(c.dir)
	var out []waiting
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".img")
		us, err := strconv.ParseInt(name, 10, 64)
		if info, ierr := e.Info(); ok && err == nil && ierr == nil {
			out = append(out, waiting{filepath.Join(c.dir, e.Name()), time.UnixMicro(us), info.Size()})
		}
	}
	slices.SortFunc(out, func(a, b waiting) int { return a.at.Compare(b.at) })
	return out
}

// capture takes a picture and puts it with those to send.
func (a *Agent) capture(ctx context.Context, c *cameraState) error {
	ts := a.now()
	data, err := c.dev.Snapshot(ctx)
	if err == nil {
		name := filepath.Join(c.dir, fmt.Sprintf("%d", ts.UnixMicro()))
		if err = os.WriteFile(name+".tmp", data, 0o600); err == nil {
			err = os.Rename(name+".tmp", name+".img")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastPoll, c.lastErr = ts, ""
	if err != nil {
		c.errors++
		c.lastErr = err.Error()
		a.log.Warn("no picture from camera", "device", c.dev.Name, "err", err)
	}
	return err
}

// CaptureAll takes a picture with every camera.
func (a *Agent) CaptureAll(ctx context.Context) {
	for _, c := range a.cameras {
		a.capture(ctx, c)
	}
}

// ForwardImages sends waiting pictures, oldest first, then trims what is
// left to the cap.
func (a *Agent) ForwardImages(ctx context.Context) {
	for _, c := range a.cameras {
		a.forwardCamera(ctx, c)
	}
	a.trimImages()
}

func (a *Agent) forwardCamera(ctx context.Context, c *cameraState) {
	c.mu.Lock()
	wait := a.now().Before(c.retryAt)
	c.mu.Unlock()
	if wait {
		return
	}
	for _, w := range c.waiting() {
		if ctx.Err() != nil {
			return
		}
		data, err := os.ReadFile(w.path)
		if err != nil {
			continue
		}
		path := "/api/v1/device/images?ts=" + url.QueryEscape(w.at.UTC().Format(time.RFC3339Nano))
		status, msg, err := a.post(ctx, path, c.dev.Token, data)
		c.mu.Lock()
		switch {
		case err == nil && status == http.StatusCreated:
			os.Remove(w.path)
			c.sent++
			c.lastForward, c.forwardErr = a.now(), ""
		case err == nil && (status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge):
			// The server will never take this one.
			os.Remove(w.path)
			c.dropped++
			c.forwardErr = "dropped a picture the server refused: " + msg
			a.log.Warn("server refused a picture; dropped", "device", c.dev.Name, "err", msg)
		default:
			if err != nil {
				msg = err.Error()
			} else {
				msg = fmt.Sprintf("%d %s", status, msg)
			}
			c.forwardErr = msg
			if status == http.StatusUnauthorized || status == http.StatusTooManyRequests {
				c.retryAt = a.now().Add(time.Minute)
			}
			c.mu.Unlock()
			a.log.Warn("sending pictures failed; keeping them", "device", c.dev.Name, "err", msg)
			return
		}
		c.mu.Unlock()
	}
}

// trimImages drops the oldest pictures, of whichever camera, past the cap.
func (a *Agent) trimImages() {
	type item struct {
		waiting
		c *cameraState
	}
	var all []item
	var total int64
	for _, c := range a.cameras {
		for _, w := range c.waiting() {
			all = append(all, item{w, c})
			total += w.size
		}
	}
	slices.SortFunc(all, func(x, y item) int { return x.at.Compare(y.at) })
	limit := int64(a.cfg.MaxImageBufferMB) << 20
	for _, it := range all {
		if total <= limit {
			return
		}
		if os.Remove(it.path) != nil {
			continue
		}
		total -= it.size
		it.c.mu.Lock()
		it.c.dropped++
		it.c.forwardErr = "buffer full: dropped the oldest picture"
		it.c.mu.Unlock()
		a.log.Warn("picture buffer full; dropped the oldest", "device", it.c.dev.Name)
	}
}

// status describes the camera and its waiting pictures.
func (c *cameraState) status() (BufferStatus, PollStatus) {
	var backlog int64
	for _, w := range c.waiting() {
		backlog += w.size
	}
	address := ""
	if u, err := url.Parse(c.dev.URL); err == nil {
		address = u.Host
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return BufferStatus{Name: c.dev.Name, BacklogBytes: backlog, Sent: c.sent, Dropped: c.dropped,
			LastForward: timePtr(c.lastForward), LastError: c.forwardErr},
		PollStatus{Kind: "camera", Name: c.dev.Name, Address: address, LastPoll: timePtr(c.lastPoll), LastError: c.lastErr, Errors: c.errors}
}
