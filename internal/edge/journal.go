package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// journal keeps the results of commands that the server has not been told
// about. It gives such a command again, but it must not be carried out
// twice: by then something else may have been asked. It is kept on disk, so
// that this holds after a restart too.
type journal struct {
	path    string
	mu      sync.Mutex
	results map[string]noted
}

type noted struct {
	Result json.RawMessage `json:"result"`
	At     time.Time       `json:"at"`
}

// interrupted is the result of a command until it was carried out. It is
// what the server gets when the node stopped in between, and can't know how
// far it came.
var interrupted = []byte(`{"ok":false,"error":"the edge node stopped while carrying this out, so it may or may not have been done"}`)

// journalKeep is longer than any command waits for its device.
const journalKeep = 8 * 24 * time.Hour

// openJournal reads what was kept. With an error it is empty and can be used:
// a damaged file must not keep a node from starting.
func openJournal(path string, now time.Time) (*journal, error) {
	j := &journal{path: path, results: map[string]noted{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	} else if err != nil {
		return j, err
	}
	if err := json.Unmarshal(b, &j.results); err != nil {
		j.results = map[string]noted{}
		return j, fmt.Errorf("%s: %w", path, err)
	}
	if j.results == nil {
		j.results = map[string]noted{}
	}
	for id, n := range j.results {
		if now.Sub(n.At) > journalKeep {
			delete(j.results, id)
		}
	}
	return j, nil
}

func (j *journal) get(id string) ([]byte, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	n, ok := j.results[id]
	return n.Result, ok
}

// put notes a result. It is remembered even when it can't be saved.
func (j *journal) put(id string, result []byte, now time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	for old, n := range j.results {
		if now.Sub(n.At) > journalKeep {
			delete(j.results, old)
		}
	}
	j.results[id] = noted{Result: result, At: now}
	return j.save()
}

// done forgets a command that the server knows the result of.
func (j *journal) done(id string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.results, id)
	return j.save()
}

func (j *journal) save() error {
	b, err := json.Marshal(j.results)
	if err != nil {
		return err
	}
	return saveFile(j.path, b)
}
