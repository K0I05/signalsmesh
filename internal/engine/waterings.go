package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/K0I05/signalsmesh/internal/farm"
	"github.com/K0I05/signalsmesh/internal/store"
)

// Orders to water a field. A person makes each one. The server sends it to
// the valve with how long to stay open, so that the valve closes by itself
// even if the connection is gone. The server never waters without an order,
// and never closes a valve that it has no order for.

const (
	// WaterWait is how long an order may wait for the valve to fetch it.
	WaterWait = 10 * time.Minute
	// waterLate is how late one may still begin after it could have.
	waterLate = 30 * time.Minute
	// waterQueue is how long one may wait for its pump.
	waterQueue = 12 * time.Hour
	// waterSettle is how long to wait after the end for the meter's reading.
	waterSettle = 15 * time.Minute
)

func (e *Engine) runWaterings(ctx context.Context) error {
	list, err := e.db.OpenWaterings(ctx)
	if err != nil {
		return err
	}
	busy := map[string]bool{}
	for _, w := range list {
		if w.Status != store.WaterPlanned {
			busy[pumpOf(w)] = true
		}
	}
	for _, w := range list {
		var err error
		if w.Status != store.WaterPlanned {
			err = e.watch(ctx, w)
		} else if e.Now().Before(w.StartsAt) {
			continue
		} else {
			var began bool
			if began, err = e.startWatering(ctx, w, busy[pumpOf(w)]); began {
				busy[pumpOf(w)] = true
			}
		}
		if taken(err) || ctx.Err() != nil {
			return err
		} else if err != nil && !errors.Is(err, store.ErrConflict) {
			slog.Warn("watering failed", "watering", w.ID, "err", err)
		}
	}
	return nil
}

func pumpOf(w store.Watering) string {
	if w.Pump != "" {
		return "pump " + w.Pump
	}
	return "valve " + w.Valve
}

// end closes an order that did not go as meant, or that did.
func (e *Engine) endWatering(ctx context.Context, w store.Watering, was, status, note string) error {
	now := e.Now().UTC()
	w.Status, w.EndedAt = status, &now
	w.Note = joinNotes(w.Note, note)
	if err := e.db.SetWatering(ctx, w, was); err != nil {
		return err
	}
	values := map[string]any{"water.problem": 0.0}
	if status == store.WaterFailed || status == store.WaterMissed {
		values["water.problem"] = 1.0
	}
	if w.Got != nil {
		values["water.given"] = math.Round(*w.Got*10) / 10
	}
	return e.db.WriteMany(ctx, []store.ResourceValues{{ResourceID: w.FieldID, TS: now, Values: values}})
}

func (e *Engine) startWatering(ctx context.Context, w store.Watering, busy bool) (bool, error) {
	now := e.Now().UTC()
	fail := func(status, why string) (bool, error) { return false, e.endWatering(ctx, w, w.Status, status, why) }
	if now.Sub(w.StartsAt) > waterQueue {
		return fail(store.WaterMissed, "Its pump or valve was in use for too long.")
	}
	if busy {
		return false, nil // it is next
	}
	could := w.StartsAt
	if w.Pump != "" {
		free, err := e.db.PumpFree(ctx, w.Pump)
		if err != nil {
			return false, err
		}
		if free.After(could) {
			could = free
		}
	}
	if now.Sub(could) > waterLate {
		return fail(store.WaterMissed, "The server was not running when it was time.")
	}
	x, err := e.db.FieldOf(ctx, w.FieldID)
	if errors.Is(err, store.ErrNotFound) {
		return fail(store.WaterFailed, "The field is no longer set up.")
	} else if err != nil {
		return false, err
	}
	s, err := farm.ParseSetup(x.Setup)
	if err != nil || s.Water == nil || s.Water.Valve != w.Valve {
		return fail(store.WaterFailed, "The settings of the field changed after it was ordered.")
	}
	if ok, err := e.near(ctx, x, w.Valve); err != nil {
		return false, err
	} else if !ok {
		return fail(store.WaterFailed, "Its valve no longer exists or belongs to another workspace.")
	}
	// Rain that fell since may have done it.
	if s.Station != "" {
		if ok, err := e.near(ctx, x, s.Station); err != nil {
			return false, err
		} else if ok {
			rain, err := e.rainSince(ctx, s, w.CreatedAt, now)
			if err != nil {
				return false, err
			}
			if need := w.MM * s.Water.Use / 100; rain >= need {
				return fail(store.WaterSkipped, fmt.Sprintf("%.0f mm of rain fell since it was ordered.", rain))
			}
		}
	}
	if from, _, err := e.meterOf(ctx, x, *s.Water); err != nil {
		return false, err
	} else if from != nil {
		w.MeterFrom = &from.value
	}
	params, _ := json.Marshal(map[string]any{s.Water.Param: valveTime(*s.Water, w.Seconds)})
	w.Status = store.WaterSent
	_, err = e.db.SendWatering(ctx, w, store.WaterPlanned, store.Command{ResourceID: w.Valve, Name: s.Water.Order, Params: params, CreatedBy: w.CreatedBy,
		Reason: fmt.Sprintf("Watering ordered by %s: %.0f mm", w.CreatedName, w.MM)}, WaterWait)
	var blocked *store.BlockedError
	if errors.As(err, &blocked) {
		w.Status = store.WaterPlanned
		return fail(store.WaterFailed, "The valve may not be used now: "+blocked.Msg+".")
	}
	return err == nil, err
}

