package edge

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// describeSignal says how an intersection is programmed, or what a field
// master looks after.
func (s *ntcipSource) describeSignal() (map[string]any, error) {
	if s.dev.Kind == "signal" {
		info := s.client.SignalAttributes()
		if info == nil {
			return nil, nil
		}
		return map[string]any{"signal": struct {
			*ntcip.SignalInfo
			Writable   bool `json:"writable"`
			AllowFlash bool `json:"allowFlash"`
		}{info, s.dev.Writable, s.dev.AllowFlash}}, nil
	}
	if s.dev.Kind == "signal-master" {
		info := s.client.MasterAttributes()
		if info == nil {
			return nil, nil
		}
		return map[string]any{"signalMaster": struct {
			*ntcip.MasterInfo
			Writable   bool `json:"writable"`
			AllowFlash bool `json:"allowFlash"`
		}{info, s.dev.Writable, s.dev.AllowFlash}}, nil
	}
	return nil, nil
}

// writeSignal has a signal controller, or a section of a field master, run
// a timing plan for a while, or passes on a request for priority. Nothing else can be written: no single
// phases, no preempts and no timings.
func (s *ntcipSource) writeSignal(stream string, value json.RawMessage) error {
	master := s.dev.Kind == "signal-master"
	if stream != "pattern" && (stream != "priority" || master) {
		return fmt.Errorf("%q is not writable on %s", stream, s.dev.Name)
	}
	if !s.dev.Writable {
		return errors.New("this signal is read-only: set writable in the edge node's configuration to allow timing plans")
	}
	if stream == "priority" {
		q, err := ntcip.ParsePriority(value)
		if err != nil {
			return err
		}
		return s.client.RequestPriority(q)
	}
	var section int
	var p ntcip.PatternCommand
	var err error
	if master {
		section, p, err = ntcip.ParseSection(value)
	} else {
		p, err = ntcip.ParsePattern(value)
	}
	if err != nil {
		return err
	}
	if p.Pattern == ntcip.PatternFlash && !s.dev.AllowFlash {
		return errors.New("flash is not allowed for this signal: set allowFlash in the edge node's configuration")
	}
	if master {
		return s.client.HoldSection(section, p, s.Every())
	}
	return s.client.HoldPattern(p, s.Every())
}
