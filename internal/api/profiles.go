package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"

	"github.com/K0I05/signalsmesh/internal/edge"
	"github.com/K0I05/signalsmesh/internal/lorawan"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
)

// A connection profile is the part of a device type that says how its devices
// connect. Each device keeps settings of its own, which the edge nodes and the
// LoRaWAN server read as before. A device follows the profile as long as it
// has the same settings: then a change of the profile changes the device too.
// One that was given others is left alone until somebody applies the profile.

var profileTime = regexp.MustCompile(`^\d+(\.\d+)?[smhd]$`)

func edgeOf(p *model.ConnectionProfile) *model.EdgeProfile {
	if p == nil {
		return nil
	}
	return p.Edge
}

// checkProfile checks a profile, and takes out what is a device's own.
func checkProfile(p *model.ConnectionProfile) error {
	if p == nil {
		return nil
	}
	for _, t := range []string{p.QuietAfter, p.ReportEvery} {
		if t != "" && !profileTime.MatchString(t) {
			return fmt.Errorf("connection: %q is not a time such as 10m", t)
		}
	}
	if e := p.Edge; e != nil {
		if len(e.Spec) > maxEdgeSpec {
			return errors.New("connection: these settings are too long")
		}
		shared, err := edge.Shared(e.Section, e.Spec)
		if err != nil {
			return fmt.Errorf("connection: %w", err)
		}
		if err := edge.CheckShared(e.Section, shared); err != nil {
			return fmt.Errorf("connection: %w", err)
		}
		e.Spec = shared
	}
	if l := p.LoRaWAN; l != nil {
		if l.Class == "" {
			l.Class = "A"
		}
		if l.Class != "A" && l.Class != "C" {
			return errors.New("connection: class is A or C")
		}
		var codec lorawan.Codec
		if len(l.Codec) > 0 {
			if err := json.Unmarshal(l.Codec, &codec); err != nil {
				return errors.New("connection: the payload format is not valid")
			}
		}
		if err := codec.Check(); err != nil {
			return fmt.Errorf("connection: %w", err)
		}
		l.Codec, _ = json.Marshal(codec)
	}
	return nil
}

// sameEdge says whether a device has the settings of a profile.
func sameEdge(p *model.ConnectionProfile, section string, spec json.RawMessage) bool {
	if p == nil || p.Edge == nil || p.Edge.Section != section {
		return false
	}
	shared, err := edge.Shared(section, spec)
	return err == nil && sameJSON(shared, p.Edge.Spec)
}

func sameLoRa(p *model.ConnectionProfile, d store.LoRaDevice) bool {
	return p != nil && p.LoRaWAN != nil && p.LoRaWAN.Class == d.Class && sameJSON(p.LoRaWAN.Codec, d.Codec)
}

type profileResult struct {
	Changed int           `json:"changed"`
	Skipped []profileSkip `json:"skipped"`
}

type profileSkip struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Why  string `json:"why"`
}

// applyProfile gives devices of a type its connection profile: those in ids,
// or without ids those that followed old.
func (s *Server) applyProfile(r *http.Request, c *caller, t model.DeviceType, old *model.ConnectionProfile, ids []string) (profileResult, error) {
	ctx, out := r.Context(), profileResult{Skipped: []profileSkip{}}
	p := t.Spec.Connection
	if p == nil {
		return out, nil // devices keep the settings they have
	}
	list, err := s.db.ConnectionsOfType(ctx, t.ID)
	if err != nil {
		return out, err
	}
	if old == nil {
		old = &model.ConnectionProfile{}
	}
	for _, d := range list {
		all := slices.Contains(ids, d.ID)
		if ids != nil && !all || !c.can(d.WorkspaceID, "editor") {
			continue
		}
		changed := false
		skip := func(why string) { out.Skipped = append(out.Skipped, profileSkip{d.ID, d.Name, why}) }

		// Labels.
		add, drop := map[string]string{}, []string{}
		for _, l := range []struct{ key, old, new string }{
			{"quiet_after", old.QuietAfter, p.QuietAfter}, {"report_every", old.ReportEvery, p.ReportEvery}} {
			has := d.Labels[l.key]
			switch {
			case has == l.new || !all && has != l.old:
			case l.new != "":
				add[l.key] = l.new
			case !all: // it had the one of the profile, which has none now
				drop = append(drop, l.key)
			}
		}
		if len(add)+len(drop) > 0 {
			if _, err := s.db.BulkLabel(ctx, []string{d.ID}, add, drop); err != nil {
				return out, err
			}
			changed = true
		}

		// What an edge node reads.
		if p.Edge != nil && d.NodeID != "" {
			x, err := s.db.GetEdgeDevice(ctx, d.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return out, err
			}
			if err == nil && !sameEdge(p, x.Section, x.Spec) && (all || sameEdge(old, x.Section, x.Spec)) {
				if why, err := s.profileOnEdge(r, c, x, p.Edge); err != nil {
					return out, err
				} else if why != "" {
					skip(why)
				} else {
					changed = true
				}
			}
		} else if all && p.Edge != nil {
			if _, _, err := s.db.EdgeFileOf(ctx, d.ID); err == nil {
				skip("it is read as the configuration file of its edge node says")
			} else if !errors.Is(err, store.ErrNotFound) {
				return out, err
			}
		}

		// LoRaWAN.
		if p.LoRaWAN != nil && d.LoRa {
			x, err := s.db.GetLoRaDevice(ctx, d.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return out, err
			}
			if err == nil && !sameLoRa(p, x) && (all || sameLoRa(old, x)) {
				if err := s.db.SetLoRaProfile(ctx, d.ID, p.LoRaWAN.Class, p.LoRaWAN.Codec); err != nil {
					return out, err
				}
				changed = true
			}
		}
		if changed {
			out.Changed++
			s.audit(r, c, d.WorkspaceID, "device.connection_profile", "device:"+d.ID, nil, map[string]any{"deviceType": t.ID, "name": t.Name})
		}
	}
	return out, nil
}

