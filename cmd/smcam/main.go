// Command smcam is a simulated network camera, for testing software that
// uses cameras. It speaks ONVIF and RTSP, and shows what it sees on a web
// page, where it can also be broken.
//
//	smcam                    a camera with pan, tilt and zoom, ONVIF on port 8081, its page on http://localhost:8215
//	smcam -type fixed        one that does not move
//	smcam -count 20          twenty cameras on ports 8081 to 8100, video on 8554 to 8573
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

	"github.com/K0I05/signalsmesh/internal/camsim"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smcam:", err)
		os.Exit(1)
	}
}

func run() error {
	var c camsim.Config
	listen := flag.String("listen", ":8081", "address of the ONVIF services and snapshots")
	rtsp := flag.Int("rtsp-port", 8554, "port of the video")
	web := flag.String("web", "localhost:8215", `address of the web page; "" for none. Anyone who can open it can break the camera`)
	count := flag.Int("count", 1, "how many cameras, on ports one after another")
	kind := flag.String("type", "ptz", "ptz (pan, tilt and zoom) or fixed")
	onvif := flag.String("onvif-profile", "S", "S, or T to also offer the newer media service")
	name := flag.String("name", "CAMERA", "name shown on the picture")
	flag.StringVar(&c.Username, "username", "admin", "user to sign in as")
	flag.StringVar(&c.Password, "password", "smcam", `password; "" lets everyone in`)
	flag.IntVar(&c.FPS, "fps", 10, "frames a second, 1 to 30")
	discovery := flag.Bool("discovery", true, "answer searches for cameras on the network")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	if *kind != "ptz" && *kind != "fixed" {
		return errors.New("type is ptz or fixed")
	}
	if *onvif != "S" && *onvif != "T" {
		return errors.New("onvif-profile is S or T")
	}
	c.Fixed, c.Media2 = *kind == "fixed", *onvif == "T"
	host, port, err := net.SplitHostPort(*listen)
	if err != nil {
		return err
	}
	first, err := strconv.Atoi(port)
	if err != nil || first < 1 || *rtsp < 1 || *count < 1 || *count > 1000 || max(first, *rtsp)+*count > 65536 {
		return errors.New("count must be 1 to 1000, with that many ports free after both ports")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var cameras []*camsim.Camera
	var places []camsim.Place
	var ports []int
	shown := host
	if shown == "" {
		shown = "localhost"
	}
	for i := range *count {
		c.Name, c.RTSPPort = *name, *rtsp+i
		if *count > 1 {
			c.Name = fmt.Sprintf("%s %d", *name, i+1)
		}
		cam, err := camsim.New(c)
		if err != nil {
			return err
		}
		video, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(c.RTSPPort)))
		if err != nil {
			return err
		}
		l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(first+i)))
		if err != nil {
			return err
		}
		go cam.ServeRTSP(ctx, video)
		go serve(ctx, l, cam.Handler())
		cameras, ports = append(cameras, cam), append(ports, first+i)
		places = append(places, camsim.Place{ONVIF: fmt.Sprintf("http://%s:%d/onvif/device_service", shown, first+i), RTSP: fmt.Sprintf("rtsp://%s:%d", shown, c.RTSPPort)})
	}
	fmt.Printf("%d simulated camera(s), the first at %s\n", *count, places[0].ONVIF)
	if c.Password != "" {
		fmt.Printf("sign in as %s with the password %s\n", c.Username, c.Password)
	}
	if *discovery {
		conn, err := net.ListenMulticastUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 3702})
		if err != nil {
			fmt.Fprintln(os.Stderr, "smcam: can't be found by searches:", err)
		} else {
			go camsim.Announce(ctx, conn, cameras, ports)
		}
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
	return serve(ctx, l, camsim.Web(cameras, places, l.Addr().(*net.TCPAddr).IP.IsLoopback()))
}

func serve(ctx context.Context, l net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	context.AfterFunc(ctx, func() { srv.Close() })
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
