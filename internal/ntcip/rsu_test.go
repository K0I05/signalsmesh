package ntcip_test

import (
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
	"github.com/K0I05/signalsmesh/internal/rsusim"
	"github.com/K0I05/signalsmesh/internal/simagent"
)

// unit is a simulated roadside unit that shares no code with this package.
func unit(t *testing.T, cfg rsusim.Config, o ntcip.Options) (*rsusim.Unit, *ntcip.Client, func(time.Duration)) {
	t.Helper()
	var ahead atomic.Int64
	cfg.Clock = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	u, err := rsusim.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go u.Agent().Serve(t.Context(), conn)
	if o.Username == "" {
		o.Username, o.AuthProtocol, o.AuthPassword, o.PrivProtocol, o.PrivPassword = "rsu", "SHA256", "simulated-rsu", "AES256", "simulated-rsu"
	}
	o.Address, o.Version, o.Timeout = conn.LocalAddr().String(), "3", 300*time.Millisecond
	c := ntcip.NewClient(o)
	t.Cleanup(c.Close)
	return u, c, func(d time.Duration) { ahead.Add(int64(d)) }
}

func readUnit(t *testing.T, c *ntcip.Client) map[string]any {
	t.Helper()
	v, errs := c.ReadRoadside()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return v
}

func tell(c *ntcip.Client, stream, value string) error {
	o, err := ntcip.ParseRoadside(stream, json.RawMessage(value))
	if err != nil {
		return err
	}
	return c.CommandRoadside(o)
}

func TestRoadside(t *testing.T) {
	for _, version := range []string{"1", "1A"} {
		t.Run(version, func(t *testing.T) {
			u, c, wait := unit(t, rsusim.Config{Version: version}, ntcip.Options{})
			pc5 := func(s string) any {
				if version == "1" {
					return nil
				}
				return s
			}
			v := readUnit(t, c)
			expect(t, v, map[string]any{"mode": "operate", "status": "ok", "error": false, "faults": "", "uptime": 26.0, "temperature": 38.0, "clock_source": "gnss",
				"radio1.enabled": true, "radio1.channel": 183.0, "radio1.power": 20.0, "radio2.enabled": false, "pc5_status": pc5("ok"),
				"stored_messages": 3.0, "stored_messages_on": 2.0, "certificates_valid": 3.0, "certificate_hours": 99.0, "enrollment": "enrolled", "sent_bsm": nil})
			if lat, d := v["latitude"].(float64), v["position_deviation"].(float64); lat < 45.4214 || lat > 45.4216 || d > 5 {
				t.Errorf("latitude %v, %v m off", lat, d)
			}
			if v["received_bsm"].(float64) < 1e6 || v["sent_spat_map"].(float64) < 1e5 || v["received_srm"].(float64) < 1000 {
				t.Errorf("counters: %v", v)
			}
			if v["enrollment_days"].(float64) < 1090 {
				t.Errorf("enrollment_days = %v", v["enrollment_days"])
			}
			time.Sleep(200 * time.Millisecond)
			if rate, _ := readUnit(t, c)["received_bsm_rate"].(float64); rate < 80 || rate > 160 {
				t.Errorf("received_bsm_rate = %v with 12 vehicles sending 10 a second", rate)
			}

			for _, a := range []simagent.Action{{Do: "satellites"}, {Do: "ntp"}, {Do: "temperature", Value: 80}, {Do: "scms"}} {
				act(t, u, a)
			}
			wait(110 * time.Hour)
			v = readUnit(t, c)
			expect(t, v, map[string]any{"status": "critical", "error": true, "clock_source": "crystal", "satellites": 0.0, "latitude": nil, "position_deviation": nil,
				"pc5_status": pc5("suspended"), "certificates_valid": 2.0, "certificate_hours": 0.0})
			for _, line := range []string{"RSU system: warning, Too hot inside", "GNSS: critical, No satellites", "Certificate 1 (spat_map): not valid"} {
				if !strings.Contains(v["faults"].(string), line) {
					t.Errorf("no %q in\n%s", line, v["faults"])
				}
			}
		})
	}
}

