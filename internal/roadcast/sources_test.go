package roadcast

import (
	"testing"
	"time"
)

func TestOverlay(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 1, 1, h, 0, 0, 0, time.UTC) }
	sun, one, none := 100.0, 1.0, 0.0
	base := []Weather{{Time: at(0), Air: -1, Wind: 1, Cloud: 0.2, Solar: &sun}, {Time: at(2), Air: -2, Wind: 1, Cloud: 0.9, Solar: &sun, Precip: 3, Snow: &none}, {Time: at(4), Wind: 1, Precip: 1}, {Time: at(9), Wind: 1}}
	airport := []Weather{{Time: at(1), Wind: 5, Cloud: 1, Precip: 0.4, Snow: &one}, {Time: at(2), Wind: 5, Cloud: 1, Precip: 0.4, Snow: &one}, {Time: at(3), Wind: 6}, {Time: at(4), Wind: 7}}
	got := Overlay(base, airport)
	if got[0].Wind != 1 || got[3].Wind != 1 {
		t.Error("used outside its time", got)
	}
	if w := got[1]; w.Wind != 5 || w.Precip != 3 || *w.Snow != 1 || w.Solar == nil || w.Air != -2 || w.Cloud != 0.9 {
		t.Error(w)
	}
	if w := got[2]; w.Wind != 7 || w.Precip != 0 {
		t.Error(w)
	}
	if base[1].Wind != 1 {
		t.Error("changed the forecast below it")
	}
}

func TestBest(t *testing.T) {
	days := func(source string, from, n, hours int, off float64) []Day {
		var out []Day
		for i := range n {
			out = append(out, Day{source, time.Date(2026, 1, from+i, 0, 0, 0, 0, time.UTC), hours, off * float64(hours)})
		}
		return out
	}
	join := func(all ...[]Day) (out []Day) {
		for _, d := range all {
			out = append(out, d...)
		}
		return out
	}
	all := []string{Public, NWS, Airport}
	for name, x := range map[string]struct {
		now  string
		have []string
		days []Day
		want string
	}{
		"nothing":             {"", nil, nil, ""},
		"no scores":           {"", all, nil, Public},
		"order":               {"", []string{Airport, NWS}, nil, NWS},
		"gone":                {Own, all, nil, Public},
		"stays":               {NWS, all, nil, NWS},
		"better":              {Public, all, join(days(Public, 1, 6, 24, 2), days(NWS, 1, 6, 24, 1.5), days(Airport, 1, 6, 24, 1.7)), NWS},
		"hardly better":       {Public, all, join(days(Public, 1, 6, 24, 2), days(NWS, 1, 6, 24, 1.95)), Public},
		"too few days":        {Public, all, join(days(Public, 1, 6, 24, 2), days(NWS, 3, 6, 24, 1)), Public},
		"too few hours":       {Public, all, join(days(Public, 1, 6, 24, 2), days(NWS, 1, 6, 5, 1)), Public},
		"easier days only":    {Public, all, join(days(Public, 1, 5, 24, 5), days(Public, 6, 6, 24, 1), days(NWS, 6, 6, 24, 1.2)), Public},
		"better, but is gone": {Public, []string{Public}, join(days(Public, 1, 6, 24, 2), days(NWS, 1, 6, 24, 1)), Public},
	} {
		if got := Best(x.now, x.have, x.days); got != x.want {
			t.Errorf("%s: %s, not %s", name, got, x.want)
		}
	}
}
