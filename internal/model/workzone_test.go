package model

import (
	"testing"
	"time"
)

func TestWorkZoneState(t *testing.T) {
	now := time.Now()
	in, ago := now.Add(time.Hour), now.Add(-time.Hour)
	for want, list := range map[string][]WorkZoneSpec{
		WorkPlanned:   {{Starts: in, Ends: in.Add(1)}},
		WorkActive:    {{Starts: ago, Ends: in}, {Starts: in, Ends: in.Add(1), BeganAt: &ago}, {Starts: ago}},
		WorkOverdue:   {{Starts: ago, Ends: now, BeganAt: &ago}},
		WorkEnded:     {{Starts: ago, Ends: now}, {Starts: ago, Ends: in, EndedAt: &now}},
		WorkCancelled: {{Starts: in, Ends: in.Add(1), Cancelled: true}},
	} {
		for i, w := range list {
			if got := w.State(now); got != want {
				t.Errorf("%s %d: %s", want, i, got)
			}
		}
	}
}

func TestWorkZoneEffect(t *testing.T) {
	lanes := func(status ...string) (l []WorkLane) {
		for _, s := range status {
			l = append(l, WorkLane{"general", s})
		}
		return l
	}
	for _, c := range []struct {
		want  string
		lanes []WorkLane
	}{
		{"unknown", nil}, {"all-lanes-closed", lanes("closed", "closed")}, {"some-lanes-closed", lanes("closed", "open")}, {"all-lanes-open", append(lanes("open"), WorkLane{"shoulder", "closed"})},
		{"some-lanes-closed-merge-right", lanes("merge-right", "open")}, {"alternating-one-way", lanes("alternating-flow")}, {"all-lanes-open-shift-left", lanes("shift-left", "shift-left")},
	} {
		if got := (WorkZoneSpec{Lanes: c.lanes}).Effect(); got != c.want {
			t.Errorf("%v: %s, want %s", c.lanes, got, c.want)
		}
	}
	if got := (WorkZoneSpec{Lanes: lanes("open"), Impact: "flagging"}).Effect(); got != "flagging" {
		t.Error(got)
	}
}
