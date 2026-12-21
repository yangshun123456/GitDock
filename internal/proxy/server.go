package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	xproxy "golang.org/x/net/proxy"
)

// ServerDeps bundles all collaborating components required by the proxy server.
type ServerDeps struct {
	CA          *CAManager
	Store       *SessionStore
	Rules       *RuleEngine
	Breakpoints *BreakpointManager
	Config      ProxyConfig
	OnEntry     func(EntrySummary)
	OnWSFrame   func(entryID string, frame WSFrame)
}

// Server is the pure-Go HTTP/HTTPS MITM and WebSocket proxy server.
type Server struct {
	ca           *CAManager
	store        *SessionStore
	rules        *RuleEngine
	breakpoints  *BreakpointManager
	procResolver *ProcessResolver
	onEntry      func(EntrySummary)
	onWSFrame    func(entryID string, frame WSFrame)

	mu            sync.RWMutex
	cfg           ProxyConfig
	autoUpstream  DetectedUpstream
	pacEngine     *PACEngine
	ln            net.Listener
	httpSrv       *http.Server
	actualPort    int
	srvCtx        context.Context
	srvCancel     context.CancelFunc
	activeConns   map[net.Conn]struct{}
	directTr      *http.Transport
	directSkipTLS *http.Transport
}

// NewServer constructs a proxy Server from dependencies.
func NewServer(deps ServerDeps) *Server {
	cfg := deps.Config
	NormalizeConfig(&cfg)
	cfg.AllowLAN = deps.Config.AllowLAN
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		ca:            deps.CA,
		store:         deps.Store,
		rules:         deps.Rules,
		breakpoints:   deps.Breakpoints,
		procResolver:  NewProcessResolver(),
		onEntry:       deps.OnEntry,
		onWSFrame:     deps.OnWSFrame,
		cfg:           cfg,
		srvCtx:        ctx,
		srvCancel:     cancel,
		activeConns:   make(map[net.Conn]struct{}),
		directTr:      newBaseTransport(&tls.Config{InsecureSkipVerify: false}),
		directSkipTLS: newBaseTransport(&tls.Config{InsecureSkipVerify: true}),
	}
}

func newBaseTransport(tlsCfg *tls.Config) *http.Transport {
	return &http.Transport{
		TLSClientConfig:       tlsCfg,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true, // preserve raw Content-Encoding for inspection and controlled rewrite
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	}
}

func (s *Server) lifecycleContext() context.Context {
	s.mu.RLock()
	ctx := s.srvCtx
	s.mu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *Server) trackConn(c net.Conn) {
	if c == nil {
		return
	}
	s.mu.Lock()
	s.activeConns[c] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrackConn(c net.Conn) {
	if c == nil {
		return
	}
	s.mu.Lock()
	delete(s.activeConns, c)
	s.mu.Unlock()
}

// UpdateConfig hot-reloads proxy runtime configuration.
func (s *Server) UpdateConfig(cfg ProxyConfig) {
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
}

// SetAutoUpstream configures the auto-detected upstream proxy or PAC engine.
func (s *Server) SetAutoUpstream(up DetectedUpstream, pac *PACEngine) {
	s.mu.Lock()
	s.autoUpstream = up
	s.pacEngine = pac
	s.mu.Unlock()
}

// Start binds listenAddr (e.g. "127.0.0.1:8899" or "0.0.0.0:0") and begins serving proxy traffic.
func (s *Server) Start(listenAddr string) (int, error) {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 30 * time.Second,
	}

	s.mu.Lock()
	if s.srvCancel != nil {
		s.srvCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.srvCtx = ctx
	s.srvCancel = cancel
	s.ln = ln
	s.httpSrv = srv
	s.actualPort = port
	s.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return port, nil
}

// Stop gracefully shuts down the listener, closes active hijacked connections, and releases pending breakpoints.
func (s *Server) Stop(ctx context.Context) error {
	if s.breakpoints != nil {
		s.breakpoints.ReleaseAll()
	}
	s.mu.Lock()
	srv := s.httpSrv
	s.httpSrv = nil
	s.ln = nil
	s.actualPort = 0
	if s.srvCancel != nil {
		s.srvCancel()
	}
	conns := make([]net.Conn, 0, len(s.activeConns))
	for c := range s.activeConns {
		conns = append(conns, c)
		delete(s.activeConns, c)
	}
	s.mu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
	if s.directTr != nil {
		s.directTr.CloseIdleConnections()
	}
	if s.directSkipTLS != nil {
		s.directSkipTLS.CloseIdleConnections()
	}
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (s *Server) snapshotConfig() (ProxyConfig, DetectedUpstream, *PACEngine, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg, s.autoUpstream, s.pacEngine, s.actualPort
}

func (s *Server) emitEntry(summary EntrySummary) {
	if s.onEntry != nil {
		s.onEntry(summary)
	}
}

func (s *Server) emitWSFrame(entryID string, frame WSFrame) {
	if s.onWSFrame != nil {
		s.onWSFrame(entryID, frame)
	}
}

// ServeHTTP dispatches CONNECT tunnels, built-in mobile setup/cert endpoints, WebSocket upgrades, and HTTP requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		s.handleConnect(w, r)
		return
	}

	_, _, _, port := s.snapshotConfig()
	if s.isDirectOrSelfTarget(r, port) {
		switch r.URL.Path {
		case "/cert", "/ca.crt":
			serveCertDownload(w, s.ca)
			return
		case "/", "/setup":
			serveSetupPage(w, r, port)
			return
		default:
			// Block non-setup direct requests (e.g. /favicon.ico) and self-proxy recursion.
			http.NotFound(w, r)
			return
		}
	}

	cfg, _, _, selfPort := s.snapshotConfig()
	appInfo := s.resolveClientApp(r.RemoteAddr, selfPort)
	if !s.shouldCaptureApp(cfg, appInfo) {
		s.forwardPlainHTTPBypass(w, r)
		return
	}

	if isWebSocketUpgrade(r) {
		s.handleWebSocket(w, r, false, r.RemoteAddr, appInfo)
		return
	}

	s.handleHTTPExchange(w, withClientAppInfo(r, appInfo), false, r.RemoteAddr)
}

type clientAppCtxKey struct{}

func withClientAppInfo(r *http.Request, info AppInfo) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), clientAppCtxKey{}, info))
}

func clientAppInfoFromRequest(r *http.Request) (AppInfo, bool) {
	if r == nil {
		return AppInfo{}, false
	}
	v, ok := r.Context().Value(clientAppCtxKey{}).(AppInfo)
	return v, ok
}

func (s *Server) resolveClientApp(remoteAddr string, listenPort int) AppInfo {
	if s.procResolver == nil {
		return AppInfo{Name: "本机应用"}
	}
	return s.procResolver.ResolveRemoteAddr(remoteAddr, listenPort)
}

