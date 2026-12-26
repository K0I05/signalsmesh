// Command smtraffic simulates roadside equipment that measures or meters
// traffic, for testing software that uses it. It speaks NTCIP over SNMP and
// shows itself on a web page, where the traffic can be changed and the
// equipment broken.
//
//	smtraffic                            a vehicle detector (NTCIP 1209 version 1): UDP port 1171, page on http://localhost:8211
//	smtraffic -ntcip-version 2           one that follows version 2, with classes of vehicle
//	smtraffic -device station            a data collection station (1206): 1172, 8212, and its files over FTP on 2121
//	smtraffic -device ramp               a ramp meter (1207): 1173, 8213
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

	"github.com/K0I05/signalsmesh/internal/trafficsim"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smtraffic:", err)
		os.Exit(1)
	}
}

func run() error {
	var c trafficsim.Config
	kind := flag.String("device", "detector", "detector (NTCIP 1209), station (1206) or ramp (1207)")
	listen := flag.String("listen", "", "UDP address to answer SNMP on (default :1171 for a detector, :1172 station, :1173 ramp)")
	web := flag.String("web", "auto", `address of the web page (default localhost:8211, 8212 or 8213); "" for none. Anyone who can open it can control the device`)
	ftp := flag.String("ftp", ":2121", "TCP address for the data files of a station")
	count := flag.Int("count", 1, "how many devices, on ports one after another")
	flag.IntVar(&c.Version, "ntcip-version", 1, "version of NTCIP 1209 or 1207 that the device follows: 1 or 2")
	flag.IntVar(&c.Lanes, "lanes", 0, "lanes of traffic, 1 to 8 (default 4), or metered lanes on a ramp, 1 to 4 (default 2)")
	flag.DurationVar(&c.Period, "period", 0, "how long a detector's samples (default 20s) or a station's recording intervals (15m) are")
	flag.BoolVar(&c.OER, "oer", false, "a station that writes its data files in OER instead of BER")
	flag.StringVar(&c.FTPUser, "ftp-user", "anonymous", "user for a station's files")
	flag.StringVar(&c.FTPPass, "ftp-password", "", "password for a station's files (default any)")
	flag.StringVar(&c.Community, "community", "public", "SNMP community for reading")
	flag.StringVar(&c.WriteCommunity, "write-community", "", "SNMP community for writing (default the one for reading)")
	flag.BoolVar(&c.V2c, "v2c", false, "also answer SNMP version 2c, which equipment of this age often doesn't")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	place := map[string]int{"detector": 1, "station": 2, "ramp": 3}[*kind]
	if place == 0 {
		return errors.New("the device is a detector, station or ramp")
	}
	if *listen == "" {
		*listen = fmt.Sprintf(":%d", 1170+place)
	}
	if *web == "auto" {
		*web = fmt.Sprintf("localhost:%d", 8210+place)
	}
	host, port, err := net.SplitHostPort(*listen)
	if err != nil {
		return err
	}
	first, err := strconv.Atoi(port)
	if err != nil || *count < 1 || *count > 5000 || first < 1 || first+*count-1 > 65535 {
		return fmt.Errorf("count must be 1 to 5000 and the ports from %q on must be enough", port)
	}
	if *kind == "station" && *count > 1 {
		return errors.New("start each station by itself: they need an FTP port each")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var devices []trafficsim.Device
	var addresses []string
	for i := range *count {
		c.Name = fmt.Sprintf("%s-%d", *kind, i+1)
		d, err := open(ctx, *kind, *ftp, c)
		if err != nil {
			return err
		}
		conn, err := net.ListenPacket("udp", net.JoinHostPort(host, strconv.Itoa(first+i)))
		if err != nil {
			return err
		}
		go d.Serve(ctx, conn)
		devices, addresses = append(devices, d), append(addresses, conn.LocalAddr().String())
	}
	fmt.Printf("simulated: %s, on UDP %s\n", devices[0].State().Title, addresses[0])
	if *count > 1 {
		fmt.Printf("and so on, %d of them, up to %s\n", *count, addresses[*count-1])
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
	srv := &http.Server{Handler: trafficsim.Web(devices, addresses, local), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func open(ctx context.Context, kind, ftp string, c trafficsim.Config) (trafficsim.Device, error) {
	switch kind {
	case "station":
		s, err := trafficsim.NewStation(c)
		if err != nil {
			return nil, err
		}
		l, err := net.Listen("tcp", ftp)
		if err != nil {
			return nil, err
		}
		go s.ServeFTP(ctx, l)
		fmt.Printf("its data files over FTP on %s\n", l.Addr())
		return s, nil
	case "ramp":
		return trafficsim.NewRamp(c)
	}
	return trafficsim.NewDetector(c)
}
