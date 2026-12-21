package edge

import (
	"fmt"
	"strings"
	"testing"
)

func TestQueue(t *testing.T) {
	dir := t.TempDir()
	q, err := OpenQueue(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := q.Append([]byte(fmt.Sprintf(`{"n":%d}`, i))); err != nil {
			t.Fatal(err)
		}
	}
	lines, m, _ := q.Peek(3)
	if len(lines) != 3 || string(lines[0]) != `{"n":0}` {
		t.Fatalf("peek: %q", lines)
	}
	// Not acknowledged: the same lines come back, also after a restart.
	q.Close()
	q, _ = OpenQueue(dir)
	if again, _, _ := q.Peek(3); string(again[2]) != `{"n":2}` {
		t.Fatalf("after restart: %q", again)
	}
	q.Ack(m)
	q.Close()
	q, _ = OpenQueue(dir)
	rest, m2, _ := q.Peek(10)
	if len(rest) != 2 || string(rest[0]) != `{"n":3}` {
		t.Fatalf("after ack: %q", rest)
	}
	q.Ack(m2)
	if n := q.Size(); n != 0 {
		t.Fatalf("size after all acked: %d", n)
	}
	if err := q.Append([]byte("a\nb")); err == nil {
		t.Fatal("newline accepted")
	}
	// Writes after a restart go to a new segment and are still read in order.
	q.Append([]byte(`{"n":5}`))
	if l, _, _ := q.Peek(10); len(l) != 1 || string(l[0]) != `{"n":5}` {
		t.Fatalf("new segment: %q", l)
	}
}

func TestQueueSegmentsAndDrop(t *testing.T) {
	q, _ := OpenQueue(t.TempDir())
	defer q.Close()
	big := []byte(`{"pad":"` + strings.Repeat("x", 1000) + `"}`)
	for i := 0; i < 2500; i++ { // about 2.5 MB: three segments
		q.Append(big)
	}
	segs, _ := q.segments()
	if len(segs) < 3 {
		t.Fatalf("segments: %v", segs)
	}
	before := q.Size()
	if freed := q.DropOldest(); freed == 0 || q.Size() != before-freed {
		t.Fatalf("drop: freed %d, size %d -> %d", freed, before, q.Size())
	}
	// Reading carries across segment boundaries.
	total := 0
	for {
		l, m, err := q.Peek(400)
		if err != nil {
			t.Fatal(err)
		}
		if len(l) == 0 {
			break
		}
		total += len(l)
		q.Ack(m)
	}
	if total == 0 || total >= 2500 {
		t.Fatalf("read %d lines after dropping a segment", total)
	}
}

func TestSpans(t *testing.T) {
	pts := []ModbusPoint{
		{Stream: "a", Table: "holding", Address: 0, Type: "uint16"},
		{Stream: "b", Table: "holding", Address: 4, Type: "float32"},
		{Stream: "c", Table: "holding", Address: 300, Type: "uint16"},
		{Stream: "d", Table: "coil", Address: 1, Type: "bool"},
		{Stream: "e", Table: "coil", Address: 2, Type: "bool"},
	}
	ss := spans(pts)
	if len(ss) != 3 {
		t.Fatalf("spans: %+v", ss)
	}
	if ss[1].table != "holding" || ss[1].start != 0 || ss[1].count != 6 || len(ss[1].points) != 2 {
		t.Fatalf("joined span: %+v", ss[1])
	}
}

func TestConfigChecks(t *testing.T) {
	good := "server: http://x\nmodbus:\n  - {name: m, address: h:502, token: t, points: [{stream: s, table: holding, address: 1}]}\n"
	if c, err := ParseConfig([]byte(good)); err != nil || c.Modbus[0].Points[0].Type != "uint16" || c.Modbus[0].Unit != 1 {
		t.Fatalf("good config: %v %+v", err, c)
	}
	for _, bad := range []string{
		"server: ftp://x",
		strings.Replace(good, "holding", "magic", 1),
		strings.Replace(good, "address: 1}", "address: 1, writable: true, table: input}", 1),
		strings.Replace(good, "table: holding", "table: holding, type: int128", 1),
		good + "bogus: 1\n",
	} {
		if _, err := ParseConfig([]byte(bad)); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
}
