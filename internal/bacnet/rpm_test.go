package bacnet

import (
	"fmt"
	"testing"
	"time"
)

func rpmServer(t *testing.T, points int) (*Server, []PropRef) {
	t.Helper()
	s := NewServer(1234)
	var refs []PropRef
	for i := 0; i < points; i++ {
		o := ObjectID{AnalogInput, uint32(i)}
		s.Set(o, fmt.Sprintf("Zone %d temperature", i), 20+float64(i)/2)
		refs = append(refs, PropRef{o, PresentValue}, PropRef{o, 77})
	}
	bo := ObjectID{BinaryOutput, 1}
	s.Set(bo, "Fan", true)
	refs = append(refs, PropRef{bo, PresentValue}, PropRef{ObjectID{AnalogInput, 999}, PresentValue},
		PropRef{bo, 28}) // unknown object, unknown property
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, refs
}

func checkResults(t *testing.T, refs []PropRef, res []Result, points int) {
	t.Helper()
	if len(res) != len(refs) {
		t.Fatalf("%d results for %d refs", len(res), len(refs))
	}
	for i := 0; i < points; i++ {
		if v := res[2*i].Value; v != 20+float64(i)/2 || res[2*i].Err != nil {
			t.Fatalf("ai:%d = %v %v", i, v, res[2*i].Err)
		}
		if v := res[2*i+1].Value; v != fmt.Sprintf("Zone %d temperature", i) {
			t.Fatalf("ai:%d name = %v %v", i, v, res[2*i+1].Err)
		}
	}
	n := 2 * points
	if res[n].Value != true {
		t.Errorf("fan = %v %v", res[n].Value, res[n].Err)
	}
	if !IsUnknown(res[n+1].Err) || !IsUnknown(res[n+2].Err) {
		t.Errorf("unknown object/property: %v / %v", res[n+1].Err, res[n+2].Err)
	}
}

func TestReadMultiple(t *testing.T) {
	s, refs := rpmServer(t, 5)
	c := NewClient(s.Addr(), Route{})
	defer c.Close()
	res, err := c.ReadMultiple(refs)
	if err != nil {
		t.Fatal(err)
	}
	checkResults(t, refs, res, 5)
	if n := s.Requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestReadMultipleSegmented(t *testing.T) {
	s, refs := rpmServer(t, 30)
	s.MaxAPDU = 206 // forces a segmented answer
	c := NewClient(s.Addr(), Route{})
	defer c.Close()
	res, err := c.ReadMultiple(refs)
	if err != nil {
		t.Fatal(err)
	}
	checkResults(t, refs, res, 30)
	if n := s.Requests.Load(); n != 2 { // 63 properties: batches of 40 and 23
		t.Errorf("%d requests, want 2", n)
	}
	left := -1
	for i := 0; i < 50 && left != 0; i++ { // the last SegmentACK arrives after the client is done
		time.Sleep(10 * time.Millisecond)
		s.mu.Lock()
		left = len(s.segs)
		s.mu.Unlock()
	}
	if left != 0 {
		t.Errorf("%d segmented transfers left open", left)
	}
}

func TestReadMultipleFallback(t *testing.T) {
	s, refs := rpmServer(t, 3)
	s.NoRPM = true
	c := NewClient(s.Addr(), Route{})
	defer c.Close()
	res, err := c.ReadMultiple(refs)
	if err != nil {
		t.Fatal(err)
	}
	checkResults(t, refs, res, 3)
	if !c.noRPM.Load() {
		t.Error("the client should remember the device has no ReadPropertyMultiple")
	}
}

func TestSkipValue(t *testing.T) {
	b := []byte{opening(4), 0x91, 0x01, opening(2), 0x21, 0x05, closing(2), closing(4), 0xFF}
	if n, err := skipValue(b); err != nil || n != 8 {
		t.Fatalf("skipValue = %d %v", n, err)
	}
}