func (s *Server) shouldCaptureApp(cfg ProxyConfig, appInfo AppInfo) bool {
	if cfg.AppFilterMode != AppFilterModeSelectedOnly || len(cfg.SelectedApps) == 0 {
		return true
	}
	return AppMatchesSelection(appInfo.Name, cfg.SelectedApps)
}

func (s *Server) forwardPlainHTTPBypass(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	origURL := buildOriginalURL(r, "http")
	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, origURL, r.Body)
	if err != nil {
		http.Error(w, "invalid target url", http.StatusBadGateway)
		return
	}
	outReq.Header = r.Header.Clone()
	removeHopByHopHeaders(outReq.Header)
	outReq.ContentLength = r.ContentLength

	tr, _, closeTr := s.selectUpstreamTransport(outReq.URL)
	if closeTr {
		defer tr.CloseIdleConnections()
	}
	resp, err := tr.RoundTrip(outReq)
	if err != nil {
		http.Error(w, "Upstream request failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	resHeaders := resp.Header.Clone()
	removeHopByHopHeaders(resHeaders)
	copyHeaderToWriter(w.Header(), resHeaders)
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		_, _ = io.Copy(w, resp.Body)
	}
}

func (s *Server) isDirectOrSelfTarget(r *http.Request, port int) bool {
	// Origin-form request sent directly to the proxy listener (e.g. browser visiting /setup or /favicon.ico).
	if r.URL.Host == "" {
		return true
	}
	hostLower := strings.ToLower(strings.TrimSpace(r.URL.Hostname()))
	if hostLower == "gitdock.proxy" {
		return true
	}
	if port > 0 && isSelfProxyAddr(r.URL.Host, port) {
		return true
	}
	reqPort := r.URL.Port()
	if port > 0 && reqPort == strconv.Itoa(port) && isLocalInterfaceIP(hostLower) {
		return true
	}
	return false
}

func isLocalInterfaceIP(ipStr string) bool {
	for _, lan := range ListLanIPv4s() {
		if lan == ipStr {
			return true
		}
	}
	return false
}

func (s *Server) shouldDecryptHost(cfg ProxyConfig, host string) bool {
	if !cfg.HttpsDecryptEnabled {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if cfg.HttpsDecryptMode == HttpsDecryptWhitelistOnly {
		for _, pat := range cfg.HttpsWhitelist {
			if WildcardMatch(strings.ToLower(pat), h) {
				return true
			}
		}
		return false
	}
	// Default: all_except_blacklist
	for _, pat := range cfg.HttpsBlacklist {
		if WildcardMatch(strings.ToLower(pat), h) {
			return false
		}
	}
	return true
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, _, err := hj.Hijack()
	if err != nil {
		return
	}

	s.trackConn(clientConn)
	defer s.untrackConn(clientConn)

	targetAddr := r.Host
	if _, _, splitErr := net.SplitHostPort(targetAddr); splitErr != nil {
		targetAddr = net.JoinHostPort(strings.Trim(targetAddr, "[]"), "443")
	}
	targetHost, _, _ := net.SplitHostPort(targetAddr)
	if targetHost == "" {
		targetHost = r.Host
	}

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = clientConn.Close()
		return
	}

	cfg, _, _, selfPort := s.snapshotConfig()
	if selfPort > 0 && (isSelfProxyAddr(targetAddr, selfPort) || (strings.HasSuffix(targetAddr, ":"+strconv.Itoa(selfPort)) && isLocalInterfaceIP(targetHost))) {
		_ = clientConn.Close()
		return
	}
	appInfo := s.resolveClientApp(r.RemoteAddr, selfPort)
	if !s.shouldCaptureApp(cfg, appInfo) {
		// Unselected application: pure silent TCP tunnel (no MITM, no capture noise).
		s.handleTunnel(clientConn, targetAddr, targetHost, r.RemoteAddr, appInfo, true)
		return
	}
	if !s.shouldDecryptHost(cfg, targetHost) {
		s.handleTunnel(clientConn, targetAddr, targetHost, r.RemoteAddr, appInfo, false)
		return
	}

	// Peek the first byte after CONNECT to distinguish TLS ClientHello (0x16) from plain HTTP/WS over CONNECT.
	br := bufio.NewReader(clientConn)
	_ = clientConn.SetReadDeadline(time.Now().Add(15 * time.Second))
	firstByte, peekErr := br.Peek(1)
	_ = clientConn.SetReadDeadline(time.Time{})
	if peekErr != nil {
		_ = clientConn.Close()
		return
	}
	if firstByte[0] != 0x16 {
		s.serveConnLoop(clientConn, br, targetAddr, r.RemoteAddr, false, appInfo)
		return
	}

	wrappedConn := &bufferedConn{Conn: clientConn, br: br}
	s.handleMITM(wrappedConn, targetAddr, targetHost, r.RemoteAddr, appInfo)
}

func (s *Server) handleTunnel(clientConn net.Conn, targetAddr, targetHost, clientAddr string, appInfo AppInfo, silent bool) {
	defer clientConn.Close()
	started := time.Now()
	entryID := uuid.NewString()

	upConn, err := s.dialUpstream(context.Background(), "tcp", targetAddr, "https://"+targetAddr)
	if err != nil {
		if !silent {
			summary := s.store.Add(EntryDetail{
				ID:           entryID,
				Method:       http.MethodConnect,
				Scheme:       "https",
				Host:         targetHost,
				Path:         "/",
				URL:          "https://" + targetAddr,
				Status:       http.StatusBadGateway,
				DurationMs:   time.Since(started).Milliseconds(),
				StartedAt:    started.UnixMilli(),
				Protocol:     "TUNNEL",
				IsTunnel:     true,
				HasError:     true,
				ErrorMessage: err.Error(),
				ClientAddr:   clientAddr,
				AppName:      appInfo.Name,
				ProcessPID:   appInfo.PID,
			})
			s.emitEntry(summary)
		}
		return
	}
	defer upConn.Close()

	cfg, _, _, _ := s.snapshotConfig()
	downKbps, upKbps, latMs, jitterMs := 0, 0, 0, 0
	if !silent && ThrottleMatchesHost(cfg.Throttle, targetHost) {
		downKbps, upKbps, latMs, jitterMs = ResolveThrottleProfile(cfg.Throttle)
	}
	effLat := ComputeJitteredLatency(latMs, jitterMs)

	var reqBytes, resBytes int64
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n, _ := io.Copy(upConn, WrapThrottledReader(clientConn, upKbps, effLat))
		reqBytes = n
		if tc, ok := upConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		n, _ := io.Copy(WrapThrottledWriter(clientConn, downKbps, effLat), upConn)
		resBytes = n
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()

	if !silent {
		summary := s.store.Add(EntryDetail{
			ID:         entryID,
			Method:     http.MethodConnect,
			Scheme:     "https",
			Host:       targetHost,
			Path:       "/",
			URL:        "https://" + targetAddr,
			Status:     http.StatusOK,
			StatusText: "200 Tunnel",
			ReqSize:    reqBytes,
			ResSize:    resBytes,
			DurationMs: time.Since(started).Milliseconds(),
			StartedAt:  started.UnixMilli(),
			Protocol:   "TUNNEL",
			IsTunnel:   true,
			ClientAddr: clientAddr,
			AppName:    appInfo.Name,
			ProcessPID: appInfo.PID,
		})
		s.emitEntry(summary)
	}
}

