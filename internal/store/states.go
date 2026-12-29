package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// StateRule sorts readings into a category. It reads like the colour rules of
// a dashboard, where the first rule that fits wins.
type StateRule struct {
	Op    string `json:"op"`    // >, >=, <, <=, =, != or default
	Value any    `json:"value"` // number, string or bool; nothing for default
}

// StateTime is how long a stream was in one category.
type StateTime struct {
	TS      time.Time `json:"ts"`              // start of the interval
	Rule    *int      `json:"rule,omitempty"`  // which rule fits
	Value   any       `json:"value,omitempty"` // the reading itself, where there are no rules
	Seconds float64   `json:"seconds"`         // neither rule nor value: any other reading
}

// StatesQuery asks for the time a stream spent in each category.
type StatesQuery struct {
	From, To time.Time     // To is not in the future
	Since    time.Time     // nothing older may be looked at; zero for no limit
	Every    time.Duration // the interval, or 0 for the whole period at once
	Loc      *time.Location
	Rules    []StateRule   // none: each value is a category of its own
	Hold     time.Duration // how long a reading counts when no other follows; 0 works it out
}

// The most separate values that are told apart. The rest counts as other.
const mostStates = 200

// A reading holds until the next one, but no longer than this without a Hold
// of its own: an hour, or 3.5 times the usual distance for slow senders.
const leastHold = time.Hour

// sql gives the condition under which the rule fits, with its arguments added
// to args. It has to agree with match() in the web app's diagram.ts.
func (r StateRule) sql(args *[]any) (string, error) {
	arg := func(v any, kind string) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d::%s", len(*args), kind)
	}
	if r.Op == "default" {
		return "true", nil
	}
	equal := r.Op == "=" || r.Op == "!="
	var cond string
	switch v := r.Value.(type) {
	case float64:
		switch r.Op {
		case ">", ">=", "<", "<=":
			return "num " + r.Op + " " + arg(v, "float8"), nil
		}
		cond = "COALESCE(num = " + arg(v, "float8") + ", txt = " + arg(fmt.Sprint(v), "text") + ")"
	case string:
		cond = "COALESCE(txt, num::text) = " + arg(v, "text")
	case bool:
		cond = "COALESCE(num <> 0, txt IN ('true', 'on')) = " + arg(v, "bool")
	default:
		return "", errors.New("a rule needs a number, a text, true or false")
	}
	if !equal {
		return "", fmt.Errorf("a rule compares numbers with >, >=, < and <=, and anything with = and !=, not %q", r.Op)
	}
	if r.Op == "!=" {
		cond = "NOT (" + cond + ")"
	}
	return cond, nil
}

// CheckStateRules reports what is wrong with the rules, if anything.
func CheckStateRules(rules []StateRule) error {
	if len(rules) > 50 {
		return errors.New("at most 50 rules")
	}
	for _, r := range rules {
		if _, err := r.sql(new([]any)); err != nil {
			return err
		}
	}
	return nil
}

