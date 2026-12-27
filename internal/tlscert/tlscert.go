// Package tlscert serves a certificate from files, and picks up a renewed one
// without a restart.
package tlscert

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

// checkEvery is how long a certificate is used before its files are looked at
// again.
var checkEvery = time.Minute

type files struct {
	cert, key string
	mu        sync.Mutex
	current   *tls.Certificate
	stamp     [2]time.Time // of the files that current was read from
	checked   time.Time
}

// Config returns a server configuration with the certificate (and chain) and
// key in two PEM files. It fails when they can't be used now. When a renewed
// one can't be, the one before stays.
func Config(cert, key string) (*tls.Config, error) {
	f := &files{cert: cert, key: key}
	stamp, err := f.stamps()
	if err != nil {
		return nil, err
	}
	if err := f.load(stamp); err != nil {
		return nil, err
	}
	f.checked = time.Now()
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: f.get}, nil
}

func (f *files) stamps() (s [2]time.Time, err error) {
	for i, name := range []string{f.cert, f.key} {
		st, err := os.Stat(name)
		if err != nil {
			return s, err
		}
		s[i] = st.ModTime()
	}
	return s, nil
}

func (f *files) load(stamp [2]time.Time) error {
	c, err := tls.LoadX509KeyPair(f.cert, f.key)
	if err != nil {
		return fmt.Errorf("certificate %s: %w", f.cert, err)
	}
	f.current, f.stamp = &c, stamp
	return nil
}

func (f *files) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if now := time.Now(); now.Sub(f.checked) >= checkEvery {
		f.checked = now
		stamp, err := f.stamps()
		if err == nil && stamp != f.stamp {
			if err = f.load(stamp); err == nil {
				slog.Info("using the renewed certificate", "file", f.cert)
			}
		}
		if err != nil {
			slog.Error("could not read the certificate again; the one before stays in use", "err", err)
		}
	}
	return f.current, nil
}
