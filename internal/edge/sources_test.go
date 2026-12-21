package edge

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"

	"github.com/K0I05/signalsmesh/internal/bacnet"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// selfSigned makes an RSA certificate for an OPC UA application.
func selfSigned(t *testing.T, uri string) (*rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(uri)
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: uri},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageDataEncipherment |
			x509.KeyUsageContentCommitment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true, URIs: []*url.URL{u}, DNSNames: []string{"localhost"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, der
}

func startOPCUA(t *testing.T, secure bool) (string, *server.MapNamespace) {
	t.Helper()
	port := freePort(t)
	opts := []server.Option{server.EnableAuthMode(ua.UserTokenTypeAnonymous), server.EndPoint("127.0.0.1", port)}
	if secure {
		key, der := selfSigned(t, "urn:signalsmesh:test-server")
		opts = append(opts, server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
			server.Certificate(der), server.PrivateKey(key))
	} else {
		opts = append(opts, server.EnableSecurity("None", ua.MessageSecurityModeNone))
	}
	srv := server.New(opts...)
	ns := server.NewMapNamespace(srv, "Plant")
	if err := srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	ns.SetValue("Boiler.Temperature", float64(71.5))
	ns.SetValue("Boiler.Running", true)
	ns.SetValue("Boiler.Setpoint", int32(70))
	ns.SetValue("Boiler.Model", "B-200")
	return fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), ns
}

func TestOPCUASource(t *testing.T) {
	endpoint, ns := startOPCUA(t, false)
	id := ns.ID()
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
opcua:
  - name: boiler
    endpoint: %s
    token: smd_x
    points:
      - {stream: temperature, node: "ns=%d;s=Boiler.Temperature"}
      - {stream: temperature_f, node: "ns=%d;s=Boiler.Temperature", scale: 1.8, offset: 32}
      - {stream: running, node: "ns=%d;s=Boiler.Running"}
      - {stream: setpoint, node: "ns=%d;s=Boiler.Setpoint", writable: true}
      - {stream: model, node: "ns=%d;s=Boiler.Model"}
`, endpoint, id, id, id, id, id)))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)[0]
	defer src.Close()
	values, errs := src.Read()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	raw := 71.5
	want := map[string]any{"temperature": 71.5, "temperature_f": raw*1.8 + 32, "running": true,
		"setpoint": 70.0, "model": "B-200"}
	for k, v := range want {
		if values[k] != v {
			t.Errorf("%s = %#v, want %#v", k, values[k], v)
		}
	}
	// writes keep the node's own type (Int32 here)
	if err := src.Write("setpoint", json.RawMessage(`72`)); err != nil {
		t.Fatal(err)
	}
	if v := ns.GetValue("Boiler.Setpoint"); v != int32(72) {
		t.Fatalf("setpoint on the server = %#v", v)
	}
	if err := src.Write("setpoint", json.RawMessage(`72.5`)); err == nil {
		t.Error("72.5 into an Int32 node should fail")
	}
	if err := src.Write("temperature", json.RawMessage(`1`)); err == nil {
		t.Error("write to a point not marked writable should fail")
	}
}

func TestOPCUASecure(t *testing.T) {
	endpoint, ns := startOPCUA(t, true)
	dir := t.TempDir()
	key, der := selfSigned(t, "urn:signalsmesh:smedge")
	certFile, keyFile := filepath.Join(dir, "cert.der"), filepath.Join(dir, "key.pem")
	os.WriteFile(certFile, der, 0o600)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
opcua:
  - name: boiler
    endpoint: %s
    token: smd_x
    security: encrypt
    certFile: %s
    keyFile: %s
    points:
      - {stream: temperature, node: "ns=%d;s=Boiler.Temperature"}
`, endpoint, certFile, keyFile, ns.ID())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)[0]
	defer src.Close()
	values, errs := src.Read()
	if len(errs) > 0 || values["temperature"] != 71.5 {
		t.Fatalf("secure read: %v %v", values, errs)
	}
	// asking for a mode the server lacks says so
	cfg.OPCUA[0].Security = "sign"
	src2 := OpenSources(cfg)[0]
	defer src2.Close()
	if _, errs := src2.Read(); len(errs) == 0 || !strings.Contains(errs[0].Error(), "offers no sign endpoint") {
		t.Fatalf("missing endpoint: %v", errs)
	}
}