// States adds up how long a stream was in each category in [From, To), by
// interval. Time after a bad reading, or too long after any, is in none.
func (s *Store) States(ctx context.Context, resourceID, stream string, q StatesQuery) ([]StateTime, error) {
	args := []any{uid(resourceID), stream, q.From, q.To, q.Since, q.Hold.Seconds(), leastHold.Seconds()}
	rule, value := "-1", "num, txt"
	if len(q.Rules) > 0 {
		var b strings.Builder
		b.WriteString("CASE")
		for i, r := range q.Rules {
			cond, err := r.sql(&args)
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&b, " WHEN %s THEN %d", cond, i)
		}
		b.WriteString(" ELSE -1 END")
		rule, value = b.String(), "NULL::float8 AS num, NULL::text AS txt"
	}
	// Readings that follow each other in the same category come back as one
	// row. The one before the period still holds at its start.
	rows, err := s.db.Query(ctx, `
		WITH raw AS (
			(SELECT ts, num, txt, mark FROM stream_points
				WHERE resource_id = $1::uuid AND stream = $2 AND ts < $3 AND ts >= $5 ORDER BY ts DESC LIMIT 1)
			UNION ALL
			SELECT ts, num, txt, mark FROM stream_points
				WHERE resource_id = $1::uuid AND stream = $2 AND ts >= $3 AND ts < $4 AND ts >= $5
		), sorted AS (
			SELECT ts, CASE WHEN `+notBad+` THEN `+rule+` ELSE -2 END AS rule, `+value+`, lead(ts) OVER (ORDER BY ts) AS next FROM raw
		), hold AS (
			SELECT make_interval(secs => CASE WHEN $6::float8 > 0 THEN $6 ELSE GREATEST($7::float8,
				3.5 * COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM next - ts)) FILTER (WHERE ts >= $3), 0)) END) AS most FROM sorted
		), held AS (
			SELECT ts, rule, num, txt, LEAST(next, ts + most, $4) AS stop,
				(rule, num, txt) IS DISTINCT FROM lag((rule, num, txt)) OVER w OR lag(ts + most) OVER w < ts AS fresh
			FROM sorted, hold WINDOW w AS (ORDER BY ts)
		), runs AS (
			SELECT *, count(*) FILTER (WHERE fresh) OVER (ORDER BY ts) AS run FROM held
		)
		SELECT rule, min(num), min(txt), GREATEST(min(ts), $3), max(stop) FROM runs
		WHERE rule > -2 GROUP BY run, rule HAVING max(stop) > $3 ORDER BY run`, args...)
	if err != nil {
		return nil, err
	}
	type key struct {
		ts   int64
		rule int
		num  float64
		txt  string
		kind byte // which of num and txt it is, or neither
	}
	type kept struct {
		rule int
		num  float64
		txt  string
		kind byte
	}
	seen := map[kept]bool{}
	at := map[key]int{}
	var out []StateTime
	var k int
	var num *float64
	var txt *string
	var from, to time.Time
	_, err = pgx.ForEachRow(rows, []any{&k, &num, &txt, &from, &to}, func() error {
		c := kept{rule: k}
		if num != nil {
			c.num, c.kind = *num, 'n'
		} else if txt != nil {
			c.txt, c.kind = *txt, 't'
		}
		if !seen[c] {
			if len(seen) >= mostStates {
				c = kept{rule: -1}
			}
			seen[c] = true
		}
		for from.Before(to) {
			start, end := q.From, to
			if q.Every > 0 {
				start, end = interval(from, q.Every, q.Loc)
			}
			if end.After(to) {
				end = to
			}
			id := key{start.UnixNano(), c.rule, c.num, c.txt, c.kind}
			i, ok := at[id]
			if !ok {
				i = len(out)
				at[id] = i
				st := StateTime{TS: start}
				if c.rule >= 0 {
					rule := c.rule
					st.Rule = &rule
				}
				switch c.kind {
				case 'n':
					st.Value = c.num
				case 't':
					st.Value = c.txt
				}
				out = append(out, st)
			}
			out[i].Seconds += end.Sub(from).Seconds()
			from = end
		}
		return nil
	})
	return out, err
}

// interval returns the interval that t falls in, cut as MarkedBuckets cuts
// them: up to an hour counted from local midnight, longer ones on the local
// wall clock from a Monday.
func interval(t time.Time, every time.Duration, loc *time.Location) (start, end time.Time) {
	l := t.In(loc)
	if every <= time.Hour {
		day := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
		start = day.Add(t.Sub(day) / every * every)
		return start, start.Add(every)
	}
	first := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute(), l.Second(), l.Nanosecond(), time.UTC)
	n := clock.Sub(first) / every
	if clock.Before(first.Add(n * every)) { // before 2001, division rounds up
		n--
	}
	back := func(n time.Duration) time.Time {
		w := first.Add(n * every)
		return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, loc)
	}
	start, end = back(n), back(n+1)
	if !end.After(t) { // the hour that comes twice when clocks go back
		end = t.Add(time.Hour).Truncate(time.Hour)
	}
	return start, end
}
