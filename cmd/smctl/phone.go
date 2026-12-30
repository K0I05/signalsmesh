package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/phone"
	"github.com/K0I05/signalsmesh/internal/phonesim"
)

// cmdPhoneSim plays a phone service. It needs no server.
func cmdPhoneSim(args []string, stdout io.Writer) error {
	fs := newFlags("phone-sim")
	listen := fs.String("listen", "127.0.0.1:8290", "address for the service and its page")
	absent := fs.String("absent", "", "numbers that never pick up, with commas")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sim := phonesim.New()
	for n := range strings.SplitSeq(*absent, ",") {
		if n = phone.CleanNumber(n); n == "" {
			continue
		} else if !phone.ValidNumber(n) {
			return fmt.Errorf("%s needs + and its country code, like +19025550101", n)
		}
		sim.Absent[n] = true
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	srv := &http.Server{Handler: sim.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	fmt.Fprintf(stdout, "Phones: http://%s\nEnter that address as the phone service under Alarms, Call lists, with any token and this account SID:\n  AC%s\n", ln.Addr(), strings.Repeat("0", 32))
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