// profileOnEdge has an edge node read a device as a profile says. It answers
// with why not, if it can't be.
func (s *Server) profileOnEdge(r *http.Request, c *caller, x store.EdgeDevice, p *model.EdgeProfile) (string, error) {
	n, err := s.db.GetEdgeNode(r.Context(), x.NodeID)
	if err != nil {
		return "", err
	}
	if !c.can(n.WorkspaceID, "admin") || !c.can(x.WorkspaceID, "admin") {
		return "you need the admin role on the workspaces of the device and of its edge node", nil
	}
	if x.Section != p.Section {
		return "it is read over another protocol", nil
	}
	spec, err := edge.WithShared(x.Section, x.Spec, p.Spec)
	if err != nil {
		return err.Error(), nil
	}
	full, problem := s.wholeEdge(spec, x.Sealed, "edge:"+x.ID)
	if problem != "" {
		return problem, nil
	}
	if err := edge.CheckDevice(x.Section, x.Name, full); err != nil {
		return err.Error(), nil
	}
	file, err := s.inFile(r, x.NodeID, x.FileKey)
	if err != nil {
		return "", err
	}
	if err := edge.CheckInFile(x.Section, full, file); err != nil {
		return err.Error(), nil
	}
	x.Spec, x.UpdatedBy = spec, c.user.Email
	return "", s.db.UpdateEdgeDevice(r.Context(), x)
}

// applyDeviceType gives devices the connection profile of their type, also
// those with settings of their own.
func (s *Server) applyDeviceType(w http.ResponseWriter, r *http.Request, c *caller) {
	t, ok := s.loadDeviceType(w, r, c, "viewer")
	if !ok {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > maxBulk {
		writeError(w, http.StatusBadRequest, "say which devices, at most 5000")
		return
	}
	if t.Spec.Connection == nil {
		writeError(w, http.StatusConflict, "this device type has no connection profile")
		return
	}
	res, err := s.applyProfile(r, c, t, nil, in.IDs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// profileView says how a device stands to the profile of its type.
type profileView struct {
	TypeID   string   `json:"typeId"`
	TypeName string   `json:"typeName"`
	Has      bool     `json:"has"`     // the type has a profile
	Differs  []string `json:"differs"` // edge, lorawan or times: where the device has settings of its own
}

func (s *Server) profileOf(r *http.Request, d model.Resource) (*profileView, error) {
	if d.DeviceTypeID == nil {
		return nil, nil
	}
	ctx := r.Context()
	t, err := s.db.GetDeviceType(ctx, *d.DeviceTypeID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	p := t.Spec.Connection
	v := &profileView{TypeID: t.ID, TypeName: t.Name, Has: p != nil, Differs: []string{}}
	if p == nil {
		return v, nil
	}
	if p.Edge != nil {
		if x, err := s.db.GetEdgeDevice(ctx, d.ID); err == nil && !sameEdge(p, x.Section, x.Spec) {
			v.Differs = append(v.Differs, "edge")
		} else if errors.Is(err, store.ErrNotFound) {
			if _, f, err := s.db.EdgeFileOf(ctx, d.ID); err == nil && !sameEdge(p, f.Section, f.Spec) {
				v.Differs = append(v.Differs, "edge")
			} else if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
	}
	if p.LoRaWAN != nil {
		if x, err := s.db.GetLoRaDevice(ctx, d.ID); err == nil && !sameLoRa(p, x) {
			v.Differs = append(v.Differs, "lorawan")
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	if p.QuietAfter != "" && p.QuietAfter != d.Labels["quiet_after"] || p.ReportEvery != "" && p.ReportEvery != d.Labels["report_every"] {
		v.Differs = append(v.Differs, "times")
	}
	return v, nil
}
