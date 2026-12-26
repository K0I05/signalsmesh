// Command smsignal is a simulated traffic signal controller, for testing
// software that watches or controls signals. It runs an intersection of two
// roads with its own traffic, speaks NTCIP 1202 over SNMP, strictly version
// 1 or version 2, and signal priority by NTCIP 1211, and shows the
// intersection on a web page, where it can also be broken.
//
//	smsignal                        one controller on UDP port 1165, its page on http://localhost:8205
//	smsignal -ntcip-version 1       one that has only what version 1 defines
//	smsignal -count 100 -web ""     a hundred controllers on ports 1165 to 1264, without the page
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

	"github.com/K0I05/signalsmesh/internal/ascsim"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smsignal:", err)
		os.Exit(1)
	}
}

func run() error {
	var c ascsim.Config
	listen := flag.String("listen", ":1165", "UDP address to answer SNMP on")
	web := flag.String("web", "localhost:8205", `address of the web page; "" for none. Anyone who can open it can control the signals`)
	count := flag.Int("count", 1, "how many controllers, on ports one after another")
	flag.IntVar(&c.Version, "ntcip-version", 2, "version of NTCIP 1202 that the controller follows: 1 or 2")
	flag.StringVar(&c.Community, "community", "public", "SNMP community for reading")
	flag.StringVar(&c.WriteCommunity, "write-community", "", "SNMP community for writing (default the one for reading)")
	flag.BoolVar(&c.V2c, "v2c", false, "also answer SNMP version 2c")
	flag.BoolVar(&c.NoPriority, "no-priority", false, "a controller without signal priority (NTCIP 1211)")
	traffic := flag.Int("traffic", 100, "how much traffic there is, in percent of an ordinary day")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	if *count < 1 || *count > 5000 {
		return errors.New("count must be 1 to 5000")
	}
	if *traffic < 0 {
		return errors.New("traffic can't be negative")
	}
	if c.Traffic = *traffic; c.Traffic == 0 {
		c.Traffic = -1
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
	var controllers []*ascsim.Controller
	var addresses []string
	for i := range *count {
		c.Name = fmt.Sprintf("signal-%d", i+1)
		s, err := ascsim.New(c)
		if err != nil {
			return err
		}
		conn, err := net.ListenPacket("udp", net.JoinHostPort(host, strconv.Itoa(first+i)))
		if err != nil {
			return err
		}
		go s.Serve(ctx, conn)
		controllers, addresses = append(controllers, s), append(addresses, conn.LocalAddr().String())
	}
	if *count == 1 {
		fmt.Printf("simulated signal controller (NTCIP 1202 version %d) on UDP %s\n", c.Version, addresses[0])
	} else {
		fmt.Printf("%d simulated signal controllers (NTCIP 1202 version %d) on UDP %s to %s\n", *count, c.Version, addresses[0], addresses[*count-1])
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
	srv := &http.Server{Handler: ascsim.Web(controllers, addresses, local), ReadHeaderTimeout: 5 * time.Second,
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
