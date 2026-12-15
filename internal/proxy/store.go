package proxy

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// SessionStore maintains an in-memory, thread-safe FIFO ring buffer of captured HTTP/WS sessions.
type SessionStore struct {
	mu         sync.RWMutex
	maxEntries int
	ring       []*EntryDetail
	head       int
	size       int
	index      map[string]int
	nextSeq    int64
}

// NewSessionStore creates a SessionStore with capacity maxEntries.
// Values <= 0 default to DefaultMaxEntries; values > MaxMaxEntries are capped at MaxMaxEntries.
// Positive values smaller than MinMaxEntries are preserved to support focused unit tests.
func NewSessionStore(maxEntries int) *SessionStore {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	} else if maxEntries > MaxMaxEntries {
		maxEntries = MaxMaxEntries
	}

	return &SessionStore{
		maxEntries: maxEntries,
		ring:       make([]*EntryDetail, maxEntries),
		index:      make(map[string]int, maxEntries),
		nextSeq:    1,
	}
}

// Add inserts a session detail into the ring buffer, evicting the oldest entry if full.
// Missing IDs and non-positive Seq values are assigned automatically.
func (s *SessionStore) Add(detail EntryDetail) EntrySummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addLocked(detail)
}

func (s *SessionStore) addLocked(detail EntryDetail) EntrySummary {
	entry := cloneEntryDetail(detail)
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.Seq <= 0 {
		entry.Seq = s.nextSeq
		s.nextSeq++
	} else if entry.Seq >= s.nextSeq {
		s.nextSeq = entry.Seq + 1
	}

	if slot, exists := s.index[entry.ID]; exists {
		s.ring[slot] = &entry
		return cloneSummary(entry.Summary())
	}

	if s.size < s.maxEntries {
		slot := (s.head + s.size) % s.maxEntries
		s.ring[slot] = &entry
		s.index[entry.ID] = slot
		s.size++
	} else {
		if evicted := s.ring[s.head]; evicted != nil {
			delete(s.index, evicted.ID)
		}
		s.ring[s.head] = &entry
		s.index[entry.ID] = s.head
		s.head = (s.head + 1) % s.maxEntries
	}

	return cloneSummary(entry.Summary())
}

// Update mutates an existing entry in place under the store lock and returns its updated summary.
func (s *SessionStore) Update(id string, fn func(*EntryDetail)) (EntrySummary, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	slot, ok := s.index[id]
	if !ok || s.ring[slot] == nil {
		return EntrySummary{}, false
	}

	entry := s.ring[slot]
	origID := entry.ID
	if fn != nil {
		fn(entry)
	}
	entry.ID = origID
	normalizeEntrySlices(entry)

	return cloneSummary(entry.Summary()), true
}

// AppendWSFrame appends a WebSocket frame to the entry identified by id, enforcing
// MaxWSFrameBytes payload truncation and MaxWSFramesPerConn FIFO retention.
func (s *SessionStore) AppendWSFrame(id string, frame WSFrame) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	slot, ok := s.index[id]
	if !ok || s.ring[slot] == nil {
		return false
	}

	entry := s.ring[slot]
	if frame.ID == "" {
		frame.ID = uuid.NewString()
	}
	if frame.Seq <= 0 {
		if n := len(entry.WSFrames); n > 0 {
			frame.Seq = entry.WSFrames[n-1].Seq + 1
		} else {
			frame.Seq = 1
		}
	}

	truncateWSFrame(&frame)

	entry.WSFrames = append(entry.WSFrames, frame)
	if len(entry.WSFrames) > MaxWSFramesPerConn {
		excess := len(entry.WSFrames) - MaxWSFramesPerConn
		copy(entry.WSFrames, entry.WSFrames[excess:])
		for i := MaxWSFramesPerConn; i < len(entry.WSFrames); i++ {
			entry.WSFrames[i] = WSFrame{}
		}
		entry.WSFrames = entry.WSFrames[:MaxWSFramesPerConn]
	}

	return true
}

