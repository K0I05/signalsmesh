package api

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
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
	server := s.publicURL(r)
	writeJSON(w, http.StatusOK, struct {
		How string `json:"how"`
		store.Connection
		Server  string            `json:"server"`
		Network string            `json:"network,omitempty"`
		MQTT    *MQTTInfo         `json:"mqtt,omitempty"`
		Topics  map[string]string `json:"topics"`
		LoRaWAN *LoRaWANInfo      `json:"lorawan,omitempty"`
		Profile *profileView      `json:"profile,omitempty"`
	}{how, known, server, networkAddress(server), s.opts.MQTT, map[string]string{"streams": mqtt.StreamsTopic, "attributes": mqtt.AttributesTopic,
		"commands": mqtt.CommandsPrefix + d.ID, "results": mqtt.CommandResultTopic, "shared": mqtt.AttributesPrefix + d.ID, "images": mqtt.ImagesTopic}, s.opts.LoRaWAN, profile})
}

// networkAddress is where other computers reach this one, when somebody opened
// it as localhost: that name is of no use in a device. It is empty when it is
// not known, as in a container, which has an address that only its host knows.
func networkAddress(server string) string {
	u, err := url.Parse(server)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	if _, err := os.Stat("/.dockerenv"); err == nil || os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return ""
	}
	// Nothing is sent: this only asks which of its addresses the computer
	// would use to reach others.
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer conn.Close()
	a, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || a.IP.IsLoopback() || a.IP.IsUnspecified() {
		return ""
	}
	return a.IP.String()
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
