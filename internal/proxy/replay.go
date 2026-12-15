package proxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

var curlOmittedHeaders = map[string]struct{}{
	"host":                {},
	"content-length":      {},
	"connection":          {},
	"proxy-connection":    {},
	"keep-alive":          {},
	"transfer-encoding":   {},
	"te":                  {},
	"trailers":            {},
	"upgrade":             {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
}

// BuildCurlCommand generates a POSIX-safe single-line curl command from a captured EntryDetail.
func BuildCurlCommand(detail EntryDetail) string {
	method := strings.ToUpper(strings.TrimSpace(detail.Method))
	if method == "" {
		method = http.MethodGet
	}

	rawURL := strings.TrimSpace(detail.URL)
	if rawURL == "" {
		scheme := strings.TrimSpace(detail.Scheme)
		if scheme == "" {
			scheme = "http"
		}
		path := detail.Path
		if path == "" {
			path = "/"
		}
		if detail.Host != "" {
			rawURL = scheme + "://" + detail.Host + path
		}
	}

	var parts []string
	parts = append(parts, "curl", "-X", method, shellSingleQuote(rawURL))

	decodedTextReq := detail.ReqContentEncoding != "" && detail.ReqBody != "" && !detail.ReqBodyIsBinary
	hasCookieHeader := false
	for _, kv := range detail.ReqHeaders {
		key := sanitizeHeaderPart(kv.Key)
		if key == "" || strings.HasPrefix(key, ":") {
			continue
		}
		lowerKey := strings.ToLower(key)
		if _, skip := curlOmittedHeaders[lowerKey]; skip {
			continue
		}
		if decodedTextReq && lowerKey == "content-encoding" {
			continue
		}
		if lowerKey == "cookie" {
			hasCookieHeader = true
		}
		val := sanitizeHeaderPart(kv.Value)
		parts = append(parts, "-H", shellSingleQuote(key+": "+val))
	}

	if !hasCookieHeader && len(detail.ReqCookies) > 0 {
		if cookieVal := formatCookieHeader(detail.ReqCookies); cookieVal != "" {
			parts = append(parts, "-H", shellSingleQuote("Cookie: "+cookieVal))
		}
	}

	if bodyArg, ok := extractCurlTextBody(detail); ok {
		parts = append(parts, "--data-raw", shellSingleQuote(bodyArg))
	}

	return strings.Join(parts, " ")
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func sanitizeHeaderPart(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.TrimSpace(s)
}

func formatCookieHeader(cookies []KeyValue) string {
	pairs := make([]string, 0, len(cookies))
	for _, c := range cookies {
		k := sanitizeHeaderPart(c.Key)
		if k == "" {
			continue
		}
		v := sanitizeHeaderPart(c.Value)
		pairs = append(pairs, k+"="+v)
	}
	return strings.Join(pairs, "; ")
}

func extractCurlTextBody(detail EntryDetail) (string, bool) {
	if detail.ReqBody != "" {
		if detail.ReqBodyIsBinary || strings.ContainsRune(detail.ReqBody, '\x00') {
			return "", false
		}
		return detail.ReqBody, true
	}
	if detail.ReqBodyBase64 != "" && !detail.ReqBodyIsBinary {
		raw, err := decodeBase64Flexible(detail.ReqBodyBase64)
		if err == nil && len(raw) > 0 && utf8.Valid(raw) && bytes.IndexByte(raw, 0) < 0 {
			return string(raw), true
		}
	}
	return "", false
}

func decodeBase64Flexible(s string) ([]byte, error) {
	cleaned := strings.TrimSpace(s)
	if cleaned == "" {
		return nil, nil
	}
	if b, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(cleaned)
}

// SendCustomRequest executes an HTTP/HTTPS request from Composer or Replay (working even when
// the proxy listener is stopped), records the result in SessionStore, and returns the stored EntryDetail.
func (m *Manager) SendCustomRequest(ctx context.Context, req ComposeRequest) (EntryDetail, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		return EntryDetail{}, errors.New("request URL must not be empty")
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return EntryDetail{}, fmt.Errorf("invalid request URL: %w", err)
	}
	scheme := strings.ToLower(parsedURL.Scheme)
	if (scheme != "http" && scheme != "https") || parsedURL.Host == "" {
		return EntryDetail{}, fmt.Errorf("request URL must use http or https with a host: %q", rawURL)
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyBytes []byte
	if strings.TrimSpace(req.BodyBase64) != "" {
		decoded, bErr := decodeBase64Flexible(req.BodyBase64)
		if bErr != nil {
			return EntryDetail{}, fmt.Errorf("invalid base64 request body: %w", bErr)
		}
		bodyBytes = decoded
	} else if req.Body != "" {
		bodyBytes = []byte(req.Body)
	}

	hdr := kvToHTTPHeader(req.Headers)
	removeHopByHopHeaders(hdr)
	hdr.Del("Connection")
	hdr.Del("Transfer-Encoding")
	hdr.Del("Upgrade")
	hdr.Del("Content-Length")
	customHost := strings.TrimSpace(hdr.Get("Host"))
	hdr.Del("Host")

	m.syncStoppedUpstreamForRequest()

	if req.ApplyRules {
		return m.sendWithRules(ctx, method, parsedURL, scheme, customHost, hdr, bodyBytes)
	}
	return m.sendDirect(ctx, method, parsedURL, scheme, customHost, hdr, bodyBytes)
}

func (m *Manager) syncStoppedUpstreamForRequest() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if m.isRunning() {
		return
	}
	cfg := m.getConfigCopy()
	if cfg.Upstream.Mode == UpstreamModeAuto {
		m.applyUpstreamForConfig(cfg, 0)
		return
	}
	m.server.SetAutoUpstream(DetectedUpstream{Kind: UpstreamModeDirect}, nil)
}

func (m *Manager) sendWithRules(
	ctx context.Context,
	method string,
	parsedURL *url.URL,
	scheme, customHost string,
	hdr http.Header,
	bodyBytes []byte,
) (EntryDetail, error) {
	var bodyRC io.ReadCloser
	if len(bodyBytes) > 0 {
		bodyRC = io.NopCloser(bytes.NewReader(bodyBytes))
	}
	inReq, err := http.NewRequestWithContext(ctx, method, parsedURL.String(), bodyRC)
	if err != nil {
		return EntryDetail{}, fmt.Errorf("build request: %w", err)
	}
	inReq.Header = hdr
	if customHost != "" {
		inReq.Host = customHost
	} else {
		inReq.Host = parsedURL.Host
	}
	if len(bodyBytes) > 0 {
		inReq.ContentLength = int64(len(bodyBytes))
	}

	entryID := uuid.NewString()
	rec := newMemResponseWriter()
	isTLS := scheme == "https"
	exErr := m.server.handleHTTPExchangeWithID(rec, inReq, isTLS, "composer", entryID)

	detail, ok := m.store.GetDetail(entryID)
	if exErr != nil {
		if ok {
			return detail, exErr
		}
		return EntryDetail{}, exErr
	}
	if !ok {
		return EntryDetail{}, fmt.Errorf("request failed with status %d: %s", rec.statusCode, strings.TrimSpace(rec.body.String()))
	}
	return detail, nil
}

func (m *Manager) sendDirect(
	ctx context.Context,
	method string,
	parsedURL *url.URL,
	scheme, customHost string,
	hdr http.Header,
	bodyBytes []byte,
) (EntryDetail, error) {
	started := time.Now()
	cfg := m.getConfigCopy()
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultMaxBodyBytes
	}

	origHost := parsedURL.Host
	if customHost != "" {
		origHost = customHost
	}
	origURL := normalizeURLHostPort(*parsedURL, origHost)

	outReq, err := http.NewRequestWithContext(ctx, method, parsedURL.String(), nil)
	if err != nil {
		return EntryDetail{}, fmt.Errorf("build upstream request: %w", err)
	}
	outReq.Header = hdr
	if customHost != "" {
		outReq.Host = customHost
	}

	reqTotalSize := int64(len(bodyBytes))
	reqCaptured := bodyBytes
	reqTruncated := false
	if len(bodyBytes) > maxBody {
		reqCaptured = bodyBytes[:maxBody]
		reqTruncated = true
	}
	if len(bodyBytes) > 0 {
		outReq.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		outReq.ContentLength = reqTotalSize
	}

	entryID := uuid.NewString()
	tr, upstreamDesc, closeTr := m.server.selectUpstreamTransport(outReq.URL)
	if closeTr {
		defer tr.CloseIdleConnections()
	}

	resp, err := tr.RoundTrip(outReq)
	if err != nil {
		tlsErr := isUpstreamTLSError(err)
		errMsg := err.Error()
		m.server.recordEntry(entryID, started, method, scheme, origHost, parsedURL.RequestURI(), origURL, "",
			http.StatusBadGateway, "502 Bad Gateway", "HTTP/1.1", "composer", upstreamDesc,
			outReq.Header, reqCaptured, reqTotalSize, reqTruncated,
			http.Header{}, []byte(errMsg), int64(len(errMsg)), false, []string{}, []SkippedRuleInfo{}, true, errMsg, tlsErr)
		detail, _ := m.store.GetDetail(entryID)
		return detail, err
	}
	defer resp.Body.Close()

	resHeaders := resp.Header.Clone()
	removeHopByHopHeaders(resHeaders)

	resHead, resRest, resOverflow, rErr := readBodyBounded(resp.Body, maxBody)
	if rErr != nil && !errors.Is(rErr, io.EOF) {
		errMsg := rErr.Error()
		m.server.recordEntry(entryID, started, method, scheme, origHost, parsedURL.RequestURI(), origURL, "",
			http.StatusBadGateway, "502 Bad Gateway", resp.Proto, "composer", upstreamDesc,
			outReq.Header, reqCaptured, reqTotalSize, reqTruncated,
			resHeaders, []byte(errMsg), int64(len(errMsg)), false, []string{}, []SkippedRuleInfo{}, true, errMsg, false)
		detail, _ := m.store.GetDetail(entryID)
		return detail, rErr
	}

	resBodyPreview := resHead
	totalResBytes := int64(len(resHead))
	resTruncated := false
	if resOverflow {
		resTruncated = true
		if len(resBodyPreview) > maxBody {
			resBodyPreview = resBodyPreview[:maxBody]
		}
		if resRest != nil {
			extra, _ := io.Copy(io.Discard, resRest)
			totalResBytes += extra
		}
	}

	m.server.recordEntry(entryID, started, method, scheme, origHost, parsedURL.RequestURI(), origURL, "",
		resp.StatusCode, resp.Status, resp.Proto, "composer", upstreamDesc,
		outReq.Header, reqCaptured, reqTotalSize, reqTruncated,
		resHeaders, resBodyPreview, totalResBytes, resTruncated, []string{}, []SkippedRuleInfo{}, false, "", false)

	detail, ok := m.store.GetDetail(entryID)
	if !ok {
		return EntryDetail{}, errors.New("recorded entry missing from store")
	}
	return detail, nil
}

