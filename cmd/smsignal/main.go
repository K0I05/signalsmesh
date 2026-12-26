// Command smsignal is a simulated traffic signal controller, for testing
// software that watches or controls signals. It runs an intersection of two
// roads with its own traffic, speaks NTCIP 1202 over SNMP, strictly version
// 1 or version 2, and signal priority by NTCIP 1211, and shows the
// intersection on a web page, where it can also be broken.
//
//	smsignal                        one controller on UDP port 1165, its page on http://localhost:8205
//	smsignal -ntcip-version 1       one that has only what version 1 defines
//	smsignal -count 4 -master :1170 four controllers and the field master (NTCIP 1210) that runs them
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
	"github.com/K0I05/signalsmesh/internal/ssmsim"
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
	master := flag.String("master", "", "UDP address of a field master (NTCIP 1210) for the controllers, like :1170; none unless given")
	masterWeb := flag.String("master-web", "localhost:8206", `address of the field master's web page; "" for none`)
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
	failed := make(chan error, 2)
	if *master != "" {
		m, err := ssmsim.New(ssmsim.Config{Controllers: addresses, Community: c.Community, WriteCommunity: c.WriteCommunity, V2c: c.V2c, ControllerCommunity: writeCommunity(c)})
		if err != nil {
			return err
		}
		conn, err := net.ListenPacket("udp", *master)
		if err != nil {
			return err
		}
		go m.Serve(ctx, conn)
		fmt.Printf("simulated field master (NTCIP 1210) on UDP %s\n", conn.LocalAddr())
		if err := serve(ctx, *masterWeb, "the field master's web page", m.Web, failed); err != nil {
			return err
		}
	}
	page := func(local bool) http.Handler { return ascsim.Web(controllers, addresses, local) }
	if err := serve(ctx, *web, "web page", page, failed); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return err
	}
}

func writeCommunity(c ascsim.Config) string {
	if c.WriteCommunity != "" {
		return c.WriteCommunity
	}
	return c.Community
}

// serve shows a page until the context ends, unless its address is empty.
func serve(ctx context.Context, address, what string, page func(local bool) http.Handler, failed chan<- error) error {
	if address == "" {
		return nil
	}
	l, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	fmt.Printf("%s on http://%s (Ctrl-C to stop)\n", what, address)
	srv := &http.Server{Handler: page(l.Addr().(*net.TCPAddr).IP.IsLoopback()), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	context.AfterFunc(ctx, func() { srv.Close() })
	go func() {
		if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()
	return nil
}
