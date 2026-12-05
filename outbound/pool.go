// Package outbound dials targets through a rotating pool of upstream proxies.
//
// A pool holds an ordered list of proxy URLs. It keeps the current upstream
// sticky for a short window (so one page load or login flow keeps one source IP)
// and otherwise advances to the next on every new connection; a failed upstream
// is skipped and cooled down. This is the source-IP rotation used when a target
// firewall blocks the VPS address.
package outbound

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FailCooldown is how long a failed upstream is skipped.
const FailCooldown = 60 * time.Second

// Pool is a concurrency-safe rotating upstream list. It is safe to share across
// goroutines; only the index and cooldowns mutate.
type Pool struct {
	mu        sync.Mutex
	urls      []*url.URL
	next      int
	sticky    time.Duration
	stickyTil time.Time
	failUntil map[string]time.Time
	dialer    *net.Dialer
}

// Parse splits a proxy list (comma or newline separated) and validates every
// entry (http/https/socks5, host required). A scheme-less entry such as
// user:pass@host:port defaults to http:// — that is the shape proxy vendors
// hand out. An empty input is an error.
func Parse(raw string) ([]*url.URL, error) {
	var out []*url.URL
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "://") {
			part = "http://" + strings.TrimPrefix(part, "//")
		}
		u, err := url.Parse(part)
		if err != nil {
			return nil, fmt.Errorf("parse proxy %q: %w", part, err)
		}
		switch u.Scheme {
		case "http", "https", "socks5":
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q (use http, https, or socks5)", u.Scheme)
		}
		if u.Hostname() == "" {
			return nil, fmt.Errorf("proxy %q is missing a host", part)
		}
		out = append(out, u)
	}
	if len(out) == 0 {
		return nil, errors.New("empty proxy list")
	}
	return out, nil
}

// Normalize parses raw and returns the canonical comma-separated form, so a
// newline-pasted list can be stored in one setting value.
func Normalize(raw string) (string, error) {
	urls, err := Parse(raw)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(urls))
	for i, u := range urls {
		parts[i] = u.String()
	}
	return strings.Join(parts, ","), nil
}

// New builds a pool. sticky is how long one upstream stays selected before the
// pool advances on its own (0 = advance per connection).
func New(raw string, sticky time.Duration) (*Pool, error) {
	urls, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	return &Pool{urls: urls, sticky: sticky, failUntil: map[string]time.Time{},
		dialer: &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}}, nil
}

// Len reports how many upstreams the pool holds.
func (p *Pool) Len() int { return len(p.urls) }

// Next returns the current upstream, rotating first when the sticky window
// expired or the current one is cooling down. Never nil while len>0.
func (p *Pool) Next() *url.URL {
	if p == nil || len(p.urls) == 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if p.sticky <= 0 || !now.Before(p.stickyTil) || p.cooling(p.urlKey(p.urls[p.next]), now) {
		for i := 0; i < len(p.urls); i++ {
			p.next = (p.next + 1) % len(p.urls)
			if !p.cooling(p.urlKey(p.urls[p.next]), now) {
				break
			}
		}
		p.stickyTil = now.Add(p.sticky)
	}
	return p.urls[p.next]
}

func (p *Pool) urlKey(u *url.URL) string { return u.Scheme + "://" + u.Host }

func (p *Pool) cooling(key string, now time.Time) bool {
	until, ok := p.failUntil[key]
	return ok && now.Before(until)
}

func (p *Pool) markFailed(u *url.URL) {
	p.mu.Lock()
	p.failUntil[p.urlKey(u)] = time.Now().Add(FailCooldown)
	p.stickyTil = time.Time{}
	p.mu.Unlock()
}

// Rotate advances to the next non-cooled upstream immediately and restarts the
// sticky window. Called when the target keeps answering 403/429/503, where the
// connection itself succeeded but the IP is being refused.
func (p *Pool) Rotate() {
	if p == nil || len(p.urls) < 2 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	from := p.urls[p.next]
	for i := 0; i < len(p.urls); i++ {
		p.next = (p.next + 1) % len(p.urls)
		if !p.cooling(p.urlKey(p.urls[p.next]), now) {
			break
		}
	}
	p.stickyTil = now.Add(p.sticky)
	log.Printf("[outbound] rotate upstream %s -> %s after a blocked response (%d in pool)", p.urlKey(from), p.urlKey(p.urls[p.next]), len(p.urls))
}