// valveTime is a time in the unit of the valve. It is never longer than what
// was asked for, but for less than a minute.
func valveTime(w farm.Water, seconds int) int {
	if w.Unit == "min" {
		return max(1, seconds/60)
	}
	return seconds
}

func (e *Engine) rainSince(ctx context.Context, s farm.Setup, from, to time.Time) (float64, error) {
	stream, kind, err := e.rainOf(ctx, s.Station, *s.Water)
	if err != nil || stream == "" {
		return 0, err
	}
	days, err := e.db.RainDays(ctx, s.Station, stream, kind, s.TZ, from, to)
	sum := 0.0
	for _, v := range days {
		sum += v
	}
	return sum, err
}

type counted struct {
	value float64
	at    time.Time
}

// meterOf reads the water meter of a field, if it has one that counts. each
// is how many mm one unit of it is on the field.
func (e *Engine) meterOf(ctx context.Context, x store.Field, w farm.Water) (c *counted, each float64, err error) {
	area, err := farm.ParseArea(x.Area)
	if w.Meter == "" || err != nil {
		return nil, 0, nil
	}
	if ok, err := e.near(ctx, x, w.Meter); err != nil || !ok {
		return nil, 0, err
	}
	latest, err := e.db.LatestOf(ctx, []string{w.Meter}, []string{w.Counts})
	if err != nil {
		return nil, 0, err
	}
	p, ok := latest[w.Meter][w.Counts]
	if ha := farm.Hectares(area); ok && p.Num != nil && !p.Bad() && ha > 0 {
		return &counted{*p.Num, p.TS}, farm.MeterUnits[w.In] / (10 * ha), nil // a mm on a hectare is 10 m3
	}
	return nil, 0, nil
}

