package edge

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// segmentBytes is when the writer starts a new segment file.
const segmentBytes = 1 << 20

// Queue is a disk-backed FIFO of JSON samples for one device. Lines are
// appended to numbered segment files; a position file records how far the
// forwarder got, so a restart neither loses nor resends acknowledged data.
type Queue struct {
	dir string

	mu      sync.Mutex
	cur     *os.File
	curSeq  int
	curSize int64
}

// QueueDir is where a device's queue lives under dataDir. The directory name
// is a hash so the token itself is not in a path. For a device from the app it
// goes by the device, so that a new token of the edge node loses nothing.
func QueueDir(dataDir, token string) string {
	if _, id, ok := strings.Cut(token, tokenJoin); ok {
		token = id
	}
	h := sha256.Sum256([]byte(token))
	return filepath.Join(dataDir, "queue", hex.EncodeToString(h[:8]))
}

// OpenQueue opens or creates the queue in dir.
func OpenQueue(dir string) (*Queue, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	q := &Queue{dir: dir}
	segs, err := q.segments()
	if err != nil {
		return nil, err
	}
	if len(segs) > 0 {
		q.curSeq = segs[len(segs)-1]
	}
	return q, nil
}

func (q *Queue) segPath(seq int) string { return filepath.Join(q.dir, fmt.Sprintf("%010d.jsonl", seq)) }
func (q *Queue) posPath() string        { return filepath.Join(q.dir, "position") }

func (q *Queue) segments() ([]int, error) {
	ents, err := os.ReadDir(q.dir)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if !ok {
			continue
		}
		if n, err := strconv.Atoi(name); err == nil {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out, nil
}

// Append adds lines (each one JSON object, without newline) to the queue.
func (q *Queue) Append(lines ...[]byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, l := range lines {
		if bytes.IndexByte(l, '\n') >= 0 {
			return errors.New("queue lines may not contain newlines")
		}
		if q.cur == nil || q.curSize >= segmentBytes {
			if err := q.rotate(); err != nil {
				return err
			}
		}
		n, err := q.cur.Write(append(l, '\n'))
		q.curSize += int64(n)
		if err != nil {
			return err
		}
	}
	return q.cur.Sync()
}

// rotate starts a new segment file. Callers hold q.mu.
func (q *Queue) rotate() error {
	if q.cur != nil {
		q.cur.Close()
	}
	q.curSeq++
	f, err := os.OpenFile(q.segPath(q.curSeq), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		q.cur = nil
		return err
	}
	q.cur, q.curSize = f, 0
	return nil
}

// position is the oldest unacknowledged line: a segment and byte offset.
func (q *Queue) position() (seq int, off int64) {
	b, err := os.ReadFile(q.posPath())
	if err != nil {
		return 0, 0
	}
	fmt.Sscanf(string(b), "%d %d", &seq, &off)
	return seq, off
}

// Peek returns up to max lines from the front of the queue, and a token to
// pass to Ack once they have been delivered.
func (q *Queue) Peek(max int) ([][]byte, Mark, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	segs, err := q.segments()
	if err != nil || len(segs) == 0 {
		return nil, Mark{}, err
	}
	pseq, poff := q.position()
	for _, seq := range segs {
		if seq < pseq {
			continue
		}
		off := int64(0)
		if seq == pseq {
			off = poff
		}
		f, err := os.Open(q.segPath(seq))
		if err != nil {
			return nil, Mark{}, err
		}
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			f.Close()
			return nil, Mark{}, err
		}
		r := bufio.NewReader(f)
		var lines [][]byte
		for len(lines) < max {
			l, err := r.ReadBytes('\n')
			if err != nil {
				break // EOF or a half-written last line: stop before it
			}
			off += int64(len(l))
			lines = append(lines, bytes.TrimSuffix(l, []byte("\n")))
		}
		f.Close()
		if len(lines) > 0 {
			return lines, Mark{seq: seq, off: off}, nil
		}
		// Nothing left in this segment. Unless it is the newest (the one
		// being written), it is finished: remove it and look at the next.
		if seq != segs[len(segs)-1] {
			os.Remove(q.segPath(seq))
		}
	}
	return nil, Mark{}, nil
}

// Mark is how far a Peek reached.
type Mark struct {
	seq int
	off int64
}

// Ack records that everything up to m was delivered, and deletes segments
// that are wholly behind it.
func (q *Queue) Ack(m Mark) error {
	if m.seq == 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	tmp := q.posPath() + ".tmp"
	if err := os.WriteFile(tmp, fmt.Appendf(nil, "%d %d", m.seq, m.off), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, q.posPath()); err != nil {
		return err
	}
	segs, _ := q.segments()
	for _, s := range segs {
		if s < m.seq {
			os.Remove(q.segPath(s))
		}
	}
	return nil
}

// Size is the bytes on disk not yet acknowledged (roughly).
func (q *Queue) Size() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	segs, _ := q.segments()
	pseq, poff := q.position()
	var n int64
	for _, s := range segs {
		if s < pseq {
			continue
		}
		if st, err := os.Stat(q.segPath(s)); err == nil {
			n += st.Size()
		}
		if s == pseq {
			n -= poff
		}
	}
	return n
}

// DropOldest deletes the oldest segment to make room, returning the bytes
// freed. It never drops the segment being written.
func (q *Queue) DropOldest() int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	segs, _ := q.segments()
	if len(segs) < 2 {
		return 0
	}
	p := q.segPath(segs[0])
	st, err := os.Stat(p)
	if err != nil || os.Remove(p) != nil {
		return 0
	}
	return st.Size()
}

// Close closes the segment being written.
func (q *Queue) Close() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.cur == nil {
		return nil
	}
	err := q.cur.Close()
	q.cur = nil
	return err
}
