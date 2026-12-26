// Command smsign is a simulated dynamic message sign, for testing software
// that controls signs. It speaks NTCIP 1203 over SNMP, strictly version 1
// or version 2, and shows its face on a web page, where it can also be
// broken.
//
//	smsign                          one sign on UDP port 1161, its page on http://localhost:8203
//	smsign -ntcip-version 2         a sign with graphics, text rectangles and the rest of version 2
//	smsign -count 100 -web ""       a hundred signs on ports 1161 to 1260, without the page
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

	"github.com/K0I05/signalsmesh/internal/dmssim"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smsign:", err)
		os.Exit(1)
	}
}

func run() error {
	var c dmssim.Config
	listen := flag.String("listen", ":1161", "UDP address to answer SNMP on")
	web := flag.String("web", "localhost:8203", `address of the web page; "" for none. Anyone who can open it can control the sign`)
	count := flag.Int("count", 1, "how many signs, on ports one after another")
	flag.StringVar(&c.Kind, "type", "full", "full (full matrix), line (three lines) or char (three lines of 18 character modules)")
	flag.IntVar(&c.Width, "width", 0, "pixels across, for a full matrix (default 125)")
	flag.IntVar(&c.Height, "height", 0, "pixels down, for a full matrix (default 27)")
	flag.IntVar(&c.Version, "ntcip-version", 1, "version of NTCIP 1203 that the sign follows: 1 or 2")
	flag.StringVar(&c.Colors, "colors", "amber", "amber, ten (the numbered colors) or, in version 2, shades (of amber) or full")
	flag.BoolVar(&c.NoBeacons, "no-beacons", false, "a sign without beacons")
	flag.IntVar(&c.Changeable, "messages", 50, "changeable messages it can store")
	flag.StringVar(&c.Community, "community", "public", "SNMP community for reading")
	flag.StringVar(&c.WriteCommunity, "write-community", "", "SNMP community for writing (default the one for reading)")
	flag.BoolVar(&c.V2c, "v2c", false, "also answer SNMP version 2c, which signs of this age don't")
	flag.DurationVar(&c.ValidateTime, "validate-time", 300*time.Millisecond, "how long the sign takes to check a message")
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
	var signs []*dmssim.Sign
	var addresses []string
	for i := range *count {
		c.Name = fmt.Sprintf("sign-%d", i+1)
		s, err := dmssim.New(c)
		if err != nil {
			return err
		}
		conn, err := net.ListenPacket("udp", net.JoinHostPort(host, strconv.Itoa(first+i)))
		if err != nil {
			return err
		}
		go s.Serve(ctx, conn)
		signs, addresses = append(signs, s), append(addresses, conn.LocalAddr().String())
	}
	if *count == 1 {
		fmt.Printf("simulated message sign (NTCIP 1203 version %d) on UDP %s\n", c.Version, addresses[0])
	} else {
		fmt.Printf("%d simulated message signs (NTCIP 1203 version %d) on UDP %s to %s\n", *count, c.Version, addresses[0], addresses[*count-1])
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
	srv := &http.Server{Handler: dmssim.Web(signs, addresses, local), ReadHeaderTimeout: 5 * time.Second,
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