// watch follows an order that was sent.
func (e *Engine) watch(ctx context.Context, w store.Watering) error {
	now := e.Now().UTC()
	was := w.Status
	var c store.Command
	if w.CommandID != nil {
		var err error
		if c, err = e.db.GetCommand(ctx, *w.CommandID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if w.Status == store.WaterSent {
		began := now
		switch c.Status {
		case "queued", "sent":
			return nil
		case "succeeded":
			if c.DoneAt != nil && c.DoneAt.Before(now) {
				began = c.DoneAt.UTC()
			}
		case "failed":
			why := "The valve refused."
			if c.Error != "" {
				why = "The valve answered: " + c.Error + "."
			}
			return e.endWatering(ctx, w, was, store.WaterFailed, why)
		default: // expired or cancelled
			if c.SentAt == nil {
				return e.endWatering(ctx, w, was, store.WaterFailed, "The valve did not fetch the order in time. Is it online?")
			}
			w.Note = "The valve got the order but did not say that it opened."
			began = c.SentAt.UTC()
		}
		if began.Before(w.StartsAt) {
			began = w.StartsAt // the clock of the database may be behind
		}
		w.Status, w.BeganAt = store.WaterRunning, &began
		return e.db.SetWatering(ctx, w, was)
	}
	if w.BeganAt == nil {
		w.BeganAt = &w.StartsAt
	}
	end := w.BeganAt.Add(time.Duration(w.Seconds) * time.Second)
	if now.Before(end) {
		return nil
	}
	unsure := w.Note != "" && w.StoppedName == ""
	want := w.MM
	if w.Got != nil { // someone stopped it
		want = *w.Got
	}
	if w.StoppedName != "" && c.Status != "succeeded" {
		if (c.Status == "queued" || c.Status == "sent") && now.Before(end.Add(WaterWait)) {
			return nil
		}
		w.Note = joinNotes(w.Note, "The valve did not confirm that it closed. Look at it.")
		w.Got = &want
		return e.endWatering(ctx, w, was, store.WaterFailed, "")
	}
	x, err := e.db.FieldOf(ctx, w.FieldID)
	if err != nil {
		return err
	}
	if s, err := farm.ParseSetup(x.Setup); err == nil && s.Water != nil && w.MeterFrom != nil {
		m, each, err := e.meterOf(ctx, x, *s.Water)
		if err != nil {
			return err
		}
		if (m == nil || m.at.Before(end)) && now.Before(end.Add(waterSettle)) {
			return nil // the meter has yet to tell
		}
		if m != nil && !m.at.Before(end) && m.value >= *w.MeterFrom {
			got := (m.value - *w.MeterFrom) * each
			w.Got, w.Metered = &got, true
			switch {
			case got < want*0.1:
				return e.endWatering(ctx, w, was, store.WaterFailed, "The meter counted next to nothing.")
			case got < want*0.8:
				return e.endWatering(ctx, w, was, store.WaterDone, "The meter counted less than was ordered. Look for something blocked, or for low pressure.")
			case got > want*1.25:
				return e.endWatering(ctx, w, was, store.WaterDone, "The meter counted more than was ordered. Look for a leak, or for a valve that closed late.")
			}
			return e.endWatering(ctx, w, was, store.WaterDone, "")
		}
		w.Note = joinNotes(w.Note, "The meter sent nothing after the end, so the water is counted by the clock.")
	}
	if unsure {
		return e.endWatering(ctx, w, was, store.WaterFailed, "No water is counted for it. If it did run, enter what it gave by hand.")
	}
	w.Got = &want
	return e.endWatering(ctx, w, was, store.WaterDone, "")
}

// StopWatering ends an order that is not over, in the name of a person. If
// the valve may be open, it is told to close.
func (e *Engine) StopWatering(ctx context.Context, w store.Watering, by, name string) (store.Watering, error) {
	now := e.Now().UTC()
	was := w.Status
	w.StoppedName = name
	if was == store.WaterPlanned {
		w.Status, w.EndedAt = store.WaterCancelled, &now
		return w, e.db.SetWatering(ctx, w, was)
	}
	x, err := e.db.FieldOf(ctx, w.FieldID)
	if err != nil {
		return w, err
	}
	s, err := farm.ParseSetup(x.Setup)
	if err != nil {
		return w, err
	}
	if s.Water == nil {
		s.Water = &farm.Water{Order: "water", Param: "seconds"}
	}
	// The first order must not reach the valve again after this one.
	if w.CommandID != nil {
		if c, err := e.db.CancelCommand(ctx, *w.CommandID); err == nil && c.SentAt == nil {
			w.Status, w.EndedAt = store.WaterCancelled, &now
			return w, e.db.SetWatering(ctx, w, was)
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return w, err
		}
	}
	if w.BeganAt == nil {
		w.BeganAt = &now
	}
	ran := max(1, int(now.Sub(*w.BeganAt).Seconds()))
	if ran < w.Seconds {
		got := w.MM * float64(ran) / float64(w.Seconds)
		w.Got, w.Seconds = &got, ran
	}
	w.Status, w.Note = store.WaterRunning, ""
	params, _ := json.Marshal(map[string]any{s.Water.Param: 0})
	var who *string
	if by != "" {
		who = &by
	}
	return e.db.SendWatering(ctx, w, was, store.Command{ResourceID: w.Valve, Name: s.Water.Order, Params: params, CreatedBy: who, Reason: "Watering stopped by " + name}, WaterWait)
}