func (s *Server) handleMITM(clientConn net.Conn, targetAddr, targetHost, clientAddr string, appInfo AppInfo) {
	defer clientConn.Close()

	if s.ca == nil {
		return
	}
	leafCert, err := s.ca.GetCertForHost(targetHost)
	if err != nil {
		return
	}

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{*leafCert},
		NextProtos:   []string{"http/1.1"},
		MinVersion:   tls.VersionTLS12,
	}
	tlsConn := tls.Server(clientConn, tlsCfg)
	hsCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err = tlsConn.HandshakeContext(hsCtx)
	cancel()
	if err != nil {
		// Record TLS client rejection to surface SSL Pinning / untrusted cert diagnostic in UI.
		summary := s.store.Add(EntryDetail{
			ID:                  uuid.NewString(),
			Method:              http.MethodConnect,
			Scheme:              "https",
			Host:                targetHost,
			Path:                "/",
			URL:                 "https://" + targetAddr,
			Status:              0,
			StartedAt:           time.Now().UnixMilli(),
			Protocol:            "TLS",
			IsTunnel:            false,
			HasError:            true,
			ErrorMessage:        "客户端 TLS 握手失败（可能存在 SSL Pinning 或未信任根证书）: " + err.Error(),
			SSLPinningSuspected: true,
			ClientAddr:          clientAddr,
			AppName:             appInfo.Name,
			ProcessPID:          appInfo.PID,
		})
		s.emitEntry(summary)
		return
	}
	defer tlsConn.Close()
	s.serveConnLoop(tlsConn, bufio.NewReader(tlsConn), targetAddr, clientAddr, true, appInfo)
}

func (s *Server) serveConnLoop(conn net.Conn, br *bufio.Reader, targetAddr, clientAddr string, isTLS bool, appInfo AppInfo) {
	defer conn.Close()
	scheme := "http"
	if isTLS {
		scheme = "https"
	}
	for {
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Time{})

		if req.Host == "" {
			req.Host = targetAddr
		}
		req.RemoteAddr = clientAddr
		req.URL.Scheme = scheme
		req.URL.Host = req.Host

		if isWebSocketUpgrade(req) {
			rw := newConnResponseWriter(conn, br, false)
			s.handleWebSocket(rw, req, isTLS, clientAddr, appInfo)
			return
		}

		rw := newConnResponseWriter(conn, br, req.Method == http.MethodHead)
		s.handleHTTPExchange(rw, withClientAppInfo(req, appInfo), isTLS, clientAddr)
		if err := rw.Finish(); err != nil {
			return
		}
		if req.Close || strings.EqualFold(req.Header.Get("Connection"), "close") || rw.closeAfter {
			return
		}
	}
}

type bufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.br.Read(p)
}

func (s *Server) handleHTTPExchange(w http.ResponseWriter, r *http.Request, isTLS bool, clientAddr string) {
	_ = s.handleHTTPExchangeWithID(w, r, isTLS, clientAddr, uuid.NewString())
}