func truncateWSFrame(frame *WSFrame) {
	if frame.Payload != "" {
		origLen := len(frame.Payload)
		if frame.Size <= 0 {
			frame.Size = origLen
		}
		if origLen > MaxWSFrameBytes {
			frame.Payload = truncateUTF8Bytes(frame.Payload, MaxWSFrameBytes)
			frame.Truncated = true
		}
	}

	if frame.PayloadBase64 != "" {
		if raw, err := base64.StdEncoding.DecodeString(frame.PayloadBase64); err == nil {
			if frame.Size <= 0 {
				frame.Size = len(raw)
			}
			if len(raw) > MaxWSFrameBytes {
				frame.PayloadBase64 = base64.StdEncoding.EncodeToString(raw[:MaxWSFrameBytes])
				frame.Truncated = true
			}
		} else {
			if frame.Size <= 0 {
				frame.Size = len(frame.PayloadBase64)
			}
			if len(frame.PayloadBase64) > MaxWSFrameBytes {
				frame.PayloadBase64 = frame.PayloadBase64[:MaxWSFrameBytes]
				frame.Truncated = true
			}
		}
	}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	if utf8.ValidString(s) {
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
	}
	return s[:cut]
}

// ListSummaries returns snapshots of all stored entry summaries in capture order.
func (s *SessionStore) ListSummaries() []EntrySummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]EntrySummary, 0, s.size)
	for i := 0; i < s.size; i++ {
		slot := (s.head + i) % s.maxEntries
		if s.ring[slot] != nil {
			out = append(out, cloneSummary(s.ring[slot].Summary()))
		}
	}
	return out
}

// GetDetail returns a deep-copied snapshot of the EntryDetail for id.
func (s *SessionStore) GetDetail(id string) (EntryDetail, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	slot, ok := s.index[id]
	if !ok || s.ring[slot] == nil {
		return EntryDetail{}, false
	}
	return cloneEntryDetail(*s.ring[slot]), true
}

// SetMaxEntries reconfigures ring capacity (clamped to [MinMaxEntries, MaxMaxEntries]),
// evicting oldest entries immediately if the buffer shrinks below current size.
func (s *SessionStore) SetMaxEntries(n int) {
	if n <= 0 {
		n = DefaultMaxEntries
	} else if n < MinMaxEntries {
		n = MinMaxEntries
	} else if n > MaxMaxEntries {
		n = MaxMaxEntries
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if n == s.maxEntries {
		return
	}

	skip := 0
	if s.size > n {
		skip = s.size - n
	}
	kept := s.size - skip
	newRing := make([]*EntryDetail, n)
	newIndex := make(map[string]int, kept)

	for i := 0; i < kept; i++ {
		oldSlot := (s.head + skip + i) % s.maxEntries
		entry := s.ring[oldSlot]
		newRing[i] = entry
		if entry != nil {
			newIndex[entry.ID] = i
		}
	}

	s.ring = newRing
	s.head = 0
	s.size = kept
	s.maxEntries = n
	s.index = newIndex
}

// Clear removes all stored entries from the ring buffer and index.
func (s *SessionStore) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.ring {
		s.ring[i] = nil
	}
	s.head = 0
	s.size = 0
	s.index = make(map[string]int, s.maxEntries)
}

// HAR 1.2 serialization models.
type harFile struct {
	Log *harLog `json:"log"`
}

type harLog struct {
	Version string     `json:"version"`
	Creator harCreator `json:"creator"`
	Entries []harEntry `json:"entries"`
}

type harCreator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type harEntry struct {
	StartedDateTime string      `json:"startedDateTime"`
	Time            float64     `json:"time"`
	Request         harRequest  `json:"request"`
	Response        harResponse `json:"response"`
	Cache           harCache    `json:"cache"`
	Timings         harTimings  `json:"timings"`
	ServerIPAddress string      `json:"serverIPAddress,omitempty"`
}

