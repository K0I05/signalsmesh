package tracker

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/K0I05/signalsmesh/internal/ingest"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/vehicle"
)

const (
	helloWithin = 30 * time.Second
	// idleFor is how long a tracker may be silent before its connection is
	// taken for dead. It connects again when it has something to say.
	idleFor   = 30 * time.Minute
	packetIn  = time.Minute // for the rest of a packet that began
	saveIn    = 30 * time.Second
	maxBroken = 5     // packets in a row, before the connection is closed
	maxConns  = 20000 // for one server
	noteEvery = time.Minute
)

// The numbers that trackers give common values.
// https://wiki.teltonika-gps.com/view/FMC130_Teltonika_Data_Sending_Parameters_ID
var known = map[uint16]vehicle.Input{
	239: {Stream: vehicle.Ignition},
	16:  {Stream: "odometer", Scale: 0.001}, // m to km
	66:  {Stream: "supply_voltage", Scale: 0.001},
	67:  {Stream: "battery_voltage", Scale: 0.001},
	21:  {Stream: "cellular_signal"}, // 0 to 5
}

// ValidIMEI reports whether s is one: 15 digits, the last of which checks the
// others.
func ValidIMEI(s string) bool {
	if len(s) != 15 {
		return false
	}
	sum := 0
	for i, c := range []byte(s) {
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// Server takes connections of trackers.
type Server struct {
	db    *store.Store
	log   *slog.Logger
	lis   []net.Listener
	conns map[net.Conn]bool
	mu    sync.Mutex
	wg    sync.WaitGroup
	done  bool
	noted time.Time // when a refused tracker was last logged
}

// Listen takes connections at addr, and encrypted ones at tlsAddr. Either
// may be empty.
func Listen(addr, tlsAddr string, conf *tls.Config, db *store.Store, log *slog.Logger) (*Server, error) {
	s := &Server{db: db, log: log, conns: map[net.Conn]bool{}}
	open := func(addr string, conf *tls.Config) error {
		if addr == "" {
			return nil
		}
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		if conf != nil {
			l = tls.NewListener(l, conf)
		}
		s.lis = append(s.lis, l)
		return nil
	}
	if err := errors.Join(open(addr, nil), open(tlsAddr, conf)); err != nil {
		s.Close()
		return nil, err
	}
	for _, l := range s.lis {
		s.wg.Go(func() { s.accept(l) })
	}
	return s, nil
}

// Addr is where the first listener is.
func (s *Server) Addr() net.Addr { return s.lis[0].Addr() }

// Close ends all connections. Trackers keep what was not confirmed.
func (s *Server) Close() {
	s.mu.Lock()
	s.done = true
	for _, l := range s.lis {
		l.Close()
	}
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *Server) accept(l net.Listener) {
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		} else if err != nil {
			time.Sleep(100 * time.Millisecond) // too many open files, for example
			continue
		}
		s.mu.Lock()
		ok := !s.done && len(s.conns) < maxConns
		if ok {
			s.conns[c] = true
			s.wg.Go(func() {
				s.serve(c)
				c.Close()
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
			})
		}
		s.mu.Unlock()
		if !ok {
			c.Close()
		}
	}
}

func (s *Server) serve(c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(helloWithin))
	var size [2]byte
	if _, err := io.ReadFull(c, size[:]); err != nil || binary.BigEndian.Uint16(size[:]) != 15 {
		return
	}
	name := make([]byte, 15)
	if _, err := io.ReadFull(c, name); err != nil {
		return
	}
	imei := string(name)
	if !ValidIMEI(imei) {
		return
	}
	if _, _, err := s.device(imei); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			_, _ = c.Write([]byte{0})
			s.refused(imei, c.RemoteAddr())
		}
		return
	}
	if _, err := c.Write([]byte{1}); err != nil {
		return
	}
	for broken := 0; broken < maxBroken; {
		data, err := next(c)
		if err != nil {
			return
		}
		var records []Record
		if data != nil {
			if records, err = Decode(data); err != nil {
				s.log.Warn("packet of a tracker not understood", "imei", imei, "err", err)
				reason := err.Error()
				s.seen(imei, nil, reason)
				if d, _, err := s.device(imei); err == nil {
					s.db.Refused(d.ID, "The packet of the tracker was not understood: "+reason)
				}
			}
		}
		n := 0
		if data == nil || err != nil {
			broken++
		} else {
			broken = 0
			if n, err = s.save(imei, records); err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					s.log.Error("data of a tracker not stored", "imei", imei, "err", err)
				}
				return // it sends it again
			}
		}
		// How many records were taken. If not all, it sends them again.
		_ = c.SetWriteDeadline(time.Now().Add(helloWithin))
		if _, err := c.Write(binary.BigEndian.AppendUint32(nil, uint32(n))); err != nil {
			return
		}
	}
}

