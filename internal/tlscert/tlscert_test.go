package tlscert

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/K0I05/signalsmesh/internal/tlscert/tlstest"
)

func TestRenewal(t *testing.T) {
	old := checkEvery
	checkEvery = 0
	t.Cleanup(func() { checkEvery = old })
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, err := Config(cert, key); err == nil {
		t.Fatal("missing files should be refused at the start")
	}
	write := func(name string, at time.Time) {
		t.Helper()
		c, k, _ := tlstest.Make(t, name)
		for f, b := range map[string][]byte{cert: c, key: k} {
			if err := os.WriteFile(f, b, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(f, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	start := time.Now().Add(-time.Hour)
	write("one.test", start)
	cfg, err := Config(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	serves := func(want string) {
		t.Helper()
		c, err := cfg.GetCertificate(nil)
		if err != nil {
			t.Fatal(err)
		}
		if l, err := x509.ParseCertificate(c.Certificate[0]); err != nil || l.DNSNames[0] != want {
			t.Fatalf("serves %v, want %s (%v)", l.DNSNames, want, err)
		}
	}
	serves("one.test")
	write("two.test", start.Add(time.Minute))
	serves("two.test")
	// Half a renewal leaves the old one in use.
	if err := os.WriteFile(key, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	serves("two.test")
	write("three.test", start.Add(2*time.Minute))
	serves("three.test")
}