func (s *Server) handleHTTPExchangeWithID(w http.ResponseWriter, r *http.Request, isTLS bool, clientAddr, entryID string) error {
	if entryID == "" {
		entryID = uuid.NewString()
	}
	appInfo, hasApp := clientAppInfoFromRequest(r)
	if !hasApp {
		if clientAddr == "composer" {
			appInfo = AppInfo{Name: "GitDock Composer"}
		} else {
			_, _, _, selfPort := s.snapshotConfig()
			appInfo = s.resolveClientApp(clientAddr, selfPort)
		}
	}
	defer func() {
		if appInfo.Name != "" || appInfo.PID > 0 {
			if updated, ok := s.store.Update(entryID, func(d *EntryDetail) {
				if d.AppName == "" {
					d.AppName = appInfo.Name
				}
				if d.ProcessPID == 0 {
					d.ProcessPID = appInfo.PID
				}
			}); ok {
				s.emitEntry(updated)
			}
		}
	}()
	started := time.Now()
	cfg, _, _, _ := s.snapshotConfig()
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultMaxBodyBytes
	}

	scheme := "http"
	if isTLS {
		scheme = "https"
	}
	origURL := buildOriginalURL(r, scheme)
	origHost := r.Host
	if origHost == "" && r.URL != nil {
		origHost = r.URL.Host
	}
	origHostOnly := stripHostPort(origHost)

	var matchedRules []string
	var skippedRules []SkippedRuleInfo

	// Read request body up to maxBody+1 to detect overflow while keeping full passthrough capability.
	reqHead, reqRest, reqTruncated, reqReadErr := readBodyBounded(r.Body, maxBody)
	if r.Body != nil {
		defer r.Body.Close()
	}
	if reqReadErr != nil {
		http.Error(w, "read request body failed", http.StatusBadRequest)
		return reqReadErr
	}
	reqBodyBytes := reqHead

	// Stage 1: Map Remote (first-match-wins).
	effectiveURLStr := origURL
	mappedURL := ""
	if target, ruleName, ok := s.rules.MatchMapRemote(r.Method, origURL); ok {
		effectiveURLStr = target
		mappedURL = target
		matchedRules = append(matchedRules, ruleName)
	}

	outURL, err := url.Parse(effectiveURLStr)
	if err != nil {
		http.Error(w, "invalid target url: "+err.Error(), http.StatusBadGateway)
		return err
	}

	outMethod := r.Method
	outReqHeaders := r.Header.Clone()
	removeHopByHopHeaders(outReqHeaders)

	// Stage 2: Request Breakpoint.
	if cfg.BreakpointsEnabled && s.breakpoints != nil {
		if bpRule, ok := s.rules.MatchBreakpoint(BreakpointStageRequest, outMethod, origURL); ok {
			if reqTruncated {
				skippedRules = append(skippedRules, SkippedRuleInfo{
					RuleName: bpRule,
					Stage:    BreakpointStageRequest,
					Reason:   "请求体超出 2MB 上限，已自动跳过请求断点",
				})
			} else {
				matchedRules = append(matchedRules, bpRule)
				bpItem := buildBreakpointItem(entryID, BreakpointStageRequest, bpRule, outMethod, outURL.String(), 0, outReqHeaders, reqBodyBytes)
				dec := s.breakpoints.Pause(r.Context(), bpItem)
				if dec.Action == BreakpointActionAbort {
					abortStatus := dec.AbortStatus
					if abortStatus < 100 || abortStatus > 599 {
						abortStatus = http.StatusBadGateway
					}
					abortBody := []byte(dec.AbortBody)
					if len(abortBody) == 0 {
						abortBody = []byte("Aborted by GitDock Breakpoint")
					}
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					w.Header().Set("Content-Length", strconv.Itoa(len(abortBody)))
					w.WriteHeader(abortStatus)
					_, _ = w.Write(abortBody)
					s.recordEntry(entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL,
						abortStatus, fmt.Sprintf("%d Aborted", abortStatus), "HTTP/1.1", clientAddr, "",
						outReqHeaders, reqBodyBytes, int64(len(reqBodyBytes)), reqTruncated,
						w.Header(), abortBody, int64(len(abortBody)), false, matchedRules, skippedRules, true, "请求已被断点中止", false)
					return nil
				}
				if dec.Method != "" {
					outMethod = dec.Method
				}
				if dec.URL != "" {
					if parsed, pErr := url.Parse(dec.URL); pErr == nil {
						outURL = parsed
					}
				}
				if dec.Headers != nil {
					outReqHeaders = kvToHTTPHeader(dec.Headers)
				}
				if dec.BodyModified {
					if dec.BodyBase64 != "" {
						if b, bErr := base64.StdEncoding.DecodeString(dec.BodyBase64); bErr == nil {
							reqBodyBytes = b
						}
					} else {
						reqBodyBytes = []byte(dec.Body)
					}
					outReqHeaders.Set("Content-Length", strconv.Itoa(len(reqBodyBytes)))
				}
			}
		}
	}

	// Throttle profile for client-facing I/O (applies to both local/mock and real upstream responses).
	downKbps, upKbps, latMs, jitterMs := 0, 0, 0, 0
	if ThrottleMatchesHost(cfg.Throttle, origHostOnly) {
		downKbps, upKbps, latMs, jitterMs = ResolveThrottleProfile(cfg.Throttle)
	}
	effLat := ComputeJitteredLatency(latMs, jitterMs)

	// Stage 3: Map Local / Mock (skips upstream if matched).
	if localRes, ruleName, ok := s.rules.MatchLocalOrMock(outMethod, origURL); ok {
		matchedRules = append(matchedRules, ruleName)
		resHeaders := kvToHTTPHeader(localRes.Headers)
		resBody := localRes.Body
		resStatus := localRes.Status

		// Stage 4 (Response Rewrite only)
		st, rwHdr, rwBody, rwMatched, _ := s.rules.ApplyResponseRewrite(origURL, outMethod, resStatus, resHeaders, resBody)
		resStatus, resHeaders, resBody = st, rwHdr, rwBody
		matchedRules = append(matchedRules, rwMatched...)

		// Stage 5 (Response Breakpoint)
		resStatus, resHeaders, resBody, aborted := s.maybeApplyResponseBreakpoint(r.Context(), cfg, entryID, outMethod, origURL, resStatus, resHeaders, resBody, &matchedRules)
		if aborted {
			setResponseLengthHeader(resHeaders, outMethod, resStatus, len(resBody))
			s.writeResponseWithThrottle(w, outMethod, resStatus, resHeaders, resBody, downKbps, effLat)
			s.recordEntry(entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL,
				resStatus, "", "HTTP/1.1", clientAddr, localRes.Source,
				outReqHeaders, reqBodyBytes, int64(len(reqBodyBytes)), reqTruncated,
				resHeaders, resBody, int64(len(resBody)), false, matchedRules, skippedRules, true, "响应已被断点中止", false)
			return nil
		}

		setResponseLengthHeader(resHeaders, outMethod, resStatus, len(resBody))
		s.writeResponseWithThrottle(w, outMethod, resStatus, resHeaders, resBody, downKbps, effLat)
		s.recordEntry(entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL,
			resStatus, http.StatusText(resStatus), "HTTP/1.1", clientAddr, localRes.Source,
			outReqHeaders, reqBodyBytes, int64(len(reqBodyBytes)), reqTruncated,
			resHeaders, resBody, int64(len(resBody)), false, matchedRules, skippedRules, localRes.Error != "", localRes.Error, false)
		return nil
	}

	// Stage 4a: Request Rewrite.
	var bodyReader io.Reader
	var reqTotalSize int64
	if reqTruncated {
		bodyReader = io.MultiReader(bytes.NewReader(reqBodyBytes), reqRest)
		reqTotalSize = r.ContentLength
		if reqTotalSize < int64(len(reqBodyBytes)) {
			reqTotalSize = int64(len(reqBodyBytes))
		}
	} else {
		bodyReader = bytes.NewReader(reqBodyBytes)
		reqTotalSize = int64(len(reqBodyBytes))
	}

	outReq, err := http.NewRequestWithContext(r.Context(), outMethod, outURL.String(), nil)
	if err != nil {
		http.Error(w, "build upstream request failed: "+err.Error(), http.StatusBadGateway)
		return err
	}
	outReq.Header = outReqHeaders

	if !reqTruncated {
		rwReqBody, rwMatched, _ := s.rules.ApplyRequestRewriteWithSkipped(origURL, outReq, reqBodyBytes, false)
		matchedRules = append(matchedRules, rwMatched...)
		reqBodyBytes = rwReqBody
		reqTotalSize = int64(len(reqBodyBytes))
		if len(reqBodyBytes) > 0 {
			outReq.Body = io.NopCloser(WrapThrottledReader(bytes.NewReader(reqBodyBytes), upKbps, 0))
			outReq.ContentLength = reqTotalSize
		}
	} else {
		_, rwMatched, rwSkipped := s.rules.ApplyRequestRewriteWithSkipped(origURL, outReq, nil, true)
		matchedRules = append(matchedRules, rwMatched...)
		skippedRules = append(skippedRules, rwSkipped...)
		outReq.Body = io.NopCloser(WrapThrottledReader(bodyReader, upKbps, 0))
		if r.ContentLength >= 0 {
			outReq.ContentLength = r.ContentLength
		}
	}

	// Execute upstream request.
	tr, upstreamDesc, closeTr := s.selectUpstreamTransport(outReq.URL)
	if closeTr {
		defer tr.CloseIdleConnections()
	}

	resp, err := tr.RoundTrip(outReq)
	if err != nil {
		tlsErr := isUpstreamTLSError(err)
		errMsg := err.Error()
		http.Error(w, "Upstream request failed: "+errMsg, http.StatusBadGateway)
		s.recordEntry(entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL,
			http.StatusBadGateway, "502 Bad Gateway", "HTTP/1.1", clientAddr, upstreamDesc,
			outReq.Header, reqBodyBytes, reqTotalSize, reqTruncated,
			http.Header{}, []byte(errMsg), int64(len(errMsg)), false, matchedRules, skippedRules, true, errMsg, tlsErr)
		return err
	}
	defer resp.Body.Close()

	resHeaders := resp.Header.Clone()
	removeHopByHopHeaders(resHeaders)

	// Check whether response requires streaming passthrough (Review Focus #4).
	ct := resHeaders.Get("Content-Type")
	isStreamingMIME := isStreamingContentType(ct)
	knownOversize := resp.ContentLength > int64(maxBody)

	bodyRuleName, hasBodyRewrite := s.rules.HasResponseBodyRewrite(outMethod, origURL)
	bpResRuleName := ""
	hasResBP := false
	if cfg.BreakpointsEnabled && s.breakpoints != nil {
		bpResRuleName, hasResBP = s.rules.MatchBreakpoint(BreakpointStageResponse, outMethod, origURL)
	}

	if isStreamingMIME || knownOversize {
		if hasBodyRewrite {
			skippedRules = append(skippedRules, SkippedRuleInfo{
				RuleName: bodyRuleName,
				Stage:    "rewrite_response",
				Reason:   "超出 2MB 或流式响应，已自动跳过响应体改包",
			})
		}
		if hasResBP {
			skippedRules = append(skippedRules, SkippedRuleInfo{
				RuleName: bpResRuleName,
				Stage:    BreakpointStageResponse,
				Reason:   "超出 2MB 或流式响应，已自动跳过响应断点",
			})
		}
		s.streamPassthroughResponse(w, resp, resHeaders, downKbps, effLat, maxBody, entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL, clientAddr, upstreamDesc, outReq.Header, reqBodyBytes, reqTotalSize, reqTruncated, matchedRules, skippedRules)
		return nil
	}

	// Read up to maxBody+1 bytes to detect unknown-length (>2MB) responses mid-stream.
	resHead, resRest, resOverflow, rErr := readBodyBounded(resp.Body, maxBody)
	if rErr != nil && !errors.Is(rErr, io.EOF) {
		http.Error(w, "read upstream body failed: "+rErr.Error(), http.StatusBadGateway)
		return rErr
	}

	if resOverflow {
		if hasBodyRewrite {
			skippedRules = append(skippedRules, SkippedRuleInfo{
				RuleName: bodyRuleName,
				Stage:    "rewrite_response",
				Reason:   "响应体超出 2MB 上限，已自动放弃改包并切换流式透传",
			})
		}
		if hasResBP {
			skippedRules = append(skippedRules, SkippedRuleInfo{
				RuleName: bpResRuleName,
				Stage:    BreakpointStageResponse,
				Reason:   "响应体超出 2MB 上限，已自动跳过响应断点",
			})
		}
		// Flush original headers + already-buffered prefix + remaining stream seamlessly!
		copyHeaderToWriter(w.Header(), resHeaders)
		w.WriteHeader(resp.StatusCode)
		tw := WrapThrottledWriter(w, downKbps, effLat)
		n1, _ := tw.Write(resHead)
		n2, _ := io.Copy(tw, resRest)
		totalResBytes := int64(n1) + n2
		preview := resHead
		if len(preview) > maxBody {
			preview = preview[:maxBody]
		}
		s.recordEntry(entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL,
			resp.StatusCode, resp.Status, resp.Proto, clientAddr, upstreamDesc,
			outReq.Header, reqBodyBytes, reqTotalSize, reqTruncated,
			resHeaders, preview, totalResBytes, true, matchedRules, skippedRules, false, "", false)
		return nil
	}

	// Response fits within maxBody: run Stage 4b Response Rewrite and Stage 5 Response Breakpoint.
	resStatus := resp.StatusCode
	resBody := resHead

	st, rwHdr, rwBody, rwMatched, rwErr := s.rules.ApplyResponseRewrite(origURL, outMethod, resStatus, resHeaders, resBody)
	if rwErr == nil {
		resStatus, resHeaders, resBody = st, rwHdr, rwBody
		matchedRules = append(matchedRules, rwMatched...)
	} else {
		skippedRules = append(skippedRules, SkippedRuleInfo{
			RuleName: bodyRuleName,
			Stage:    "rewrite_response",
			Reason:   "响应体解压失败，已跳过改包: " + rwErr.Error(),
		})
	}

	resStatus, resHeaders, resBody, aborted := s.maybeApplyResponseBreakpoint(r.Context(), cfg, entryID, outMethod, origURL, resStatus, resHeaders, resBody, &matchedRules)
	if aborted {
		setResponseLengthHeader(resHeaders, outMethod, resStatus, len(resBody))
		s.writeResponseWithThrottle(w, outMethod, resStatus, resHeaders, resBody, downKbps, effLat)
		s.recordEntry(entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL,
			resStatus, "", resp.Proto, clientAddr, upstreamDesc,
			outReq.Header, reqBodyBytes, reqTotalSize, reqTruncated,
			resHeaders, resBody, int64(len(resBody)), false, matchedRules, skippedRules, true, "响应已被断点中止", false)
		return nil
	}

	setResponseLengthHeader(resHeaders, outMethod, resStatus, len(resBody))
	s.writeResponseWithThrottle(w, outMethod, resStatus, resHeaders, resBody, downKbps, effLat)

	s.recordEntry(entryID, started, outMethod, scheme, origHost, r.URL.RequestURI(), origURL, mappedURL,
		resStatus, resp.Status, resp.Proto, clientAddr, upstreamDesc,
		outReq.Header, reqBodyBytes, reqTotalSize, reqTruncated,
		resHeaders, resBody, int64(len(resBody)), false, matchedRules, skippedRules, false, "", false)
	return nil
}

