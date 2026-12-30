package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/store"
)

func TestEventText(t *testing.T) {
	at := time.Date(2026, 1, 9, 18, 0, 0, 0, time.UTC)
	ev := Event{Kind: "raised", Alarm: store.Alarm{RuleName: "Ice is too warm", ResourceName: "Ice sensor", Severity: "major", RaisedAt: at}}
	if s := ev.text(); strings.Contains(s, "Affects") || strings.Contains(s, "Likely") {
		t.Error(s)
	}
	ev.Cause = &EventCause{Rule: "Brine pump has stopped", Resource: "Brine pump", RaisedAt: at}
	for want, set := range map[string]func(){
		"Affects: Ice pad, Public skating and 2 more\n":                                       func() { ev.Affects, ev.AffectsMore = []string{"Ice pad", "Public skating"}, 2 },
		"Affects: 1 of other workspaces\n":                                                    func() { ev.Affects, ev.AffectsMore = nil, 1 },
		"Likely because of: Brine pump has stopped on Brine pump, since 2026-01-09T18:00:00Z": func() { ev.AffectsMore = 0 },
	} {
		set()
		if s := ev.text(); !strings.Contains(s, want) {
			t.Errorf("no %q in %s", want, s)
		}
	}
}
