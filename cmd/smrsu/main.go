// Command smrsu is a simulated roadside unit, for testing software that
// manages the radios that talk to vehicles. It speaks NTCIP 1218 over SNMP
// version 3, signed and encrypted, and shows itself on a web page, where it
// can also be broken. It has no radio: only its management is simulated.
//
//	smrsu                       one unit on UDP port 1271, the page on http://localhost:8206
//	smrsu -ntcip-version 1      a unit of the first version
//	smrsu -count 100 -web ""    a hundred units on ports 1271 to 1370, without the page
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/K0I05/signalsmesh/internal/rsusim"
	"github.com/K0I05/signalsmesh/internal/simagent"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "smrsu:", err)
		os.Exit(1)
	}
}

func run() error {
	var c rsusim.Config
	o := simagent.Options{Page: rsusim.Page}
	flag.StringVar(&o.Listen, "listen", ":1271", "UDP address to answer SNMP on")
	flag.StringVar(&o.Web, "web", "localhost:8206", `address of the web page; "" for none. Anyone who can open it can control the unit`)
	flag.IntVar(&o.Count, "count", 1, "how many units, on ports one after another")
	flag.StringVar(&c.Version, "ntcip-version", "1A", "version of NTCIP 1218: 1 or 1A")
	flag.StringVar(&c.User, "user", "rsu", "SNMP version 3 user")
	flag.StringVar(&c.AuthProtocol, "auth", "SHA256", "how messages are signed: SHA, SHA256 or SHA512")
	flag.StringVar(&c.AuthPassword, "auth-password", "simulated-rsu", "password to sign with")
	flag.StringVar(&c.PrivProtocol, "priv", "AES256", "how messages are encrypted: AES or AES256")
	flag.StringVar(&c.PrivPassword, "priv-password", "", "password to encrypt with (default the one to sign with)")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	o.What = "simulated roadside unit (NTCIP 1218 version " + c.Version + ")"
	return simagent.Run(o, func(n int) (simagent.Device, error) {
		c.Name = fmt.Sprintf("rsu-%d", n)
		return rsusim.New(c)
	})
}
