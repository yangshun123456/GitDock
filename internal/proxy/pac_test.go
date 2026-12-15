package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPACEngineStandardFunctionsAndTimeout(t *testing.T) {
	script := `
function FindProxyForURL(url, host) {
	if (isPlainHostName(host)) {
		return "DIRECT";
	}
	if (localHostOrDomainIs(host, "git.internal.local")) {
		return "DIRECT";
	}
	if (dnsDomainIs(host, ".corp.example.com") && dnsDomainLevels(host) >= 3) {
		return "HTTP 10.0.0.2:8080; HTTPS 10.0.0.3:8443; DIRECT";
	}
	if (isInNet(host, "192.168.10.0", "255.255.255.0")) {
		return "SOCKS 127.0.0.1:1080";
	}
	if (shExpMatch(url, "https://*.github.com/*")) {
		return "PROXY 127.0.0.1:7890; DIRECT";
	}
	if (shExpMatch(host, "*.onion")) {
		return "SOCKS5 127.0.0.1:7891; DIRECT";
	}
	return "DIRECT";
}
`
	engine, err := NewPACEngineFromScript(script, "http://127.0.0.1/proxy.pac")
	if err != nil {
		t.Fatalf("NewPACEngineFromScript failed: %v", err)
	}
	if engine.SourceURL() != "http://127.0.0.1/proxy.pac" {
		t.Fatalf("unexpected SourceURL: %q", engine.SourceURL())
	}

	tests := []struct {
		name     string
		rawURL   string
		host     string
		expected []PACRoute
	}{
		{
			name:     "isPlainHostName",
			rawURL:   "http://localhost/api",
			host:     "localhost",
			expected: []PACRoute{{Type: "DIRECT"}},
		},
		{
			name:     "localHostOrDomainIs",
			rawURL:   "http://git.internal.local/repo",
			host:     "git.internal.local",
			expected: []PACRoute{{Type: "DIRECT"}},
		},
		{
			name:   "dnsDomainIs and dnsDomainLevels and HTTP/HTTPS normalization",
			rawURL: "https://api.corp.example.com/v1",
			host:   "api.corp.example.com",
			expected: []PACRoute{
				{Type: "PROXY", Address: "10.0.0.2:8080"},
				{Type: "PROXY", Address: "10.0.0.3:8443"},
				{Type: "DIRECT"},
			},
		},
		{
			name:     "isInNet and SOCKS normalization",
			rawURL:   "http://192.168.10.42/status",
			host:     "192.168.10.42",
			expected: []PACRoute{{Type: "SOCKS5", Address: "127.0.0.1:1080"}},
		},
		{
			name:   "shExpMatch multi-route PROXY + DIRECT",
			rawURL: "https://api.github.com/user/repos",
			host:   "api.github.com",
			expected: []PACRoute{
				{Type: "PROXY", Address: "127.0.0.1:7890"},
				{Type: "DIRECT"},
			},
		},
		{
			name:   "SOCKS5 + DIRECT",
			rawURL: "http://duckduckgogg42xjoc72x3sjasowoarfbgcmvfimaftt6twagswzczad.onion/",
			host:   "duckduckgogg42xjoc72x3sjasowoarfbgcmvfimaftt6twagswzczad.onion",
			expected: []PACRoute{
				{Type: "SOCKS5", Address: "127.0.0.1:7891"},
				{Type: "DIRECT"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			routes, err := engine.Resolve(tc.rawURL, tc.host)
			if err != nil {
				t.Fatalf("Resolve failed: %v", err)
			}
			if len(routes) != len(tc.expected) {
				t.Fatalf("expected %d routes, got %d (%+v)", len(tc.expected), len(routes), routes)
			}
			for i := range tc.expected {
				if routes[i] != tc.expected[i] {
					t.Fatalf("route[%d] = %+v, expected %+v", i, routes[i], tc.expected[i])
				}
			}
		})
	}

	// Infinite loop protection test (150ms interrupt)
	loopScript := `
function FindProxyForURL(url, host) {
	if (host === "hang.example.com") {
		while (true) {}
	}
	return "PROXY 127.0.0.1:8888";
}
`
	loopEngine, err := NewPACEngineFromScript(loopScript, "")
	if err != nil {
		t.Fatalf("NewPACEngineFromScript loopScript failed: %v", err)
	}

	start := time.Now()
	_, err = loopEngine.Resolve("http://hang.example.com/", "hang.example.com")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected timeout error for infinite loop PAC, got nil")
	}
	if elapsed > 600*time.Millisecond {
		t.Fatalf("infinite loop took too long to interrupt: %v", elapsed)
	}

	// Verify subsequent calls on the same engine still succeed cleanly after interrupt
	routes, err := loopEngine.Resolve("http://ok.example.com/", "ok.example.com")
	if err != nil {
		t.Fatalf("expected clean recovery after interrupt, got error: %v", err)
	}
	if len(routes) != 1 || routes[0] != (PACRoute{Type: "PROXY", Address: "127.0.0.1:8888"}) {
		t.Fatalf("unexpected route after recovery: %+v", routes)
	}
}

