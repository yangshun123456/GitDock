package proxy

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestSessionStoreRingAndHARRoundTrip(t *testing.T) {
	// 1. maxEntries=3 写入 5 条，验证仅剩最新 3 条（FIFO 淘汰）且 GetDetail 查不到旧 ID
	store := NewSessionStore(3)
	var ids []string
	for i := 1; i <= 5; i++ {
		sum := store.Add(EntryDetail{
			Method:      "GET",
			Scheme:      "https",
			Host:        "api.example.com",
			Path:        fmt.Sprintf("/items/%d", i),
			URL:         fmt.Sprintf("https://api.example.com/items/%d", i),
			Status:      200,
			ContentType: "application/json",
			StartedAt:   1700000000000 + int64(i*1000),
		})
		ids = append(ids, sum.ID)
	}

	summaries := store.ListSummaries()
	if len(summaries) != 3 {
		t.Fatalf("expected 3 summaries after FIFO eviction, got %d", len(summaries))
	}
	for idx, wantID := range ids[2:] {
		if summaries[idx].ID != wantID {
			t.Fatalf("summary[%d].ID = %q, want %q", idx, summaries[idx].ID, wantID)
		}
	}
	for _, evictedID := range ids[:2] {
		if _, ok := store.GetDetail(evictedID); ok {
			t.Fatalf("expected evicted ID %q to be absent from GetDetail", evictedID)
		}
	}
	if _, ok := store.GetDetail(ids[4]); !ok {
		t.Fatalf("expected latest ID %q to exist in GetDetail", ids[4])
	}

	// 2. AppendWSFrame 写入 1005 帧，验证上限裁剪到 1000 帧且单帧 >256KB 被截断
	wsID := ids[4]
	oversizedText := strings.Repeat("A", MaxWSFrameBytes+4096)
	for i := 1; i <= 1005; i++ {
		payload := fmt.Sprintf("msg-%d", i)
		if i == 1005 {
			payload = oversizedText
		}
		ok := store.AppendWSFrame(wsID, WSFrame{
			Direction:   "recv",
			Opcode:      1,
			Type:        "text",
			Payload:     payload,
			TimestampMs: 1700000005000 + int64(i),
		})
		if !ok {
			t.Fatalf("AppendWSFrame(%d) returned false", i)
		}
	}
	if ok := store.AppendWSFrame("missing-id", WSFrame{Payload: "x"}); ok {
		t.Fatalf("expected AppendWSFrame for unknown ID to return false")
	}

	wsDetail, ok := store.GetDetail(wsID)
	if !ok {
		t.Fatalf("expected wsDetail to exist")
	}
	if len(wsDetail.WSFrames) != MaxWSFramesPerConn {
		t.Fatalf("expected %d WSFrames, got %d", MaxWSFramesPerConn, len(wsDetail.WSFrames))
	}
	if wsDetail.WSFrames[0].Payload != "msg-6" {
		t.Fatalf("expected oldest kept WS frame payload 'msg-6', got %q", wsDetail.WSFrames[0].Payload)
	}
	lastFrame := wsDetail.WSFrames[len(wsDetail.WSFrames)-1]
	if !lastFrame.Truncated {
		t.Fatalf("expected oversized WS frame to be marked Truncated=true")
	}
	if len(lastFrame.Payload) > MaxWSFrameBytes {
		t.Fatalf("expected truncated WS payload <= %d bytes, got %d", MaxWSFrameBytes, len(lastFrame.Payload))
	}
	if lastFrame.Size != len(oversizedText) {
		t.Fatalf("expected original size %d recorded on truncated frame, got %d", len(oversizedText), lastFrame.Size)
	}

	// Also verify binary WS frame >256KB truncation via PayloadBase64.
	oversizedBin := bytes.Repeat([]byte{0xff, 0x00, 0xab}, (MaxWSFrameBytes/3)+2000)
	if !store.AppendWSFrame(wsID, WSFrame{
		Direction:     "send",
		Opcode:        2,
		Type:          "binary",
		PayloadBase64: base64.StdEncoding.EncodeToString(oversizedBin),
	}) {
		t.Fatalf("expected binary AppendWSFrame to succeed")
	}
	wsDetail, _ = store.GetDetail(wsID)
	binFrame := wsDetail.WSFrames[len(wsDetail.WSFrames)-1]
	if !binFrame.Truncated {
		t.Fatalf("expected oversized binary WS frame to be marked Truncated=true")
	}
	decodedWSBin, err := base64.StdEncoding.DecodeString(binFrame.PayloadBase64)
	if err != nil {
		t.Fatalf("failed to decode truncated binary WS PayloadBase64: %v", err)
	}
	if len(decodedWSBin) != MaxWSFrameBytes {
		t.Fatalf("expected truncated binary WS payload length %d, got %d", MaxWSFrameBytes, len(decodedWSBin))
	}

	// 3. ExportHAR 导出含请求头、JSON 响应体、二进制 Base64 响应体的条目，再 ImportHAR 到新 Store
	harStore := NewSessionStore(10)
	jsonEntry := harStore.Add(EntryDetail{
		Method:      "POST",
		Scheme:      "https",
		Host:        "api.example.com",
		Path:        "/v1/orders",
		URL:         "https://api.example.com/v1/orders?dryRun=1",
		Status:      201,
		StatusText:  "Created",
		ContentType: "application/json",
		Protocol:    "HTTP/1.1",
		StartedAt:   1700000010000,
		DurationMs:  42,
		QueryParams: []KeyValue{{Key: "dryRun", Value: "1"}},
		ReqHeaders: []KeyValue{
			{Key: "Content-Type", Value: "application/json"},
			{Key: "X-Trace-Id", Value: "trace-123"},
		},
		ReqCookies: []KeyValue{{Key: "sid", Value: "abc"}},
		ReqBody:    `{"item":"book","qty":2}`,
		ResHeaders: []KeyValue{
			{Key: "Content-Type", Value: "application/json"},
			{Key: "X-Server", Value: "gitdock-test"},
		},
		ResCookies: []KeyValue{{Key: "pref", Value: "dark"}},
		ResBody:    `{"orderId":"ord-99","ok":true}`,
		Timing: EntryTiming{
			DNSMs:      3,
			ConnectMs:  7,
			TLSMs:      11,
			TTFBMs:     15,
			DownloadMs: 6,
			TotalMs:    42,
		},
	})

	binaryPayload := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0xff, 0xfe}
	binaryB64 := base64.StdEncoding.EncodeToString(binaryPayload)
	binEntry := harStore.Add(EntryDetail{
		Method:          "GET",
		Scheme:          "https",
		Host:            "cdn.example.com",
		Path:            "/logo.png",
		URL:             "https://cdn.example.com/logo.png",
		Status:          200,
		StatusText:      "OK",
		ContentType:     "image/png",
		Protocol:        "HTTP/2.0",
		StartedAt:       1700000020000,
		DurationMs:      18,
		ReqHeaders:      []KeyValue{{Key: "Accept", Value: "image/png"}},
		ResHeaders:      []KeyValue{{Key: "Content-Type", Value: "image/png"}},
		ResBodyBase64:   binaryB64,
		ResBodyIsBinary: true,
		ResSize:         int64(len(binaryPayload)),
	})

	harBytes, err := harStore.ExportHAR(nil)
	if err != nil {
		t.Fatalf("ExportHAR failed: %v", err)
	}

	var parsed struct {
		Log struct {
			Version string `json:"version"`
			Creator struct {
				Name string `json:"name"`
			} `json:"creator"`
			Entries []struct {
				Response struct {
					Content struct {
						Text     string `json:"text"`
						Encoding string `json:"encoding"`
					} `json:"content"`
				} `json:"response"`
			} `json:"entries"`
		} `json:"log"`
	}
	if err := json.Unmarshal(harBytes, &parsed); err != nil {
		t.Fatalf("ExportHAR output invalid JSON: %v", err)
	}
	if parsed.Log.Version != "1.2" {
		t.Fatalf("expected HAR log.version '1.2', got %q", parsed.Log.Version)
	}
	if parsed.Log.Creator.Name != "GitDock" {
		t.Fatalf("expected HAR log.creator.name 'GitDock', got %q", parsed.Log.Creator.Name)
	}
	if len(parsed.Log.Entries) != 2 {
		t.Fatalf("expected 2 HAR entries, got %d", len(parsed.Log.Entries))
	}
	if parsed.Log.Entries[1].Response.Content.Encoding != "base64" {
		t.Fatalf("expected binary response encoding 'base64', got %q", parsed.Log.Entries[1].Response.Content.Encoding)
	}

	importedStore := NewSessionStore(10)
	importedSummaries, err := importedStore.ImportHAR(harBytes)
	if err != nil {
		t.Fatalf("ImportHAR failed: %v", err)
	}
	if len(importedSummaries) != 2 {
		t.Fatalf("expected 2 imported summaries, got %d", len(importedSummaries))
	}

	for i, s := range importedSummaries {
		if !s.Imported {
			t.Fatalf("expected imported summary[%d].Imported == true", i)
		}
		if s.ID == "" || s.ID == jsonEntry.ID || s.ID == binEntry.ID {
			t.Fatalf("expected fresh UUID on imported entry[%d], got %q", i, s.ID)
		}
	}
	if importedSummaries[0].Seq != 1 || importedSummaries[1].Seq != 2 {
		t.Fatalf("expected monotonic seq [1, 2], got [%d, %d]", importedSummaries[0].Seq, importedSummaries[1].Seq)
	}

	gotJSON, ok := importedStore.GetDetail(importedSummaries[0].ID)
	if !ok {
		t.Fatalf("expected imported JSON entry detail to exist")
	}
	if gotJSON.Method != "POST" || gotJSON.URL != "https://api.example.com/v1/orders?dryRun=1" ||
		gotJSON.Scheme != "https" || gotJSON.Host != "api.example.com" || gotJSON.Path != "/v1/orders" ||
		gotJSON.Status != 201 || gotJSON.ReqBody != `{"item":"book","qty":2}` ||
		gotJSON.ResBody != `{"orderId":"ord-99","ok":true}` || !gotJSON.Imported {
		t.Fatalf("imported JSON entry mismatch: %+v", gotJSON)
	}
	if len(gotJSON.ReqHeaders) != 2 || gotJSON.ReqHeaders[1] != (KeyValue{Key: "X-Trace-Id", Value: "trace-123"}) {
		t.Fatalf("imported ReqHeaders mismatch: %+v", gotJSON.ReqHeaders)
	}
	if len(gotJSON.QueryParams) != 1 || gotJSON.QueryParams[0] != (KeyValue{Key: "dryRun", Value: "1"}) {
		t.Fatalf("imported QueryParams mismatch: %+v", gotJSON.QueryParams)
	}
	if len(gotJSON.ReqCookies) != 1 || gotJSON.ReqCookies[0] != (KeyValue{Key: "sid", Value: "abc"}) {
		t.Fatalf("imported ReqCookies mismatch: %+v", gotJSON.ReqCookies)
	}

	gotBin, ok := importedStore.GetDetail(importedSummaries[1].ID)
	if !ok {
		t.Fatalf("expected imported binary entry detail to exist")
	}
	if !gotBin.ResBodyIsBinary || gotBin.ResBodyBase64 != binaryB64 || !gotBin.Imported {
		t.Fatalf("imported binary entry mismatch: isBinary=%v b64=%q want=%q", gotBin.ResBodyIsBinary, gotBin.ResBodyBase64, binaryB64)
	}
}

