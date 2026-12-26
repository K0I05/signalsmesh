// Command smlight is a simulated street lighting controller, for testing
// software that runs lights. It speaks NTCIP 1213 over SNMP and shows its
// lights on a web page, where they can also be broken.
//
//	smlight                          24 lights on UDP port 1261, the page on http://localhost:8205
//	smlight -ntcip-version 2 -lamp hps   sodium lamps on a controller of version 2
//	smlight -count 100 -web ""       a hundred controllers on ports 1261 to 1360, without the page
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/K0I05/signalsmesh/internal/elmssim"
	"github.com/K0I05/signalsmesh/internal/simagent"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smlight:", err)
		os.Exit(1)
	}
}

func run() error {
	var c elmssim.Config
	o := simagent.Options{Page: elmssim.Page}
	flag.StringVar(&o.Listen, "listen", ":1261", "UDP address to answer SNMP on")
	flag.StringVar(&o.Web, "web", "localhost:8205", `address of the web page; "" for none. Anyone who can open it can control the lights`)
	flag.IntVar(&o.Count, "count", 1, "how many controllers, on ports one after another")
	flag.StringVar(&c.Version, "ntcip-version", "3", "version of NTCIP 1213: 2, 3, or draft for the numbering of the MIB file 1213v0219")
	flag.IntVar(&c.Luminaires, "lights", 24, "how many lights")
	flag.IntVar(&c.Circuits, "circuits", 3, "how many circuits feed them")
	flag.StringVar(&c.Lamp, "lamp", "led", "led, or hps (high pressure sodium, which has to warm up)")
	flag.StringVar(&c.Community, "community", "public", "SNMP community for reading")
	flag.StringVar(&c.WriteCommunity, "write-community", "", "SNMP community for writing (default the one for reading)")
	flag.BoolVar(&c.V2c, "v2c", false, "also answer SNMP version 2c")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	o.What = "simulated lighting controller (NTCIP 1213 version " + c.Version + ")"
	return simagent.Run(o, func(n int) (simagent.Device, error) {
		c.Name = fmt.Sprintf("lights-%d", n)
		return elmssim.New(c)
	})
}
