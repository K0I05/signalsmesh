package edge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The settings of a wind warning can be changed from the server, so that a
// site needs only a name and a token in the configuration file. What was
// changed is kept beside the rule's buffer and goes before the file. Which
// devices the edge node may write to stays in the file.

// windChanges are the settings that the server gave, by name.
type windChanges map[string]json.RawMessage

var windSettingNames = []string{"stations", "signs", "beacons", "every", "threshold", "hold", "blankAfter", "minutes", "priority",
	"needDirection", "stuckAfter", "leaveOutFrozen", "watchOnly"}

// merge returns the changes with those of a command: {"threshold": 60}, with
// null for what the file says, or null to go back to the file altogether.
func (c windChanges) merge(value json.RawMessage) (windChanges, error) {
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return windChanges{}, nil
	}
	var more windChanges
	if err := json.Unmarshal(value, &more); err != nil || len(more) == 0 {
		return nil, errors.New(`settings takes an object such as {"threshold": 60}, or null for those of the configuration file`)
	}
	out := maps.Clone(c)
	if out == nil {
		out = windChanges{}
	}
	for k, v := range more {
		if !slices.Contains(windSettingNames, k) {
			return nil, fmt.Errorf("there is no setting %q; there are %s", k, strings.Join(windSettingNames, ", "))
		}
		if string(v) == "null" {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out, nil
}

// resolveWind returns the i-th wind warning of the file with changes. taken
// gets its signs if it can be used.
func (c *Config) resolveWind(i int, changes windChanges, taken map[string]string) (*WindWarning, error) {
	w := c.windFile[i]
	// Lists are replaced, and must not be decoded into those of the file.
	for name, list := range map[string]*[]string{"stations": &w.Stations, "signs": &w.Signs, "beacons": &w.Beacons} {
		if _, ok := changes[name]; ok {
			*list = nil
		}
	}
	for name, v := range changes {
		if err := json.Unmarshal([]byte(fmt.Sprintf("{%q: %s}", name, v)), &w); err != nil {
			return nil, fmt.Errorf("%s can't be %s", name, brief(v))
		}
	}
	mine := maps.Clone(taken)
	if err := w.complete(c, mine); err != nil {
		return nil, err
	}
	maps.Copy(taken, mine)
	return &w, nil
}

// windSetting is what a wind warning runs with.
type windSetting struct {
	cfg     *WindWarning
	changes windChanges
	err     error // why the changes are not in use
}

// windSettings returns what every wind warning runs with. Changes that no
// longer fit the file, such as a sign that is gone from it, are left out as a
// whole: better the settings someone wrote down than half of others.
func (c *Config) windSettings() []windSetting {
	out := make([]windSetting, len(c.windFile))
	taken := maps.Clone(c.windTaken)
	for i := range c.windFile {
		s := &out[i]
		b, err := os.ReadFile(c.windSettingsPath(i))
		if err == nil {
			err = json.Unmarshal(b, &s.changes)
		} else if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		if err == nil {
			if s.cfg, err = c.resolveWind(i, s.changes, taken); err == nil {
				continue
			}
		}
		s.err = err
	}
	for i := range out { // after those that can have the signs they were given
		s := &out[i]
		if s.cfg != nil {
			continue
		}
		var err error
		if s.cfg, err = c.resolveWind(i, nil, taken); err != nil {
			// Another rule was given its signs meanwhile.
			s.err = errors.Join(s.err, err)
			s.cfg, _ = c.resolveWind(i, windChanges{"watchOnly": json.RawMessage("true")}, taken)
		}
	}
	return out
}

// rulePath is a file next to a rule's buffer, for what must survive a restart.
func (c *Config) rulePath(token, name string) string {
	return filepath.Join(QueueDir(c.DataDir, token), name)
}

func (c *Config) windSettingsPath(i int) string {
	return c.rulePath(c.windFile[i].Token, "wind-settings.json")
}

// use has the rule go by cfg. Signs and beacons that are no longer its own are
// told to go dark first. The caller holds the lock, or is alone.
func (w *windRule) use(cfg *WindWarning) {
	w.cfg, w.stations = cfg, nil
	memory := map[string]*windMemory{}
	for _, s := range cfg.Stations {
		if memory[s] = w.st.Stations[s]; memory[s] == nil {
			memory[s] = &windMemory{}
		}
		w.stations = append(w.stations, w.agent.polls[s])
	}
	w.st.Stations = memory

	want := map[string]bool{} // and whether it is a beacon
	if !cfg.WatchOnly {
		for _, s := range cfg.Signs {
			want[s] = false
		}
		for _, s := range cfg.Beacons {
			want[s] = true
		}
	}
	for _, d := range w.devices {
		name := d.ps.src.Name()
		if beacon, ok := want[name]; ok && beacon == d.beacon {
			d.leaveBy = time.Time{}
			delete(want, name)
		} else if d.leaveBy.IsZero() {
			d.leaveBy = w.agent.now().Add(cfg.lasts())
		}
	}
	for _, name := range slices.Concat(cfg.Signs, cfg.Beacons) {
		if beacon, ok := want[name]; ok {
			delete(want, name)
			d := &windDevice{ps: w.agent.polls[name], beacon: beacon, wake: make(chan struct{}, 1), gone: make(chan struct{})}
			w.devices = append(w.devices, d)
			if w.start != nil {
				w.start(d)
			}
		}
	}
}

// changeWind gives a rule other settings, or says why it can't have them.
func (a *Agent) changeWind(w *windRule, value json.RawMessage) error {
	a.windMu.Lock()
	defer a.windMu.Unlock()
	taken := maps.Clone(a.cfg.windTaken)
	for _, other := range a.winds {
		if other == w {
			continue
		}
		other.mu.Lock()
		for _, d := range other.devices { // also those it is letting go of
			if !d.beacon {
				taken[d.ps.src.Name()] = other.file.Name
			}
		}
		other.mu.Unlock()
	}
	i := slices.Index(a.winds, w)
	w.mu.Lock()
	before := w.changes
	w.mu.Unlock()
	changes, err := before.merge(value)
	if err != nil {
		return err
	}
	cfg, err := a.cfg.resolveWind(i, changes, taken)
	if err != nil {
		return err
	}
	for _, name := range slices.Concat(cfg.Stations, cfg.Signs, cfg.Beacons) {
		if a.leaves(name) {
			return fmt.Errorf("%s is set up in the app now, where a wind warning can't use it; give it back to the configuration file first, on the page of the edge node", name)
		}
	}
	b, _ := json.Marshal(changes)
	if err := saveFile(a.cfg.windSettingsPath(i), b); err != nil {
		return err
	}
	w.mu.Lock()
	w.changes, w.problem = changes, ""
	w.use(cfg)
	w.st.At = time.Time{} // the next period starts now, and none was missed
	w.save()
	if w.round > 0 {
		w.next()
	}
	w.mu.Unlock()
	a.log.Info("wind warning has new settings", "rule", w.file.Name, "changed", slices.Sorted(maps.Keys(changes)))
	a.describeWinds()
	w.report()
	return nil
}

// windUses names the wind warnings that use a device, or still have to let go
// of it.
func (a *Agent) windUses() map[string][]string {
	out := map[string][]string{}
	for _, w := range a.winds {
		w.mu.Lock()
		names := slices.Concat(w.cfg.Stations, w.cfg.Signs, w.cfg.Beacons)
		for _, d := range w.devices {
			names = append(names, d.ps.src.Name())
		}
		w.mu.Unlock()
		slices.Sort(names)
		for _, name := range slices.Compact(names) {
			out[name] = append(out[name], w.file.Name)
		}
	}
	return out
}

// describeWinds tells the server the settings of the wind warnings and what
// there is to choose from, in the attribute wind.
func (a *Agent) describeWinds() {
	type choice struct {
		Name   string `json:"name"`
		UsedBy string `json:"usedBy,omitempty"` // another rule, which must let go of it first
	}
	uses := maps.Clone(a.cfg.windTaken)
	for _, w := range a.winds {
		w.mu.Lock()
		if !w.cfg.WatchOnly {
			for _, s := range w.cfg.Signs {
				uses[s] = w.file.Name
			}
		}
		w.mu.Unlock()
	}
	for _, w := range a.winds {
		stations, signs, beacons := []choice{}, []choice{}, []choice{}
		for _, d := range a.cfg.NTCIP {
			switch {
			case a.leaves(d.Name): // the app reads it
			case d.Kind == "weather":
				stations = append(stations, choice{Name: d.Name})
			case d.Kind == "sign" && d.Writable:
				c := choice{Name: d.Name}
				if u := uses[d.Name]; u != w.file.Name {
					c.UsedBy = u
				}
				signs = append(signs, c)
			}
		}
		for _, b := range a.cfg.Beacons {
			if b.Writable && !a.leaves(b.Name) {
				beacons = append(beacons, choice{Name: b.Name})
			}
		}
		w.mu.Lock()
		settings := map[string]any{}
		b, _ := json.Marshal(w.cfg)
		_ = json.Unmarshal(b, &settings)
		maps.DeleteFunc(settings, func(k string, _ any) bool { return !slices.Contains(windSettingNames, k) })
		info := map[string]any{"settings": settings, "changed": slices.AppendSeq([]string{}, maps.Keys(w.changes)), "problem": w.problem,
			"stations": stations, "signs": signs, "beacons": beacons}
		slices.Sort(info["changed"].([]string))
		w.mu.Unlock()
		a.describe(w.info, map[string]any{"wind": info})
	}
}
