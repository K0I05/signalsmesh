package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// meterHolds keeps the commands that ramp meters were given going. A meter
// drops a command that isn't repeated, so that it falls back to its own
// schedule when the network fails; the edge node repeats it until its time
// is up, and then takes it back. After a restart nothing is repeated: the
// meter falls back by itself.
type meterHolds struct {
	client *ntcip.Client

	mu    sync.Mutex
	lanes map[int]*meterHold
	wake  chan struct{} // tells the loop, which runs while there are holds
	done  bool
}

type meterHold struct {
	command ntcip.MeterCommand
	until   time.Time
	next    time.Time     // when to repeat it
	every   time.Duration // a third of the time in which it lapses
	err     error         // why it went wrong, until it has been told
	over    bool
}

// command carries out one from the server.
func (h *meterHolds) command(value json.RawMessage) error {
	m, err := ntcip.ParseMeterCommand(value)
	if err != nil {
		return err
	}
	// Meanwhile nothing is repeated, which could undo the new command.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done {
		return errors.New("the edge node is stopping")
	}
	lanes, lapse, err := h.client.CommandMeter(m)
	for _, n := range lanes {
		delete(h.lanes, n) // also when the new one was taken back
	}
	if err != nil {
		return err
	}
	now := time.Now()
	for _, n := range lanes {
		if m.Action != ntcip.Release {
			every := max(lapse/3, time.Second)
			h.lanes[n] = &meterHold{command: m, until: now.Add(time.Duration(m.Minutes) * time.Minute), next: now.Add(every), every: every}
		}
	}
	if h.wake == nil {
		h.wake = make(chan struct{}, 1)
		go h.run(h.wake)
	}
	h.nudge()
	return nil
}

func (h *meterHolds) nudge() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *meterHolds) run(wake chan struct{}) {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
		case <-wake:
		}
		h.mu.Lock()
		if h.done {
			h.mu.Unlock()
			return
		}
		next := h.step(time.Now())
		h.mu.Unlock()
		timer.Reset(max(time.Until(next), 10*time.Millisecond))
	}
}

// step repeats and ends what is due, and says when to come back.
func (h *meterHolds) step(now time.Time) time.Time {
	next := now.Add(time.Hour)
	for n, l := range h.lanes {
		if l.over {
			continue
		}
		var err error
		switch {
		case !now.Before(l.until):
			// If this fails, the command lapses soon.
			err, l.over = h.client.ReleaseMeter(l.command, n), true
		case !now.Before(l.next):
			err = h.client.RenewMeter(l.command, n)
			l.next = now.Add(l.every)
			l.over = errors.Is(err, ntcip.ErrOvertaken)
		}
		if err != nil {
			l.err = fmt.Errorf("lane %d: %w", n, err)
		}
		if l.over {
			continue
		}
		for _, t := range []time.Time{l.next, l.until} {
			if t.Before(next) {
				next = t
			}
		}
	}
	return next
}

// report adds lane<n>.command, what we have the lane do, to a reading, and
// says once what went wrong.
func (h *meterHolds) report(values map[string]any) []error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var errs []error
	for k := range values {
		var n int
		var what string
		if _, err := fmt.Sscanf(k, "lane%d.%s", &n, &what); err != nil || what != "action" {
			continue
		}
		values[fmt.Sprintf("lane%d.command", n)] = "none"
	}
	for _, n := range sortedLanes(h.lanes) {
		l := h.lanes[n]
		if l.err != nil {
			errs = append(errs, l.err)
			l.err = nil
		}
		if l.over {
			delete(h.lanes, n)
		} else if name := fmt.Sprintf("lane%d.command", n); values[name] != nil {
			values[name] = l.command.Action
		}
	}
	return errs
}

func sortedLanes(m map[int]*meterHold) []int {
	var out []int
	for n := range m {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func (h *meterHolds) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done = true; h.wake != nil {
		h.nudge()
	}
}