func (s *Server) maybeApplyResponseBreakpoint(
	ctx context.Context,
	cfg ProxyConfig,
	entryID, method, origURL string,
	status int,
	headers http.Header,
	body []byte,
	matchedRules *[]string,
) (int, http.Header, []byte, bool) {
	if !cfg.BreakpointsEnabled || s.breakpoints == nil {
		return status, headers, body, false
	}
	bpRule, ok := s.rules.MatchBreakpoint(BreakpointStageResponse, method, origURL)
	if !ok {
		return status, headers, body, false
	}
	*matchedRules = append(*matchedRules, bpRule)

	// Decode body for human editing if compressed.
	displayBody := body
	if enc := headers.Get("Content-Encoding"); enc != "" {
		if dec, err := DecodeBody(enc, body); err == nil {
			displayBody = dec
		}
	}

	item := buildBreakpointItem(entryID, BreakpointStageResponse, bpRule, method, origURL, status, headers, displayBody)
	dec := s.breakpoints.Pause(ctx, item)
	if dec.Action == BreakpointActionAbort {
		abortStatus := dec.AbortStatus
		if abortStatus < 100 || abortStatus > 599 {
			abortStatus = http.StatusBadGateway
		}
		abortBody := []byte(dec.AbortBody)
		if len(abortBody) == 0 {
			abortBody = []byte("Response aborted by GitDock Breakpoint")
		}
		h := make(http.Header)
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Length", strconv.Itoa(len(abortBody)))
		return abortStatus, h, abortBody, true
	}

	outStatus := status
	if dec.Status >= 100 && dec.Status <= 599 {
		outStatus = dec.Status
	}
	outHeaders := headers
	if dec.Headers != nil {
		outHeaders = kvToHTTPHeader(dec.Headers)
	}
	outBody := body
	if dec.BodyModified {
		if dec.BodyBase64 != "" {
			if b, err := base64.StdEncoding.DecodeString(dec.BodyBase64); err == nil {
				outBody = b
			}
		} else {
			outBody = []byte(dec.Body)
		}
		outHeaders.Del("Content-Encoding")
		outHeaders.Del("Transfer-Encoding")
		outHeaders.Set("Content-Length", strconv.Itoa(len(outBody)))
	}
	return outStatus, outHeaders, outBody, false
}

