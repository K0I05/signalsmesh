// Command smbeacon is a simulated roadside flashing beacon that is switched
// with HTTP requests, for testing software that runs beacons. A web page shows
// it, and can break it.
//
//	smbeacon                               takes requests on port 8231, the page on http://localhost:8230
//	smbeacon -sign-in digest               asks for a sign-in: basic, digest or bearer
//	smbeacon -count 4                      four beacons, on ports 8231 to 8234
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

	"github.com/K0I05/signalsmesh/internal/beaconsim"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smbeacon:", err)
		os.Exit(1)
	}
}

func run() error {
	var c beaconsim.Config
	listen := flag.String("listen", ":8231", "address to take requests on")
	web := flag.String("web", "localhost:8230", `address of the web page; "" for none. Anyone who can open it can switch and break the beacon`)
	count := flag.Int("count", 1, "how many beacons, on ports one after another")
	flag.StringVar(&c.SignIn, "sign-in", "none", "none, basic, digest or bearer")
	flag.StringVar(&c.Username, "username", "admin", "user to sign in as, for basic and digest")
	flag.StringVar(&c.Password, "password", "smbeacon", "password, or the token for bearer")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	host, port, err := net.SplitHostPort(*listen)
	if err != nil {
		return err
	}
	first, err := strconv.Atoi(port)
	if err != nil || first < 1 || *count < 1 || *count > 1000 || first+*count > 65536 {
		return errors.New("count must be 1 to 1000, with that many ports free")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var beacons []*beaconsim.Beacon
	var addresses []string
	for i := range *count {
		c.Name = fmt.Sprintf("beacon-%d", i+1)
		b, err := beaconsim.New(c)
		if err != nil {
			return err
		}
		l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(first+i)))
		if err != nil {
			return err
		}
		go serve(ctx, l, b.Handler())
		shown := host
		if shown == "" {
			shown = "localhost"
		}
		beacons, addresses = append(beacons, b), append(addresses, "http://"+net.JoinHostPort(shown, strconv.Itoa(first+i)))
	}
	fmt.Printf("%d simulated beacon(s), the first at %s\n", *count, addresses[0])
	if c.SignIn == "bearer" {
		fmt.Printf("sign in with the bearer token %s\n", c.Password)
	} else if c.SignIn != "none" {
		fmt.Printf("sign in as %s with the password %s\n", c.Username, c.Password)
	}
	if *web == "" {
		<-ctx.Done()
		return nil
	}
	l, err := net.Listen("tcp", *web)
	if err != nil {
		return err
	}
	fmt.Printf("web page on http://%s (Ctrl-C to stop)\n", *web)
	return serve(ctx, l, beaconsim.Web(beacons, addresses, l.Addr().(*net.TCPAddr).IP.IsLoopback()))
}

func serve(ctx context.Context, l net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	context.AfterFunc(ctx, func() { srv.Close() })
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