func TestSessionStoreExportFilterAndImportEdgeCases(t *testing.T) {
	store := NewSessionStore(10)
	e1 := store.Add(EntryDetail{Method: "GET", URL: "https://a.test/1", Status: 200, ResBody: "one"})
	_ = store.Add(EntryDetail{Method: "GET", URL: "https://a.test/2", Status: 200, ResBody: "two"})
	e3 := store.Add(EntryDetail{Method: "GET", URL: "https://a.test/3", Status: 200, ResBody: "three"})

	// Pass IDs in reverse order and with an unknown ID; export must return matching IDs in capture order.
	raw, err := store.ExportHAR([]string{e3.ID, "non-existent", e1.ID, e1.ID})
	if err != nil {
		t.Fatalf("ExportHAR filtered failed: %v", err)
	}
	other := NewSessionStore(10)
	sums, err := other.ImportHAR(raw)
	if err != nil {
		t.Fatalf("ImportHAR filtered failed: %v", err)
	}
	if len(sums) != 2 || sums[0].URL != "https://a.test/1" || sums[1].URL != "https://a.test/3" {
		t.Fatalf("expected capture order [1, 3], got %+v", sums)
	}

	// Base64-encoded UTF-8 text in HAR should decode back to ResBody text.
	textHAR := []byte(`{
		"log": {
			"version": "1.2",
			"creator": {"name": "Chrome", "version": "120"},
			"entries": [{
				"startedDateTime": "2026-12-15T01:00:00Z",
				"time": 12,
				"request": {"method": "GET", "url": "https://example.com/hello?k=v"},
				"response": {
					"status": 200,
					"statusText": "OK",
					"content": {
						"mimeType": "text/plain",
						"text": "` + base64.StdEncoding.EncodeToString([]byte("hello utf8 world")) + `",
						"encoding": "base64"
					}
				}
			}]
		}
	}`)
	sums, err = other.ImportHAR(textHAR)
	if err != nil {
		t.Fatalf("ImportHAR base64 UTF-8 failed: %v", err)
	}
	det, ok := other.GetDetail(sums[0].ID)
	if !ok {
		t.Fatalf("expected imported UTF-8 entry")
	}
	if det.ResBodyIsBinary || det.ResBody != "hello utf8 world" {
		t.Fatalf("expected UTF-8 base64 content to decode as text, got isBinary=%v body=%q", det.ResBodyIsBinary, det.ResBody)
	}
	if len(det.QueryParams) != 1 || det.QueryParams[0] != (KeyValue{Key: "k", Value: "v"}) {
		t.Fatalf("expected fallback query parse from URL, got %+v", det.QueryParams)
	}

	if _, err := other.ImportHAR([]byte(`not-json`)); err == nil {
		t.Fatalf("expected error on malformed HAR JSON")
	}
	if _, err := other.ImportHAR([]byte(`{}`)); err == nil {
		t.Fatalf("expected error on missing HAR log object")
	}
}