func TestBACnetSource(t *testing.T) {
	dev := bacnet.NewServer(3001)
	dev.Set(bacnet.ObjectID{Type: bacnet.AnalogInput, Instance: 1}, "Zone temp", 22.3)
	dev.Set(bacnet.ObjectID{Type: bacnet.AnalogValue, Instance: 5}, "Zone setpoint", 21.0)
	dev.Set(bacnet.ObjectID{Type: bacnet.BinaryValue, Instance: 2}, "Occupied", true)
	if err := dev.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
bacnet:
  - name: vav-3
    address: %s
    network: 2001
    mac: "0c"
    token: smd_y
    points:
      - {stream: zone_temp, object: "ai:1"}
      - {stream: setpoint, object: "analog-value:5", writable: true, priority: 8}
      - {stream: occupied, object: "bv:2", writable: true}
      - {stream: name, object: "ai:1", property: object-name}
      - {stream: missing, object: "ai:9"}
`, dev.Addr())))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)[0]
	defer src.Close()
	values, errs := src.Read()
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "unknown object") {
		t.Fatalf("errors: %v", errs)
	}
	if values["zone_temp"] != 22.3 || values["setpoint"] != 21.0 || values["occupied"] != true || values["name"] != "Zone temp" {
		t.Fatalf("values: %v", values)
	}
	if err := src.Write("setpoint", json.RawMessage(`23.5`)); err != nil {
		t.Fatal(err)
	}
	if v := dev.Get(bacnet.ObjectID{Type: bacnet.AnalogValue, Instance: 5}); v != 23.5 {
		t.Fatalf("setpoint = %v", v)
	}
	if err := src.Write("occupied", json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	if v := dev.Get(bacnet.ObjectID{Type: bacnet.BinaryValue, Instance: 2}); v != false {
		t.Fatalf("occupied = %v", v)
	}
	if err := src.Write("zone_temp", json.RawMessage(`1`)); err == nil {
		t.Error("zone_temp is not writable")
	}
}

func TestSourceConfigErrors(t *testing.T) {
	bad := map[string]string{
		"opcua endpoint": `opcua: [{name: a, endpoint: "http://x", token: t, points: [{stream: s, node: "ns=1;i=1"}]}]`,
		"opcua node":     `opcua: [{name: a, endpoint: "opc.tcp://x:4840", token: t, points: [{stream: s, node: "nonsense"}]}]`,
		"opcua certs":    `opcua: [{name: a, endpoint: "opc.tcp://x:4840", token: t, security: sign, points: [{stream: s, node: "ns=1;i=1"}]}]`,
		"bacnet object":  `bacnet: [{name: b, address: x, token: t, points: [{stream: s, object: "pump:1"}]}]`,
		"bacnet mac":     `bacnet: [{name: b, address: x, token: t, network: 5, points: [{stream: s, object: "ai:1"}]}]`,
		"bacnet prio":    `bacnet: [{name: b, address: x, token: t, points: [{stream: s, object: "ai:1", priority: 17}]}]`,
		"duplicate name": "modbus: [{name: a, address: x, token: t, points: [{stream: s, table: holding, address: 1}]}]\nbacnet: [{name: a, address: x, token: t, points: [{stream: s, object: ai:1}]}]",
	}
	for name, body := range bad {
		if _, err := ParseConfig([]byte("server: http://localhost\n" + body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	t.Setenv("SM_TEST_OPC_PW", "s3cret")
	c, err := ParseConfig([]byte("server: http://localhost\nopcua: [{name: a, endpoint: \"opc.tcp://x:4840\", token: t, username: u, password: \"${SM_TEST_OPC_PW}\", points: [{stream: s, node: \"ns=1;i=1\"}]}]"))
	if err != nil || c.OPCUA[0].Password != "s3cret" {
		t.Fatalf("env password: %v", err)
	}
}

func TestOPCUASubscribe(t *testing.T) {
	endpoint, ns := startOPCUA(t, false)
	id := ns.ID()
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`
server: http://localhost:8080
opcua:
  - name: boiler
    endpoint: %s
    token: smd_x
    subscribe: true
    publishInterval: 100ms
    points:
      - {stream: temperature, node: "ns=%d;s=Boiler.Temperature", deadband: 0.5}
      - {stream: running, node: "ns=%d;s=Boiler.Running"}
`, endpoint, id, id)))
	if err != nil {
		t.Fatal(err)
	}
	src := OpenSources(cfg)[0]
	defer src.Close()
	w, ok := src.(Watcher)
	if !ok || !w.Watching() {
		t.Fatal("an OPC UA source with subscribe: true should watch")
	}
	got := make(chan map[string]any, 32)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Watch(ctx, func(values map[string]any, errs []error) {
			if len(errs) > 0 {
				t.Errorf("watch errors: %v", errs)
			}
			got <- values
		})
	}()
	defer func() { cancel(); <-done }()

	// Collect what arrives until want is seen (or time runs out).
	seen := map[string]any{}
	waitFor := func(want map[string]any) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			match := true
			for k, v := range want {
				if seen[k] != v {
					match = false
				}
			}
			if match {
				return
			}
			select {
			case v := <-got:
				for k, x := range v {
					seen[k] = x
				}
			case <-deadline:
				t.Fatalf("waited for %v, have %v", want, seen)
			}
		}
	}
	waitFor(map[string]any{"temperature": 71.5, "running": true})

	// A change inside the deadband is not reported; one outside it is.
	ns.SetValue("Boiler.Temperature", float64(71.7))
	time.Sleep(400 * time.Millisecond)
	ns.SetValue("Boiler.Running", false)
	waitFor(map[string]any{"running": false})
	if seen["temperature"] != 71.5 {
		t.Fatalf("a 0.2 change got through a 0.5 deadband: %v", seen["temperature"])
	}
	ns.SetValue("Boiler.Temperature", float64(73))
	waitFor(map[string]any{"temperature": 73.0})
}
