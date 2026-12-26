package edge

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/ascsim"
	"github.com/K0I05/signalsmesh/internal/ssmsim"
)

func TestSignalSource(t *testing.T) {
	s, err := ascsim.New(ascsim.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: locked, kind: signal, address: "%[1]s", token: a}
  - {name: signal, kind: signal, address: "%[1]s", token: b, writable: true}
`, conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	defer src[0].Close()
	defer src[1].Close()
	if src[1].Every() != time.Second {
		t.Errorf("read every %s", src[1].Every())
	}
	if v, errs := src[1].Read(); len(errs) > 0 || v["phases_green"] == nil || v["plan"] == nil {
		t.Errorf("read %v %v", v, errs)
	}
	about, err := src[1].(Describer).Describe()
	if b, _ := json.Marshal(about["signal"]); err != nil || !strings.Contains(string(b), `"rings":[[1,2,3,4],[5,6,7,8]]`) || !strings.Contains(string(b), `"writable":true`) {
		t.Errorf("described as %s %v", b, err)
	}
	for _, w := range []struct {
		source        int
		stream, value string
		words         string
	}{{0, "pattern", `2`, "read-only"}, {0, "priority", `{"strategy": 1, "arrive": 20}`, "read-only"}, {1, "phases_green", `"2"`, "not writable"},
		{1, "pattern", `"flash"`, "allowFlash"}, {1, "pattern", `"now"`, "a pattern is"}} {
		if err := src[w.source].Write(w.stream, json.RawMessage(w.value)); err == nil || !strings.Contains(err.Error(), w.words) {
			t.Errorf("%s %s: %v", w.stream, w.value, err)
		}
	}
	if s.State().Control == "systemControl" {
		t.Errorf("a refused write counts: %+v", s.State())
	}
	if err := src[1].Write("pattern", json.RawMessage(`{"pattern": 2, "minutes": 5}`)); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		if time.Sleep(100 * time.Millisecond); s.State().Control == "systemControl" {
			break
		}
	}
	if st := s.State(); st.Wanted != 2 || st.Control != "systemControl" {
		t.Errorf("runs %d by %s", st.Wanted, st.Control)
	}
	for _, bad := range []string{`{name: x, kind: signal, address: h, token: t, slot: 3}`, `{name: x, kind: signal, address: h, token: t, allowFlash: true}`,
		`{name: x, kind: detector, address: h, token: t, writable: true}`} {
		if _, err := ParseConfig([]byte("server: http://localhost\nntcip:\n  - " + bad)); err == nil {
			t.Errorf("config passes: %s", bad)
		}
	}
}

func TestMasterSource(t *testing.T) {
	m, err := ssmsim.New(ssmsim.Config{Controllers: []string{"127.0.0.1:1"}})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go m.Serve(t.Context(), conn)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
ntcip:
  - {name: locked, kind: signal-master, address: "%[1]s", token: a}
  - {name: master, kind: signal-master, address: "%[1]s", token: b, writable: true}
`, conn.LocalAddr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)
	defer src[0].Close()
	defer src[1].Close()
	if v, errs := src[1].Read(); len(errs) > 0 || v["section1.mode"] == nil {
		t.Errorf("read %v %v", v, errs)
	}
	about, err := src[1].(Describer).Describe()
	if b, _ := json.Marshal(about["signalMaster"]); err != nil || !strings.Contains(string(b), `"name":"Main Street"`) || !strings.Contains(string(b), `"writable":true`) {
		t.Errorf("described as %s %v", b, err)
	}
	for _, w := range []struct {
		source        int
		stream, value string
		words         string
	}{{0, "pattern", `{"section": 1, "pattern": 2}`, "read-only"}, {1, "priority", `{"strategy": 1, "arrive": 20}`, "not writable"},
		{1, "pattern", `{"section": 1, "pattern": "flash"}`, "allowFlash"}, {1, "pattern", `2`, "field master"}} {
		if err := src[w.source].Write(w.stream, json.RawMessage(w.value)); err == nil || !strings.Contains(err.Error(), w.words) {
			t.Errorf("%s %s: %v", w.stream, w.value, err)
		}
	}
	if s := m.State(); s.Backup != -1 {
		t.Errorf("a refused write reached the master: %+v", s)
	}
	if err := src[1].Write("pattern", json.RawMessage(`{"section": 1, "pattern": 2, "minutes": 5}`)); err != nil || m.State().Backup < 0 {
		t.Errorf("write: %v, %+v", err, m.State())
	}
}
