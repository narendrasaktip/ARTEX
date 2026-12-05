package outbound

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseRejectsBadEntries(t *testing.T) {
	if _, err := Parse(" "); err == nil {
		t.Fatal("empty list should fail")
	}
	if _, err := Parse("ftp://a:1"); err == nil {
		t.Fatal("unsupported scheme should fail")
	}
	if _, err := Parse("http://:1"); err == nil {
		t.Fatal("missing host should fail")
	}
	urls, err := Parse("http://a:1, socks5://b:2")
	if err != nil || len(urls) != 2 {
		t.Fatalf("urls=%v err=%v", urls, err)
	}
}

// A vendor list is scheme-less and newline separated; both must be accepted and
// normalized to one comma-separated line.
func TestParseAcceptsVendorList(t *testing.T) {
	raw := "u:p@1.2.3.4:3129\nu:p@5.6.7.8:3129\n"
	urls, err := Parse(raw)
	if err != nil || len(urls) != 2 {
		t.Fatalf("urls=%v err=%v", urls, err)
	}
	if urls[0].Scheme != "http" || urls[0].Host != "1.2.3.4:3129" {
		t.Fatalf("scheme-less entry not defaulted to http: %v", urls[0])
	}
	norm, err := Normalize(raw)
	if err != nil || norm != "http://u:p@1.2.3.4:3129,http://u:p@5.6.7.8:3129" {
		t.Fatalf("normalize = %q, %v", norm, err)
	}
}

// With no sticky window Next rotates on every call and wraps around.
func TestNextRotatesWhenNotSticky(t *testing.T) {
	p, err := New("http://a:1,http://b:2", 0)
	if err != nil {
		t.Fatal(err)
	}
	first := p.Next()
	if first.Host == p.Next().Host {
		t.Fatal("expected a different upstream on the next call")
	}
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		seen[p.Next().Host] = true
	}
	if len(seen) != 2 {
		t.Fatalf("did not cycle both upstreams: %v", seen)
	}
}

func TestStickyKeepsOneUpstream(t *testing.T) {
	p, err := New("http://a:1,http://b:2", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	first := p.Next()
	for i := 0; i < 5; i++ {
		if p.Next().Host != first.Host {
			t.Fatal("sticky pool switched early")
		}
	}
}

// A refused upstream is skipped and cooled down; the connection succeeds
// through the next one.
func TestDialSkipsFailedUpstream(t *testing.T) {
	bad := connectProxy(t, false)
	good := connectProxy(t, true)
	defer bad.Close()
	defer good.Close()
	p, err := New("http://"+good.Addr().String()+",http://"+bad.Addr().String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := p.Dial(context.Background(), "tcp", "example.com:80")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.0\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "OK!!" {
		t.Fatalf("body=%q", buf)
	}
	p.mu.Lock()
	cooling := p.cooling("http://"+bad.Addr().String(), time.Now())
	p.mu.Unlock()
	if !cooling {
		t.Fatal("failed upstream was not cooled down")
	}
}

// connectProxy is a minimal CONNECT proxy. When honest it answers 200 and
// serves a 4-byte body; otherwise it refuses the tunnel.
func connectProxy(t *testing.T, honest bool) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				var line string
				for {
					l, err := br.ReadString('\n')
					if err != nil {
						return
					}
					if l == "\r\n" || l == "\n" {
						break
					}
					if line == "" {
						line = l
					}
				}
				if !strings.HasPrefix(line, "CONNECT ") || !honest {
					_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
				_, _ = br.ReadString('\n')
				_, _ = io.WriteString(c, "OK!!")
			}(c)
		}
	}()
	return ln
}

var _ = http.MethodConnect

func TestRotateAdvancesAndRestartsSticky(t *testing.T) {
	p, err := New("http://a:1,http://b:2", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	first := p.Next()
	p.Rotate()
	if p.Next().Host == first.Host {
		t.Fatal("Rotate did not switch upstream")
	}
}