type harRequest struct {
	Method      string       `json:"method"`
	URL         string       `json:"url"`
	HTTPVersion string       `json:"httpVersion"`
	Cookies     []harNVP     `json:"cookies"`
	Headers     []harNVP     `json:"headers"`
	QueryString []harNVP     `json:"queryString"`
	PostData    *harPostData `json:"postData,omitempty"`
	HeadersSize int64        `json:"headersSize"`
	BodySize    int64        `json:"bodySize"`
}

type harResponse struct {
	Status      int        `json:"status"`
	StatusText  string     `json:"statusText"`
	HTTPVersion string     `json:"httpVersion"`
	Cookies     []harNVP   `json:"cookies"`
	Headers     []harNVP   `json:"headers"`
	Content     harContent `json:"content"`
	RedirectURL string     `json:"redirectURL"`
	HeadersSize int64      `json:"headersSize"`
	BodySize    int64      `json:"bodySize"`
}

type harNVP struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harPostData struct {
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
	Encoding string `json:"encoding,omitempty"`
}

type harContent struct {
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
	Encoding string `json:"encoding,omitempty"`
}

type harCache struct{}

type harTimings struct {
	Blocked float64 `json:"blocked"`
	DNS     float64 `json:"dns"`
	Connect float64 `json:"connect"`
	Send    float64 `json:"send"`
	Wait    float64 `json:"wait"`
	Receive float64 `json:"receive"`
	SSL     float64 `json:"ssl"`
}

// ExportHAR serializes matching entries (or all entries when ids is empty) in capture order as HAR 1.2 JSON.
func (s *SessionStore) ExportHAR(ids []string) ([]byte, error) {
	entries := s.snapshotEntriesForExport(ids)

	harEntries := make([]harEntry, 0, len(entries))
	for _, e := range entries {
		harEntries = append(harEntries, entryToHAR(e))
	}

	doc := harFile{
		Log: &harLog{
			Version: "1.2",
			Creator: harCreator{
				Name:    "GitDock",
				Version: "1.0",
			},
			Entries: harEntries,
		},
	}

	return json.MarshalIndent(doc, "", "  ")
}

func (s *SessionStore) snapshotEntriesForExport(ids []string) []EntryDetail {
	var wanted map[string]struct{}
	if len(ids) > 0 {
		wanted = make(map[string]struct{}, len(ids))
		for _, id := range ids {
			wanted[id] = struct{}{}
		}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]EntryDetail, 0, s.size)
	for i := 0; i < s.size; i++ {
		slot := (s.head + i) % s.maxEntries
		e := s.ring[slot]
		if e == nil {
			continue
		}
		if wanted != nil {
			if _, ok := wanted[e.ID]; !ok {
				continue
			}
		}
		out = append(out, cloneEntryDetail(*e))
	}
	return out
}

