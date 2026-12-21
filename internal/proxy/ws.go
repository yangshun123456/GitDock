package proxy

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func isWebSocketUpgrade(req *http.Request) bool {
	if req == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(req.Header.Get("Upgrade")), "websocket") {
		return false
	}
	connHdr := strings.ToLower(req.Header.Get("Connection"))
	return strings.Contains(connHdr, "upgrade")
}

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request, isTLS bool, clientAddr string, appInfo AppInfo) {
	started := time.Now()
	origScheme := "ws"
	httpAltScheme := "http"
	if isTLS {
		origScheme = "wss"
		httpAltScheme = "https"
	}
	origURL := buildOriginalURLWithScheme(r, origScheme)
	origHost := r.Host
	if origHost == "" && r.URL != nil {
		origHost = r.URL.Host
	}

	entryID := uuid.NewString()
	var matchedRules []string

	// Stage 1: Map Remote on handshake URL (supports both ws/wss and http/https rule patterns).
	targetURLStr := origURL
	if mapped, ruleName, ok := s.rules.MatchMapRemote(r.Method, origURL); ok {
		targetURLStr = mapped
		matchedRules = append(matchedRules, ruleName)
	} else if mapped, ruleName, ok := s.rules.MatchMapRemote(r.Method, buildOriginalURLWithScheme(r, httpAltScheme)); ok {
		targetURLStr = mapped
		matchedRules = append(matchedRules, ruleName)
	}

	targetURL, err := url.Parse(targetURLStr)
	if err != nil {
		http.Error(w, "invalid websocket target url", http.StatusBadGateway)
		finishIfBufferedWriter(w)
		return
	}
	switch strings.ToLower(targetURL.Scheme) {
	case "http":
		targetURL.Scheme = "ws"
	case "https":
		targetURL.Scheme = "wss"
	case "":
		targetURL.Scheme = origScheme
	}

	// Stage 4 (Handshake Request Rewrite): rewrite handshake headers/query.
	outReq := r.Clone(r.Context())
	outReq.URL = targetURL
	outReq.Host = targetURL.Host
	_, rwMatched := s.rules.ApplyRequestRewrite(origURL, outReq, nil)
	matchedRules = append(matchedRules, rwMatched...)

	dialHeaders := make(http.Header)
	for k, vals := range outReq.Header {
		switch strings.ToLower(k) {
		case "upgrade", "connection", "sec-websocket-key", "sec-websocket-version", "sec-websocket-extensions", "sec-websocket-protocol":
			continue
		default:
			for _, v := range vals {
				dialHeaders.Add(k, v)
			}
		}
	}

	subprotocols := websocket.Subprotocols(r)
	dialer := s.buildWSDialer(outReq.URL, subprotocols)
	upConn, upResp, err := dialer.DialContext(r.Context(), outReq.URL.String(), dialHeaders)
	if err != nil {
		status := http.StatusBadGateway
		var resHeaders []KeyValue
		if upResp != nil {
			status = upResp.StatusCode
			resHeaders = httpHeaderToKV(upResp.Header)
		}
		detail := EntryDetail{
			ID:           entryID,
			Method:       r.Method,
			Scheme:       origScheme,
			Host:         origHost,
			Path:         r.URL.RequestURI(),
			URL:          origURL,
			Status:       status,
			DurationMs:   time.Since(started).Milliseconds(),
			StartedAt:    started.UnixMilli(),
			Protocol:     "WS",
			IsWebSocket:  true,
			MatchedRules: matchedRules,
			HasError:     true,
			ErrorMessage: err.Error(),
			ClientAddr:   clientAddr,
			AppName:      appInfo.Name,
			ProcessPID:   appInfo.PID,
			ReqHeaders:   httpHeaderToKV(outReq.Header),
			ResHeaders:   resHeaders,
			UpstreamTLSError: isUpstreamTLSError(err),
		}
		if targetURLStr != origURL {
			detail.MappedURL = outReq.URL.String()
		}
		summary := s.store.Add(detail)
		s.emitEntry(summary)
		http.Error(w, "WebSocket upstream dial failed: "+err.Error(), status)
		finishIfBufferedWriter(w)
		return
	}
	defer upConn.Close()

	respHdr := make(http.Header)
	if proto := upConn.Subprotocol(); proto != "" {
		respHdr.Set("Sec-WebSocket-Protocol", proto)
	}
	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}
	clientConn, err := upgrader.Upgrade(w, r, respHdr)
	if err != nil {
		return
	}
	defer clientConn.Close()

	var resHeaders []KeyValue
	if upResp != nil {
		resHeaders = httpHeaderToKV(upResp.Header)
	}
	detail := EntryDetail{
		ID:           entryID,
		Method:       r.Method,
		Scheme:       origScheme,
		Host:         origHost,
		Path:         r.URL.RequestURI(),
		URL:          origURL,
		Status:       http.StatusSwitchingProtocols,
		StatusText:   "101 Switching Protocols",
		ContentType:  "websocket",
		DurationMs:   time.Since(started).Milliseconds(),
		StartedAt:    started.UnixMilli(),
		Protocol:     "WS",
		IsWebSocket:  true,
		MatchedRules: matchedRules,
		ClientAddr:   clientAddr,
		AppName:      appInfo.Name,
		ProcessPID:   appInfo.PID,
		QueryParams:  parseOrderedQuery(r.URL.RawQuery),
		ReqHeaders:   httpHeaderToKV(outReq.Header),
		ReqCookies:   parseReqCookies(outReq.Header),
		ResHeaders:   resHeaders,
	}
	if targetURLStr != origURL {
		detail.MappedURL = outReq.URL.String()
	}
	summary := s.store.Add(detail)
	s.emitEntry(summary)

	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = clientConn.Close()
			_ = upConn.Close()
		})
	}
	defer closeBoth()

	// Unblock active WebSocket connections if Server.Stop cancels srvCtx.
	srvCtx := s.lifecycleContext()
	stopWatchDone := make(chan struct{})
	defer close(stopWatchDone)
	go func() {
		select {
		case <-srvCtx.Done():
			closeBoth()
		case <-stopWatchDone:
		}
	}()

	var frameSeq atomic.Int64
	var wg sync.WaitGroup
	wg.Add(2)

	pump := func(src, dst *websocket.Conn, direction string) {
		defer wg.Done()
		defer closeBoth()
		for {
			msgType, payload, rErr := src.ReadMessage()
			if rErr != nil {
				_ = dst.WriteControl(
					websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
					time.Now().Add(time.Second),
				)
				return
			}
			frame := buildWSFrame(frameSeq.Add(1), direction, msgType, payload)
			s.store.AppendWSFrame(entryID, frame)
			s.emitWSFrame(entryID, frame)
			if wErr := dst.WriteMessage(msgType, payload); wErr != nil {
				return
			}
		}
	}

	go pump(clientConn, upConn, "send")
	go pump(upConn, clientConn, "recv")
	wg.Wait()

	if updated, ok := s.store.Update(entryID, func(d *EntryDetail) {
		d.DurationMs = time.Since(started).Milliseconds()
		d.Timing.TotalMs = d.DurationMs
	}); ok {
		s.emitEntry(updated)
	}
}

