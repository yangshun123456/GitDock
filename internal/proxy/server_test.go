package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestProxyServerEndToEnd(t *testing.T) {
	dir := t.TempDir()
	ca, err := NewCAManager(dir)
	if err != nil {
		t.Fatalf("NewCAManager: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	caPEM, err := ca.CertPEM()
	if err != nil {
		t.Fatalf("CertPEM: %v", err)
	}
	caPool := x509.NewCertPool()
	caPool.AppendCertsFromPEM(caPEM)

	// Upstream HTTP server (also serves 3MB blob, SSE stream, and WebSocket).
	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/hello":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"msg":"from-upstream"}`))
		case "/no-content":
			w.WriteHeader(http.StatusNoContent)
		case "/head-check":
			w.Header().Set("Content-Length", "1234")
			w.WriteHeader(http.StatusOK)
		case "/upload-big":
			n, _ := io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprintf(w, "received:%d", n)
		case "/big":
			w.Header().Set("Content-Type", "application/octet-stream")
			// Chunked response (> 2MB, no Content-Length set)
			chunk := bytes.Repeat([]byte("Z"), 64*1024)
			for i := 0; i < 48; i++ { // 3MB
				_, _ = w.Write(chunk)
			}
		case "/sse":
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: event-1\n\n"))
			if fl != nil {
				fl.Flush()
			}
			_, _ = w.Write([]byte("data: event-2\n\n"))
			if fl != nil {
				fl.Flush()
			}
		case "/ws":
			c, err := wsUpgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			mt, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			_ = c.WriteMessage(mt, append([]byte("echo:"), msg...))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upHTTP.Close()

	// Upstream HTTPS server.
	upHTTPS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tls":"ok"}`))
	}))
	defer upHTTPS.Close()

	cfg := DefaultConfig()
	cfg.VerifyUpstreamTLS = false // allow httptest self-signed upstream
	cfg.HttpsDecryptEnabled = true
	cfg.HttpsDecryptMode = HttpsDecryptAllExceptBlacklist
	cfg.MaxBodyBytes = DefaultMaxBodyBytes // 2MB

	// Rules: Map Remote from http://mapped.local/api/* -> upHTTP/api/*, plus Response Rewrite on original URL,
	// plus Response Body Rewrite on /big and /sse to verify Review Focus #4 fallback.
	cfg.RuleGroups = []RuleGroup{
		{
			ID:      "g1",
			Name:    "E2E",
			Enabled: true,
			Rules: []Rule{
				{
					ID:           "r-mr",
					Name:         "MapRemoteAPI",
					Enabled:      true,
					Type:         RuleTypeMapRemote,
					MatchType:    MatchTypeWildcard,
					Pattern:      "http://mapped.local/api/*",
					TargetURL:    upHTTP.URL + "/api",
					PreservePath: true,
				},
				{
					ID:        "r-rw-orig",
					Name:      "RewriteOrigURL",
					Enabled:   true,
					Type:      RuleTypeRewriteResponse,
					MatchType: MatchTypeWildcard,
					Pattern:   "http://mapped.local/api/*",
					BodyMod: BodyMod{
						Mode:    "string_replace",
						Find:    "from-upstream",
						Replace: "rewritten-ok",
					},
				},
				{
					ID:        "r-rw-big",
					Name:      "RewriteBig",
					Enabled:   true,
					Type:      RuleTypeRewriteResponse,
					MatchType: MatchTypeWildcard,
					Pattern:   upHTTP.URL + "/big*",
					BodyMod:   BodyMod{Mode: "string_replace", Find: "Z", Replace: "X"},
				},
				{
					ID:        "r-rw-sse",
					Name:      "RewriteSSE",
					Enabled:   true,
					Type:      RuleTypeRewriteResponse,
					MatchType: MatchTypeWildcard,
					Pattern:   upHTTP.URL + "/sse*",
					BodyMod:   BodyMod{Mode: "string_replace", Find: "event-1", Replace: "changed"},
				},
				{
					ID:           "r-ws-mr",
					Name:         "MapRemoteWS",
					Enabled:      true,
					Type:         RuleTypeMapRemote,
					MatchType:    MatchTypeWildcard,
					Pattern:      "ws://prod-ws.local/ws*",
					TargetURL:    strings.Replace(upHTTP.URL, "http://", "ws://", 1) + "/ws",
					PreservePath: false,
				},
				{
					ID:        "r-req-big",
					Name:      "RewriteBigReq",
					Enabled:   true,
					Type:      RuleTypeRewriteRequest,
					MatchType: MatchTypeWildcard,
					Pattern:   upHTTP.URL + "/upload-big*",
					BodyMod:   BodyMod{Mode: "replace_all", Content: "small"},
				},
			},
		},
	}

	store := NewSessionStore(100)
	rules := NewRuleEngine(cfg.RuleGroups)
	bm := NewBreakpointManager(120, nil, nil)
	srv := NewServer(ServerDeps{
		CA:          ca,
		Store:       store,
		Rules:       rules,
		Breakpoints: bm,
		Config:      cfg,
	})
	port, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("srv.Start: %v", err)
	}
	defer srv.Stop(context.Background())

	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: caPool},
		},
		Timeout: 10 * time.Second,
	}

	// 1. HTTP MITM + Map Remote + Response Rewrite on original URL.
	resp, err := client.Get("http://mapped.local/api/hello")
	if err != nil {
		t.Fatalf("GET mapped.local: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `{"msg":"rewritten-ok"}` {
		t.Fatalf("expected rewritten body, got %q", string(body))
	}

	// 2. HTTPS MITM capture (client trusts GitDock Root CA, NOT upHTTPS cert).
	resp, err = client.Get(upHTTPS.URL + "/secure")
	if err != nil {
		t.Fatalf("GET https MITM: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `{"tls":"ok"}` {
		t.Fatalf("unexpected HTTPS MITM body: %q", string(body))
	}

	// 3. HTTPS blacklist tunnel passthrough (client trusts upHTTPS cert, NOT GitDock Root CA).
	upHTTPSURL, _ := url.Parse(upHTTPS.URL)
	cfg.HttpsBlacklist = append(cfg.HttpsBlacklist, upHTTPSURL.Hostname())
	srv.UpdateConfig(cfg)
	tunnelClient := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		Timeout: 5 * time.Second,
	}
	resp, err = tunnelClient.Get(upHTTPS.URL + "/tunneled")
	if err != nil {
		t.Fatalf("GET tunneled HTTPS: %v", err)
	}
	peerCN := ""
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		peerCN = resp.TLS.PeerCertificates[0].Issuer.CommonName
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if peerCN == "GitDock Proxy Root CA" {
		t.Fatalf("expected tunneled cert from upstream, got MITM Root CA")
	}

	// 4a. [Review Focus #4] >2MB chunked response hitting Body Rewrite must stream full 3MB & mark skippedRules.
	resp, err = client.Get(upHTTP.URL + "/big")
	if err != nil {
		t.Fatalf("GET /big: %v", err)
	}
	bigBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(bigBytes) != 3*1024*1024 {
		t.Fatalf("expected full 3MB streamed to client, got %d bytes", len(bigBytes))
	}

	// 4b. [Review Focus #4] SSE stream hitting Body Rewrite must stream unmodified & mark skippedRules.
	resp, err = client.Get(upHTTP.URL + "/sse")
	if err != nil {
		t.Fatalf("GET /sse: %v", err)
	}
	sseBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(sseBytes), "data: event-1") || !strings.Contains(string(sseBytes), "data: event-2") {
		t.Fatalf("unexpected SSE output: %q", string(sseBytes))
	}

	// Verify /big and /sse entries in store have skippedRules & truncation metadata.
	var foundBig, foundSSE bool
	for _, sm := range store.ListSummaries() {
		d, ok := store.GetDetail(sm.ID)
		if !ok {
			continue
		}
		if strings.HasSuffix(d.Path, "/big") {
			foundBig = true
			if !d.BodyTruncated || len(d.SkippedRules) == 0 {
				t.Fatalf("expected /big BodyTruncated=true and non-empty SkippedRules, got trunc=%v skipped=%+v", d.BodyTruncated, d.SkippedRules)
			}
		}
		if strings.HasSuffix(d.Path, "/sse") {
			foundSSE = true
			if len(d.SkippedRules) == 0 {
				t.Fatalf("expected /sse non-empty SkippedRules, got empty")
			}
		}
	}
	if !foundBig || !foundSSE {
		t.Fatalf("missing store entries: foundBig=%v foundSSE=%v", foundBig, foundSSE)
	}

	// 5. WebSocket handshake with Map Remote + bidirectional frame capture.
	wsDialer := &websocket.Dialer{
		Proxy:            http.ProxyURL(proxyURL),
		HandshakeTimeout: 5 * time.Second,
	}
	wsConn, _, err := wsDialer.Dial("ws://prod-ws.local/ws", nil)
	if err != nil {
		t.Fatalf("WS dial via proxy: %v", err)
	}
	if err := wsConn.WriteMessage(websocket.TextMessage, []byte("ping-gitdock")); err != nil {
		t.Fatalf("WS write: %v", err)
	}
	_, reply, err := wsConn.ReadMessage()
	if err != nil {
		t.Fatalf("WS read: %v", err)
	}
	if string(reply) != "echo:ping-gitdock" {
		t.Fatalf("unexpected WS reply: %q", string(reply))
	}
	_ = wsConn.Close()
	time.Sleep(50 * time.Millisecond)

	foundWS := false
	for _, sm := range store.ListSummaries() {
		if sm.IsWebSocket {
			d, _ := store.GetDetail(sm.ID)
			if len(d.WSFrames) >= 2 {
				foundWS = true
			}
		}
	}
	if !foundWS {
		t.Fatalf("expected captured WebSocket entry with >= 2 frames")
	}

	// 6. Built-in /setup HTML and /cert PEM endpoints.
	directClient := &http.Client{Timeout: 5 * time.Second}
	setupResp, err := directClient.Get(fmt.Sprintf("http://127.0.0.1:%d/setup", port))
	if err != nil {
		t.Fatalf("GET /setup: %v", err)
	}
	setupHTML, _ := io.ReadAll(setupResp.Body)
	setupResp.Body.Close()
	if setupResp.StatusCode != 200 || !strings.Contains(string(setupHTML), "GitDock 手机抓包协同") {
		t.Fatalf("unexpected /setup response: status=%d", setupResp.StatusCode)
	}

	certResp, err := directClient.Get(fmt.Sprintf("http://127.0.0.1:%d/cert", port))
	if err != nil {
		t.Fatalf("GET /cert: %v", err)
	}
	certBody, _ := io.ReadAll(certResp.Body)
	certResp.Body.Close()
	if certResp.StatusCode != 200 || !strings.Contains(string(certBody), "BEGIN CERTIFICATE") {
		t.Fatalf("unexpected /cert response: status=%d", certResp.StatusCode)
	}

	// 7. Direct /favicon.ico to proxy port must return 404 immediately (no infinite self-proxy recursion).
	favResp, err := directClient.Get(fmt.Sprintf("http://127.0.0.1:%d/favicon.ico", port))
	if err != nil {
		t.Fatalf("GET /favicon.ico: %v", err)
	}
	favResp.Body.Close()
	if favResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for /favicon.ico on proxy port, got %d", favResp.StatusCode)
	}

	// 8. 204 No Content must omit Content-Length; HEAD must preserve upstream Content-Length.
	ncResp, err := client.Get(upHTTP.URL + "/no-content")
	if err != nil {
		t.Fatalf("GET /no-content: %v", err)
	}
	ncResp.Body.Close()
	if ncResp.StatusCode != http.StatusNoContent || ncResp.Header.Get("Content-Length") != "" {
		t.Fatalf("unexpected 204 response: status=%d cl=%q", ncResp.StatusCode, ncResp.Header.Get("Content-Length"))
	}
	headResp, err := client.Head(upHTTP.URL + "/head-check")
	if err != nil {
		t.Fatalf("HEAD /head-check: %v", err)
	}
	headResp.Body.Close()
	if headResp.Header.Get("Content-Length") != "1234" {
		t.Fatalf("expected HEAD Content-Length=1234 preserved, got %q", headResp.Header.Get("Content-Length"))
	}

	// 9. >2MB request body hitting Request Body Rewrite must stream full 3MB unmodified & record skipped rule.
	bigUpload := bytes.Repeat([]byte("U"), 3*1024*1024)
	upResp, err := client.Post(upHTTP.URL+"/upload-big", "application/octet-stream", bytes.NewReader(bigUpload))
	if err != nil {
		t.Fatalf("POST /upload-big: %v", err)
	}
	upBody, _ := io.ReadAll(upResp.Body)
	upResp.Body.Close()
	if string(upBody) != fmt.Sprintf("received:%d", len(bigUpload)) {
		t.Fatalf("expected upstream to receive full 3MB upload, got %q", string(upBody))
	}
}
