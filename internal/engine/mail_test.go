package engine

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// mailServer answers one email like a mail server, or not at all.
func mailServer(t *testing.T, silent bool) (addr string, got chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		if silent {
			_, _ = r.ReadString('\n') // until the other side gives up
			return
		}
		fmt.Fprint(c, "220 test\r\n")
		var all strings.Builder
		data := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			all.WriteString(line)
			switch {
			case data && line != ".\r\n":
			case data:
				data = false
				fmt.Fprint(c, "250 ok\r\n")
			case strings.HasPrefix(line, "DATA"):
				data = true
				fmt.Fprint(c, "354 go\r\n")
			case strings.HasPrefix(line, "QUIT"):
				fmt.Fprint(c, "221 bye\r\n")
				got <- all.String()
				return
			default:
				fmt.Fprint(c, "250 ok\r\n")
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestMail(t *testing.T) {
	addr, got := mailServer(t, false)
	if err := (SMTPMailer{URL: "smtp://" + addr + "?from=a@x.example"}).Send(Mail{To: []string{"b@x.example", "c@x.example"}, Subject: "Hi", Text: "Hello"}); err != nil {
		t.Fatal(err)
	}
	s := <-got
	for _, want := range []string{"MAIL FROM:<a@x.example>", "RCPT TO:<b@x.example>", "RCPT TO:<c@x.example>", "Subject: Hi", "Hello"} {
		if !strings.Contains(s, want) {
			t.Fatalf("no %q in %s", want, s)
		}
	}
}

// TestMailServerHangs: a mail server that never answers must not hold up
// the alarms.
func TestMailServerHangs(t *testing.T) {
	defer func(d time.Duration) { mailTimeout = d }(mailTimeout)
	mailTimeout = 200 * time.Millisecond
	addr, _ := mailServer(t, true)
	start := time.Now()
	if err := (SMTPMailer{URL: "smtp://" + addr}).Send(Mail{To: []string{"b@x.example"}}); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("after %s: %v", time.Since(start), err)
	}
}

type outbox []Mail

func (o *outbox) Send(m Mail) error { *o = append(*o, m); return nil }

// A workspace can only send so many emails an hour. Others are not held up.
func TestMailLimit(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 59, 0, 0, time.UTC)
	var box outbox
	e := &Engine{Now: func() time.Time { return now }, Mail: &box, MailPerHour: 3}
	two := Mail{To: []string{"a@example.com", "b@example.com"}}
	if err := e.sendMail("one", two); err != nil {
		t.Fatal(err)
	}
	if err := e.sendMail("one", two); err == nil || !strings.Contains(err.Error(), "3 emails an hour") {
		t.Errorf("%v", err)
	}
	if err := e.sendMail("other", two); err != nil {
		t.Error(err)
	}
	now = now.Add(time.Minute)
	if err := e.sendMail("one", two); err != nil {
		t.Error(err)
	}
	e.MailPerHour = 0
	for range 5 {
		if err := e.sendMail("one", two); err != nil {
			t.Error(err)
		}
	}
	if len(box) != 8 {
		t.Errorf("%d sent", len(box))
	}
}