func TestRoadsideOrders(t *testing.T) {
	u, c, wait := unit(t, rsusim.Config{}, ntcip.Options{})
	do := func(stream, value string) {
		t.Helper()
		if err := tell(c, stream, value); err != nil {
			t.Fatalf("%s %s: %v", stream, value, err)
		}
	}
	fails := func(stream, value, problem string) {
		t.Helper()
		if err := tell(c, stream, value); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("%s %s: %v", stream, value, err)
		}
	}
	do("mode", `"standby"`)
	expect(t, readUnit(t, c), map[string]any{"mode": "standby", "radio1.enabled": false})
	fails("radio1.enabled", "true", "in standby")
	do("mode", `"operate"`)
	do("radio1.enabled", "false")
	expect(t, readUnit(t, c), map[string]any{"mode": "operate", "radio1.enabled": false})
	do("radio1.enabled", "1")
	expect(t, readUnit(t, c), map[string]any{"radio1.enabled": true})

	// A restart counts the unit's own clock from zero, which the encryption
	// goes by, and its counters too.
	do("reboot", "true")
	if _, errs := c.ReadRoadside(); len(errs) == 0 {
		t.Error("it answers while it starts")
	}
	wait(time.Minute)
	v := readUnit(t, c)
	expect(t, v, map[string]any{"mode": "operate", "received_bsm_rate": nil})
	if v["uptime"].(float64) > 0.1 {
		t.Errorf("up for %v hours after a reboot", v["uptime"])
	}

	act(t, u, simagent.Action{Do: "fault", On: true})
	fails("mode", `"standby"`, "fault mode")
	expect(t, readUnit(t, c), map[string]any{"mode": "fault", "error": true})

	fails("mode", `"off"`, "operate or standby")
	fails("mode", `null`, "operate or standby")
	fails("reboot", "false", "write true")
	fails("radio1.enabled", `"yes"`, "true or false")
	fails("radio1.enabled", `null`, "true or false")
	fails("radio9.enabled", "true", "no radio 9")
	fails("temperature", "3", "not writable")
}

func TestRoadsideSecurity(t *testing.T) {
	for _, x := range []struct{ auth, priv string }{{"SHA", "AES"}, {"SHA512", "AES256"}} {
		_, c, _ := unit(t, rsusim.Config{AuthProtocol: x.auth, PrivProtocol: x.priv, PrivPassword: "another-one"},
			ntcip.Options{Username: "rsu", AuthProtocol: x.auth, AuthPassword: "simulated-rsu", PrivProtocol: x.priv, PrivPassword: "another-one"})
		readUnit(t, c)
	}
	for name, o := range map[string]ntcip.Options{
		"another user":   {Username: "root", AuthProtocol: "SHA256", AuthPassword: "simulated-rsu", PrivProtocol: "AES256", PrivPassword: "simulated-rsu"},
		"wrong password": {Username: "rsu", AuthProtocol: "SHA256", AuthPassword: "simulated-rsx", PrivProtocol: "AES256", PrivPassword: "simulated-rsu"},
		"not encrypted":  {Username: "rsu", AuthProtocol: "SHA256", AuthPassword: "simulated-rsu"},
	} {
		if _, c, _ := unit(t, rsusim.Config{}, o); true {
			if v, errs := c.ReadRoadside(); len(errs) == 0 {
				t.Errorf("%s: read %v", name, v)
			}
		}
	}
}

func TestRoadsideAttributes(t *testing.T) {
	_, c, _ := unit(t, rsusim.Config{}, ntcip.Options{})
	readUnit(t, c)
	a, err := c.RoadsideAttributes()
	if err != nil {
		t.Fatal(err)
	}
	if i := a["rsu"].(ntcip.RoadsideInfo); i.ID != "RSU" || i.MIB != "NTCIP 1218 v01A.46" || len(i.Radios) != 2 || i.Radios[0].Type != "c-v2x" {
		t.Errorf("%+v", i)
	}
	if a, _ := c.RoadsideAttributes(); a != nil {
		t.Errorf("again: %v", a)
	}
}