func (s *Server) streamPassthroughResponse(
	w http.ResponseWriter,
	resp *http.Response,
	resHeaders http.Header,
	downKbps, effLat, maxBody int,
	entryID string,
	started time.Time,
	method, scheme, host, reqPath, origURL, mappedURL, clientAddr, upstreamDesc string,
	reqHeaders http.Header,
	reqBody []byte,
	reqSize int64,
	reqTruncated bool,
	matchedRules []string,
	skippedRules []SkippedRuleInfo,
) {
	copyHeaderToWriter(w.Header(), resHeaders)
	w.WriteHeader(resp.StatusCode)
	flusher, canFlush := w.(http.Flusher)

	tw := WrapThrottledWriter(w, downKbps, effLat)
	var preview bytes.Buffer
	var total int64
	truncated := false

	buf := make([]byte, 32*1024)
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, wErr := tw.Write(chunk)
			if canFlush {
				flusher.Flush()
			}
			total += int64(n)
			if preview.Len() < maxBody {
				remain := maxBody - preview.Len()
				if n <= remain {
					preview.Write(chunk)
				} else {
					preview.Write(chunk[:remain])
					truncated = true
				}
			} else {
				truncated = true
			}
			if wErr != nil {
				break
			}
		}
		if rErr != nil {
			break
		}
	}

	if isStreamingContentType(resHeaders.Get("Content-Type")) && total > int64(maxBody) {
		truncated = true
	}
	if resp.ContentLength > int64(maxBody) {
		truncated = true
	}

	s.recordEntry(entryID, started, method, scheme, host, reqPath, origURL, mappedURL,
		resp.StatusCode, resp.Status, resp.Proto, clientAddr, upstreamDesc,
		reqHeaders, reqBody, reqSize, reqTruncated,
		resHeaders, preview.Bytes(), total, truncated, matchedRules, skippedRules, false, "", false)
}

func setResponseLengthHeader(h http.Header, method string, status int, bodyLen int) {
	h.Del("Transfer-Encoding")
	if status == http.StatusNoContent || (status >= 100 && status < 200) {
		h.Del("Content-Length")
		return
	}
	if method == http.MethodHead || status == http.StatusNotModified {
		// Preserve upstream Content-Length on HEAD/304 if present; do not overwrite with 0.
		return
	}
	h.Set("Content-Length", strconv.Itoa(bodyLen))
}

func (s *Server) writeResponseWithThrottle(w http.ResponseWriter, method string, status int, headers http.Header, body []byte, downKbps, effLat int) {
	copyHeaderToWriter(w.Header(), headers)
	w.WriteHeader(status)
	if method == http.MethodHead || status == http.StatusNoContent || status == http.StatusNotModified || (status >= 100 && status < 200) {
		return
	}
	if len(body) > 0 {
		tw := WrapThrottledWriter(w, downKbps, effLat)
		_, _ = tw.Write(body)
	}
}

func (s *Server) recordEntry(
	id string,
	started time.Time,
	method, scheme, host, reqPath, origURL, mappedURL string,
	status int, statusText, proto, clientAddr, upstreamDesc string,
	reqHeaders http.Header, reqBody []byte, reqSize int64, reqTruncated bool,
	resHeaders http.Header, resBody []byte, resSize int64, resTruncated bool,
	matchedRules []string, skippedRules []SkippedRuleInfo,
	hasError bool, errMsg string, upstreamTLSError bool,
) {
	u, _ := url.Parse(origURL)
	rawQuery := ""
	if u != nil {
		rawQuery = u.RawQuery
	}

	reqEnc := reqHeaders.Get("Content-Encoding")
	reqDecoded := reqBody
	if reqEnc != "" {
		if d, err := DecodeBody(reqEnc, reqBody); err == nil {
			reqDecoded = d
		}
	}
	reqStr, reqB64, reqBin := encodePayloadForUI(reqDecoded, reqHeaders.Get("Content-Type"))

	resEnc := resHeaders.Get("Content-Encoding")
	resDecoded := resBody
	if resEnc != "" {
		if d, err := DecodeBody(resEnc, resBody); err == nil {
			resDecoded = d
		}
	}
	resStr, resB64, resBin := encodePayloadForUI(resDecoded, resHeaders.Get("Content-Type"))

	dur := time.Since(started).Milliseconds()
	detail := EntryDetail{
		ID:                 id,
		Method:             method,
		Scheme:             scheme,
		Host:               host,
		Path:               reqPath,
		URL:                origURL,
		MappedURL:          mappedURL,
		Status:             status,
		StatusText:         statusText,
		ContentType:        resHeaders.Get("Content-Type"),
		ReqSize:            reqSize,
		ResSize:            resSize,
		DurationMs:         dur,
		StartedAt:          started.UnixMilli(),
		Protocol:           proto,
		MatchedRules:       matchedRules,
		HasError:           hasError,
		ErrorMessage:       errMsg,
		ClientAddr:         clientAddr,
		UpstreamTLSError:   upstreamTLSError,
		QueryParams:        parseOrderedQuery(rawQuery),
		ReqHeaders:         httpHeaderToKV(reqHeaders),
		ReqCookies:         parseReqCookies(reqHeaders),
		ReqBody:            reqStr,
		ReqBodyBase64:      reqB64,
		ReqBodyIsBinary:    reqBin,
		ReqBodyTruncated:   reqTruncated,
		ReqContentEncoding: reqEnc,
		ResHeaders:         httpHeaderToKV(resHeaders),
		ResCookies:         parseResCookies(resHeaders),
		ResBody:            resStr,
		ResBodyBase64:      resB64,
		ResBodyIsBinary:    resBin,
		ResBodyTruncated:   resTruncated,
		BodyTruncated:      reqTruncated || resTruncated,
		ResContentEncoding: resEnc,
		ResRawSize:         int64(len(resBody)),
		SkippedRules:       skippedRules,
		Timing: EntryTiming{
			TotalMs: dur,
		},
		UpstreamUsed: upstreamDesc,
	}
	summary := s.store.Add(detail)
	s.emitEntry(summary)
}

