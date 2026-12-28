package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

const (
	maxLevels    = 10
	maxLevelHold = 24 * time.Hour
	// levelName is added to the level's stream for the one with its name.
	levelName = ".name"
	noLevel   = "none"
)

// Levels turns a value into a level, such as 0, advisory (1) or warning (2).
// A level has one limit to start and another to end, and both must be passed
// for a while, so that a value near a limit does not switch it on and off.
type Levels struct {
	Value  string  `json:"value"`           // an expression
	Stream string  `json:"stream"`          // gets 0, 1, 2, ...; <stream>.name gets "none" or the level's name
	Steps  []Level `json:"steps"`           // least severe first
	Below  bool    `json:"below,omitempty"` // low values are the severe ones, as with visibility

	RaiseAfter Duration `json:"raiseAfter,omitempty"` // how long the value must be past "at"
	ClearAfter Duration `json:"clearAfter,omitempty"` // how long it must be back past "clear"
}

// Level is one step. It starts when the value reaches At, and ends when the
// value is back past Clear.
type Level struct {
	Name  string   `json:"name"`
	At    *float64 `json:"at"`
	Clear *float64 `json:"clear,omitempty"` // default At
}

// past reports whether v is at least as severe as limit.
func (l *Levels) past(v, limit float64) bool {
	if l.Below {
		return v <= limit
	}
	return v >= limit
}

func (l *Levels) validate() error {
	if !streamName.MatchString(l.Stream) || len(l.Stream)+len(levelName) > 64 {
		return errors.New("levels.stream uses letters, digits, _ . - (max 59)")
	}
	if len(l.Steps) == 0 || len(l.Steps) > maxLevels {
		return fmt.Errorf("give 1 to %d levels", maxLevels)
	}
	for _, d := range []Duration{l.RaiseAfter, l.ClearAfter} {
		if d < 0 || d.D() > maxLevelHold {
			return errors.New("raiseAfter and clearAfter must be between 0 and 24h")
		}
	}
	names := map[string]bool{noLevel: true}
	for i := range l.Steps {
		s := &l.Steps[i]
		if s.Name == "" || len(s.Name) > 50 || names[s.Name] {
			return fmt.Errorf("level %d needs a name of its own, at most 50 characters and not %q", i+1, noLevel)
		}
		names[s.Name] = true
		if s.At == nil {
			return fmt.Errorf("level %q needs at, the value where it starts", s.Name)
		}
		if s.Clear == nil {
			at := *s.At
			s.Clear = &at
		}
		if !l.past(*s.At, *s.Clear) {
			return fmt.Errorf("level %q: clear must be on the safe side of at", s.Name)
		}
		if i > 0 {
			prev := l.Steps[i-1]
			if *s.At == *prev.At || !l.past(*s.At, *prev.At) {
				return fmt.Errorf("level %q must start at a more severe value than %q", s.Name, prev.Name)
			}
			if !l.past(*s.Clear, *prev.Clear) {
				return fmt.Errorf("level %q cannot end at a less severe value than %q", s.Name, prev.Name)
			}
		}
	}
	return nil
}

// levelState is what is remembered between values.
type levelState struct {
	TS time.Time `json:"ts"` // of the newest value seen
	// On holds the names of the levels that are on, and Since when the value
	// went past the limit that ends or starts a level, while it waits.
	On    map[string]bool      `json:"on,omitempty"`
	Since map[string]time.Time `json:"since,omitempty"`
}

// step takes in the value measured at ts and returns the level.
func (l *Levels) step(st *levelState, v float64, ts time.Time) int {
	if st.On == nil {
		st.On = map[string]bool{}
	}
	if st.Since == nil {
		st.Since = map[string]time.Time{}
	}
	st.TS = ts
	level := 0
	for i, s := range l.Steps {
		on := st.On[s.Name]
		turning, hold := l.past(v, *s.At), l.RaiseAfter
		if on {
			turning, hold = !l.past(v, *s.Clear), l.ClearAfter
		}
		if !turning {
			delete(st.Since, s.Name)
		} else {
			since, ok := st.Since[s.Name]
			if !ok {
				since = ts
				st.Since[s.Name] = ts
			}
			if ts.Sub(since) >= hold.D() {
				on = !on
				delete(st.Since, s.Name)
			}
		}
		if on {
			st.On[s.Name] = true
			level = i + 1
		} else {
			delete(st.On, s.Name)
		}
	}
	return level
}

// results is what is written for a level.
func (l *Levels) results(level int) results {
	name := noLevel
	if level > 0 {
		name = l.Steps[level-1].Name
	}
	return results{streams: map[string]any{l.Stream: float64(level), l.Stream + levelName: name}}
}

// levelValue evaluates the value. ok is false when there is none.
func (b *batch) levelValue(ctx context.Context, c *calculation, r *model.Resource, ts time.Time, fresh fresh) (v float64, ok bool, env map[string]any, err error) {
	if env, err = b.env(ctx, c.WorkspaceID, r, ts, fresh, c.inputs, nil); err != nil {
		return 0, false, nil, err
	}
	x, err := c.value.Eval(env)
	if err != nil {
		return 0, false, env, evalErr("value", err)
	}
	if _, list := x.(expr.Series); list {
		return 0, false, env, evalErr("value", errors.New("the result is a list; use a function such as avg() or last()"))
	}
	if x == nil {
		return 0, false, env, nil
	}
	if v, ok = toFloat(x); !ok {
		return 0, false, env, evalErr("value", errors.New("the result is text, not a number"))
	}
	return v, true, env, nil
}

// levels takes a new value into account. Levels describe the present, so
// late values are left out, and without a value nothing changes. Only values
// move time on: a station that goes quiet does not end its own warning.
func (b *batch) levels(ctx context.Context, c *calculation, r *model.Resource, it store.QueueItem, fresh fresh, trail store.Trail) error {
	at := it.TS
	if at.After(b.now) { // a clock that runs ahead must not make later values look late
		at = b.now
	}
	var st levelState
	if err := b.e.db.LevelState(ctx, c.ID, r.ID, &st); err != nil {
		return err
	}
	if at.Before(st.TS) {
		return nil
	}
	v, ok, env, err := b.levelValue(ctx, c, r, it.TS, fresh)
	if err != nil || !ok {
		return err
	}
	level := c.spec.Levels.step(&st, v, at)
	o := c.spec.Levels.results(level)
	o.suspect = doubtful(env)
	// Written first: when saving fails, the same value is worked out again
	// from the state before it.
	if err := b.e.write(store.WithTrail(ctx, trail), []model.Resource{*r}, it.TS, o); err != nil {
		return err
	}
	return b.e.db.SetLevelState(ctx, c.ID, r.ID, st)
}

// tryLevels shows the level the present value stands for, as if it had
// lasted long enough.
func (b *batch) tryLevels(ctx context.Context, c *calculation, r *model.Resource, ts time.Time) (results, map[string]any, error) {
	v, ok, env, err := b.levelValue(ctx, c, r, ts, fresh{})
	if err != nil || !ok {
		return results{}, env, err
	}
	l := *c.spec.Levels
	l.RaiseAfter = 0
	return l.results(l.step(&levelState{}, v, ts)), env, nil
}