func entryToHAR(e EntryDetail) harEntry {
	httpVer := e.Protocol
	if httpVer == "" {
		httpVer = "HTTP/1.1"
	}

	started := ""
	if e.StartedAt > 0 {
		started = time.UnixMilli(e.StartedAt).UTC().Format(time.RFC3339Nano)
	}

	reqBodySize := e.ReqSize
	var postData *harPostData
	if e.ReqBody != "" || e.ReqBodyBase64 != "" {
		reqText, reqEnc, rawLen := encodeHARBody(e.ReqBody, e.ReqBodyBase64, e.ReqBodyIsBinary)
		if reqBodySize <= 0 {
			reqBodySize = rawLen
		}
		postData = &harPostData{
			MimeType: findHeaderValue(e.ReqHeaders, "Content-Type"),
			Text:     reqText,
			Encoding: reqEnc,
		}
	}

	resText, resEnc, resRawLen := encodeHARBody(e.ResBody, e.ResBodyBase64, e.ResBodyIsBinary)
	resSize := e.ResSize
	if resSize <= 0 {
		if e.ResRawSize > 0 {
			resSize = e.ResRawSize
		} else {
			resSize = resRawLen
		}
	}

	mimeType := e.ContentType
	if mimeType == "" {
		mimeType = findHeaderValue(e.ResHeaders, "Content-Type")
	}

	return harEntry{
		StartedDateTime: started,
		Time:            float64(e.DurationMs),
		Request: harRequest{
			Method:      e.Method,
			URL:         e.URL,
			HTTPVersion: httpVer,
			Cookies:     keyValuesToHAR(e.ReqCookies),
			Headers:     keyValuesToHAR(e.ReqHeaders),
			QueryString: keyValuesToHAR(e.QueryParams),
			PostData:    postData,
			HeadersSize: -1,
			BodySize:    reqBodySize,
		},
		Response: harResponse{
			Status:      e.Status,
			StatusText:  e.StatusText,
			HTTPVersion: httpVer,
			Cookies:     keyValuesToHAR(e.ResCookies),
			Headers:     keyValuesToHAR(e.ResHeaders),
			Content: harContent{
				Size:     resSize,
				MimeType: mimeType,
				Text:     resText,
				Encoding: resEnc,
			},
			RedirectURL: findHeaderValue(e.ResHeaders, "Location"),
			HeadersSize: -1,
			BodySize:    resSize,
		},
		Cache: harCache{},
		Timings: harTimings{
			Blocked: -1,
			DNS:     float64(e.Timing.DNSMs),
			Connect: float64(e.Timing.ConnectMs),
			Send:    0,
			Wait:    float64(e.Timing.TTFBMs),
			Receive: float64(e.Timing.DownloadMs),
			SSL:     float64(e.Timing.TLSMs),
		},
		ServerIPAddress: e.RemoteAddr,
	}
}

