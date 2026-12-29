package warning

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/expr"
)

// Reading is one value of one device.
type Reading struct {
	TS      time.Time
	Value   any // float64 or string
	Suspect bool
}

// Value is an input at one moment. V is nil when it is lost, a float64, or the
// different texts of its devices.
type Value struct {
	V       any
	At      time.Time // of the newest reading in it
	From    int       // devices that have a reading that counts
	Devices int
}

// Text writes the value the way expressions and messages see it.
func (v Value) Text() any {
	if list, ok := v.V.([]string); ok {
		return strings.Join(list, ", ")
	}
	return v.V
}

// Read makes the value of an input from the readings of each of its devices,
// oldest first, as it is at now. Later readings are left out.
func (in Input) Read(devices [][]Reading, now time.Time) Value {
	out := Value{Devices: len(devices)}
	var nums []float64
	var texts []string
	for _, all := range devices {
		end, _ := slices.BinarySearchFunc(all, now, func(r Reading, t time.Time) int {
			if r.TS.After(t) {
				return 1
			}
			return -1
		})
		var used []Reading
		for i := end - 1; i >= 0; i-- {
			r := all[i]
			if in.Over != 0 && now.Sub(r.TS) >= in.Over.D() {
				break
			}
			if in.SkipSuspect && r.Suspect {
				if in.Over == 0 && now.Sub(r.TS) <= in.MaxAge.D() {
					continue // the one before may still do
				}
				if in.Over == 0 {
					break
				}
				continue
			}
			used = append(used, r)
			if in.Over == 0 {
				break
			}
		}
		if len(used) == 0 || now.Sub(used[0].TS) > in.MaxAge.D() {
			continue
		}
		if t, ok := used[0].Value.(string); ok {
			if t = strings.TrimSpace(t); t != "" && !slices.Contains(texts, t) {
				texts = append(texts, t)
			}
		} else {
			var mine []float64
			for _, r := range used { // the newest first
				if n, ok := number(r.Value); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
					mine = append(mine, n)
				}
			}
			switch {
			case len(mine) == 0:
				continue
			case in.Fn == FnChange:
				nums = append(nums, mine[0]-mine[len(mine)-1])
			case in.Over != 0:
				nums = append(nums, combine(in.Fn, mine))
			default:
				nums = append(nums, mine[0])
			}
		}
		out.From++
		if used[0].TS.After(out.At) {
			out.At = used[0].TS
		}
	}
	switch {
	case out.From < in.AtLeast || out.From == 0:
	case len(texts) > 0:
		slices.Sort(texts)
		out.V = texts
	case len(nums) > 0:
		out.V = combine(in.Combine, nums)
	}
	return out
}

