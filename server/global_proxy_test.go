package server

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"testing"
)

// fakeConnectProxy accepts one CONNECT and answers 200, so a test entry can
// "work" without any real upstream.
func fakeConnectProxy(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					line, err := br.ReadString('\n')
					if err != nil || line == "\r\n" {
						break
					}
				}
				_, _ = c.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
			}(c)
		}
	}()
	return ln.Addr().String()
}

// deadAddr returns a loopback address nothing listens on.
func deadAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// The test endpoint reports per-entry success and accepts the scheme-less
// vendor format, so a dead entry is visible before it is saved.
func TestGlobalProxyTestEndpoint(t *testing.T) {
	_, _, request := trafficEvidenceServer(t)
	good := fakeConnectProxy(t)
	bad := deadAddr(t)
	body, _ := json.Marshal(map[string]string{
		"global_proxy": "u:p@" + good + "\nu:p@" + bad + "\n",
	})
	resp := request("POST", "/api/settings/global-proxy/test", string(body))
	if resp.Code != 200 {
		t.Fatalf("HTTP %d: %s", resp.Code, resp.Body.String())
	}
	var got struct {
		OK      bool `json:"ok"`
		OKCount int  `json:"ok_count"`
		Total   int  `json:"total"`
		Results []struct {
			Proxy string `json:"proxy"`
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 || got.OKCount != 1 || !got.OK {
		t.Fatalf("want 1 of 2 working, got %+v", got)
	}
	if !got.Results[0].OK || got.Results[1].OK || got.Results[1].Error == "" {
		t.Fatalf("per-entry results wrong: %+v", got.Results)
	}
	// Credentials must not leak in the response.
	if strings.Contains(resp.Body.String(), "u:p@") {
		t.Fatalf("response leaks credentials: %s", resp.Body.String())
	}
}

// A malformed list is a 200 with ok=false and the parse error, not a 500.
func TestGlobalProxyTestEndpointBadList(t *testing.T) {
	_, _, request := trafficEvidenceServer(t)
	resp := request("POST", "/api/settings/global-proxy/test", `{"global_proxy":"ftp://a:1"}`)
	if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"ok":false`) {
		t.Fatalf("HTTP %d: %s", resp.Code, resp.Body.String())
	}
}