// ImportHAR parses HAR 1.2 JSON, marks imported entries with Imported=true, assigns fresh UUIDs
// and monotonic sequence numbers, appends them to the store, and returns their summaries.
func (s *SessionStore) ImportHAR(data []byte) ([]EntrySummary, error) {
	var file harFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Log == nil {
		return nil, errors.New("invalid HAR: missing log object")
	}
	if file.Log.Version != "" && !strings.HasPrefix(file.Log.Version, "1.") {
		return nil, errors.New("unsupported HAR version: " + file.Log.Version)
	}

	details := make([]EntryDetail, 0, len(file.Log.Entries))
	for _, he := range file.Log.Entries {
		details = append(details, harToEntryDetail(he))
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	imported := make([]EntrySummary, 0, len(details))
	for _, d := range details {
		imported = append(imported, s.addLocked(d))
	}
	return imported, nil
}

func harToEntryDetail(he harEntry) EntryDetail {
	scheme, host, path, fallbackQuery := parseURLComponents(he.Request.URL)
	queryParams := harToKeyValues(he.Request.QueryString)
	if len(queryParams) == 0 && len(fallbackQuery) > 0 {
		queryParams = fallbackQuery
	}

	reqHeaders := harToKeyValues(he.Request.Headers)
	resHeaders := harToKeyValues(he.Response.Headers)
	reqCookies := harToKeyValues(he.Request.Cookies)
	resCookies := harToKeyValues(he.Response.Cookies)

	var reqBody, reqBodyB64 string
	var reqIsBin bool
	var reqBodyLen int64
	if he.Request.PostData != nil {
		reqBody, reqBodyB64, reqIsBin, reqBodyLen = decodeHARBody(
			he.Request.PostData.Text,
			he.Request.PostData.Encoding,
			he.Request.PostData.MimeType,
		)
	}
	reqSize := he.Request.BodySize
	if reqSize <= 0 {
		reqSize = reqBodyLen
	}

	mimeType := he.Response.Content.MimeType
	if mimeType == "" {
		mimeType = findHeaderValue(resHeaders, "Content-Type")
	}
	resBody, resBodyB64, resIsBin, resBodyLen := decodeHARBody(
		he.Response.Content.Text,
		he.Response.Content.Encoding,
		mimeType,
	)
	resSize := he.Response.Content.Size
	if resSize <= 0 {
		resSize = he.Response.BodySize
	}
	if resSize <= 0 {
		resSize = resBodyLen
	}

	protocol := he.Response.HTTPVersion
	if protocol == "" {
		protocol = he.Request.HTTPVersion
	}

	durationMs := int64(math.Round(he.Time))
	if durationMs < 0 {
		durationMs = 0
	}

	return EntryDetail{
		ID:              uuid.NewString(),
		Method:          strings.ToUpper(he.Request.Method),
		Scheme:          scheme,
		Host:            host,
		Path:            path,
		URL:             he.Request.URL,
		Status:          he.Response.Status,
		StatusText:      he.Response.StatusText,
		ContentType:     mimeType,
		ReqSize:         reqSize,
		ResSize:         resSize,
		ResRawSize:      resSize,
		DurationMs:      durationMs,
		StartedAt:       parseHARTimeMs(he.StartedDateTime),
		Protocol:        protocol,
		Imported:        true,
		MatchedRules:    []string{},
		QueryParams:     queryParams,
		ReqHeaders:      reqHeaders,
		ReqCookies:      reqCookies,
		ReqBody:         reqBody,
		ReqBodyBase64:   reqBodyB64,
		ReqBodyIsBinary: reqIsBin,
		ResHeaders:      resHeaders,
		ResCookies:      resCookies,
		ResBody:         resBody,
		ResBodyBase64:   resBodyB64,
		ResBodyIsBinary: resIsBin,
		SkippedRules:    []SkippedRuleInfo{},
		WSFrames:        []WSFrame{},
		Timing: EntryTiming{
			DNSMs:      nonNegativeRound(he.Timings.DNS),
			ConnectMs:  nonNegativeRound(he.Timings.Connect),
			TLSMs:      nonNegativeRound(he.Timings.SSL),
			TTFBMs:     nonNegativeRound(he.Timings.Wait),
			DownloadMs: nonNegativeRound(he.Timings.Receive),
			TotalMs:    durationMs,
		},
		RemoteAddr: he.ServerIPAddress,
	}
}

func encodeHARBody(plain, b64 string, isBinary bool) (text, encoding string, rawLen int64) {
	if b64 != "" {
		if raw, err := base64.StdEncoding.DecodeString(b64); err == nil {
			return b64, "base64", int64(len(raw))
		}
		return b64, "base64", int64(len(b64))
	}
	if plain != "" && (isBinary || !utf8.ValidString(plain)) {
		raw := []byte(plain)
		return base64.StdEncoding.EncodeToString(raw), "base64", int64(len(raw))
	}
	return plain, "", int64(len(plain))
}

func decodeHARBody(text, encoding, mimeType string) (plain, b64 string, isBinary bool, rawLen int64) {
	if text == "" {
		return "", "", false, 0
	}
	if strings.EqualFold(encoding, "base64") {
		cleaned := strings.TrimSpace(text)
		raw, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(cleaned)
		}
		if err != nil {
			return text, "", false, int64(len(text))
		}
		if isLikelyBinaryPayload(raw, mimeType) {
			return "", base64.StdEncoding.EncodeToString(raw), true, int64(len(raw))
		}
		return string(raw), "", false, int64(len(raw))
	}
	return text, "", false, int64(len(text))
}

func isLikelyBinaryPayload(raw []byte, mimeType string) bool {
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return true
	}
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	return strings.HasPrefix(mt, "image/") ||
		strings.HasPrefix(mt, "audio/") ||
		strings.HasPrefix(mt, "video/") ||
		strings.HasPrefix(mt, "font/") ||
		mt == "application/octet-stream" ||
		mt == "application/pdf" ||
		mt == "application/zip"
}