func TestPACEngineTimeDateAndDNSHelpers(t *testing.T) {
	script := `
function FindProxyForURL(url, host) {
	if (host === "dns.check") {
		var myip = myIpAddress();
		var lo = dnsResolve("localhost");
		var ok = isResolvable("localhost");
		var bad = isResolvable("nonexistent.invalid.test.local");
		if (myip && lo && ok && !bad) {
			return "DIRECT";
		}
		return "PROXY 127.0.0.1:9999";
	}
	if (host === "time.check") {
		var w = weekdayRange("SUN", "SAT");
		var d = dateRange(1, "JAN", 2000, 31, "DEC", 2099, "GMT");
		var tm = timeRange(0, 0, 0, 23, 59, 59, "GMT");
		if (w && d && tm) {
			return "DIRECT";
		}
		return "PROXY 127.0.0.1:9999";
	}
	return "DIRECT";
}
`
	engine, err := NewPACEngineFromScript(script, "")
	if err != nil {
		t.Fatalf("NewPACEngineFromScript failed: %v", err)
	}

	routes, err := engine.Resolve("http://dns.check/", "dns.check")
	if err != nil {
		t.Fatalf("dns.check failed: %v", err)
	}
	if len(routes) != 1 || routes[0].Type != "DIRECT" {
		t.Fatalf("dns helper check returned unexpected routes: %+v", routes)
	}

	routes, err = engine.Resolve("http://time.check/", "time.check")
	if err != nil {
		t.Fatalf("time.check failed: %v", err)
	}
	if len(routes) != 1 || routes[0].Type != "DIRECT" {
		t.Fatalf("time/date helper check returned unexpected routes: %+v", routes)
	}
}