func buildWSFrame(seq int64, direction string, opcode int, payload []byte) WSFrame {
	f := WSFrame{
		ID:          uuid.NewString(),
		Seq:         seq,
		Direction:   direction,
		Opcode:      opcode,
		Size:        len(payload),
		TimestampMs: time.Now().UnixMilli(),
	}
	switch opcode {
	case websocket.TextMessage:
		f.Type = "text"
		if len(payload) > MaxWSFrameBytes {
			f.Payload = string(payload[:MaxWSFrameBytes])
			f.Truncated = true
		} else {
			f.Payload = string(payload)
		}
	case websocket.BinaryMessage:
		f.Type = "binary"
		raw := payload
		if len(raw) > MaxWSFrameBytes {
			raw = raw[:MaxWSFrameBytes]
			f.Truncated = true
		}
		f.PayloadBase64 = base64.StdEncoding.EncodeToString(raw)
	case websocket.CloseMessage:
		f.Type = "close"
		f.Payload = string(payload)
	case websocket.PingMessage:
		f.Type = "ping"
		f.Payload = string(payload)
	case websocket.PongMessage:
		f.Type = "pong"
		f.Payload = string(payload)
	default:
		f.Type = "binary"
		f.PayloadBase64 = base64.StdEncoding.EncodeToString(payload)
	}
	return f
}

func finishIfBufferedWriter(w http.ResponseWriter) {
	if fw, ok := w.(interface{ Finish() error }); ok {
		_ = fw.Finish()
	}
}

func (s *Server) buildWSDialer(targetURL *url.URL, subprotocols []string) *websocket.Dialer {
	host := targetURL.Hostname()
	tlsCfg := s.upstreamTLSConfig(host)
	httpURL := *targetURL
	if httpURL.Scheme == "ws" {
		httpURL.Scheme = "http"
	} else if httpURL.Scheme == "wss" {
		httpURL.Scheme = "https"
	}
	return &websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
		TLSClientConfig:  tlsCfg,
		Subprotocols:     subprotocols,
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return s.dialUpstream(ctx, network, addr, httpURL.String())
		},
	}
}
