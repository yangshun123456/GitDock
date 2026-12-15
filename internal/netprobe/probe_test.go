package netprobe

import (
	"context"
	"fmt"
	"net"
	"testing"
)

func TestParseTarget(t *testing.T) {
	cases := []struct {
		raw      string
		wantMode string
		wantHost string
		wantPort int
		wantErr  bool
	}{
		{raw: "172.16.40.101", wantMode: "ping", wantHost: "172.16.40.101", wantPort: 0},
		{raw: "172.16.40.101:8888", wantMode: "tcp", wantHost: "172.16.40.101", wantPort: 8888},
		{raw: "192.168.1.10 3306", wantMode: "tcp", wantHost: "192.168.1.10", wantPort: 3306},
		{raw: "github.com", wantMode: "ping", wantHost: "github.com", wantPort: 0},
		{raw: "api.example.com:443", wantMode: "tcp", wantHost: "api.example.com", wantPort: 443},
		{raw: "http://172.16.40.101:8888/kong", wantMode: "tcp", wantHost: "172.16.40.101", wantPort: 8888},
		{raw: "https://github.com/yangshun123456/GitDock", wantMode: "tcp", wantHost: "github.com", wantPort: 443},
		{raw: "redis://10.0.0.5", wantMode: "tcp", wantHost: "10.0.0.5", wantPort: 6379},
		{raw: "[::1]:5173", wantMode: "tcp", wantHost: "::1", wantPort: 5173},
		{raw: "::1", wantMode: "ping", wantHost: "::1", wantPort: 0},
		{raw: "", wantErr: true},
		{raw: "-c 10 127.0.0.1", wantErr: true},
		{raw: "127.0.0.1:99999", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			parsed, err := ParseTarget(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %+v", tc.raw, parsed)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.raw, err)
			}
			if parsed.Mode != tc.wantMode || parsed.Host != tc.wantHost || parsed.Port != tc.wantPort {
				t.Fatalf("ParseTarget(%q) = %+v, want mode=%s host=%s port=%d", tc.raw, parsed, tc.wantMode, tc.wantHost, tc.wantPort)
			}
		})
	}
}

func TestProbeTCPReachableAndRefusedAndBatch(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	openAddr := ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	defer ln.Close()

	// Find an ephemeral port and close it immediately so it refuses connections
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen closed probe failed: %v", err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()
	closedAddr := fmt.Sprintf("127.0.0.1:%d", closedPort)

	resOpen := ProbeTarget(context.Background(), openAddr, 2000)
	if !resOpen.Reachable || resOpen.Mode != "tcp" || resOpen.ResolvedIP != "127.0.0.1" {
		t.Fatalf("expected open port to be reachable, got %+v", resOpen)
	}

	resClosed := ProbeTarget(context.Background(), closedAddr, 2000)
	if resClosed.Reachable || resClosed.Mode != "tcp" {
		t.Fatalf("expected closed port to be unreachable, got %+v", resClosed)
	}

	batch := ProbeBatch(context.Background(), []string{openAddr, closedAddr, "invalid:99999"}, 2000)
	if len(batch) != 3 {
		t.Fatalf("expected 3 batch results, got %d", len(batch))
	}
	if !batch[0].Reachable || batch[1].Reachable || batch[2].Reachable {
		t.Fatalf("unexpected batch order/states: %+v", batch)
	}
}