func TestPACEngineLRUCacheAndConcurrency(t *testing.T) {
	var evalCount atomic.Int64
	script := `
var counter = 0;
function FindProxyForURL(url, host) {
	counter++;
	return "PROXY 127.0.0.1:7890";
}
`
	engine, err := NewPACEngineFromScript(script, "")
	if err != nil {
		t.Fatalf("NewPACEngineFromScript failed: %v", err)
	}

	// Fill 512 entries: host-0 .. host-511
	for i := 0; i < 512; i++ {
		h := fmt.Sprintf("host-%d.example.com", i)
		if _, err := engine.Resolve("https://"+h+"/", h); err != nil {
			t.Fatalf("Resolve %d failed: %v", i, err)
		}
	}

	// Hit host-0 so it becomes MRU, making host-1 the LRU entry
	if _, err := engine.Resolve("https://host-0.example.com/", "host-0.example.com"); err != nil {
		t.Fatalf("Resolve host-0 failed: %v", err)
	}

	// Insert host-512 -> should evict host-1
	if _, err := engine.Resolve("https://host-512.example.com/", "host-512.example.com"); err != nil {
		t.Fatalf("Resolve host-512 failed: %v", err)
	}

	// Read JS counter before checking host-0 (cached) vs host-1 (evicted)
	readCounter := func() int64 {
		engine.mu.Lock()
		defer engine.mu.Unlock()
		return engine.vm.Get("counter").ToInteger()
	}

	before := readCounter()
	if before != 513 {
		t.Fatalf("expected 513 JS evaluations, got %d", before)
	}

	// host-0 should still be cached (counter stays 513)
	if _, err := engine.Resolve("https://host-0.example.com/", "host-0.example.com"); err != nil {
		t.Fatalf("Resolve host-0 failed: %v", err)
	}
	if got := readCounter(); got != 513 {
		t.Fatalf("expected host-0 to be cached (counter=513), got %d", got)
	}

	// host-1 was evicted (counter increments to 514)
	if _, err := engine.Resolve("https://host-1.example.com/", "host-1.example.com"); err != nil {
		t.Fatalf("Resolve host-1 failed: %v", err)
	}
	if got := readCounter(); got != 514 {
		t.Fatalf("expected host-1 to be evicted (counter=514), got %d", got)
	}

	// Concurrent execution safety test
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				h := fmt.Sprintf("conc-%d-%d.example.com", id, j)
				routes, err := engine.Resolve("https://"+h+"/", h)
				if err != nil {
					evalCount.Add(1)
					return
				}
				if len(routes) != 1 || routes[0].Address != "127.0.0.1:7890" {
					evalCount.Add(1)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	if evalCount.Load() != 0 {
		t.Fatalf("concurrent Resolve failures: %d", evalCount.Load())
	}
}

func TestPACEngineFromURL(t *testing.T) {
	// Set a broken HTTP_PROXY env var to verify NewPACEngineFromURL uses Proxy: nil (direct client).
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.pac":
			w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
			_, _ = w.Write([]byte(`function FindProxyForURL(url, host) { return "PROXY 127.0.0.1:7890"; }`))
		case "/big.pac":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Repeat(" ", (2<<20)+1024)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	engine, err := NewPACEngineFromURL(context.Background(), srv.URL+"/ok.pac")
	if err != nil {
		t.Fatalf("NewPACEngineFromURL failed: %v", err)
	}
	if engine.SourceURL() != srv.URL+"/ok.pac" {
		t.Fatalf("unexpected SourceURL: %q", engine.SourceURL())
	}
	routes, err := engine.Resolve("https://example.com/", "example.com")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(routes) != 1 || routes[0] != (PACRoute{Type: "PROXY", Address: "127.0.0.1:7890"}) {
		t.Fatalf("unexpected routes: %+v", routes)
	}

	if _, err := NewPACEngineFromURL(context.Background(), srv.URL+"/missing.pac"); err == nil {
		t.Fatalf("expected error on 404 PAC URL")
	}

	if _, err := NewPACEngineFromURL(context.Background(), srv.URL+"/big.pac"); err == nil {
		t.Fatalf("expected error when PAC body exceeds 2MB cap")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewPACEngineFromURL(canceledCtx, srv.URL+"/ok.pac"); err == nil {
		t.Fatalf("expected error on canceled context")
	}
}

func TestPACEngineInvalidScriptsAndDirectives(t *testing.T) {
	if _, err := NewPACEngineFromScript(`function broken( {`, ""); err == nil {
		t.Fatalf("expected syntax error")
	}
	if _, err := NewPACEngineFromScript(`var x = 1;`, ""); err == nil {
		t.Fatalf("expected error when FindProxyForURL is missing")
	}
	if _, err := NewPACEngineFromScript(`while(true){}`, ""); err == nil {
		t.Fatalf("expected timeout error on top-level infinite loop")
	}

	badReturnEngine, err := NewPACEngineFromScript(`function FindProxyForURL(u, h) { return "UNKNOWN 1.2.3.4:80"; }`, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := badReturnEngine.Resolve("http://example.com/", "example.com"); err == nil {
		t.Fatalf("expected error on unknown PAC directive")
	}

	emptyReturnEngine, err := NewPACEngineFromScript(`function FindProxyForURL(u, h) { return ""; }`, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := emptyReturnEngine.Resolve("http://example.com/", "example.com"); err == nil {
		t.Fatalf("expected error on empty PAC return string")
	}
}

func TestPACEnginePerResolveDNSCache(t *testing.T) {
	script := `
function FindProxyForURL(url, host) {
	if (isInNet(host, "10.0.0.0", "255.0.0.0") ||
		isInNet(host, "172.16.0.0", "255.240.0.0") ||
		isInNet(host, "192.168.0.0", "255.255.0.0") ||
		isInNet(host, "127.0.0.0", "255.0.0.0")) {
		return "PROXY 127.0.0.1:7890";
	}
	if (isResolvable(host) && dnsResolve(host) !== "") {
		return "PROXY 127.0.0.1:7891";
	}
	return "DIRECT";
}
`
	engine, err := NewPACEngineFromScript(script, "")
	if err != nil {
		t.Fatalf("NewPACEngineFromScript failed: %v", err)
	}

	var slowCalls atomic.Int64
	engine.dnsLookup = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		if host == "unresolvable.corp.internal" {
			slowCalls.Add(1)
			// 45ms per call: 6 uncached calls would take 270ms (>150ms eval timeout),
			// whereas a single cached lookup finishes cleanly within the budget.
			select {
			case <-time.After(45 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return nil, errors.New("no such host")
		}
		if host == "svc.corp.internal" {
			slowCalls.Add(1)
			return []net.IPAddr{{IP: net.ParseIP("192.168.10.5")}}, nil
		}
		return nil, errors.New("unexpected host")
	}

	routes, err := engine.Resolve("https://unresolvable.corp.internal/a", "unresolvable.corp.internal")
	if err != nil {
		t.Fatalf("expected chained isInNet on unresolvable host to fall through without timeout, got: %v", err)
	}
	if len(routes) != 1 || routes[0].Type != "DIRECT" {
		t.Fatalf("expected DIRECT fallback, got %+v", routes)
	}
	if got := slowCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 DNS lookup for chained isInNet/isResolvable/dnsResolve calls, got %d", got)
	}

	// Resolvable host across chained isInNet calls should also invoke dnsLookup once.
	routes, err = engine.Resolve("https://svc.corp.internal/1", "svc.corp.internal")
	if err != nil {
		t.Fatalf("Resolve svc.corp.internal failed: %v", err)
	}
	if len(routes) != 1 || routes[0] != (PACRoute{Type: "PROXY", Address: "127.0.0.1:7890"}) {
		t.Fatalf("expected PROXY 127.0.0.1:7890, got %+v", routes)
	}
	if got := slowCalls.Load(); got != 2 {
		t.Fatalf("expected cumulative DNS lookups to be 2, got %d", got)
	}

	// A separate Resolve invocation with a new URL (missing the route LRU cache) should resolve freshly.
	routes, err = engine.Resolve("https://svc.corp.internal/2", "svc.corp.internal")
	if err != nil {
		t.Fatalf("Resolve svc.corp.internal/2 failed: %v", err)
	}
	if len(routes) != 1 || routes[0] != (PACRoute{Type: "PROXY", Address: "127.0.0.1:7890"}) {
		t.Fatalf("expected PROXY 127.0.0.1:7890, got %+v", routes)
	}
	if got := slowCalls.Load(); got != 3 {
		t.Fatalf("expected cumulative DNS lookups to be 3 on new Resolve call, got %d", got)
	}
}
