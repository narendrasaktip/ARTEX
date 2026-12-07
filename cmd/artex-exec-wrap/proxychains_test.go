//go:build unix

package main

import (
	"os"
	"strings"
	"testing"
)

func TestWriteProxychainsConfPointsAtGateway(t *testing.T) {
	t.Setenv("ALL_PROXY", "socks5h://artex-egress-3:1080")
	writeProxychainsConf()
	b, err := os.ReadFile(proxychainsConfPath)
	if err != nil {
		t.Fatalf("read conf: %v", err)
	}
	got := string(b)
	if !strings.Contains(got, "socks5 artex-egress-3 1080") {
		t.Fatalf("conf missing gateway line:\n%s", got)
	}
	if !strings.Contains(got, "strict_chain") {
		t.Fatalf("conf not strict_chain:\n%s", got)
	}
	if strings.Contains(got, "127.0.0.1 9050") {
		t.Fatalf("conf still the tor stub:\n%s", got)
	}
}

func TestWriteProxychainsConfHTTPUpstream(t *testing.T) {
	t.Setenv("ALL_PROXY", "http://gw:3128")
	writeProxychainsConf()
	b, _ := os.ReadFile(proxychainsConfPath)
	if !strings.Contains(string(b), "http gw 3128") {
		t.Fatalf("http upstream not mapped to http type:\n%s", b)
	}
}

func TestWriteProxychainsConfNoUpstream(t *testing.T) {
	t.Setenv("ALL_PROXY", "")
	_ = os.Remove(proxychainsConfPath)
	writeProxychainsConf()
	if _, err := os.Stat(proxychainsConfPath); !os.IsNotExist(err) {
		t.Fatalf("conf written with no ALL_PROXY")
	}
}
