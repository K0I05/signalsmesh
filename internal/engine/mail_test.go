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