func TestSessionStoreUpdateResizeClearAndConcurrency(t *testing.T) {
	store := NewSessionStore(0) // default 3000
	if store.maxEntries != DefaultMaxEntries {
		t.Fatalf("expected default maxEntries %d, got %d", DefaultMaxEntries, store.maxEntries)
	}

	// SetMaxEntries clamps to [MinMaxEntries, MaxMaxEntries].
	store.SetMaxEntries(10)
	if store.maxEntries != MinMaxEntries {
		t.Fatalf("expected clamped min maxEntries %d, got %d", MinMaxEntries, store.maxEntries)
	}
	store.SetMaxEntries(999999)
	if store.maxEntries != MaxMaxEntries {
		t.Fatalf("expected clamped max maxEntries %d, got %d", MaxMaxEntries, store.maxEntries)
	}

	// Add 600 entries, then shrink to 500 -> oldest 100 evicted.
	var added []string
	for i := 0; i < 600; i++ {
		s := store.Add(EntryDetail{
			Method:       "GET",
			URL:          fmt.Sprintf("https://example.com/%d", i),
			MatchedRules: []string{"r1"},
		})
		added = append(added, s.ID)
	}
	store.SetMaxEntries(500)
	if got := len(store.ListSummaries()); got != 500 {
		t.Fatalf("expected 500 entries after shrink, got %d", got)
	}
	if _, ok := store.GetDetail(added[99]); ok {
		t.Fatalf("expected entry 99 to be evicted on shrink")
	}
	if _, ok := store.GetDetail(added[100]); !ok {
		t.Fatalf("expected entry 100 to survive shrink")
	}

	// Update + snapshot isolation check.
	updated, ok := store.Update(added[100], func(d *EntryDetail) {
		d.Status = 202
		d.MatchedRules = append(d.MatchedRules, "r2")
	})
	if !ok || updated.Status != 202 || len(updated.MatchedRules) != 2 {
		t.Fatalf("unexpected Update result: ok=%v sum=%+v", ok, updated)
	}
	if _, ok := store.Update("missing", func(d *EntryDetail) {}); ok {
		t.Fatalf("expected Update on missing ID to return false")
	}

	snap, ok := store.GetDetail(added[100])
	if !ok {
		t.Fatalf("expected entry 100")
	}
	snap.MatchedRules[0] = "mutated-externally"
	snap2, _ := store.GetDetail(added[100])
	if snap2.MatchedRules[0] != "r1" {
		t.Fatalf("GetDetail returned shared slice backing array: %+v", snap2.MatchedRules)
	}

	// Concurrent stress under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				sum := store.Add(EntryDetail{
					Method: "POST",
					URL:    fmt.Sprintf("https://conc.test/%d/%d", worker, j),
				})
				store.Update(sum.ID, func(d *EntryDetail) {
					d.Status = 200
					d.ResBody = "ok"
				})
				store.AppendWSFrame(sum.ID, WSFrame{Payload: "ping"})
				_, _ = store.GetDetail(sum.ID)
				_ = store.ListSummaries()
			}
		}(g)
	}
	wg.Wait()

	store.Clear()
	if got := len(store.ListSummaries()); got != 0 {
		t.Fatalf("expected 0 entries after Clear, got %d", got)
	}
}
