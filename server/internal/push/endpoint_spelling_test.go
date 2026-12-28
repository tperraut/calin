package push

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestEndpointRequestLine(t *testing.T) {
	for _, path := range []string{"/x|y?q=a%20b", "/x%y", "/x%2fy?", "//a/b"} {
		t.Run(path, func(t *testing.T) {
			f := deliveries(t)
			l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			check(t, err)
			defer l.Close()
			check(t, l.SetDeadline(time.Now().Add(3*time.Second)))
			url := "http://" + l.Addr().String() + path
			_, err = f.store.Subscribe("a", request(url), "", dev)
			check(t, err)
			_, targets := reopen(t, f.store).targets("a")
			equal(t, targets[0].endpoint.url.Reveal(), url)
			line := make(chan string, 1)
			go func() {
				conn, err := l.Accept()
				if err != nil {
					line <- err.Error()
					return
				}
				defer conn.Close()
				first, _ := bufio.NewReader(conn).ReadString('\n')
				fmt.Fprint(conn, "HTTP/1.1 410 Gone\r\nContent-Length: 0\r\n\r\n")
				line <- first
			}()
			d := f.once()
			equal(t, <-line, "POST "+path+" HTTP/1.1\r\n")
			equal(t, d.Removed, true)
		})
	}
}

func TestGoneWithPipeInEndpoint(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/410/x-y")
	path := f.store.path
	write(t, path, strings.Replace(read(t, path), "x-y", "x|y", 1))
	f.store = reopen(t, f.store)
	equal(t, len(f.store.List("a")), 1)
	d := f.once()
	equal(t, d.Outcome, Gone)
	equal(t, d.Removed, true)
	equal(t, len(f.store.List("a")), 0)
}

func TestLoadKeepsUnescapedPercent(t *testing.T) {
	s, _ := fixture(t)
	subscribe(t, s, "a", "x-y")
	write(t, s.path, strings.Replace(read(t, s.path), "x-y", "x%y", 1))
	r := reopen(t, s)
	equal(t, r.LoadReport().InvalidDropped, 0)
	equal(t, len(r.List("a")), 1)
}
