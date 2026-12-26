// Package video passes live video from cameras to the people watching. An
// edge node sends it in short fragments (fragmented MP4) only while someone
// watches, and the hub keeps just enough for a new viewer to start with.
package video

import (
	"encoding/binary"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Record kinds of a video message.
const (
	Init     = 'I' // the start of the file: how the video is encoded
	KeyFrame = 'K' // a fragment that starts with a whole picture
	Fragment = 'F' // a fragment that needs those before it
	Failure  = 'E' // why there is no video, as text
)

const (
	// MaxMessage is the most one message may hold.
	MaxMessage = 16 << 20
	// maxHeld is the most kept of one camera.
	maxHeld = 32 << 20
	// linger is how long video goes on after the last viewer left, so that
	// reloading a page does not start the camera anew.
	linger = 5 * time.Second
)

// Record is a piece of a video message.
type Record struct {
	Kind byte
	Data []byte
}

// Append adds a record to a message.
func Append(b []byte, kind byte, data []byte) []byte {
	b = append(b, kind)
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

// Parse reads the records of a message.
func Parse(b []byte) ([]Record, error) {
	var out []Record
	for len(b) > 0 {
		if len(b) < 5 || uint64(len(b)-5) < uint64(binary.BigEndian.Uint32(b[1:])) {
			return nil, errors.New("a record is cut short")
		}
		n := 5 + int(binary.BigEndian.Uint32(b[1:]))
		switch b[0] {
		case Init, KeyFrame, Fragment, Failure:
		default:
			return nil, errors.New("a record is of an unknown kind")
		}
		out = append(out, Record{b[0], b[5:n]})
		b = b[n:]
	}
	return out, nil
}

var codecs = regexp.MustCompile(`^(avc1\.[0-9A-Fa-f]{6}|hvc1\.[0-9A-Za-z.]{1,60})$`)

// ValidCodecs reports whether s names an encoding as browsers know it, like avc1.64001f.
func ValidCodecs(s string) bool { return codecs.MatchString(s) }

// Hub holds the video that is being watched.
type Hub struct {
	mu   sync.Mutex
	cams map[string]*camera
	now  func() time.Time
}

type camera struct {
	viewers   int
	left      time.Time              // when the last viewer left
	followers map[chan struct{}]bool // edge nodes that wait to be asked

	session string // names one run of the video
	codecs  string
	init    []byte
	parts   []Record // from the one before the last whole picture on
	first   int      // number of parts[0]
	pushed  time.Time
	err     string
	news    chan struct{} // closed when anything of the above changes
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{cams: map[string]*camera{}, now: time.Now} }

func (h *Hub) camera(id string) *camera {
	c := h.cams[id]
	if c == nil {
		c = &camera{followers: map[chan struct{}]bool{}, news: make(chan struct{})}
		h.cams[id] = c
	}
	return c
}

// tidy forgets a camera that nobody watches or sends for.
func (h *Hub) tidy(id string) {
	if c := h.cams[id]; c != nil && !h.wanted(c) {
		c.reset("", "")
		if len(c.followers) == 0 {
			delete(h.cams, id)
		}
	}
}

func (c *camera) reset(session, codecs string) {
	c.session, c.codecs, c.init, c.parts, c.first, c.err = session, codecs, nil, nil, 0, ""
}

func (c *camera) tell() {
	close(c.news)
	c.news = make(chan struct{})
}

func (h *Hub) wanted(c *camera) bool { return c.viewers > 0 || h.now().Sub(c.left) < linger }

// Follow has C receive whenever someone starts to watch the camera.
func (h *Hub) Follow(id string) (wanted <-chan struct{}, stop func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ch := h.camera(id), make(chan struct{}, 1)
	c.followers[ch] = true
	if c.viewers > 0 {
		ch <- struct{}{}
	}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(c.followers, ch)
		h.tidy(id)
	}
}

// Push takes in video of a camera. It is false when nobody watches any
// more, so that the edge node can stop.
func (h *Hub) Push(id, session, codecs string, records []Record) (wanted bool, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.cams[id]
	if c == nil || !h.wanted(c) {
		h.tidy(id)
		return false, nil
	}
	defer c.tell()
	if c.session != session {
		c.reset(session, codecs)
	}
	c.pushed = h.now()
	for _, r := range records {
		switch r.Kind {
		case Failure:
			c.reset(session, codecs)
			c.err = strings.ToValidUTF8(string(r.Data[:min(len(r.Data), 500)]), "")
			return false, nil
		case Init:
			if c.init != nil {
				return false, errors.New("a new session is needed for a new start")
			}
			c.init = slices.Clone(r.Data)
		default:
			if c.init == nil {
				return false, errors.New("the video has no start") // this server was restarted
			}
			c.add(Record{r.Kind, slices.Clone(r.Data)})
		}
	}
	return true, nil
}

// add keeps a fragment, and drops those from before the last whole picture
// but one.
func (c *camera) add(r Record) {
	if len(c.parts) == 0 && r.Kind != KeyFrame {
		return
	}
	c.parts = append(c.parts, r)
	size, keys := 0, 0
	for i := len(c.parts) - 1; i >= 0; i-- {
		size += len(c.parts[i].Data)
		if c.parts[i].Kind == KeyFrame {
			keys++
		}
		if keys == 2 || size > maxHeld {
			if size > maxHeld { // the rest is of no use without its whole picture
				i = max(i, c.lastKey())
				if held(c.parts[i:]) > maxHeld {
					i = len(c.parts)
				}
			}
			c.first += i
			c.parts = slices.Clone(c.parts[i:])
			return
		}
	}
}

func held(parts []Record) (n int) {
	for _, p := range parts {
		n += len(p.Data)
	}
	return n
}

func (c *camera) lastKey() int {
	for i := len(c.parts) - 1; i >= 0; i-- {
		if c.parts[i].Kind == KeyFrame {
			return i
		}
	}
	return len(c.parts)
}

// Viewer is someone watching a camera.
type Viewer struct {
	hub     *Hub
	id      string
	cam     *camera
	session string
	next    int
}

// Watch starts to watch a camera, and asks for its video if it does not
// come in yet.
func (h *Hub) Watch(id string) *Viewer {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.camera(id)
	c.viewers++
	if c.init == nil || h.now().Sub(c.pushed) > linger {
		c.reset("", "")
		for f := range c.followers {
			select {
			case f <- struct{}{}:
			default:
			}
		}
	}
	return &Viewer{hub: h, id: id, cam: c}
}

// Close ends the watching.
func (v *Viewer) Close() {
	h := v.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	v.cam.viewers--
	v.cam.left = h.now()
	if v.cam.viewers == 0 {
		time.AfterFunc(linger+time.Second, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.tidy(v.id)
		})
	}
}

