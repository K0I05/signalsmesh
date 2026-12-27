package mqtt

import (
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/K0I05/signalsmesh/internal/tlscert"
	"github.com/K0I05/signalsmesh/internal/tlscert/tlstest"
)

// Devices can use an encrypted connection, also when it is the only one.
func TestEncrypted(t *testing.T) {
	_, db, ids, tokens := broker(t, "mqtt_tls")
	cert, key, roots := tlstest.Make(t, "mqtt.test")
	dir := t.TempDir()
	for name, b := range map[string][]byte{"tls.crt": cert, "tls.key": key} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := tlscert.Config(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StartTLS("", freePort(t), nil, db); err == nil {
		t.Fatal("encryption without a certificate should be refused")
	}
	addr := freePort(t)
	b, err := StartTLS("", addr, cfg, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	time.Sleep(100 * time.Millisecond)
	dial := func(scheme string, c *tls.Config) (paho.Client, error) {
		cl := paho.NewClient(paho.NewClientOptions().AddBroker(scheme + "://" + addr).SetUsername(tokens[0]).SetClientID("x").
			SetTLSConfig(c).SetAutoReconnect(false).SetConnectTimeout(3 * time.Second))
		tok := cl.Connect()
		if !tok.WaitTimeout(5 * time.Second) {
			t.Fatal("no answer")
		}
		return cl, tok.Error()
	}
	if _, err := dial("tcp", nil); err == nil {
		t.Error("a connection without encryption got in")
	}
	if _, err := dial("ssl", &tls.Config{}); err == nil {
		t.Error("a client that does not trust the certificate should refuse it")
	}
	c, err := dial("ssl", &tls.Config{RootCAs: roots})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Disconnect(10)
	c.Publish(StreamsTopic, 1, false, `{"level": 3}`).WaitTimeout(5 * time.Second)
	if !stored(db, ids[0], "level") {
		t.Fatal("nothing arrived")
	}
}