// Dial opens one TCP connection to addr through the pool, trying every upstream
// once. A failed upstream is cooled down and the next one is tried.
func (p *Pool) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if p == nil || len(p.urls) == 0 {
		return p.dialer.DialContext(ctx, network, addr)
	}
	var lastErr error
	for i := 0; i < len(p.urls); i++ {
		u := p.Next()
		conn, err := p.dialOne(ctx, u, addr)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		p.markFailed(u)
	}
	return nil, fmt.Errorf("all upstream proxies failed: %w", lastErr)
}

// DialOne opens one connection to addr through exactly this upstream, for
// per-entry testing. Safe on a zero Pool.
func (p *Pool) DialOne(ctx context.Context, u *url.URL, addr string) (net.Conn, error) {
	if p.dialer == nil {
		p.dialer = &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	}
	return p.dialOne(ctx, u, addr)
}

func (p *Pool) dialOne(ctx context.Context, u *url.URL, addr string) (net.Conn, error) {
	proxyAddr := u.Host
	if u.Port() == "" {
		proxyAddr = net.JoinHostPort(u.Hostname(), defaultPort(u.Scheme))
	}
	conn, err := p.dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()
	if u.Scheme == "socks5" {
		if err := socks5Handshake(conn, u, addr); err != nil {
			return nil, err
		}
		ok = true
		return conn, nil
	}
	if err := httpConnect(conn, u, addr); err != nil {
		return nil, err
	}
	ok = true
	return conn, nil
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func proxyAuth(u *url.URL) (string, bool) {
	if u.User == nil {
		return "", false
	}
	pass, _ := u.User.Password()
	return u.User.Username() + ":" + pass, true
}

func httpConnect(conn net.Conn, u *url.URL, addr string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", addr, addr)
	if auth, ok := proxyAuth(u); ok {
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", base64.StdEncoding.EncodeToString([]byte(auth)))
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		return err
	}
	br := bufio.NewReader(conn)
	resp, err := br.ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.Contains(resp, " 200 ") {
		return fmt.Errorf("proxy CONNECT refused: %s", strings.TrimSpace(resp))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if line == "\r\n" || line == "\n" {
			return nil
		}
	}
}

func socks5Handshake(conn net.Conn, u *url.URL, addr string) error {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return err
	}
	_, hasAuth := proxyAuth(u)
	if hasAuth {
		if _, err := conn.Write([]byte{5, 2, 0, 2}); err != nil {
			return err
		}
	} else if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return err
	}
	if buf[0] != 5 {
		return errors.New("not a SOCKS5 proxy")
	}
	if buf[1] == 2 {
		auth, _ := proxyAuth(u)
		user, pass, _ := strings.Cut(auth, ":")
		req := []byte{1, byte(len(user))}
		req = append(req, user...)
		req = append(req, byte(len(pass)))
		req = append(req, pass...)
		if _, err := conn.Write(req); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, buf); err != nil {
			return err
		}
		if buf[1] != 0 {
			return errors.New("SOCKS5 auth rejected")
		}
	} else if buf[1] != 0 {
		return errors.New("SOCKS5: no acceptable auth method")
	}
	req := []byte{5, 1, 0}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 1)
			req = append(req, ip4...)
		} else {
			req = append(req, 4)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return errors.New("SOCKS5 host too long")
		}
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := conn.Write(req); err != nil {
		return err
	}
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return err
	}
	if hdr[1] != 0 {
		return fmt.Errorf("SOCKS5 connect failed with code %d", hdr[1])
	}
	switch hdr[3] {
	case 1:
		_, err = io.CopyN(io.Discard, conn, 4+2)
	case 4:
		_, err = io.CopyN(io.Discard, conn, 16+2)
	case 3:
		l := make([]byte, 1)
		if _, err = io.ReadFull(conn, l); err == nil {
			_, err = io.CopyN(io.Discard, conn, int64(l[0])+2)
		}
	}
	return err
}