func (s *Server) resolveUpstreamRoute(targetURL string) (kind string, addr string, user string, pass string) {
	cfg, autoUp, pacEng, selfPort := s.snapshotConfig()

	switch cfg.Upstream.Mode {
	case UpstreamModeDirect:
		return "direct", "", "", ""
	case UpstreamModeHTTP:
		if cfg.Upstream.Address != "" && !isSelfProxyAddr(cfg.Upstream.Address, selfPort) {
			return "http", cfg.Upstream.Address, cfg.Upstream.Username, cfg.Upstream.Password
		}
		return "direct", "", "", ""
	case UpstreamModeSOCKS5:
		if cfg.Upstream.Address != "" && !isSelfProxyAddr(cfg.Upstream.Address, selfPort) {
			return "socks5", cfg.Upstream.Address, cfg.Upstream.Username, cfg.Upstream.Password
		}
		return "direct", "", "", ""
	default: // auto
		if pacEng != nil {
			u, _ := url.Parse(targetURL)
			host := ""
			if u != nil {
				host = u.Hostname()
			}
			if routes, err := pacEng.Resolve(targetURL, host); err == nil {
				for _, rt := range routes {
					switch rt.Type {
					case "DIRECT":
						return "direct", "", "", ""
					case "PROXY":
						if rt.Address != "" && !isSelfProxyAddr(rt.Address, selfPort) {
							return "http", rt.Address, "", ""
						}
					case "SOCKS5":
						if rt.Address != "" && !isSelfProxyAddr(rt.Address, selfPort) {
							return "socks5", rt.Address, "", ""
						}
					}
				}
			}
		}
		if autoUp.Kind == "http" && autoUp.Address != "" && !isSelfProxyAddr(autoUp.Address, selfPort) {
			return "http", autoUp.Address, "", ""
		}
		if autoUp.Kind == "socks5" && autoUp.Address != "" && !isSelfProxyAddr(autoUp.Address, selfPort) {
			return "socks5", autoUp.Address, "", ""
		}
		return "direct", "", "", ""
	}
}

func (s *Server) upstreamTLSConfig(host string) *tls.Config {
	cfg, _, _, _ := s.snapshotConfig()
	skip := !cfg.VerifyUpstreamTLS
	if !skip && host != "" {
		h := strings.ToLower(strings.TrimSpace(host))
		for _, pat := range cfg.IgnoreUpstreamTLSHosts {
			if WildcardMatch(strings.ToLower(pat), h) {
				skip = true
				break
			}
		}
	}
	return &tls.Config{
		InsecureSkipVerify: skip,
		ServerName:         host,
	}
}

func normalizeUpstreamHostPort(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return strings.TrimRight(s, "/")
}

func (s *Server) selectUpstreamTransport(targetURL *url.URL) (*http.Transport, string, bool) {
	kind, rawAddr, user, pass := s.resolveUpstreamRoute(targetURL.String())
	addr := normalizeUpstreamHostPort(rawAddr)
	host := ""
	if targetURL != nil {
		host = targetURL.Hostname()
	}

	if kind == "direct" {
		tlsCfg := s.upstreamTLSConfig(host)
		if tlsCfg.InsecureSkipVerify && s.directSkipTLS != nil {
			return s.directSkipTLS, "direct", false
		}
		if !tlsCfg.InsecureSkipVerify && s.directTr != nil {
			return s.directTr, "direct", false
		}
	}

	tr := newBaseTransport(s.upstreamTLSConfig(host))
	switch kind {
	case "http":
		proxyURL := &url.URL{Scheme: "http", Host: addr}
		if user != "" {
			proxyURL.User = url.UserPassword(user, pass)
		}
		tr.Proxy = http.ProxyURL(proxyURL)
		return tr, "HTTP " + addr, true
	case "socks5":
		var auth *xproxy.Auth
		if user != "" {
			auth = &xproxy.Auth{User: user, Password: pass}
		}
		dialer, err := xproxy.SOCKS5("tcp", addr, auth, &net.Dialer{Timeout: 15 * time.Second})
		if err == nil {
			if cd, ok := dialer.(xproxy.ContextDialer); ok {
				tr.DialContext = cd.DialContext
			} else {
				tr.DialContext = func(_ context.Context, network, address string) (net.Conn, error) {
					return dialer.Dial(network, address)
				}
			}
			return tr, "SOCKS5 " + addr, true
		}
	}
	return tr, "direct", true
}

func (s *Server) dialUpstream(ctx context.Context, network, addr, targetURL string) (net.Conn, error) {
	kind, rawProxyAddr, user, pass := s.resolveUpstreamRoute(targetURL)
	proxyAddr := normalizeUpstreamHostPort(rawProxyAddr)
	baseDialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}

	switch kind {
	case "socks5":
		var auth *xproxy.Auth
		if user != "" {
			auth = &xproxy.Auth{User: user, Password: pass}
		}
		d, err := xproxy.SOCKS5("tcp", proxyAddr, auth, baseDialer)
		if err != nil {
			return nil, err
		}
		if cd, ok := d.(xproxy.ContextDialer); ok {
			return cd.DialContext(ctx, network, addr)
		}
		return d.Dial(network, addr)
	case "http":
		conn, err := baseDialer.DialContext(ctx, "tcp", proxyAddr)
		if err != nil {
			return nil, err
		}
		connectReq := &http.Request{
			Method: http.MethodConnect,
			URL:    &url.URL{Opaque: addr},
			Host:   addr,
			Header: make(http.Header),
		}
		if user != "" {
			token := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
			connectReq.Header.Set("Proxy-Authorization", "Basic "+token)
		}
		if err := connectReq.Write(conn); err != nil {
			_ = conn.Close()
			return nil, err
		}
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, connectReq)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			_ = conn.Close()
			return nil, fmt.Errorf("upstream HTTP proxy CONNECT failed: %s", resp.Status)
		}
		if br.Buffered() > 0 {
			return &bufferedConn{Conn: conn, br: br}, nil
		}
		return conn, nil
	default:
		return baseDialer.DialContext(ctx, network, addr)
	}
}

// =========================================================================
// Helpers
// =========================================================================

func buildOriginalURL(r *http.Request, defaultScheme string) string {
	var u url.URL
	if r.URL != nil {
		u = *r.URL
	}
	if u.Scheme == "" {
		u.Scheme = defaultScheme
	}
	return normalizeURLHostPort(u, r.Host)
}

func buildOriginalURLWithScheme(r *http.Request, forcedScheme string) string {
	var u url.URL
	if r.URL != nil {
		u = *r.URL
	}
	u.Scheme = forcedScheme
	return normalizeURLHostPort(u, r.Host)
}

func normalizeURLHostPort(u url.URL, fallbackHost string) string {
	if u.Host == "" {
		u.Host = fallbackHost
	}
	if h, p, err := net.SplitHostPort(u.Host); err == nil {
		sc := strings.ToLower(u.Scheme)
		if (p == "80" && (sc == "http" || sc == "ws")) || (p == "443" && (sc == "https" || sc == "wss")) {
			u.Host = h
		}
	}
	return u.String()
}

