package simagent_test

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/K0I05/signalsmesh/internal/simagent"
)

const base = "1.3.6.1.4.1.99999."

// agent has a number from 0 to 9, a text of up to 4 characters and a
// constant.
func agent(t *testing.T, a *simagent.Agent, g *gosnmp.GoSNMP) (number *int, text *string) {
	t.Helper()
	number, text = new(int), new(string)
	var tree simagent.Tree
	tree.String(base+"2.0", "text", text, 0, 4)
	tree.Variable(base+"1.0", "number", number, 0, 9)
	tree.Constant(base+"10.0", "constant", 7)
	tree.Sort()
	a.Objects, a.Update, a.MaxPacket = func() simagent.Tree { return tree }, func() bool { return true }, 1472
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go a.Serve(t.Context(), conn)
	g.Target, g.Port, g.Timeout, g.MaxOids = "127.0.0.1", uint16(conn.LocalAddr().(*net.UDPAddr).Port), 300*time.Millisecond, 60
	if err := g.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Conn.Close() })
	return number, text
}

func num(oid string, n int) gosnmp.SnmpPDU {
	return gosnmp.SnmpPDU{Name: base + oid, Type: gosnmp.Integer, Value: n}
}

// A request that fails says which object is to blame, in the words of its
// version, and changes nothing.
func TestWritesAllOrNothing(t *testing.T) {
	long := gosnmp.SnmpPDU{Name: base + "2.0", Type: gosnmp.OctetString, Value: "too long"}
	for _, v := range []gosnmp.SnmpVersion{gosnmp.Version1, gosnmp.Version2c} {
		g := &gosnmp.GoSNMP{Version: v, Community: "public"}
		number, _ := agent(t, &simagent.Agent{V1: true, V2c: true, Community: "public", WriteCommunity: "public"}, g)
		for _, x := range []struct {
			second   gosnmp.SnmpPDU
			old, new gosnmp.SNMPError
		}{{long, gosnmp.BadValue, gosnmp.WrongValue}, {num("10.0", 1), gosnmp.NoSuchName, gosnmp.NotWritable}, {num("3.0", 1), gosnmp.NoSuchName, gosnmp.NoCreation}} {
			want := x.old
			if v != gosnmp.Version1 {
				want = x.new
			}
			res, err := g.Set([]gosnmp.SnmpPDU{num("1.0", 5), x.second})
			if err != nil || res.Error != want || res.ErrorIndex != 2 || *number != 0 {
				t.Errorf("version %s, %s: %v at %d, %v; the number is %d", v, x.second.Name, res.Error, res.ErrorIndex, err, *number)
			}
		}
		if res, err := g.Set([]gosnmp.SnmpPDU{num("1.0", 5)}); err != nil || res.Error != gosnmp.NoError || *number != 5 {
			t.Errorf("version %s: %v, %v; the number is %d", v, res, err, *number)
		}
		all, err := g.WalkAll(strings.TrimSuffix(base, "."))
		if err != nil || len(all) != 3 || all[2].Value != 7 {
			t.Errorf("version %s: walked %v, %v", v, all, err)
		}
	}
}

func TestVersion3Only(t *testing.T) {
	u, err := simagent.NewUser("ann", "SHA256", "password-1", "AES", "password-2", "box")
	if err != nil {
		t.Fatal(err)
	}
	g := &gosnmp.GoSNMP{Version: gosnmp.Version3, SecurityModel: gosnmp.UserSecurityModel, MsgFlags: gosnmp.AuthPriv,
		SecurityParameters: &gosnmp.UsmSecurityParameters{UserName: "ann", AuthenticationProtocol: gosnmp.SHA256, AuthenticationPassphrase: "password-1",
			PrivacyProtocol: gosnmp.AES, PrivacyPassphrase: "password-2"}}
	a := &simagent.Agent{User: u}
	agent(t, a, g)
	for range 2 {
		if res, err := g.Get([]string{base + "10.0"}); err != nil || res.Variables[0].Value != 7 {
			t.Fatalf("%v, %v", res, err)
		}
		a.Mu.Lock()
		u.Restart() // a manager has to learn the new time
		a.Mu.Unlock()
	}
	old := &gosnmp.GoSNMP{Target: g.Target, Port: g.Port, Version: gosnmp.Version2c, Community: "public", Timeout: g.Timeout}
	if err := old.Connect(); err != nil {
		t.Fatal(err)
	}
	defer old.Conn.Close()
	if res, err := old.Get([]string{base + "10.0"}); err == nil {
		t.Errorf("answered version 2c: %v", res.Variables)
	}
}
