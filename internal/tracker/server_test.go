package tracker

import (
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/testdb"
)

const imei = "356307042441013" // the example of Teltonika's wiki

func TestValidIMEI(t *testing.T) {
	if !ValidIMEI(imei) || ValidIMEI("356307042441014") || ValidIMEI("35630704244101") || ValidIMEI("35630704244101a") {
		t.Fatal("IMEI")
	}
}

// ask sends something and returns n bytes of the answer.
func ask(t *testing.T, c net.Conn, b []byte, n int) []byte {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write(b); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, n)
	if _, err := io.ReadFull(c, out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestServer(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, testdb.URL(t, "tracker_server"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, err := db.CreateWorkspace(ctx, model.Workspace{Name: "Roads", Slug: "roads"})
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "truck"})
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewTLSServer(nil) // for its certificate
	defer web.Close()
	conf := &tls.Config{Certificates: web.TLS.Certificates}
	s, err := Listen("127.0.0.1:0", "127.0.0.1:0", conf, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dial := func() net.Conn {
		c, err := net.Dial("tcp", s.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}

	// Nobody added it yet.
	c := dial()
	if got := ask(t, c, Hello(imei), 1); got[0] != 0 {
		t.Fatal("an unknown tracker was let in")
	}
	if err := db.SetTracker(ctx, d.ID, imei); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAttributes(ctx, d.ID, store.ScopeServer, map[string]json.RawMessage{"vehicle": json.RawMessage(`{"inputs":{"1":{"stream":"plow.down"},"9":{"stream":"spreader.rate","scale":0.1}}}`)}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	record := func(at time.Time, lat float64) Record {
		return Record{Time: at, Lat: lat, Lon: -63.5, Speed: 42, Heading: 270, Satellites: 11, Altitude: 30,
			Values: map[uint16]Value{1: {Raw: 1, Size: 1}, 9: {Raw: 1250, Size: 2}, 16: {Raw: 123456, Size: 4}, 239: {Raw: 1, Size: 1}, 500: {Raw: 7, Size: 1}}}
	}
	c = dial()
	if got := ask(t, c, Hello(imei), 1); got[0] != 1 {
		t.Fatal("a known tracker was refused")
	}
	count := func(b []byte) uint32 { return binary.BigEndian.Uint32(b) }
	good := Packet([]Record{record(now.Add(-time.Minute), 44.6), record(now, 44.7)})
	broken := append([]byte{}, good...)
	broken[20] ^= 1
	if got := ask(t, c, broken, 4); count(got) != 0 {
		t.Fatal("a broken packet was confirmed")
	}
	if got := ask(t, c, append([]byte{0xFF}, good...), 4); count(got) != 2 {
		t.Fatalf("confirmed %d of 2", count(got))
	}
	// A clock from the past does not hold up the rest.
	if got := ask(t, c, Packet([]Record{record(time.Unix(0, 0), 1)}), 4); count(got) != 1 {
		t.Fatal("a record without a time holds up the rest")
	}

	last, err := db.Latest(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	for stream, want := range map[string]any{"latitude": 44.7, "longitude": -63.5, "speed": 42.0, "heading": 270.0, "plow.down": 1.0, "spreader.rate": 125.0, "odometer": 123.456, "ignition": 1.0} {
		if last[stream].Value != want {
			t.Errorf("%s is %v, want %v", stream, last[stream].Value, want)
		}
	}
	all, err := db.Trackers(ctx, []string{d.ID})
	if err != nil {
		t.Fatal(err)
	}
	if x := all[d.ID]; x.IMEI != imei || x.SeenAt == nil || x.Problem == "" || len(x.Values) < 10 {
		t.Errorf("tracker %+v", x)
	}

	// Encrypted.
	enc, err := tls.Dial("tcp", s.lis[1].Addr().String(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // a test certificate
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	if got := ask(t, enc, Hello(imei), 1); got[0] != 1 {
		t.Fatal("refused over TLS")
	}

	// Over the quota it keeps what it has.
	one := int64(1)
	if err := db.SetQuota(ctx, store.Quota{WorkspaceID: ws.ID, MaxPointsPerDay: &one}); err != nil {
		t.Fatal(err)
	}
	if got := ask(t, enc, Packet([]Record{record(now.Add(time.Second), 44.8)}), 4); count(got) != 0 {
		t.Fatal("confirmed what was not stored")
	}
	if all, _ = db.Trackers(ctx, []string{d.ID}); all[d.ID].Problem == "" {
		t.Error("the quota is not told")
	}

	// Another device cannot take it.
	d2, _, _ := db.CreateDevice(ctx, model.Resource{OwnerWorkspace: ws.ID, Name: "truck 2"})
	if err := db.SetTracker(ctx, d2.ID, imei); err != store.ErrConflict { //nolint:errorlint // it is that one
		t.Errorf("taken: %v", err)
	}
	// Once it is taken away, nothing more is stored.
	if err := db.DeleteTracker(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Write(good); err != nil {
		t.Fatal(err)
	}
	if n, err := enc.Read(make([]byte, 4)); err == nil {
		t.Fatalf("still answers with %d bytes", n)
	}
}
