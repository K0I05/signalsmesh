// Command smess is a simulated road weather station (environmental sensor
// station), for testing software that reads them. It speaks NTCIP 1204 over
// SNMP: version 1, as most stations do, or version 2, 3 or 4. A web page
// shows its weather and road, where both can be changed and it can be
// broken.
//
//	smess                          one station on UDP port 11204, its page on http://localhost:8224
//	smess -ntcip-version 3         one with a sprayer and the rest of version 3
//	smess -count 100 -web ""       a hundred stations on ports 11204 to 11303, without the page
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/K0I05/signalsmesh/internal/esssim"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smess:", err)
		os.Exit(1)
	}
}

func run() error {
	var c esssim.Config
	listen := flag.String("listen", ":11204", "UDP address to answer SNMP on")
	web := flag.String("web", "localhost:8224", `address of the web page; "" for none. Anyone who can open it can control the station`)
	count := flag.Int("count", 1, "how many stations, on ports one after another")
	flag.IntVar(&c.Version, "ntcip-version", 1, "version of NTCIP 1204 that the station follows: 1 to 4")
	flag.BoolVar(&c.FirstEdition, "first-edition", false, "a version 1 station from before its amendment of September 1998, with other numbers for location and description")
	flag.BoolVar(&c.Basic, "basic", false, "a simple station, with only what the standard asks of one")
	flag.BoolVar(&c.Older, "older", false, "keep the objects that the version calls deprecated")
	flag.BoolVar(&c.Mobile, "mobile", false, "a station on a truck that drives around and spreads salt")
	flag.IntVar(&c.Wind, "wind", 0, "wind sensors (default 1; more from version 2 on; -1 for none)")
	flag.IntVar(&c.Temperature, "temperature", 0, "air temperature sensors (default 1; -1 for none)")
	flag.IntVar(&c.Road, "road", 0, "sensors in the road; every second one is on a bridge (default 2; -1 for none)")
	flag.IntVar(&c.Subsurface, "subsurface", 0, "probes below the road (default 1; -1 for none)")
	flag.BoolVar(&c.NoSprayer, "no-sprayer", false, "without the sprayer that versions 2 to 4 describe")
	flag.StringVar(&c.Weather, "weather", "changing", "changing (every 10 minutes), clear, rain, downpour, freezing rain, snow, frost, fog, gale or heat")
	flag.Float64Var(&c.Latitude, "latitude", 0, "where it is (default a mountain pass in Colorado)")
	flag.Float64Var(&c.Longitude, "longitude", 0, "where it is")
	flag.StringVar(&c.Community, "community", "public", "SNMP community for reading")
	flag.StringVar(&c.WriteCommunity, "write-community", "", "SNMP community for writing (default the one for reading)")
	flag.BoolVar(&c.V2c, "v2c", false, "also answer SNMP version 2c, which older stations don't")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	if *count < 1 || *count > 5000 {
		return errors.New("count must be 1 to 5000")
	}
	host, port, err := net.SplitHostPort(*listen)
	if err != nil {
		return err
	}
	first, err := strconv.Atoi(port)
	if err != nil || first < 1 || first+*count-1 > 65535 {
		return fmt.Errorf("not enough ports from %q on", port)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var stations []*esssim.Station
	var addresses []string
	for i := range *count {
		c.Name = fmt.Sprintf("station-%d", i+1)
		s, err := esssim.New(c)
		if err != nil {
			return err
		}
		conn, err := net.ListenPacket("udp", net.JoinHostPort(host, strconv.Itoa(first+i)))
		if err != nil {
			return err
		}
		go s.Serve(ctx, conn)
		stations, addresses = append(stations, s), append(addresses, conn.LocalAddr().String())
	}
	if *count == 1 {
		fmt.Printf("simulated weather station (NTCIP 1204 version %d) on UDP %s\n", c.Version, addresses[0])
	} else {
		fmt.Printf("%d simulated weather stations (NTCIP 1204 version %d) on UDP %s to %s\n", *count, c.Version, addresses[0], addresses[*count-1])
	}
	if *web == "" {
		<-ctx.Done()
		return nil
	}
	l, err := net.Listen("tcp", *web)
	if err != nil {
		return err
	}
	local := l.Addr().(*net.TCPAddr).IP.IsLoopback()
	fmt.Printf("web page on http://%s (Ctrl-C to stop)\n", *web)
	srv := &http.Server{Handler: esssim.Web(stations, addresses, local), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
