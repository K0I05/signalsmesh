package edge

import (
	"context"
	"path/filepath"
	"time"

	"github.com/K0I05/signalsmesh/internal/ntcip"
)

// signalEventsPath is where the server takes the log of a traffic signal.
const signalEventsPath = "/api/v1/device/signal-events"

// recorder writes the log of a traffic signal, from reading its lights and
// detectors several times a second. The log has a buffer of its own: it goes
// to another address than readings, in another form.
type recorder struct {
	dev     *NTCIPDevice
	client  *ntcip.Client
	pending [][]byte
	saved   time.Time
	failing bool
}

// saveEvery is how long events are held before they go to the disk, which
// would otherwise have to write several times a second.
const saveEvery = 2 * time.Second

func (a *Agent) openRecorders() error {
	for i := range a.cfg.NTCIP {
		d := &a.cfg.NTCIP[i]
		if d.Kind != "signal" || !d.Events {
			continue
		}
		qs, err := a.openQueue("events "+d.Token, filepath.Join(a.cfg.DataDir, "signal-events", filepath.Base(QueueDir("", d.Token))))
		if err != nil {
			return err
		}
		qs.name, qs.token, qs.path = d.Name+" events", d.Token, signalEventsPath
		a.recorders = append(a.recorders, &recorder{dev: d, client: ntcip.NewClient(d.options())})
	}
	return nil
}

// record keeps the log of one signal until ctx ends.
func (r *recorder) record(ctx context.Context, a *Agent) {
	t := time.NewTicker(r.dev.eventsEvery())
	defer t.Stop()
	defer r.client.Close()
	for {
		r.read(a)
		select {
		case <-ctx.Done():
			r.save(a)
			return
		case <-t.C:
		}
	}
}

func (r *recorder) read(a *Agent) {
	events, err := r.client.ReadSignalEvents()
	for _, e := range events {
		r.pending = append(r.pending, e.Line())
	}
	if failing := err != nil; failing != r.failing {
		if r.failing = failing; failing {
			a.log.Warn("signal log interrupted", "device", r.dev.Name, "err", err)
		} else {
			a.log.Info("signal log goes on", "device", r.dev.Name)
		}
	}
	if now := time.Now(); now.Sub(r.saved) >= saveEvery {
		r.saved = now
		r.save(a)
	}
}

func (r *recorder) save(a *Agent) {
	if len(r.pending) == 0 {
		return
	}
	a.mu.Lock()
	qs := a.queues["events "+r.dev.Token]
	a.mu.Unlock()
	if err := qs.q.Append(r.pending...); err != nil {
		a.log.Error("buffering failed", "device", r.dev.Name, "err", err)
	}
	r.pending = nil
}
