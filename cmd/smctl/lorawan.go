package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"time"

	"github.com/K0I05/signalsmesh/internal/lorawan"
)

// cmdLoRaSim plays a gateway and a device against a LoRaWAN network
// server, to try the server without radio hardware.
func cmdLoRaSim(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("lorawan-sim", flag.ContinueOnError)
	server := fs.String("server", "localhost:1700", "the network server's UDP address")
	gwEUI := fs.String("gateway", "AA555A0000000001", "gateway EUI (register it on the LoRaWAN page first)")
	devEUI := fs.String("dev-eui", "", "device EUI")
	joinEUI := fs.String("join-eui", "0000000000000000", "JoinEUI / AppEUI")
	appKey := fs.String("app-key", "", "AppKey (32 hex digits)")
	region := fs.String("region", "US915", "US915 or EU868")
	every := fs.Duration("every", 30*time.Second, "time between uplinks")
	count := fs.Int("count", 0, "stop after this many uplinks (0: run until Ctrl-C)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *devEUI == "" || *appKey == "" {
		return errors.New("lorawan-sim needs --dev-eui and --app-key (the same as on the device's LoRaWAN settings)")
	}
	gw, err := lorawan.ParseEUI(*gwEUI)
	if err != nil {
		return err
	}
	dev := &lorawan.SimDevice{}
	if dev.DevEUI, err = lorawan.ParseEUI(*devEUI); err != nil {
		return err
	}
	if dev.JoinEUI, err = lorawan.ParseEUI(*joinEUI); err != nil {
		return err
	}
	if dev.AppKey, err = lorawan.ParseKey(*appKey); err != nil {
		return err
	}
	freq, datr := 902.3, "SF7BW125"
	if r, err := lorawan.RegionByName(*region); err != nil {
		return err
	} else if r == lorawan.EU868 {
		freq = 868.1
	}
	g, err := lorawan.DialGateway(gw, *server)
	if err != nil {
		return err
	}
	defer g.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	time.Sleep(200 * time.Millisecond) // let the gateway's keepalive open the downlink path

	for attempt := 1; ; attempt++ {
		fmt.Fprintf(stdout, "join request %d from %s\n", attempt, dev.DevEUI)
		g.Send(dev.JoinRequest(), freq, datr, -60, 9)
		select {
		case pk := <-g.TX:
			if err := dev.AcceptJoin(pk.Decode()); err != nil {
				return fmt.Errorf("join accept: %w", err)
			}
			fmt.Fprintf(stdout, "joined: DevAddr %s\n", dev.DevAddr)
		case <-time.After(8 * time.Second):
			if attempt == 3 {
				return errors.New("no join accept: is the gateway registered and the device's DevEUI, JoinEUI and AppKey set?")
			}
			continue
		case <-ctx.Done():
			return nil
		}
		break
	}
	start := time.Now()
	for n := 1; *count == 0 || n <= *count; n++ {
		el := time.Since(start).Seconds()
		temp := int16(math.Round((21 + 2*math.Sin(el/300)) * 10))
		hum := byte(math.Round((45 + 10*math.Sin(el/600)) * 2))
		payload := []byte{0x01, 0x67, byte(temp >> 8), byte(temp), 0x02, 0x68, hum} // Cayenne LPP
		g.Send(dev.Uplink(1, payload, false, nil), freq, datr, -70, 7.5)
		fmt.Fprintf(stdout, "uplink %d: temperature_1 %.1f, humidity_2 %.1f\n", n, float64(temp)/10, float64(hum)/2)
		wait := time.After(*every)
		for {
			select {
			case pk := <-g.TX:
				if r, err := dev.Downlink(pk.Decode()); err == nil && r.FPort > 0 {
					fmt.Fprintf(stdout, "downlink on port %d: %s\n", r.FPort, hex.EncodeToString(r.Payload))
				}
				continue
			case <-ctx.Done():
				return nil
			case <-wait:
			}
			break
		}
	}
	return nil
}
