package main

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/tracker"
)

// truck is a made-up plow truck that goes along a path and back, and stands
// for a while at each end.
type truck struct {
	path   [][2]float64
	along  []float64 // metres from the start to each corner
	speed  float64   // m/s
	rest   time.Duration
	plow   bool
	rate   float64 // kg per km
	spread bool
}

const metresPerDegree = 111194.93

func newTruck(path string, kmh float64, rest time.Duration) (*truck, error) {
	t := &truck{speed: kmh / 3.6, rest: rest}
	for _, corner := range strings.Fields(path) {
		a, b, _ := strings.Cut(corner, ",")
		lat, err1 := strconv.ParseFloat(a, 64)
		lon, err2 := strconv.ParseFloat(b, 64)
		if err1 != nil || err2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			return nil, fmt.Errorf("%q is not a corner: write latitude,longitude", corner)
		}
		t.path = append(t.path, [2]float64{lat, lon})
		n := len(t.path)
		if n == 1 {
			t.along = append(t.along, 0)
			continue
		}
		x, y := t.leg(n - 1)
		t.along = append(t.along, t.along[n-2]+math.Hypot(x, y))
	}
	if len(t.path) < 2 || t.length() < 1 {
		return nil, errors.New("truck-sim needs --path with two corners or more, like \"44.65,-63.57 44.70,-63.60\"")
	}
	if kmh <= 0 || kmh > 200 || rest < 0 {
		return nil, errors.New("the speed must be above 0 and at most 200 km/h, and the rest not below 0")
	}
	return t, nil
}

func (t *truck) length() float64 { return t.along[len(t.along)-1] }

// leg returns how far corner i is east and north of the one before, in metres.
func (t *truck) leg(i int) (x, y float64) {
	a, b := t.path[i-1], t.path[i]
	return (b[1] - a[1]) * metresPerDegree * math.Cos(a[0]*math.Pi/180), (b[0] - a[0]) * metresPerDegree
}

// at returns what the tracker of the truck knows at a time.
func (t *truck) at(now time.Time) tracker.Record {
	drive := t.length() / t.speed // seconds
	half := drive + t.rest.Seconds()
	in := math.Mod(float64(now.UnixMilli())/1000, 2*half)
	back := in >= half
	if back {
		in -= half
	}
	moving := in < drive
	m := math.Min(in, drive) * t.speed
	if back {
		m = t.length() - m
	}
	i := 1
	for i < len(t.path)-1 && t.along[i] < m {
		i++
	}
	share := (m - t.along[i-1]) / max(t.along[i]-t.along[i-1], 1e-9)
	x, y := t.leg(i)
	heading := math.Atan2(x, y) * 180 / math.Pi
	if back {
		heading += 180
	}
	a, b := t.path[i-1], t.path[i]
	bit := func(on bool) tracker.Value {
		if on {
			return tracker.Value{Raw: 1, Size: 1}
		}
		return tracker.Value{Size: 1}
	}
	r := tracker.Record{
		Time: now.Truncate(time.Millisecond), Lat: a[0] + share*(b[0]-a[0]), Lon: a[1] + share*(b[1]-a[1]),
		Heading: int(math.Mod(heading+360, 360)), Satellites: 12, Altitude: 40,
		Values: map[uint16]tracker.Value{
			239: bit(moving), 1: bit(moving && t.plow), 2: bit(moving && t.spread),
			9:  {Size: 2},
			66: {Raw: 13800, Size: 2}, 21: {Raw: 4, Size: 1},
		},
	}
	if moving {
		r.Speed = int(math.Round(t.speed * 3.6))
		if t.spread {
			r.Values[9] = tracker.Value{Raw: uint64(math.Round(t.rate * 10)), Size: 2}
		}
	}
	return r
}

// cmdTruckSim plays the GPS tracker of a plow truck, to try the Vehicles page
// without a truck.
func cmdTruckSim(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("truck-sim", flag.ContinueOnError)
	server := fs.String("server", "localhost:5027", "where the server listens for trackers")
	encrypted := fs.Bool("tls", false, "connect with encryption")
	imei := fs.String("imei", "356307042441013", "IMEI of the tracker (add it to the vehicle first)")
	path := fs.String("path", "", "the road it drives along and back: \"lat,lon lat,lon ...\"")
	speed := fs.Float64("speed", 50, "km/h")
	rest := fs.Duration("rest", 10*time.Minute, "how long it stands at each end")
	plow := fs.Bool("plow", true, "plow down while it drives (digital input 1)")
	rate := fs.Float64("rate", 130, "salt it spreads, in kg per km (analog input 1, 0.1 each; digital input 2 tells that it spreads); 0 for none")
	every := fs.Duration("every", 5*time.Second, "time between positions")
	history := fs.Duration("history", 0, "send this long before now first, as after a time without a connection")
	count := fs.Int("count", 0, "stop after this many positions (0: run until Ctrl-C)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	t, err := newTruck(*path, *speed, *rest)
	if err != nil {
		return err
	}
	if t.plow, t.rate, t.spread = *plow, *rate, *rate > 0; *rate < 0 || *rate > 6500 {
		return errors.New("the rate must be from 0 to 6500 kg per km")
	}
	if !tracker.ValidIMEI(*imei) {
		return errors.New("that is not an IMEI: it has 15 digits, and the last one checks the others")
	}
	if *every < 100*time.Millisecond || *history < 0 {
		return errors.New("--every must be at least 100ms, and --history not below 0")
	}
	var c net.Conn
	d := &net.Dialer{Timeout: 10 * time.Second}
	if *encrypted {
		c, err = tls.DialWithDialer(d, "tcp", *server, nil)
	} else {
		c, err = d.Dial("tcp", *server)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ask := func(data []byte, answer []byte) error {
		_ = c.SetDeadline(time.Now().Add(time.Minute))
		if _, err := c.Write(data); err != nil {
			return err
		}
		_, err := io.ReadFull(c, answer)
		return err
	}
	var yes [1]byte
	if err := ask(tracker.Hello(*imei), yes[:]); err != nil {
		return err
	} else if yes[0] != 1 {
		return fmt.Errorf("the server does not know the tracker %s: add it to a vehicle first", *imei)
	}
	fmt.Fprintf(stdout, "connected as %s\n", *imei)
	send := func(records []tracker.Record) error {
		var taken [4]byte
		if err := ask(tracker.Packet(records), taken[:]); err != nil {
			return err
		}
		if n := binary.BigEndian.Uint32(taken[:]); int(n) != len(records) {
			return fmt.Errorf("the server took %d of %d positions; the vehicle's page may say why", n, len(records))
		}
		return nil
	}
	now := time.Now()
	var old []tracker.Record
	for at := now.Add(-*history); at.Before(now); at = at.Add(*every) {
		old = append(old, t.at(at))
	}
	for len(old) > 0 {
		n := min(len(old), 100)
		if err := send(old[:n]); err != nil {
			return err
		}
		if old = old[n:]; len(old) == 0 {
			fmt.Fprintf(stdout, "sent the last %s\n", *history)
		}
	}
	tick := time.NewTicker(*every)
	defer tick.Stop()
	for n := 1; ; n++ {
		r := t.at(time.Now())
		if err := send([]tracker.Record{r}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%.5f, %.5f  %d km/h  plow %v  %.1f kg/km\n", r.Lat, r.Lon, r.Speed, r.Values[1].Raw == 1, float64(r.Values[9].Raw)/10)
		if n == *count {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