// next reads a packet. It is nil without an error if its checksum is wrong.
func next(c net.Conn) ([]byte, error) {
	_ = c.SetReadDeadline(time.Now().Add(idleFor))
	var head [8]byte
	for {
		if _, err := io.ReadFull(c, head[:1]); err != nil {
			return nil, err
		}
		if head[0] != 0xFF { // sent now and then to keep the connection open
			break
		}
	}
	_ = c.SetReadDeadline(time.Now().Add(packetIn))
	if _, err := io.ReadFull(c, head[1:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[4:])
	if binary.BigEndian.Uint32(head[:4]) != 0 || n < 3 || n > MaxPacket {
		return nil, errors.New("not a packet")
	}
	data := make([]byte, n+4)
	if _, err := io.ReadFull(c, data); err != nil {
		return nil, err
	}
	if uint32(checksum(data[:n])) != binary.BigEndian.Uint32(data[n:]) {
		return nil, nil
	}
	return data[:n], nil
}

// refused logs a tracker nobody added, but not each of a flood.
func (s *Server) refused(imei string, from net.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := time.Now(); now.Sub(s.noted) >= noteEvery {
		s.noted = now
		s.log.Warn("a tracker that no vehicle has tried to connect", "imei", imei, "from", from.String())
	}
}

func (s *Server) device(imei string) (model.Resource, vehicle.Setup, error) {
	ctx, cancel := context.WithTimeout(context.Background(), saveIn)
	defer cancel()
	d, raw, err := s.db.TrackerDevice(ctx, imei)
	if err != nil {
		return d, vehicle.Setup{}, err
	}
	return d, setupOf(raw), nil
}

// setupOf reads the setup. One that is wrong, which the app shows, does not
// keep the positions out.
func setupOf(raw json.RawMessage) vehicle.Setup {
	if raw == nil {
		return vehicle.Setup{}
	}
	s, _ := vehicle.ParseSetup(raw)
	return s
}

func (s *Server) seen(imei string, values map[string]uint64, problem string) {
	ctx, cancel := context.WithTimeout(context.Background(), saveIn)
	defer cancel()
	if err := s.db.TrackerSeen(ctx, imei, values, problem, time.Now().UTC()); err != nil {
		s.log.Error("tracker not noted", "imei", imei, "err", err)
	}
}

// save stores records and returns how many the tracker need not send again.
func (s *Server) save(imei string, records []Record) (int, error) {
	// Each time, because the vehicle may have changed or be gone.
	d, setup, err := s.device(imei)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	var samples []ingest.Sample
	last := map[string]uint64{}
	problem := ""
	for _, r := range records {
		for id, v := range r.Values {
			last[strconv.Itoa(int(id))] = v.Raw
		}
		if r.Time.Year() < 2000 || r.Time.After(now.Add(time.Hour)) {
			problem = "the clock of the tracker is wrong, so its records are left out"
			continue
		}
		if values := valuesOf(r, setup); len(values) > 0 {
			samples = append(samples, ingest.Sample{TS: r.Time, Values: values})
		}
	}
	if len(samples) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), saveIn)
		defer cancel()
		err := s.db.IngestMany(ctx, d, samples)
		var invalid *store.InvalidError
		var quota *store.QuotaError
		switch {
		case errors.As(err, &quota):
			// It keeps them, and tries again.
			s.seen(imei, last, quota.Msg)
			return 0, nil
		case errors.As(err, &invalid):
			// Trying again would not help, and nothing after it would come.
			problem = "not stored: " + invalid.Msg
		case err != nil:
			return 0, err
		default:
			s.db.CameBy(ctx, d.ID, store.ViaTracker)
		}
	}
	s.seen(imei, last, problem)
	return len(records), nil
}

// valuesOf makes streams of a record.
func valuesOf(r Record, setup vehicle.Setup) map[string]any {
	out := map[string]any{}
	if r.Fixed() {
		out[vehicle.Latitude], out[vehicle.Longitude] = r.Lat, r.Lon
		out[vehicle.Speed], out[vehicle.Heading] = float64(r.Speed), float64(r.Heading)
		out["altitude"], out["satellites"] = float64(r.Altitude), float64(r.Satellites)
	}
	for id, v := range r.Values {
		in, ok := setup.Inputs[strconv.Itoa(int(id))]
		if !ok {
			if in, ok = known[id]; !ok {
				continue
			}
		}
		x := v.Unsigned()
		if in.Signed {
			x = v.Signed()
		}
		if x = in.Value(x); !math.IsInf(x, 0) && !math.IsNaN(x) {
			out[in.Stream] = x
		}
	}
	return out
}
