// Command smedge is the SignalsMesh edge node. It polls Modbus TCP
// equipment, takes readings from local devices, buffers them on disk while
// the server is unreachable and forwards them when it is back.
//
//	smedge run -config edge.yaml       run the edge node
//	smedge check -config edge.yaml     read every Modbus point once and print it
//	smedge simulate -listen :5020      a Modbus TCP unit with changing values, for trying things out
package main

import (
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

	"github.com/K0I05/signalsmesh/internal/edge"
	"github.com/K0I05/signalsmesh/internal/modbus"
)

const usage = `smedge, the SignalsMesh edge node

  smedge run -config edge.yaml       run the edge node
  smedge check -config edge.yaml     read every Modbus point once and print it
  smedge simulate -listen :5020      a simulated Modbus TCP unit (see below)

The simulator serves, on any unit ID:
  input registers 0-1    temperature, float32, around 21 C
  input register  2      humidity in tenths of a percent (uint16)
  input registers 10-11  energy counter in Wh (uint32), always rising
  holding register 100   setpoint in tenths of a degree (writable)
  coil 0                 pump on/off (writable)
  discrete input 0       door open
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
	a, err := edge.New(cfg, slog.Default())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("smedge started", "server", cfg.Server, "modbus devices", len(cfg.Modbus), "buffer", cfg.DataDir)
	return a.Run(ctx)
}

func check(args []string) error {
	cfg, err := loadConfig(args, "check")
	if err != nil {
		return err
	}
	failed := false
	for i := range cfg.Modbus {
		d := &cfg.Modbus[i]
		c := modbus.NewClient(d.Address)
		values, errs := edge.Read(c, d)
		c.Close()
		fmt.Printf("%s (%s unit %d)\n", d.Name, d.Address, d.Unit)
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
	if failed {
		return fmt.Errorf("some points could not be read")
	}
	return nil
}

func simulate(args []string) error {
	fs := flag.NewFlagSet("simulate", flag.ExitOnError)
	listen := fs.String("listen", ":5020", "address to serve Modbus TCP on")
	fs.Parse(args)
	var s modbus.Server
	if err := s.Listen(*listen); err != nil {
		return err
	}
	defer s.Close()
	s.Update(func(s *modbus.Server) { s.Holding[100] = 210 })
	fmt.Printf("simulated Modbus unit on %s (Ctrl-C to stop)\n", s.Addr())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	t := time.NewTicker(time.Second)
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
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
