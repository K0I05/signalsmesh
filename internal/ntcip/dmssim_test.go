package ntcip_test

import (
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/dmssim"
	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// simSign is a simulated sign that follows version 1 or 2 of NTCIP 1203
// strictly and shares no code with this package, unlike Server.
func simSign(t *testing.T, cfg dmssim.Config) (*dmssim.Sign, *ntcip.Client) {
	t.Helper()
	s, err := dmssim.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(t.Context(), conn)
	c := ntcip.NewClient(ntcip.Options{Address: conn.LocalAddr().String(), Timeout: time.Second})
	t.Cleanup(func() { c.Close() })
	return s, c
}

func eachVersion(t *testing.T, f func(t *testing.T, version int)) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprint("version ", version), func(t *testing.T) { f(t, version) })
	}
}

func show(t *testing.T, c *ntcip.Client, m ntcip.Message) {
	t.Helper()
	if err := c.ShowMessage(m, 0); err != nil {
		t.Fatalf("%+v: %v", m, err)
	}
}

func TestStrictSign(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		s, c := simSign(t, dmssim.Config{Version: version})
		show(t, c, ntcip.Message{Text: "ROAD WORK\nAHEAD\n\nUSE EXIT 5", Beacon: true})
		st := s.State()
		if st.Multi != ntcip.MULTI("ROAD WORK\nAHEAD\n\nUSE EXIT 5") || st.Pages != 2 || !st.Beacon || st.Owner != "SignalsMesh" || st.MinutesLeft != 60 || st.Priority != 128 {
			t.Errorf("the sign shows %+v", st)
		}
		v, errs := c.ReadSign()
		if len(errs) > 0 || v["message"] != "ROAD WORK\nAHEAD\n\nUSE EXIT 5" || v["minutes_left"] != 60.0 || v["message_source"] != "central" || v["error"] != false {
			t.Errorf("read %v, %v", v, errs)
		}
		s.Do(dmssim.Action{Do: "pixels", Value: 3})
		s.Do(dmssim.Action{Do: "door", On: true})
		if v, _ = c.ReadSign(); v["errors"] != map[int]string{1: "pixel", 2: "pixel, door_open"}[version] || v["door_open"] != true {
			t.Errorf("read %v", v)
		}
		for text, want := range map[string]string{
			"THIS IS FAR TOO LONG FOR ONE LINE OF ANY SIGN": "does not fit",
			"SNOW ☃": "",
		} {
			if err := c.ShowMessage(ntcip.Message{Text: text}, 0); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v", text, err)
			}
		}
		s.Do(dmssim.Action{Do: "local", On: true})
		if err := c.ShowMessage(ntcip.Message{Text: "HELLO"}, 0); err == nil || !strings.Contains(err.Error(), "the sign is under local control") {
			t.Errorf("under local control: %v", err)
		}
	})
}

// Someone else may use what only version 2 has. The text must still read as
// text, rectangle by rectangle.
func TestReadsVersion2Markup(t *testing.T) {
	s, c := simSign(t, dmssim.Config{Version: 2, Colors: "full"})
	show(t, c, ntcip.Message{Multi: "[pb0,0,60][cr1,1,40,27,200,0,0][tr1,1,40,27]EXIT 5[tr42,1,84,27][cf255,255,255]CLOSED[np][mvcl40,1,1,Slow down]"})
	if v, errs := c.ReadSign(); len(errs) > 0 || v["message"] != "EXIT 5\nCLOSED\n\nSlow down" {
		t.Errorf("read %v, %v", v, errs)
	}
	if err := c.ShowMessage(ntcip.Message{Multi: "[g3]ICE"}, 0); err == nil || !strings.Contains(err.Error(), "graphic not defined") {
		t.Errorf("a missing graphic: %v", err)
	}
	show(t, c, ntcip.Message{})
	if st := s.State(); st.TableSource != "blank 1" {
		t.Errorf("a blank sign shows %s", st.TableSource)
	}
}

