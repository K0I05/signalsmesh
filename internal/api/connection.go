package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/K0I05/signalsmesh/internal/mqtt"
	"github.com/K0I05/signalsmesh/internal/store"
)

// MQTTInfo says where devices connect over MQTT.
type MQTTInfo struct {
	Addr    string `json:"addr,omitempty"`
	TLSAddr string `json:"tlsAddr,omitempty"`
}

// deviceConnection says how a device sends its data, and what its maker or
// owner has to enter in it for that.
func (s *Server) deviceConnection(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.ownDevice(w, r, c, "")
	if !ok {
		return
	}
	ctx := r.Context()
	known, err := s.db.DeviceConnection(ctx, d.ID, s.now().Add(-7*24*time.Hour))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	how := ""
	for _, x := range []struct {
		how string
		is  func() error
	}{
		{"station", func() error { _, err := s.db.Feed(ctx, d.ID); return err }},
		{"node", func() error { _, err := s.db.GetEdgeNode(ctx, d.ID); return err }},
		{"edge", func() error { _, err := s.db.GetEdgeDevice(ctx, d.ID); return err }},
		{"edge", func() error { _, _, err := s.db.EdgeFileOf(ctx, d.ID); return err }},
		{"lorawan", func() error { _, err := s.db.GetLoRaDevice(ctx, d.ID); return err }},
		{"tracker", func() error {
			list, err := s.db.Trackers(ctx, []string{d.ID})
			if _, ok := list[d.ID]; err == nil && !ok {
				return store.ErrNotFound
			}
			return err
		}},
	} {
		if err := x.is(); err == nil {
			how = x.how
			break
		} else if !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
	}
	if how == "" {
		if how = "itself"; known.Via == store.ViaIntegration {
			how = "integration"
		}
	}
	profile, err := s.profileOf(r, d)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		How string `json:"how"`
		store.Connection
		Server  string            `json:"server"`
		MQTT    *MQTTInfo         `json:"mqtt,omitempty"`
		Topics  map[string]string `json:"topics"`
		LoRaWAN *LoRaWANInfo      `json:"lorawan,omitempty"`
		Profile *profileView      `json:"profile,omitempty"`
	}{how, known, s.publicURL(r), s.opts.MQTT, map[string]string{"streams": mqtt.StreamsTopic, "attributes": mqtt.AttributesTopic,
		"commands": mqtt.CommandsPrefix + d.ID, "results": mqtt.CommandResultTopic, "shared": mqtt.AttributesPrefix + d.ID, "images": mqtt.ImagesTopic}, s.opts.LoRaWAN, profile})
}

// nodesForDevice lists the edge nodes that could read a device: those of its
// workspace and of the ones above it that the caller is an admin of.
func (s *Server) nodesForDevice(w http.ResponseWriter, r *http.Request, c *caller) {
	d, ok := s.ownDevice(w, r, c, "admin")
	if !ok {
		return
	}
	var from []string
	for _, ws := range c.chain(d.OwnerWorkspace) {
		if c.can(ws, "admin") {
			from = append(from, ws)
		}
	}
	list, err := s.db.EdgeNodes(r.Context(), from)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(list)})
}
