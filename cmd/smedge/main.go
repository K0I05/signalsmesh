// Command smedge is the SignalsMesh edge node. It polls PLCs, Modbus TCP, DNP3, OPC UA,
// BACnet/IP and NTCIP equipment, flashing beacons and network cameras, takes readings from local devices, buffers them
// on disk while the server is unreachable and forwards them when it is back.
//
//	smedge run -config edge.yaml       run the edge node
//	smedge check -config edge.yaml     read every point once and print it
//	smedge discover bacnet             list BACnet devices on the network
//	smedge discover onvif              list the ONVIF cameras on the network
//	smedge sign -config edge.yaml NAME list the fonts and graphics on a sign, or store one
//	smedge simulate                    simulated equipment with changing values, for trying things out
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"sort"
	"syscall"
	"time"

	"github.com/K0I05/signalsmesh/internal/bacnet"
	"github.com/K0I05/signalsmesh/internal/edge"
	"github.com/K0I05/signalsmesh/internal/modbus"
	"github.com/K0I05/signalsmesh/internal/ntcip"
	"github.com/K0I05/signalsmesh/internal/onvif"
)

const usage = `smedge, the SignalsMesh edge node

  smedge run -config edge.yaml       run the edge node
  smedge check -config edge.yaml     read every point once and print it
               [-signs]              also have signs check the rules' warnings, without showing them
  smedge discover bacnet [-target 192.168.1.255] [-local :47808]
                                     list BACnet devices that answer Who-Is
  smedge discover onvif [-wait 4s]   list the ONVIF cameras on this network
  smedge sign -config edge.yaml [-number 3] [-name arrow] SIGN [FILE]
                                     store a graphic (a PNG, GIF or JPEG file) or a font (a BDF file) on
                                     a sign; without a file, list those it has
              [-one-color]           the graphic takes the color of the text
              [-invert]              light its dark pixels
              [-delete font|graphic] delete the one with that number
  smedge simulate [-listen :5020] [-bacnet :47808] [-bacnet-device 1001] [-ntcip :1161]
                                     simulated equipment (see below)

The Modbus simulator serves, on any unit ID:
  input registers 0-1    temperature, float32, around 21 C
  input register  2      humidity in tenths of a percent (uint16)
  input registers 10-11  energy counter in Wh (uint32), always rising
  holding register 100   setpoint in tenths of a degree (writable)
  coil 0                 pump on/off (writable)
  discrete input 0       door open

With -bacnet it is also a BACnet device holding:
  analog-input:1         zone temperature, around 21 C
  analog-value:1         zone setpoint (writable)
  binary-output:1        fan on/off (writable)
  multi-state-value:1    mode, 1-3 (writable)

With -ntcip it is also roadside equipment, all at that one address:
  sign                   3 lines of 18 characters, 20 stored messages (write community "public")
  detector               zones 1 and 2, a sample every 20 seconds; a queue builds up and clears every 10 minutes
  detector outputs       1: a vehicle stopped on the shoulder, for 90 seconds from the first of every 10 minutes
                         2: a wrong-way driver, for 3 seconds, 4 minutes into them
  weather                a road weather station with one pavement sensor, around freezing
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = run(os.Args[2:])
	case "check":
		err = check(os.Args[2:])
	case "discover":
		err = discover(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "simulate":
		err = simulate(os.Args[2:])
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "smedge:", err)
		os.Exit(1)
	}
}

func loadConfig(args []string, name string) (*edge.Config, error) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	path := fs.String("config", "edge.yaml", "config file")
	fs.Parse(args)
	return edge.LoadConfig(*path)
}

func run(args []string) error {
	cfg, err := loadConfig(args, "run")
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("smedge started", "server", cfg.Server, "modbus", len(cfg.Modbus), "plc", len(cfg.PLC), "dnp3", len(cfg.DNP3), "opcua", len(cfg.OPCUA),
		"bacnet", len(cfg.BACnet), "ntcip", len(cfg.NTCIP), "sensors", len(cfg.Sensors), "cameras", len(cfg.Cameras), "beacons", len(cfg.Beacons), "rules", len(cfg.QueueWarnings)+len(cfg.StoppedVehicles)+len(cfg.WrongWay)+len(cfg.WindWarnings), "app", cfg.App != nil, "buffer", cfg.DataDir)
	return edge.Run(ctx, cfg, slog.Default())
}

func check(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	path := fs.String("config", "edge.yaml", "config file")
	signs := fs.Bool("signs", false, "store the rules' warnings on their signs and have the signs check them, without showing them")
	fs.Parse(args)
	cfg, err := edge.LoadConfig(*path)
	if err != nil {
		return err
	}
	failed := false
	for _, src := range edge.OpenSources(cfg) {
		values, errs := src.Read()
		if b, ok := src.(edge.Backlogger); ok && len(errs) == 0 {
			var state json.RawMessage
			n := 0
			for more := true; more && len(errs) == 0; {
				var readings []edge.Reading
				readings, state, more, errs = b.Backlog(state)
				n += len(readings)
			}
			if n > 0 {
				values["(readings kept there)"] = n
			}
		}
		src.Close()
		fmt.Printf("%s (%s %s)\n", src.Name(), src.Kind(), src.Address())
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b, _ := json.Marshal(values[k])
			fmt.Printf("  %-24s %s\n", k, b)
		}
		for _, e := range errs {
			failed = true
			fmt.Printf("  error: %v\n", e)
		}
	}
	for i := range cfg.Cameras {
		c := &cfg.Cameras[i]
		fmt.Printf("%s (camera)\n", c.Name)
		lines, err := edge.CheckCamera(context.Background(), c)
		for _, l := range lines {
			fmt.Println(" ", l)
		}
		if err != nil {
			failed = true
			fmt.Printf("  error: %v\n", err)
		}
	}
	if *signs {
		edge.CheckSigns(cfg, func(rule, sign string, err error) {
			if err != nil {
				failed = true
				fmt.Printf("%s: %s can't show its warnings: %v\n", rule, sign, err)
				return
			}
			fmt.Printf("%s: %s accepts its warnings\n", rule, sign)
		})
	}
	if failed {
		return fmt.Errorf("some checks failed")
	}
	return nil
}

// sign lists, stores or deletes the fonts and graphics on a sign.
func sign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	path := fs.String("config", "edge.yaml", "config file")
	number := fs.Int("number", 0, "number of the font or graphic, 1 to 255")
	name := fs.String("name", "", "name to give it")
	oneColor := fs.Bool("one-color", false, "store only which pixels of the graphic are lit; they take the color of the text")
	invert := fs.Bool("invert", false, "light the dark pixels of the graphic, for black drawings on white")
	del := fs.String("delete", "", "font or graphic: delete the one with the number")
	fs.Parse(args)
	if fs.NArg() < 1 || fs.NArg() > 2 {
		return fmt.Errorf("name the sign as in the config file, and perhaps a file (options go first)")
	}
	cfg, err := edge.LoadConfig(*path)
	if err != nil {
		return err
	}
	c, err := edge.OpenSign(cfg, fs.Arg(0))
	if err != nil {
		return err
	}
	defer c.Close()
	done := func(what string, err error) error {
		if err == nil {
			fmt.Println(what, *number)
		}
		return err
	}
	switch file := fs.Arg(1); {
	case *del == "font":
		return done("deleted font", c.UploadFont(ntcip.Font{Number: *number, Delete: true}))
	case *del == "graphic":
		return done("deleted graphic", c.UploadGraphic(ntcip.Graphic{Number: *number, Delete: true}))
	case *del != "":
		return fmt.Errorf("-delete takes font or graphic")
	case file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if bytes.HasPrefix(b, []byte("STARTFONT")) {
			return done("the sign now has font", c.UploadFont(ntcip.Font{Number: *number, Name: *name, BDF: string(b)}))
		}
		return done("the sign now has graphic", c.UploadGraphic(ntcip.Graphic{Number: *number, Name: *name, Image: b, OneColor: *oneColor, Invert: *invert}))
	}
	for _, l := range []struct {
		what string
		read func() ([]ntcip.SignFile, error)
	}{{"fonts", c.Fonts}, {"graphics", c.Graphics}} {
		files, err := l.read()
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d\n", l.what, len(files))
		for _, f := range files {
			fmt.Printf("  %s\n", f)
		}
	}
	return nil
}

func simulate(args []string) error {
	fs := flag.NewFlagSet("simulate", flag.ExitOnError)
	listen := fs.String("listen", ":5020", "address to serve Modbus TCP on")
	bacAddr := fs.String("bacnet", "", "also be a BACnet/IP device on this address, like :47808")
	bacDev := fs.Uint("bacnet-device", 1001, "BACnet device instance")
	road := fs.String("ntcip", "", "also be roadside equipment on this address, like :1161")
	fs.Parse(args)
	var s modbus.Server
	if err := s.Listen(*listen); err != nil {
		return err
	}
	defer s.Close()
	s.Update(func(s *modbus.Server) { s.Holding[100] = 210 })
	fmt.Printf("simulated Modbus unit on %s (Ctrl-C to stop)\n", s.Addr())
	var bac *bacnet.Server
	zone := bacnet.ObjectID{Type: bacnet.AnalogInput, Instance: 1}
	setpoint := bacnet.ObjectID{Type: bacnet.AnalogValue, Instance: 1}
	fan := bacnet.ObjectID{Type: bacnet.BinaryOutput, Instance: 1}
	if *bacAddr != "" {
		bac = bacnet.NewServer(uint32(*bacDev))
		bac.Set(zone, "Zone temperature", 21.0)
		bac.Set(setpoint, "Zone setpoint", 21.0)
		bac.Set(fan, "Fan", false)
		bac.Set(bacnet.ObjectID{Type: bacnet.MultiStateValue, Instance: 1}, "Mode", 1.0)
		if err := bac.Listen(*bacAddr); err != nil {
			return err
		}
		defer bac.Close()
		fmt.Printf("simulated BACnet device %d on %s\n", *bacDev, bac.Addr())
	}
	var roadside *ntcip.Server
	if *road != "" {
		roadside = &ntcip.Server{}
		roadside.AddSign(20)
		roadside.AddZone(1, roadSample)
		roadside.AddZone(2, roadSample)
		simulateRoad(roadside, 0)
		if err := roadside.Listen(*road); err != nil {
			return err
		}
		defer roadside.Close()
		fmt.Printf("simulated sign, detector and weather station (NTCIP) on %s\n", roadside.Addr())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	t := time.NewTicker(time.Second)
	nextRoad := roadSample
	defer t.Stop()
	var wh uint32
	for start := time.Now(); ; {
		el := time.Since(start).Seconds()
		s.Update(func(s *modbus.Server) {
			sp := float64(s.Holding[100]) / 10
			temp := float32(sp + math.Sin(el/60)*1.5)
			if s.Coils[0] {
				temp -= 2
			}
			bits := math.Float32bits(temp)
			s.Input[0], s.Input[1] = uint16(bits>>16), uint16(bits)
			s.Input[2] = uint16(450 + 50*math.Sin(el/90))
			wh += 3
			s.Input[10], s.Input[11] = uint16(wh>>16), uint16(wh)
			s.Discrete[0] = int(el)%300 < 20
		})
		if bac != nil {
			sp, _ := bac.Get(setpoint).(float64)
			t := sp + math.Sin(el/45)*0.8
			if on, _ := bac.Get(fan).(bool); on {
				t -= 1
			}
			bac.Set(zone, "", math.Round(t*10)/10)
		}
		if roadside != nil {
			m := math.Mod(el, 600)
			roadside.SetOutput(1, 1, m >= 60 && m < 150)
			roadside.SetOutput(2, 2, m >= 240 && m < 243)
		}
		if roadside != nil && time.Since(start) >= nextRoad {
			simulateRoad(roadside, nextRoad)
			nextRoad += roadSample
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// roadSample is the simulated detector's sample period.
const roadSample = 20 * time.Second

// simulateRoad finishes a sample period: free-flowing traffic, except for
// a queue that builds up from the fifth to the eighth of every ten minutes,
// first in zone 2, then in zone 1 upstream of it.
func simulateRoad(s *ntcip.Server, at time.Duration) {
	el := at.Seconds()
	for zone, begin := range map[int]float64{1: 340, 2: 300} {
		volume, occupancy, speed := 9+2*math.Sin(el/70+float64(zone)), 8+2*math.Sin(el/50), 98+4*math.Sin(el/40)
		if m := math.Mod(el, 600); m >= begin && m < 480 {
			volume, occupancy, speed = 5, 55+5*math.Sin(el/30), 14+6*math.Sin(el/25)
		}
		s.Sample(zone, int(math.Round(volume)), occupancy, speed)
	}
	temp := math.Sin(el/600) * 2
	w := ntcip.Station{WindSpeed: 4 + 2*math.Sin(el/80), WindDirection: 250 + math.Round(20*math.Sin(el/100)),
		WindGust: 8 + 2*math.Sin(el/80), Temperature: temp, Dewpoint: temp - 1, Humidity: 92, Pressure: 1006,
		Visibility: 6000, SurfaceTemperature: temp - 0.5, FreezePoint: -0.2, WaterDepth: 0.2, Condition: 6, Precipitation: 3}
	if w.SurfaceTemperature < w.FreezePoint {
		w.Condition = 12 // ice
	}
	s.SetWeather(w)
}

func discover(args []string) error {
	if len(args) > 0 && args[0] == "onvif" {
		return discoverCameras(args[1:])
	}
	if len(args) == 0 || args[0] != "bacnet" {
		return fmt.Errorf("usage: smedge discover onvif [-wait 4s], or\n       smedge discover bacnet [-target 255.255.255.255] [-local :47808] [-wait 3s]")
	}
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	target := fs.String("target", "255.255.255.255", "where to send Who-Is: a broadcast address, or one device")
	local := fs.String("local", ":47808", "local address; many devices only answer to port 47808")
	wait := fs.Duration("wait", 3*time.Second, "how long to collect answers")
	low := fs.Int("low", -1, "lowest device instance to ask for")
	high := fs.Int("high", -1, "highest device instance to ask for")
	fs.Parse(args[1:])
	found, err := bacnet.WhoIs(*local, *target, *low, *high, *wait)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		fmt.Println("no BACnet devices answered")
		return nil
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Device < found[j].Device })
	fmt.Printf("%-10s %-22s %-8s %-6s %s\n", "DEVICE", "ADDRESS", "NETWORK", "MAC", "VENDOR")
	for _, d := range found {
		net, mac := "", ""
		if d.Network > 0 {
			net, mac = fmt.Sprint(d.Network), d.MAC
		}
		fmt.Printf("%-10d %-22s %-8s %-6s %d\n", d.Device, d.Address, net, mac, d.VendorID)
	}
	return nil
}

func discoverCameras(args []string) error {
	fs := flag.NewFlagSet("discover onvif", flag.ExitOnError)
	wait := fs.Duration("wait", 4*time.Second, "how long to collect answers")
	fs.Parse(args)
	found, err := onvif.Discover(context.Background(), *wait)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		fmt.Println("no ONVIF cameras answered; some have to be told to, in their own settings")
		return nil
	}
	fmt.Printf("%-24s %-24s %s\n", "NAME", "MODEL", "ONVIF ADDRESS")
	for _, f := range found {
		fmt.Printf("%-24s %-24s %s\n", f.Name, f.Model, f.Address)
	}
	return nil
}