func combine(fn string, v []float64) float64 {
	switch fn {
	case FnMin:
		return slices.Min(v)
	case FnMax:
		return slices.Max(v)
	case FnMedian:
		s := slices.Sorted(slices.Values(v))
		return (s[(len(s)-1)/2] + s[len(s)/2]) / 2
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	if fn == FnSum {
		return sum
	}
	return sum / float64(len(v))
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// State is what a warning remembers from one look to the next.
type State struct {
	At    time.Time `json:"at"`
	Level int       `json:"level"`
	Since time.Time `json:"since"` // of the level
	// On and Turning have the levels that are on, and since when one has been
	// about to change.
	On      map[string]bool      `json:"on,omitempty"`
	Turning map[string]time.Time `json:"turning,omitempty"`
	Met     map[string]Met       `json:"met,omitempty"` // by condition
	// Of is the logic that the conditions belong to.
	Of     string  `json:"of,omitempty"`
	Manual *Manual `json:"manual,omitempty"`
}

// Met is how a condition was when it was last known.
type Met struct {
	Yes bool      `json:"yes"`
	At  time.Time `json:"at"`
}

// Manual is a level that a person set.
type Manual struct {
	Level  string    `json:"level"` // key, or "none"
	Until  time.Time `json:"until"`
	By     string    `json:"by"`
	Reason string    `json:"reason,omitempty"`
	SetAt  time.Time `json:"setAt"`
}

// ConditionNow says how a condition is, for people.
type ConditionNow struct {
	Met   bool   `json:"met"`
	Known bool   `json:"known"` // false: its input is lost
	Error string `json:"error,omitempty"`
}

// LevelNow says how a level is.
type LevelNow struct {
	Key     string           `json:"key"`
	On      bool             `json:"on"`
	Turning *time.Time       `json:"turning,omitempty"` // when it changes if things stay like this
	Any     [][]ConditionNow `json:"any"`
}

// Outcome is what one look at the readings came to.
type Outcome struct {
	Level   int        `json:"level"`   // with what a person set
	Worked  int        `json:"worked"`  // what the readings say
	Missing []string   `json:"missing"` // keys of the inputs that are lost
	Levels  []LevelNow `json:"levels"`
}

// Logic is a warning ready to work out.
type Logic struct {
	Spec Spec
	id   string
	loc  *time.Location
	expr map[string]*expr.Program
	lost map[string]string // by input
}

// Compile prepares a spec that was validated.
func Compile(s Spec) (*Logic, error) {
	l := &Logic{Spec: s, loc: time.UTC, expr: map[string]*expr.Program{}, lost: map[string]string{}}
	var err error
	if l.loc, err = time.LoadLocation(s.Timezone); err != nil {
		return nil, err
	}
	for _, in := range s.Inputs {
		l.lost[in.Key] = in.Lost
	}
	for _, v := range s.Levels {
		for g, group := range v.Any {
			for n, c := range group.Of {
				if c.Expr == "" {
					continue
				}
				if l.expr[place(v.Key, g, n)], err = expr.Parse(c.Expr); err != nil {
					return nil, err
				}
			}
		}
	}
	raw, err := json.Marshal([]any{s.Inputs, s.Levels})
	h := fnv.New64a()
	_, _ = h.Write(raw)
	l.id = strconv.FormatUint(h.Sum64(), 36)
	return l, err
}

func place(level string, group, n int) string { return fmt.Sprintf("%s/%d/%d", level, group, n) }

// Env is what expressions and messages can use.
func (l *Logic) Env(values map[string]Value, now time.Time) map[string]any {
	t := now.In(l.loc)
	env := map[string]any{"hour": float64(t.Hour()) + float64(t.Minute())/60, "month": float64(t.Month()), "weekday": float64((int(t.Weekday())+6)%7 + 1)}
	for _, in := range l.Spec.Inputs {
		env[in.Key] = values[in.Key].Text()
	}
	return env
}

// Step takes the inputs as they are at now into account.
func (l *Logic) Step(st *State, values map[string]Value, now time.Time) Outcome {
	if st.Of != l.id {
		// What was remembered of the conditions was about others. The levels
		// that are on stay so until the new logic says otherwise.
		st.Of, st.Met, st.Turning = l.id, nil, nil
		for k := range st.On {
			if l.Spec.Number(k) == 0 {
				delete(st.On, k)
			}
		}
	}
	if st.On == nil {
		st.On = map[string]bool{}
	}
	if st.Met == nil {
		st.Met = map[string]Met{}
	}
	if st.Turning == nil {
		st.Turning = map[string]time.Time{}
	}
	// Nobody looked for a while, such as while the server was down. What was so
	// then says nothing about now: no message may go out because of it.
	ended := now
	if keep := l.Spec.Keep.D(); !st.At.IsZero() && now.Sub(st.At) > keep {
		ended = st.At.Add(keep)
		clear(st.Met)
		for k := range st.Turning {
			if !st.On[k] {
				delete(st.Turning, k)
			}
		}
	}
	out := Outcome{Missing: []string{}}
	for _, in := range l.Spec.Inputs {
		if values[in.Key].V == nil {
			out.Missing = append(out.Missing, in.Key)
		}
	}
	env := l.Env(values, now)
	for i, v := range l.Spec.Levels {
		at := LevelNow{Key: v.Key}
		met := false
		for g, group := range v.Any {
			row := make([]ConditionNow, len(group.Of))
			yes := 0
			for n, c := range group.Of {
				p := place(v.Key, g, n)
				row[n] = l.condition(c, l.expr[p], st.Met[p], values, env, now)
				if row[n].Known {
					st.Met[p] = Met{row[n].Met, now}
				}
				if row[n].Met {
					yes++
				}
			}
			need := group.Need
			if need == 0 {
				need = len(group.Of)
			}
			met = met || yes >= need
			at.Any = append(at.Any, row)
		}
		on, hold := st.On[v.Key], v.RaiseAfter.D()
		if on {
			hold = v.ClearAfter.D()
		}
		if met == on {
			delete(st.Turning, v.Key)
		} else {
			since, waiting := st.Turning[v.Key]
			if !waiting {
				since = now
				if on {
					since = ended
				}
				st.Turning[v.Key] = since
			}
			if due := since.Add(hold); now.Before(due) {
				at.Turning = &due
			} else {
				on = !on
				delete(st.Turning, v.Key)
			}
		}
		if at.On = on; on {
			st.On[v.Key] = true
			out.Worked = i + 1
		} else {
			delete(st.On, v.Key)
		}
		out.Levels = append(out.Levels, at)
	}
	out.Level = out.Worked
	if m := st.Manual; m != nil {
		if n := l.Spec.Number(m.Level); !now.Before(m.Until) || n == 0 && m.Level != None {
			st.Manual = nil
		} else {
			out.Level = n
		}
	}
	if out.Level != st.Level || st.Since.IsZero() {
		st.Level, st.Since = out.Level, now
	}
	st.At = now
	return out
}

func (l *Logic) condition(c Condition, p *expr.Program, was Met, values map[string]Value, env map[string]any, now time.Time) ConditionNow {
	lost := "" // what the inputs that are lost have it count as
	uses := []string{c.Input}
	if p != nil {
		uses = p.Vars()
	}
	for _, k := range uses {
		if how, input := l.lost[k]; input && values[k].V == nil {
			if lost == "" || how == LostYes || how == LostKeep && lost == LostNo {
				lost = how
			}
		}
	}
	if p != nil {
		// Only an expression that mentions null copes with a lost input itself:
		// wet != "no" is true without a reading, and not meant so.
		v, err := p.Eval(env)
		if err != nil {
			return ConditionNow{Error: err.Error()}
		}
		if lost == "" || strings.Contains(p.Source(), "null") {
			return ConditionNow{Met: expr.Truthy(v), Known: true}
		}
	} else if lost == "" {
		return ConditionNow{Met: c.met(values[c.Input].V, was.Yes), Known: true}
	}
	switch lost {
	case LostYes:
		return ConditionNow{Met: true}
	case LostKeep:
		return ConditionNow{Met: was.Yes && now.Sub(was.At) <= l.Spec.Keep.D()}
	}
	return ConditionNow{}
}

// met compares a value. was is whether the condition was met before.
func (c Condition) met(v any, was bool) bool {
	switch c.Op {
	case "lt", "lte", "gt", "gte":
		n, ok := v.(float64)
		if !ok {
			return false
		}
		limit, _ := number(c.Value)
		if was && c.End != nil {
			// Until it is past the other limit, whichever sort this one is.
			if c.Op[0] == 'l' {
				return n <= *c.End && (n < *c.End || *c.End != limit || c.Op == "lte")
			}
			return n >= *c.End && (n > *c.End || *c.End != limit || c.Op == "gte")
		}
		switch c.Op {
		case "lt":
			return n < limit
		case "lte":
			return n <= limit
		case "gt":
			return n > limit
		}
		return n >= limit
	case "eq":
		return same(v, c.Value)
	case "ne":
		return !same(v, c.Value)
	case "in":
		list, _ := c.Value.([]any)
		return slices.ContainsFunc(list, func(x any) bool { return same(v, x) })
	case "contains":
		part, _ := c.Value.(string)
		texts, _ := v.([]string)
		return slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(strings.ToLower(t), strings.ToLower(part)) })
	}
	return false
}

// same reports whether a value is x. Of several texts one is enough.
func same(v, x any) bool {
	if texts, ok := v.([]string); ok {
		t, ok := x.(string)
		return ok && slices.ContainsFunc(texts, func(have string) bool { return strings.EqualFold(have, strings.TrimSpace(t)) })
	}
	a, ok1 := v.(float64)
	b, ok2 := number(x)
	return ok1 && ok2 && a == b
}

// Check reports what is wrong with the limits of a manual level.
func (s *Spec) Check(m Manual) error {
	if m.Level != None && s.Number(m.Level) == 0 {
		return errors.New("there is no such level")
	}
	return nil
}
