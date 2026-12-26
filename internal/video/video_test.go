package video

import (
	"bytes"
	"testing"
	"time"
)

func rec(kind byte, s string) Record { return Record{kind, []byte(s)} }

func TestRecords(t *testing.T) {
	b := Append(Append(nil, Init, []byte("head")), KeyFrame, nil)
	got, err := Parse(b)
	if err != nil || len(got) != 2 || string(got[0].Data) != "head" || got[1].Kind != KeyFrame {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range [][]byte{b[:3], b[:7], {'X', 0, 0, 0, 0}, {'K', 0xff, 0xff, 0xff, 0xff}} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	for s, want := range map[string]bool{"avc1.64001f": true, "hvc1.1.6.L93.90": true, "avc1.64001f\"; x": false, "text/html": false, "": false} {
		if ValidCodecs(s) != want {
			t.Errorf("%q: %v", s, !want)
		}
	}
}

func TestHub(t *testing.T) {
	h, now := NewHub(), time.Now()
	h.now = func() time.Time { return now }
	if on, _ := h.Push("cam", "s", "avc1.42c01f", []Record{rec(Init, "i")}); on {
		t.Fatal("nobody watches yet")
	}
	asked, stop := h.Follow("cam")
	v := h.Watch("cam")
	select {
	case <-asked:
	default:
		t.Fatal("the edge node was not asked")
	}
	if _, data, wait, err := v.Next(); data != nil || wait == nil || err != nil {
		t.Fatal("there can't be video yet")
	}
	push := func(session string, r ...Record) bool {
		t.Helper()
		on, err := h.Push("cam", session, "avc1.42c01f", r)
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	next := func(v *Viewer) string {
		t.Helper()
		_, data, _, err := v.Next()
		if err != nil {
			t.Fatal(err)
		}
		return string(bytes.Join(data, []byte(" ")))
	}
	// Fragments before the first whole picture are of no use.
	push("s", rec(Init, "i"), rec(Fragment, "f0"), rec(KeyFrame, "k1"), rec(Fragment, "f1"))
	if got := next(v); got != "i k1 f1" {
		t.Fatal(got)
	}
	push("s", rec(KeyFrame, "k2"), rec(Fragment, "f2"))
	late := h.Watch("cam") // starts at the newest whole picture
	if got := next(late); got != "i k2 f2" {
		t.Fatal(got)
	}
	if got := next(v); got != "k2 f2" {
		t.Fatal(got)
	}
	// A viewer that fell behind goes on with a whole picture.
	push("s", rec(KeyFrame, "k3"), rec(Fragment, "f3"), rec(KeyFrame, "k4"), rec(KeyFrame, "k5"), rec(Fragment, "f5"))
	if got := next(late); got != "k5 f5" {
		t.Fatal(got)
	}
	// It stops a little after the last viewer left.
	v.Close()
	late.Close()
	if !push("s", rec(Fragment, "f6")) {
		t.Fatal("it stopped at once")
	}
	now = now.Add(linger + time.Second)
	if push("s", rec(Fragment, "f7")) {
		t.Fatal("it goes on for nobody")
	}
	// A failure reaches those who watch, and a new viewer asks again.
	w := h.Watch("cam")
	<-asked
	push("s2", rec(Failure, "no signal"))
	if _, _, _, err := w.Next(); err == nil || err.Error() != "no signal" {
		t.Fatal(err)
	}
	w.Close()
	w = h.Watch("cam")
	<-asked
	push("s3", rec(Init, "i"), rec(KeyFrame, "k"))
	next(w)
	push("s4", rec(Init, "j"), rec(KeyFrame, "l"))
	if _, _, _, err := w.Next(); err != ErrEnded {
		t.Fatal("a viewer can't go from one video to the next:", err)
	}
	w.Close()
	stop()
	now = now.Add(linger + time.Second)
	if h.Push("cam", "s4", "avc1.42c01f", nil); len(h.cams) != 0 {
		t.Error("the camera is still kept")
	}
}

func TestHubKeepsLittle(t *testing.T) {
	h := NewHub()
	v := h.Watch("cam")
	defer v.Close()
	big := make([]byte, maxHeld/4)
	h.Push("cam", "s", "avc1.42c01f", []Record{rec(Init, "i"), {KeyFrame, big}})
	for range 20 {
		h.Push("cam", "s", "avc1.42c01f", []Record{{Fragment, big}})
		if n := held(h.cams["cam"].parts); n > maxHeld {
			t.Fatalf("%d bytes are kept", n)
		}
	}
	h.Push("cam", "s", "avc1.42c01f", []Record{rec(KeyFrame, "k")})
	if _, data, _, err := v.Next(); err != nil || len(data) != 2 || string(data[1]) != "k" {
		t.Fatal("it does not go on after too much came in", err)
	}
}