func parseURLComponents(rawURL string) (scheme, host, path string, query []KeyValue) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", "", []KeyValue{}
	}
	path = u.EscapedPath()
	if path == "" && u.Host != "" {
		path = "/"
	}
	return u.Scheme, u.Host, path, parseOrderedQuery(u.RawQuery)
}

func parseOrderedQuery(rawQuery string) []KeyValue {
	if rawQuery == "" {
		return []KeyValue{}
	}
	parts := strings.Split(rawQuery, "&")
	out := make([]KeyValue, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		k, v, hasEq := strings.Cut(p, "=")
		dk, err := url.QueryUnescape(k)
		if err != nil {
			dk = k
		}
		dv := ""
		if hasEq {
			dv, err = url.QueryUnescape(v)
			if err != nil {
				dv = v
			}
		}
		out = append(out, KeyValue{Key: dk, Value: dv})
	}
	return out
}

func parseHARTimeMs(s string) int64 {
	if s == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UnixMilli()
	}
	return 0
}

func nonNegativeRound(v float64) int64 {
	if v <= 0 {
		return 0
	}
	return int64(math.Round(v))
}

func findHeaderValue(headers []KeyValue, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Key, name) {
			return h.Value
		}
	}
	return ""
}

func keyValuesToHAR(kvs []KeyValue) []harNVP {
	out := make([]harNVP, 0, len(kvs))
	for _, kv := range kvs {
		out = append(out, harNVP{Name: kv.Key, Value: kv.Value})
	}
	return out
}

func harToKeyValues(nvps []harNVP) []KeyValue {
	out := make([]KeyValue, 0, len(nvps))
	for _, nvp := range nvps {
		out = append(out, KeyValue{Key: nvp.Name, Value: nvp.Value})
	}
	return out
}

func cloneStringSlice(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneKeyValues(in []KeyValue) []KeyValue {
	out := make([]KeyValue, len(in))
	copy(out, in)
	return out
}

func cloneSummary(s EntrySummary) EntrySummary {
	s.MatchedRules = cloneStringSlice(s.MatchedRules)
	return s
}

func cloneEntryDetail(d EntryDetail) EntryDetail {
	d.MatchedRules = cloneStringSlice(d.MatchedRules)
	d.QueryParams = cloneKeyValues(d.QueryParams)
	d.ReqHeaders = cloneKeyValues(d.ReqHeaders)
	d.ReqCookies = cloneKeyValues(d.ReqCookies)
	d.ResHeaders = cloneKeyValues(d.ResHeaders)
	d.ResCookies = cloneKeyValues(d.ResCookies)

	skipped := make([]SkippedRuleInfo, len(d.SkippedRules))
	copy(skipped, d.SkippedRules)
	d.SkippedRules = skipped

	frames := make([]WSFrame, len(d.WSFrames))
	copy(frames, d.WSFrames)
	d.WSFrames = frames
	return d
}

func normalizeEntrySlices(d *EntryDetail) {
	if d.MatchedRules == nil {
		d.MatchedRules = []string{}
	}
	if d.QueryParams == nil {
		d.QueryParams = []KeyValue{}
	}
	if d.ReqHeaders == nil {
		d.ReqHeaders = []KeyValue{}
	}
	if d.ReqCookies == nil {
		d.ReqCookies = []KeyValue{}
	}
	if d.ResHeaders == nil {
		d.ResHeaders = []KeyValue{}
	}
	if d.ResCookies == nil {
		d.ResCookies = []KeyValue{}
	}
	if d.SkippedRules == nil {
		d.SkippedRules = []SkippedRuleInfo{}
	}
	if d.WSFrames == nil {
		d.WSFrames = []WSFrame{}
	}
}