// Connected reports whether an edge node waits to be asked for the video.
func (v *Viewer) Connected() bool {
	v.hub.mu.Lock()
	defer v.hub.mu.Unlock()
	return len(v.cam.followers) > 0 || v.cam.init != nil
}

// ErrEnded is what Next returns when the video stopped or was started anew.
var ErrEnded = errors.New("the video ended")

// Next returns what came in since the last call: first the codecs with the
// start of the video, then fragments. With nothing new, it returns a channel
// that is closed when there may be. A viewer that is too slow misses
// fragments, up to a whole picture.
func (v *Viewer) Next() (codecs string, data [][]byte, wait <-chan struct{}, err error) {
	v.hub.mu.Lock()
	defer v.hub.mu.Unlock()
	c := v.cam
	if c.err != "" {
		return "", nil, nil, errors.New(c.err)
	}
	if v.session == "" {
		if c.init == nil || len(c.parts) == 0 {
			return "", nil, c.news, nil
		}
		v.session, v.next = c.session, c.first+c.lastKey()
		codecs, data = c.codecs, append(data, c.init)
	} else if c.session != v.session {
		return "", nil, nil, ErrEnded
	}
	if v.next < c.first {
		v.next = c.first + c.lastKey()
	}
	for ; v.next < c.first+len(c.parts); v.next++ {
		data = append(data, c.parts[v.next-c.first].Data)
	}
	if len(data) == 0 {
		return "", nil, c.news, nil
	}
	return codecs, data, nil, nil
}