// Version 1 has no blank message, so blanking one stores an empty one. It must
// not keep the priority it was sent with, or nothing less could follow.
func TestBlankLetsAnythingFollow(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		s, c := simSign(t, dmssim.Config{Version: version})
		show(t, c, ntcip.Message{Text: "ICE", Priority: 200})
		if err := c.ShowMessage(ntcip.Message{Priority: 100}, 0); err == nil || !strings.Contains(err.Error(), "priority") {
			t.Errorf("blanking over something more important: %v", err)
		}
		show(t, c, ntcip.Message{Priority: 200})
		if st := s.State(); st.Multi != "" {
			t.Errorf("the sign shows %q", st.Multi)
		}
		show(t, c, ntcip.Message{Text: "QUEUE", Priority: 100})
		if st := s.State(); st.Multi != ntcip.MULTI("QUEUE") {
			t.Errorf("the sign shows %q", st.Multi)
		}
	})
}

// A message is taken down only while the sign still shows it.
func TestReplacesOnlyThat(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		s, c := simSign(t, dmssim.Config{Version: version})
		ice := "ICE ON ROAD\nREDUCE SPEED"
		show(t, c, ntcip.Message{Text: ice, Priority: 90})
		show(t, c, ntcip.Message{Priority: 90, Replaces: "FOG AHEAD"})
		if st := s.State(); st.Multi != ntcip.MULTI(ice) {
			t.Errorf("the sign shows %q", st.Multi)
		}
		// Something as important, and the blank would be allowed to replace it.
		show(t, c, ntcip.Message{Text: "FOG AHEAD", Priority: 90})
		show(t, c, ntcip.Message{Priority: 90, Replaces: ice})
		if st := s.State(); st.Multi != ntcip.MULTI("FOG AHEAD") {
			t.Errorf("the sign shows %q", st.Multi)
		}
		for _, replaces := range []string{"FOG AHEAD", ntcip.MULTI(ice)} {
			show(t, c, ntcip.Message{Priority: 90, Replaces: replaces})
			if st := s.State(); st.Multi != "" {
				t.Errorf("the sign shows %q", st.Multi)
			}
			show(t, c, ntcip.Message{Text: ice, Priority: 90})
		}
	})
}

// A connection that breaks while a message is being written leaves its row
// in the modifying state, where a sign refuses another request to modify.
func TestRowLeftHalfWritten(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		s, c := simSign(t, dmssim.Config{Version: version, Changeable: 5})
		conn, _ := net.ListenPacket("udp", "127.0.0.1:0")
		go s.Serve(t.Context(), conn)
		g := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(conn.LocalAddr().(*net.UDPAddr).Port), Version: gosnmp.Version1, Community: "public", Timeout: time.Second}
		if err := g.Connect(); err != nil {
			t.Fatal(err)
		}
		defer g.Conn.Close()
		p, err := g.Set([]gosnmp.SnmpPDU{{Name: "1.3.6.1.4.1.1206.4.2.3.5.8.1.9.3.5", Type: gosnmp.Integer, Value: 6}})
		if err != nil || p.Error != gosnmp.NoError {
			t.Fatal(p, err)
		}
		show(t, c, ntcip.Message{Text: "HELLO"})
		if st := s.State(); st.Multi != ntcip.MULTI("HELLO") {
			t.Errorf("the sign shows %q", st.Multi)
		}
	})
}

// Every other answer gets lost, so the sign carries out every request twice.
func TestSignOverABadLine(t *testing.T) {
	eachVersion(t, func(t *testing.T, version int) {
		s, err := dmssim.New(dmssim.Config{Version: version})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go s.Serve(t.Context(), &lossy{PacketConn: conn})
		c := ntcip.NewClient(ntcip.Options{Address: conn.LocalAddr().String(), Timeout: 100 * time.Millisecond})
		defer c.Close()
		show(t, c, ntcip.Message{Text: "FIRST"})
		show(t, c, ntcip.Message{Text: "SECOND"})
		if st := s.State(); st.Multi != ntcip.MULTI("SECOND") {
			t.Errorf("the sign shows %q", st.Multi)
		}
		s.Do(dmssim.Action{Do: "communications"})
		if _, errs := c.ReadSign(); len(errs) == 0 {
			t.Error("a sign that is cut off was read")
		}
	})
}

type lossy struct {
	net.PacketConn
	n atomic.Int64
}

func (l *lossy) WriteTo(b []byte, to net.Addr) (int, error) {
	if l.n.Add(1)%2 == 1 {
		return len(b), nil
	}
	return l.PacketConn.WriteTo(b, to)
}