func stripHostPort(hostPort string) string {
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		return h
	}
	return hostPort
}

func readBodyBounded(rc io.ReadCloser, limit int) (head []byte, rest io.Reader, overflow bool, err error) {
	if rc == nil {
		return nil, nil, false, nil
	}
	lr := io.LimitReader(rc, int64(limit)+1)
	data, rErr := io.ReadAll(lr)
	if rErr != nil {
		return nil, nil, false, rErr
	}
	if len(data) > limit {
		return data, rc, true, nil
	}
	return data, nil, false, nil
}

func isStreamingContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if ct == "" {
		return false
	}
	if idx := strings.Index(ct, ";"); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	return ct == "text/event-stream" ||
		strings.HasPrefix(ct, "video/") ||
		strings.HasPrefix(ct, "audio/") ||
		ct == "multipart/x-mixed-replace"
}

func isUpstreamTLSError(err error) bool {
	if err == nil {
		return false
	}
	var unk x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var certInvalid x509.CertificateInvalidError
	if errors.As(err, &unk) || errors.As(err, &hostErr) || errors.As(err, &certInvalid) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "x509:") || strings.Contains(msg, "certificate signed by unknown authority")
}

func encodePayloadForUI(data []byte, contentType string) (text string, b64 string, isBinary bool) {
	if len(data) == 0 {
		return "", "", false
	}
	ct := strings.ToLower(contentType)
	if strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/") ||
		strings.Contains(ct, "octet-stream") || strings.Contains(ct, "pdf") || strings.Contains(ct, "zip") {
		return "", base64.StdEncoding.EncodeToString(data), true
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", base64.StdEncoding.EncodeToString(data), true
	}
	return string(data), "", false
}

func buildBreakpointItem(entryID, stage, ruleName, method, rawURL string, status int, headers http.Header, body []byte) BreakpointItem {
	str, b64, isBin := encodePayloadForUI(body, headers.Get("Content-Type"))
	return BreakpointItem{
		ID:         uuid.NewString(),
		EntryID:    entryID,
		Stage:      stage,
		RuleName:   ruleName,
		Method:     method,
		URL:        rawURL,
		Status:     status,
		Headers:    httpHeaderToKV(headers),
		Body:       str,
		BodyBase64: b64,
		IsBinary:   isBin,
	}
}

func httpHeaderToKV(h http.Header) []KeyValue {
	if len(h) == 0 {
		return []KeyValue{}
	}
	out := make([]KeyValue, 0, len(h))
	for k, vals := range h {
		for _, v := range vals {
			out = append(out, KeyValue{Key: k, Value: v})
		}
	}
	return out
}

func kvToHTTPHeader(kvs []KeyValue) http.Header {
	h := make(http.Header)
	for _, kv := range kvs {
		if strings.TrimSpace(kv.Key) != "" {
			h.Add(kv.Key, kv.Value)
		}
	}
	return h
}

func parseReqCookies(h http.Header) []KeyValue {
	raw := h.Get("Cookie")
	if raw == "" {
		return []KeyValue{}
	}
	parts := strings.Split(raw, ";")
	out := make([]KeyValue, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			out = append(out, KeyValue{Key: p, Value: ""})
		} else {
			out = append(out, KeyValue{Key: strings.TrimSpace(k), Value: strings.TrimSpace(v)})
		}
	}
	return out
}

func parseResCookies(h http.Header) []KeyValue {
	vals := h.Values("Set-Cookie")
	if len(vals) == 0 {
		return []KeyValue{}
	}
	out := make([]KeyValue, 0, len(vals))
	for _, raw := range vals {
		first, _, _ := strings.Cut(raw, ";")
		k, v, _ := strings.Cut(first, "=")
		out = append(out, KeyValue{Key: strings.TrimSpace(k), Value: strings.TrimSpace(v)})
	}
	return out
}

func removeHopByHopHeaders(h http.Header) {
	for _, k := range []string{
		"Proxy-Connection",
		"Proxy-Authenticate",
		"Proxy-Authorization",
		"Te",
		"Trailers",
		"Keep-Alive",
	} {
		h.Del(k)
	}
}

func copyHeaderToWriter(dst, src http.Header) {
	for k, vals := range src {
		dst.Del(k)
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

// connResponseWriter adapts a hijacked MITM TLS net.Conn to http.ResponseWriter + Flusher + Hijacker.
type connResponseWriter struct {
	conn        net.Conn
	br          *bufio.Reader
	bw          *bufio.Writer
	header      http.Header
	wroteHeader bool
	chunked     bool
	closeAfter  bool
	isHead      bool
	noBody      bool
}

func newConnResponseWriter(conn net.Conn, br *bufio.Reader, isHead bool) *connResponseWriter {
	return &connResponseWriter{
		conn:   conn,
		br:     br,
		bw:     bufio.NewWriter(conn),
		header: make(http.Header),
		isHead: isHead,
	}
}

func (cw *connResponseWriter) Header() http.Header {
	return cw.header
}

func (cw *connResponseWriter) WriteHeader(statusCode int) {
	if cw.wroteHeader {
		return
	}
	cw.wroteHeader = true
	cw.noBody = cw.isHead || statusCode == http.StatusNoContent || statusCode == http.StatusNotModified || (statusCode >= 100 && statusCode < 200)
	if !cw.noBody && cw.header.Get("Content-Length") == "" {
		cw.chunked = true
		cw.header.Set("Transfer-Encoding", "chunked")
	}
	if strings.EqualFold(cw.header.Get("Connection"), "close") {
		cw.closeAfter = true
	}
	statusText := http.StatusText(statusCode)
	_, _ = fmt.Fprintf(cw.bw, "HTTP/1.1 %d %s\r\n", statusCode, statusText)
	_ = cw.header.Write(cw.bw)
	_, _ = cw.bw.WriteString("\r\n")
}

func (cw *connResponseWriter) Write(p []byte) (int, error) {
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	if cw.noBody || len(p) == 0 {
		return len(p), nil
	}
	if cw.chunked {
		if _, err := fmt.Fprintf(cw.bw, "%x\r\n", len(p)); err != nil {
			return 0, err
		}
		n, err := cw.bw.Write(p)
		if err != nil {
			return n, err
		}
		if _, err := cw.bw.WriteString("\r\n"); err != nil {
			return n, err
		}
		return n, nil
	}
	return cw.bw.Write(p)
}

func (cw *connResponseWriter) Flush() {
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	_ = cw.bw.Flush()
}

func (cw *connResponseWriter) Finish() error {
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	if cw.chunked {
		if _, err := cw.bw.WriteString("0\r\n\r\n"); err != nil {
			return err
		}
	}
	return cw.bw.Flush()
}

func (cw *connResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return cw.conn, bufio.NewReadWriter(cw.br, cw.bw), nil
}
