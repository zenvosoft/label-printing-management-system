package printer

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// fake answers one status request with the given lines and returns what it
// receives afterwards.
func fake(t *testing.T, answer string) (string, chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		if answer != "" {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
			_, _ = io.WriteString(c, answer)
		}
		all, _ := io.ReadAll(r)
		got <- string(all)
	}()
	return ln.Addr().String(), got
}

func TestSend(t *testing.T) {
	ready := "\x02030,0,0,1245,000,0,0,0,000,0,0,0\x03\r\n\x02000,0,0,0,1,2,4,0,00000000,1,000\x03\r\n\x021234,0\x03\r\n"
	at, got := fake(t, ready)
	if sent, err := Send(at, "^XA^XZ", true, time.Second); err != nil || !sent {
		t.Fatal(sent, err)
	}
	if g := <-got; g != "^XA^XZ" {
		t.Errorf("%q", g)
	}
	at, got = fake(t, strings.Replace(ready, "030,0,0", "030,1,0", 1))
	if sent, err := Send(at, "^XA^XZ", true, time.Second); err == nil || sent || !strings.Contains(err.Error(), "out of labels") {
		t.Error(sent, err)
	}
	if g := <-got; g != "" {
		t.Errorf("an empty printer got %q", g)
	}
	at, got = fake(t, "")
	if _, err := Send(at, "^XA^XZ", false, time.Second); err != nil || <-got != "^XA^XZ" {
		t.Error(err)
	}
}

func TestStatus(t *testing.T) {
	s, err := parseStatus("\x02030,0,1,1245,007,0,0,0,000,0,0,0\x03", "\x02000,0,1,0,1,2,4,0,00000000,1,000\x03")
	if err != nil || !s.Paused || !s.HeadOpen || s.PaperOut || s.Waiting != 7 || s.Problem() != "The print head is open." {
		t.Error(s, err)
	}
	if _, err := parseStatus("x", "y"); err == nil {
		t.Error("nonsense accepted")
	}
}
