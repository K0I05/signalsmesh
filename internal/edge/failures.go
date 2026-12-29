package edge

import (
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// failuresPath is where the server takes what could not be read.
const failuresPath = "/api/v1/device/failures"

// openFailures opens the buffer of a device's readings that failed. They wait
// there while the server can't be reached, as readings do.
func (a *Agent) openFailures(token, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := "failures " + token
	if _, open := a.queues[key]; open {
		return nil // two sources can fill one device
	}
	q, err := OpenQueue(filepath.Join(a.cfg.DataDir, "failures", filepath.Base(QueueDir("", token))))
	if err != nil {
		return err
	}
	a.queues[key] = &queueState{name: name + " failures", token: token, path: failuresPath, q: q}
	return nil
}

func (a *Agent) addFailure(token string, ts time.Time, reason string) {
	a.mu.Lock()
	qs := a.queues["failures "+token]
	a.mu.Unlock()
	if qs == nil {
		return
	}
	b, _ := json.Marshal(map[string]any{"ts": ts.UTC().Format(time.RFC3339Nano), "reason": reason})
	if err := qs.q.Append(b); err != nil {
		a.log.Error("buffering failed", "device", qs.name, "err", err)
	}
}

// refused notes bad data from a device that posts to this node. One that
// never sent good data is not known, so it can't fill the disk.
func (a *Agent) refused(token, reason string) {
	a.mu.Lock()
	_, known := a.queues[token]
	a.mu.Unlock()
	if !known {
		return
	}
	if err := a.openFailures(token, localName(token)); err != nil {
		a.log.Error("could not open the buffer of failures", "err", err)
		return
	}
	a.addFailure(token, a.now(), "Refused by the edge node: "+reason)
}

// address is that of a device in its network, which is nobody's business in
// a report that goes to others.
var address = regexp.MustCompile(`\[?\b(?:\d{1,3}\.){3}\d{1,3}\b(?::\d+)?|\[[0-9a-fA-F:]+(?:%\w+)?\](?::\d+)?`)

// plainly says what the usual errors of a network mean.
var plainly = [][2]string{
	{"timeout", "no answer"},
	{"timed out", "no answer"},
	{"connection refused", "it refused the connection"},
	{"actively refused", "it refused the connection"}, // Windows
	{"no route to host", "its network can't be reached"},
	{"unreachable", "its network can't be reached"},
	{"connection reset", "it broke off the connection"},
	{"forcibly closed", "it broke off the connection"}, // Windows
	{"no such host", "its name is not known"},
}

func failureText(part bool, errs []error) string {
	what := "The edge node could not read the device"
	if part {
		what = "The edge node could not read all of the device"
	}
	err := errs[0] // others mostly say the same
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return what + ": no answer"
	}
	text := strings.ToLower(err.Error())
	for _, x := range plainly {
		if strings.Contains(text, x[0]) {
			return what + ": " + x[1]
		}
	}
	return what + ": " + strings.Join(strings.Fields(address.ReplaceAllString(err.Error(), "its address")), " ")
}
