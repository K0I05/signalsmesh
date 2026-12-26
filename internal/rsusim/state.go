package rsusim

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

type radioState struct {
	Name    string `json:"name"`
	On      bool   `json:"on"`
	Channel int    `json:"channel"`
	Power   int    `json:"power"` // dBm
}

type messageState struct {
	Index    int    `json:"index"`
	Kind     string `json:"kind"`
	On       bool   `json:"on"`
	Interval int    `json:"interval"` // ms
	Bytes    int    `json:"bytes"`
}

type counterState struct {
	Kind  string `json:"kind"`
	Sent  bool   `json:"sent"`
	Count int64  `json:"count"`
}

type certState struct {
	Kind  string `json:"kind"`
	Hours int    `json:"hours"` // left; 0 or less when expired
}

type serviceState struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Desc   string `json:"desc"`
}

type state struct {
	simagent.Link
	PowerOn     bool           `json:"powerOn"`
	Rebooting   int            `json:"rebooting"` // seconds to go
	Version     string         `json:"version"`
	User        string         `json:"user"`
	Mode        string         `json:"mode"`
	Status      string         `json:"status"`
	Fault       bool           `json:"fault"`
	Sends       bool           `json:"sends"`
	Uptime      int            `json:"uptime"` // seconds
	Clock       string         `json:"clock"`  // where the time comes from
	Satellites  bool           `json:"satellites"`
	NTP         bool           `json:"ntp"`
	SCMS        bool           `json:"scms"`
	StorageFull bool           `json:"storageFull"`
	Temperature int            `json:"temperature"`
	Vehicles    int            `json:"vehicles"`
	Moved       int            `json:"moved"`
	Radios      []radioState   `json:"radios"`
	Messages    []messageState `json:"messages"`
	Counters    []counterState `json:"counters"`
	Certs       []certState    `json:"certs"`
	Services    []serviceState `json:"services"`
}

func kindOf(psid []byte) string {
	p := strings.ToUpper(hex.EncodeToString(psid))
	if s := map[string]string{"20": "vehicle positions", "8002": "signals and maps", "8003": "traveler information", "8000": "GNSS corrections", "E0000016": "priority requests"}[p]; s != "" {
		return s
	}
	return "PSID " + p
}

// State is what the page shows.
func (u *Unit) State() any {
	now := u.now()
	s := state{Link: u.agent.Link(), PowerOn: !u.off, Version: u.cfg.Version, User: u.cfg.User, Mode: enumerations["rsuModeStatus"][u.state()], Fault: u.fault,
		Status: enumerations["rsuStatus"][u.status()], Sends: u.running(now) && u.sends(), Clock: enumerations["rsuClockSource"][u.clock()],
		Satellites: !u.skyBlocked, NTP: !u.noNTP, SCMS: !u.noSCMS, StorageFull: u.storageFull, Temperature: u.temperature, Vehicles: u.vehicles, Moved: u.moved}
	if left := u.booted.Sub(now); left > 0 {
		s.Rebooting = int(left/time.Second) + 1
	} else {
		s.Uptime = int(-left / time.Second)
	}
	for _, r := range u.radios {
		s.Radios = append(s.Radios, radioState{r.name, u.onAir(r), r.ch1, r.power1})
	}
	s.Messages = []messageState{}
	for _, m := range u.messages {
		s.Messages = append(s.Messages, messageState{m.index, kindOf(m.psid), m.enable == 1, m.interval, len(m.payload) + len(m.payload2)})
	}
	for _, c := range u.counters {
		s.Counters = append(s.Counters, counterState{kindOf(c.psid), c.direction == 2, int64(c.count)})
	}
	for _, c := range u.certs {
		s.Certs = append(s.Certs, certState{kindOf(c.psid), int(c.expires.Sub(now) / time.Hour)})
	}
	for _, v := range u.services {
		s.Services = append(s.Services, serviceState{v.name, enumerations["rsuStatus"][v.status], v.desc})
	}
	return s
}

// Act carries out an action:
//
//	power (on), fault (on: startup failed), reboot
//	satellites, ntp, scms (on: they can be reached), storage (on: nearly full)
//	temperature (value: °C), vehicles (value), moved (value: meters off its place)
//	skip (value: hours the clock moves on)
func (u *Unit) Act(a simagent.Action) error {
	amount := func(p *int, low, high int) error {
		err := a.Within(low, high)
		if err == nil {
			*p = a.Value
		}
		return err
	}
	switch a.Do {
	case "power":
		if on := !u.off; on != a.On {
			if u.off = !a.On; a.On {
				u.reboot()
			}
		}
	case "fault":
		u.fault = a.On
	case "reboot":
		if u.off {
			return errors.New("it is switched off")
		}
		u.reboot()
	case "satellites":
		u.skyBlocked = !a.On
	case "ntp":
		u.noNTP = !a.On
	case "scms":
		u.noSCMS = !a.On
	case "storage":
		u.storageFull = a.On
	case "temperature":
		return amount(&u.temperature, -100, 100)
	case "vehicles":
		return amount(&u.vehicles, 0, 500)
	case "moved":
		return amount(&u.moved, 0, 20000)
	case "skip":
		if err := a.Within(1, 720); err != nil {
			return err
		}
		u.skip += time.Duration(a.Value) * time.Hour
	default:
		return fmt.Errorf("no such action: %q", a.Do)
	}
	return nil
}
