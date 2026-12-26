package esssim

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ptsOperationalMode, ptsCommandState and ptsSprayerState.
const (
	modeOff       = 1
	modeManual    = 2
	modeAutomatic = 3
	inactive      = 2
	active        = 3
)

// spray signals the sprayer, unless the system is off.
func (s *Station) spray() {
	t := &s.treat
	if t.mode == modeOff || t.state == active {
		return
	}
	now := s.utc().Unix()
	t.state, t.until = active, s.clock().Add(time.Duration(t.duration)*time.Millisecond)
	t.signals, t.lastSignal = t.signals+1, now
	if t.broken || t.tank <= 0 {
		return // signalled, but nothing comes out
	}
	t.sprayer, t.on, t.lastOn = active, t.on+1, now
	t.tank = max(0, t.tank-2)
	for _, r := range s.road {
		if r.bridge || len(s.road) == 1 {
			r.salt += 20
			r.water += 0.03
			r.ice *= 0.4
		}
	}
}

func (s *Station) stopSpraying() {
	t := &s.treat
	t.state = inactive
	if t.sprayer == active {
		t.sprayer, t.off, t.lastOff = inactive, t.off+1, s.utc().Unix()
	}
}

// treatment ends a spraying that has lasted its time and, in automatic
// mode, begins one when a road sensor it watches is about to freeze.
func (s *Station) treatment() {
	if !s.sprays() {
		return
	}
	t := &s.treat
	if t.state == active && !s.clock().Before(t.until) {
		s.stopSpraying()
	}
	switch t.fault = 2; {
	case t.broken:
		t.fault = 3
	case t.tank < 10:
		t.fault = 4
	}
	if t.mode != modeAutomatic || t.state == active || !s.online() {
		return
	}
	for i, r := range s.road {
		watched := t.detectors[i/8]>>(7-i%8)&1 == 1
		risky := r.fault == 2 && (r.water >= film || r.ice > 0.002) && r.surface < r.freezePoint()+0.5
		if watched && risky && s.clock().Sub(r.treated) > 5*time.Minute {
			r.treated = s.clock()
			s.spray()
		}
	}
}

// ---- pictures ----

const pictureTime = 2 * time.Second

var fields = regexp.MustCompile(`<[^<>]*>`)

// goodName checks a filename for pictures.
func goodName(b []byte) bool {
	rest := fields.ReplaceAllStringFunc(string(b), func(f string) string {
		switch f {
		case "<camera>", "<sequence>", "<date>", "<time>":
			return "x"
		}
		return f
	})
	for _, c := range rest {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_. ", c)) {
			return false
		}
	}
	return rest != ""
}

func (s *Station) capture(c *camera) {
	if c.until.IsZero() {
		c.until = s.clock().Add(pictureTime)
	}
}

func (s *Station) taken(c *camera) {
	c.until = time.Time{}
	if c.fault = 1; c.broken {
		c.fault = 2
		return
	}
	n := 0
	for i := range s.cameras {
		if s.cameras[i] == c {
			n = i + 1
		}
	}
	at := s.utc()
	c.last = c.path + "/" + strings.NewReplacer("<camera>", fmt.Sprintf("%03d", n), "<sequence>", fmt.Sprintf("%03d", c.sequence),
		"<date>", at.Format("060102"), "<time>", at.Format("150405")).Replace(c.file)
	c.sequence = (c.sequence + 1) % 1000
}