// Replay re-executes a previously captured HTTP/HTTPS session with rules bypassed by default.
func (m *Manager) Replay(ctx context.Context, id string) (EntryDetail, error) {
	detail, ok := m.store.GetDetail(id)
	if !ok {
		return EntryDetail{}, fmt.Errorf("entry %s not found", id)
	}
	if detail.IsTunnel || strings.EqualFold(detail.Method, http.MethodConnect) {
		return EntryDetail{}, errors.New("cannot replay raw CONNECT tunnel entry")
	}
	if detail.IsWebSocket || strings.HasPrefix(strings.ToLower(detail.URL), "ws://") || strings.HasPrefix(strings.ToLower(detail.URL), "wss://") {
		return EntryDetail{}, errors.New("cannot replay WebSocket entry")
	}

	decodedTextReq := detail.ReqContentEncoding != "" && detail.ReqBody != "" && !detail.ReqBodyIsBinary
	headers := make([]KeyValue, 0, len(detail.ReqHeaders)+1)
	hasCookieHeader := false
	for _, kv := range detail.ReqHeaders {
		k := strings.TrimSpace(kv.Key)
		if k == "" || strings.HasPrefix(k, ":") {
			continue
		}
		lower := strings.ToLower(k)
		if lower == "content-length" || lower == "transfer-encoding" || lower == "host" {
			continue
		}
		if decodedTextReq && lower == "content-encoding" {
			continue
		}
		if lower == "cookie" {
			hasCookieHeader = true
		}
		headers = append(headers, kv)
	}
	if !hasCookieHeader && len(detail.ReqCookies) > 0 {
		if cookieVal := formatCookieHeader(detail.ReqCookies); cookieVal != "" {
			headers = append(headers, KeyValue{Key: "Cookie", Value: cookieVal})
		}
	}

	return m.SendCustomRequest(ctx, ComposeRequest{
		Method:     detail.Method,
		URL:        detail.URL,
		Headers:    headers,
		Body:       detail.ReqBody,
		BodyBase64: detail.ReqBodyBase64,
		ApplyRules: false,
	})
}

const maxMemResponseWriterBytes = 8192

type memResponseWriter struct {
	header     http.Header
	body       bytes.Buffer
	statusCode int
	truncated  bool
}

func newMemResponseWriter() *memResponseWriter {
	return &memResponseWriter{
		header:     make(http.Header),
		statusCode: http.StatusOK,
	}
}

func (w *memResponseWriter) Header() http.Header {
	return w.header
}

func (w *memResponseWriter) WriteHeader(statusCode int) {
	w.statusCode = statusCode
}

func (w *memResponseWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	remain := maxMemResponseWriterBytes - w.body.Len()
	if remain > 0 {
		toWrite := p
		if len(toWrite) > remain {
			toWrite = toWrite[:remain]
			w.truncated = true
		}
		_, _ = w.body.Write(toWrite)
	} else {
		w.truncated = true
	}
	return len(p), nil
}

func (w *memResponseWriter) Flush() {}
