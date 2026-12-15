package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type threadSafeSysProxyDriver struct {
	mu            sync.Mutex
	current       SystemProxySnapshot
	pointingPorts map[int]bool

	captureCalls int
	applyCalls   []int
	restoreCalls []SystemProxySnapshot
	captureErr   error
	applyErr     error
	restoreErr   error
}

func newThreadSafeSysProxyDriver(initial SystemProxySnapshot) *threadSafeSysProxyDriver {
	return &threadSafeSysProxyDriver{
		current:       initial,
		pointingPorts: make(map[int]bool),
	}
}

func (d *threadSafeSysProxyDriver) CaptureSnapshot() (SystemProxySnapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.captureCalls++
	if d.captureErr != nil {
		return SystemProxySnapshot{}, d.captureErr
	}
	return d.current, nil
}

func (d *threadSafeSysProxyDriver) ApplyGitDockProxy(port int, snap SystemProxySnapshot) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.applyCalls = append(d.applyCalls, port)
	if d.applyErr != nil {
		return d.applyErr
	}
	d.pointingPorts = map[int]bool{port: true}
	return nil
}

func (d *threadSafeSysProxyDriver) RestoreSnapshot(snap SystemProxySnapshot) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.restoreCalls = append(d.restoreCalls, snap)
	if d.restoreErr != nil {
		return d.restoreErr
	}
	d.current = snap
	d.pointingPorts = make(map[int]bool)
	return nil
}

func (d *threadSafeSysProxyDriver) IsPointingToPort(port int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pointingPorts[port]
}

func (d *threadSafeSysProxyDriver) stats() (applyCalls []int, restoreCount int, pointing map[int]bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ac := append([]int(nil), d.applyCalls...)
	pm := make(map[int]bool, len(d.pointingPorts))
	for k, v := range d.pointingPorts {
		pm[k] = v
	}
	return ac, len(d.restoreCalls), pm
}

func pickFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pickFreePort: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	return u
}

func TestManagerReplayCurlAndShutdown(t *testing.T) {
	// 1. BuildCurlCommand 正确转义含单引号/换行 JSON Body 与 Header，过滤 hop-by-hop，并优雅处理空/二进制 Body
	bodyWithQuotesAndNewlines := "{\n  \"user\": \"O'Reilly\",\n  \"note\": \"line1's\\nline2\"\n}"
	curlCmd := BuildCurlCommand(EntryDetail{
		Method: "POST",
		URL:    "https://api.example.com/v1/items?name=a'b",
		ReqHeaders: []KeyValue{
			{Key: "Host", Value: "api.example.com"},
			{Key: "Content-Length", Value: "123"},
			{Key: "Proxy-Connection", Value: "keep-alive"},
			{Key: "Connection", Value: "close"},
			{Key: "Content-Type", Value: "application/json"},
			{Key: "X-Custom-Quote", Value: "it's working"},
		},
		ReqBody: bodyWithQuotesAndNewlines,
	})
	if !strings.HasPrefix(curlCmd, "curl -X POST 'https://api.example.com/v1/items?name=a'\\''b'") {
		t.Fatalf("unexpected curl prefix: %s", curlCmd)
	}
	if strings.Contains(curlCmd, "Host:") || strings.Contains(curlCmd, "Content-Length:") ||
		strings.Contains(curlCmd, "Proxy-Connection:") || strings.Contains(curlCmd, "Connection:") {
		t.Fatalf("expected hop-by-hop headers to be omitted: %s", curlCmd)
	}
	if !strings.Contains(curlCmd, `-H 'Content-Type: application/json'`) {
		t.Fatalf("missing Content-Type header in curl: %s", curlCmd)
	}
	if !strings.Contains(curlCmd, `-H 'X-Custom-Quote: it'\''s working'`) {
		t.Fatalf("expected single quote escaping in header: %s", curlCmd)
	}
	if !strings.Contains(curlCmd, `--data-raw '`) || !strings.Contains(curlCmd, `O'\''Reilly`) || !strings.Contains(curlCmd, "\n") {
		t.Fatalf("expected escaped single quotes and preserved newlines in --data-raw: %s", curlCmd)
	}

	emptyCurl := BuildCurlCommand(EntryDetail{
		Method: "GET",
		URL:    "http://example.com/ping",
	})
	if strings.Contains(emptyCurl, "--data-raw") {
		t.Fatalf("empty body should omit --data-raw: %s", emptyCurl)
	}

	binCurl := BuildCurlCommand(EntryDetail{
		Method:          "POST",
		URL:             "http://example.com/upload",
		ReqBodyIsBinary: true,
		ReqBodyBase64:   base64.StdEncoding.EncodeToString([]byte{0x00, 0x01, 0xff, 0xfe}),
	})
	if strings.ContainsRune(binCurl, '\x00') || strings.Contains(binCurl, "--data-raw") {
		t.Fatalf("binary body must not leak NUL bytes or raw binary into --data-raw: %s", binCurl)
	}

	// Upstream test server for SendCustomRequest, Replay, batch test, and Breakpoint Shutdown test.
	var hitCount atomic.Int32
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hitCount.Add(1)
		reqBody, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Server-Hit", fmt.Sprintf("%d", n))
		_, _ = fmt.Fprintf(w, `{"path":%q,"method":%q,"hdr":%q,"body":%q}`,
			r.URL.RequestURI(), r.Method, r.Header.Get("X-Composer"), string(reqBody))
	}))
	defer upSrv.Close()

	dir := t.TempDir()
	driver := newThreadSafeSysProxyDriver(SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{
				Service: "Wi-Fi",
				Active:  true,
				Web:     ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890},
			},
		},
	})

	var batchMu sync.Mutex
	var batches [][]EntrySummary
	bpHitCh := make(chan BreakpointItem, 4)
	bpResolvedCh := make(chan string, 4)
	var statusMu sync.Mutex
	var statuses []ProxyStatus

	mgr, err := newManagerWithDriver(dir, ManagerCallbacks{
		OnEntriesBatch: func(batch []EntrySummary) {
			batchMu.Lock()
			cp := make([]EntrySummary, len(batch))
			copy(cp, batch)
			batches = append(batches, cp)
			batchMu.Unlock()
		},
		OnStatusChanged: func(st ProxyStatus) {
			statusMu.Lock()
			statuses = append(statuses, st)
			statusMu.Unlock()
		},
		OnBreakpointHit: func(item BreakpointItem) {
			select {
			case bpHitCh <- item:
			default:
			}
		},
		OnBreakpointResolved: func(id string) {
			select {
			case bpResolvedCh <- id:
			default:
			}
		},
	}, driver)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	// 2. 代理处于停止状态时调用 SendCustomRequest(applyRules=false) 仍可直连测试服并写入 SessionStore
	if mgr.GetStatus().Running {
		t.Fatalf("expected manager to start in stopped state")
	}

	// Ensure direct upstream for Step 2 & 3 since mock driver holds a non-listening Clash 127.0.0.1:7890 for Step 4.
	initCfg := mgr.GetConfig()
	initCfg.Upstream = UpstreamConfig{Mode: UpstreamModeDirect}
	if err := mgr.SaveConfig(initCfg); err != nil {
		t.Fatalf("SaveConfig direct: %v", err)
	}

	// Add a Mock rule that should be IGNORED when ApplyRules=false.
	if err := mgr.SaveRuleGroups([]RuleGroup{
		{
			ID:      "g-mock",
			Name:    "MockAndBP",
			Enabled: true,
			Rules: []Rule{
				{
					ID:         "r-mock",
					Name:       "MockOverride",
					Enabled:    true,
					Type:       RuleTypeMock,
					MatchType:  MatchTypeContains,
					Pattern:    "/compose-test",
					MockStatus: 418,
					MockBody:   "mocked",
				},
			},
		},
	}); err != nil {
		t.Fatalf("SaveRuleGroups: %v", err)
	}

	sent, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method: "POST",
		URL:    upSrv.URL + "/compose-test?x=1",
		Headers: []KeyValue{
			{Key: "X-Composer", Value: "from-stopped"},
			{Key: "Content-Type", Value: "application/json"},
		},
		Body:       `{"hello":"world"}`,
		ApplyRules: false,
	})
	if err != nil {
		t.Fatalf("SendCustomRequest when stopped failed: %v", err)
	}
	if sent.Status != http.StatusOK {
		t.Fatalf("expected 200 from upstream (bypassing mock), got %d (%s)", sent.Status, sent.ResBody)
	}
	if !strings.Contains(sent.ResBody, `"hdr":"from-stopped"`) || !strings.Contains(sent.ResBody, `\"hello\":\"world\"`) {
		t.Fatalf("unexpected response body: %s", sent.ResBody)
	}
	if len(mgr.ListEntries()) != 1 {
		t.Fatalf("expected 1 stored entry, got %d", len(mgr.ListEntries()))
	}

	replayed, err := mgr.Replay(context.Background(), sent.ID)
	if err != nil {
		t.Fatalf("Replay failed: %v", err)
	}
	if replayed.ID == sent.ID || replayed.Status != http.StatusOK {
		t.Fatalf("expected distinct replayed 200 entry, got id=%s status=%d", replayed.ID, replayed.Status)
	}

	// Clear before batching check
	mgr.ClearEntries()
	batchMu.Lock()
	batches = nil
	batchMu.Unlock()

	// 3. 短时间产生 20 条记录，验证 OnEntriesBatch 在 80ms 窗口内合并推送（回调次数 << 20）
	for i := 0; i < 20; i++ {
		_, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
			Method:     "GET",
			URL:        fmt.Sprintf("%s/batch/%d", upSrv.URL, i),
			ApplyRules: false,
		})
		if err != nil {
			t.Fatalf("batch SendCustomRequest %d failed: %v", i, err)
		}
	}

	deadline := time.Now().Add(1 * time.Second)
	totalFlushed := 0
	batchCount := 0
	for time.Now().Before(deadline) {
		batchMu.Lock()
		totalFlushed = 0
		for _, b := range batches {
			totalFlushed += len(b)
		}
		batchCount = len(batches)
		batchMu.Unlock()
		if totalFlushed == 20 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if totalFlushed != 20 {
		t.Fatalf("expected 20 flushed entries, got %d in %d batches", totalFlushed, batchCount)
	}
	if batchCount >= 10 {
		t.Fatalf("expected 80ms batching to coalesce 20 entries into << 20 callbacks, got %d", batchCount)
	}

	// 4. [Review Focus #5] 存在挂起断点时调用 Shutdown()，立即放行断点并还原系统代理，不死锁
	cfg := mgr.GetConfig()
	cfg.Port = pickFreePort(t)
	cfg.SystemProxyOnStart = true
	cfg.BreakpointsEnabled = true
	cfg.BreakpointTimeoutSec = 120
	cfg.Upstream = UpstreamConfig{Mode: UpstreamModeDirect}
	cfg.RuleGroups = []RuleGroup{
		{
			ID:      "g-bp",
			Name:    "BP",
			Enabled: true,
			Rules: []Rule{
				{
					ID:        "r-bp-req",
					Name:      "PauseMe",
					Enabled:   true,
					Type:      RuleTypeBreakpointRequest,
					MatchType: MatchTypeContains,
					Pattern:   "/pause-on-shutdown",
				},
			},
		},
	}
	if err := mgr.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	st, err := mgr.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !st.Running || !st.SystemProxyEnabled {
		t.Fatalf("expected proxy running with system proxy enabled, got %+v", st)
	}
	if !driver.IsPointingToPort(st.Port) {
		t.Fatalf("expected mock sysProxy driver pointing to port %d", st.Port)
	}

	// Send request through proxy that hits the request breakpoint.
	proxyClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(mustParseURL(t, fmt.Sprintf("http://127.0.0.1:%d", st.Port))),
		},
		Timeout: 5 * time.Second,
	}
	reqDone := make(chan error, 1)
	go func() {
		resp, err := proxyClient.Get(upSrv.URL + "/pause-on-shutdown")
		if err != nil {
			reqDone <- err
			return
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			reqDone <- fmt.Errorf("unexpected status %d", resp.StatusCode)
			return
		}
		reqDone <- nil
	}()

	select {
	case hit := <-bpHitCh:
		if hit.Stage != BreakpointStageRequest {
			t.Fatalf("expected request breakpoint hit, got %+v", hit)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for breakpoint hit")
	}

	// Verify Shutdown unblocks the breakpoint, finishes the in-flight request, restores system proxy, and is idempotent.
	shutdownDone := make(chan struct{})
	go func() {
		mgr.Shutdown()
		mgr.Shutdown() // idempotent second call
		close(shutdownDone)
	}()

	select {
	case <-shutdownDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("Shutdown deadlocked while breakpoint was pending")
	}

	select {
	case <-bpResolvedCh:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected OnBreakpointResolved on Shutdown")
	}

	select {
	case rErr := <-reqDone:
		if rErr != nil {
			t.Fatalf("paused request failed after Shutdown release: %v", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("paused HTTP request did not unblock on Shutdown")
	}

	_, restoreCount, pointing := driver.stats()
	if restoreCount == 0 || pointing[st.Port] {
		t.Fatalf("expected system proxy restored on Shutdown (restoreCount=%d, pointing=%v)", restoreCount, pointing)
	}
	if _, statErr := os.Stat(filepath.Join(dir, sysProxyBackupFileName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected sysproxy-backup.json removed after Shutdown, got err=%v", statErr)
	}
	if mgr.GetStatus().Running || mgr.GetStatus().SystemProxyEnabled {
		t.Fatalf("expected stopped status after Shutdown, got %+v", mgr.GetStatus())
	}
}

func TestManagerComposerApplyRulesToggle(t *testing.T) {
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("real-upstream:" + r.Header.Get("X-Rewritten")))
	}))
	defer upSrv.Close()

	dir := t.TempDir()
	driver := newThreadSafeSysProxyDriver(SystemProxySnapshot{OS: "darwin"})
	mgr, err := newManagerWithDriver(dir, ManagerCallbacks{}, driver)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	if err := mgr.SaveRuleGroups([]RuleGroup{
		{
			ID:      "g1",
			Name:    "Rules",
			Enabled: true,
			Rules: []Rule{
				{
					ID:         "r-rw",
					Name:       "AddHdr",
					Enabled:    true,
					Type:       RuleTypeRewriteRequest,
					MatchType:  MatchTypeContains,
					Pattern:    "/rewrite-me",
					HeaderMods: []HeaderMod{{Op: "set", Key: "X-Rewritten", Value: "yes"}},
				},
				{
					ID:         "r-mock",
					Name:       "MockMe",
					Enabled:    true,
					Type:       RuleTypeMock,
					MatchType:  MatchTypeContains,
					Pattern:    "/mock-me",
					MockStatus: 201,
					MockBody:   `{"mocked":true}`,
				},
			},
		},
	}); err != nil {
		t.Fatalf("SaveRuleGroups: %v", err)
	}

	// Stopped state with ApplyRules=true: runs Request Rewrite against upstream!
	resRW, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method:     "GET",
		URL:        upSrv.URL + "/rewrite-me",
		ApplyRules: true,
	})
	if err != nil {
		t.Fatalf("SendCustomRequest(ApplyRules=true) rewrite failed: %v", err)
	}
	if resRW.ResBody != "real-upstream:yes" {
		t.Fatalf("expected rewritten header reflected in upstream response, got %q", resRW.ResBody)
	}
	if len(resRW.MatchedRules) == 0 {
		t.Fatalf("expected matched rules populated")
	}

	// Stopped state with ApplyRules=true: hits Mock rule!
	resMock, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method:     "GET",
		URL:        upSrv.URL + "/mock-me",
		ApplyRules: true,
	})
	if err != nil {
		t.Fatalf("SendCustomRequest(ApplyRules=true) mock failed: %v", err)
	}
	if resMock.Status != 201 || resMock.ResBody != `{"mocked":true}` {
		t.Fatalf("expected mock 201 response, got status=%d body=%q", resMock.Status, resMock.ResBody)
	}

	// ApplyRules=false bypasses Mock rule!
	resNoRules, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method:     "GET",
		URL:        upSrv.URL + "/mock-me",
		ApplyRules: false,
	})
	if err != nil {
		t.Fatalf("SendCustomRequest(ApplyRules=false) failed: %v", err)
	}
	if resNoRules.Status != 200 || resNoRules.ResBody != "real-upstream:" {
		t.Fatalf("expected upstream 200 bypassing mock, got status=%d body=%q", resNoRules.Status, resNoRules.ResBody)
	}
}

func TestManagerPortConflictAndAllowLANRestart(t *testing.T) {
	// Occupy basePort so Manager must fall back to basePort+1..basePort+20.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}
	defer blocker.Close()
	occupiedPort := blocker.Addr().(*net.TCPAddr).Port

	dir := t.TempDir()
	origSnap := SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{Service: "Wi-Fi", Active: true, Web: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890}},
		},
	}
	driver := newThreadSafeSysProxyDriver(origSnap)
	mgr, err := newManagerWithDriver(dir, ManagerCallbacks{}, driver)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	cfg := mgr.GetConfig()
	cfg.Port = occupiedPort
	cfg.AllowLAN = false
	cfg.SystemProxyOnStart = true
	if err := mgr.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	st, err := mgr.Start()
	if err != nil {
		t.Fatalf("Start with occupied port failed: %v", err)
	}
	if st.Port <= occupiedPort || st.Port > occupiedPort+20 {
		t.Fatalf("expected fallback port in (%d..%d], got %d", occupiedPort, occupiedPort+20, st.Port)
	}
	if st.ListenAddr != fmt.Sprintf("127.0.0.1:%d", st.Port) {
		t.Fatalf("unexpected ListenAddr %q", st.ListenAddr)
	}
	if !st.SystemProxyEnabled || !driver.IsPointingToPort(st.Port) {
		t.Fatalf("expected system proxy pointing to fallback port %d", st.Port)
	}

	// Toggle AllowLAN=true via SaveConfig while running -> smooth restart without losing original backup!
	cfg2 := mgr.GetConfig()
	cfg2.AllowLAN = true
	if err := mgr.SaveConfig(cfg2); err != nil {
		t.Fatalf("SaveConfig AllowLAN=true failed: %v", err)
	}

	st2 := mgr.GetStatus()
	if !st2.Running || !st2.AllowLAN || !strings.HasPrefix(st2.ListenAddr, "0.0.0.0:") {
		t.Fatalf("expected running on 0.0.0.0 with AllowLAN=true, got %+v", st2)
	}
	if !st2.SystemProxyEnabled {
		t.Fatalf("expected SystemProxyEnabled preserved across AllowLAN restart")
	}

	// Verify disk config persisted AllowLAN=false while runtime keeps AllowLAN=true.
	diskCfg, err := NewConfigStore(dir).Load()
	if err != nil {
		t.Fatalf("ConfigStore.Load: %v", err)
	}
	if diskCfg.AllowLAN {
		t.Fatalf("expected AllowLAN=false on disk")
	}
	if !mgr.GetConfig().AllowLAN {
		t.Fatalf("expected runtime GetConfig().AllowLAN=true")
	}

	// Verify restoreCount is still 0 (original backup was NOT overwritten or lost during restart).
	_, restoreCount, _ := driver.stats()
	if restoreCount != 0 {
		t.Fatalf("expected 0 restores during smooth restart, got %d", restoreCount)
	}

	// Stop must restore the original Clash proxy (port 7890), NOT 127.0.0.1:occupiedPort!
	if _, err := mgr.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	driver.mu.Lock()
	restored := driver.restoreCalls
	driver.mu.Unlock()
	if len(restored) != 1 || restored[0].Services[0].Web.Port != 7890 {
		t.Fatalf("expected original snapshot (port 7890) restored on Stop, got %+v", restored)
	}
}

func TestManagerAutoUpstreamPACAndFallback(t *testing.T) {
	// Upstream target server & intermediate HTTP proxy.
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("pac-target-ok"))
	}))
	defer targetSrv.Close()

	var viaUpstreamProxy atomic.Bool
	fakeUpstreamProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		viaUpstreamProxy.Store(true)
		resp, err := http.Get(r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer fakeUpstreamProxy.Close()
	upProxyHost := strings.TrimPrefix(fakeUpstreamProxy.URL, "http://")

	pacSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/good.pac" {
			_, _ = fmt.Fprintf(w, `function FindProxyForURL(url, host) { return "PROXY %s"; }`, upProxyHost)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer pacSrv.Close()

	// Case 1: valid PAC URL -> UpstreamKind == "pac", traffic chains through PAC proxy.
	dir1 := t.TempDir()
	driver1 := newThreadSafeSysProxyDriver(SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{
				Service:          "Wi-Fi",
				Active:           true,
				AutoProxyEnabled: true,
				AutoProxyURL:     pacSrv.URL + "/good.pac",
			},
		},
	})
	mgr1, err := newManagerWithDriver(dir1, ManagerCallbacks{}, driver1)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr1.Shutdown()

	cfg1 := mgr1.GetConfig()
	cfg1.Port = pickFreePort(t)
	cfg1.SystemProxyOnStart = true
	cfg1.Upstream = UpstreamConfig{Mode: UpstreamModeAuto}
	_ = mgr1.SaveConfig(cfg1)

	st1, err := mgr1.Start()
	if err != nil {
		t.Fatalf("Start PAC: %v", err)
	}
	if st1.UpstreamKind != "pac" || st1.PACError != "" {
		t.Fatalf("expected UpstreamKind=pac with empty PACError, got %+v", st1)
	}

	client1 := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(mustParseURL(t, fmt.Sprintf("http://127.0.0.1:%d", st1.Port)))},
	}
	resp, err := client1.Get(targetSrv.URL + "/hello")
	if err != nil {
		t.Fatalf("GET via PAC-chained proxy: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "pac-target-ok" || !viaUpstreamProxy.Load() {
		t.Fatalf("expected response via PAC upstream proxy, body=%q viaProxy=%v", string(body), viaUpstreamProxy.Load())
	}

	// Case 2: broken PAC URL -> falls back to direct and sets PACError on ProxyStatus.
	dir2 := t.TempDir()
	driver2 := newThreadSafeSysProxyDriver(SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{
				Service:          "Wi-Fi",
				Active:           true,
				AutoProxyEnabled: true,
				AutoProxyURL:     pacSrv.URL + "/broken.pac",
			},
		},
	})
	mgr2, err := newManagerWithDriver(dir2, ManagerCallbacks{}, driver2)
	if err != nil {
		t.Fatalf("newManagerWithDriver 2: %v", err)
	}
	defer mgr2.Shutdown()

	cfg2 := mgr2.GetConfig()
	cfg2.Port = pickFreePort(t)
	cfg2.SystemProxyOnStart = true
	cfg2.Upstream = UpstreamConfig{Mode: UpstreamModeAuto}
	_ = mgr2.SaveConfig(cfg2)

	st2, err := mgr2.Start()
	if err != nil {
		t.Fatalf("Start broken PAC should still succeed via direct fallback: %v", err)
	}
	if st2.UpstreamKind != "direct" || st2.PACError == "" {
		t.Fatalf("expected direct fallback with PACError populated, got %+v", st2)
	}
}

func TestManagerStartupRecoverAndManagementAPIs(t *testing.T) {
	dir := t.TempDir()
	driver := newThreadSafeSysProxyDriver(SystemProxySnapshot{OS: "darwin"})
	driver.pointingPorts[8899] = true

	// Seed leftover backup file as if process crashed while system proxy pointed to 8899.
	leftover := SystemProxySnapshot{
		OS:          "darwin",
		GitDockPort: 8899,
		Services: []ServiceProxyState{
			{Service: "Wi-Fi", Active: true},
		},
		CapturedAt: time.Now().UTC(),
	}
	if err := writeJSONAtomic(dir, filepath.Join(dir, sysProxyBackupFileName), leftover, 0o600); err != nil {
		t.Fatalf("write leftover backup: %v", err)
	}

	var recoveredMsg string
	mgr, err := newManagerWithDriver(dir, ManagerCallbacks{
		OnSysProxyRecovered: func(msg string) {
			recoveredMsg = msg
		},
	}, driver)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	recovered, msg := mgr.StartupRecover()
	if !recovered || msg == "" || recoveredMsg != msg {
		t.Fatalf("expected startup recovery callback, got recovered=%v msg=%q cb=%q", recovered, msg, recoveredMsg)
	}

	// Test AddHttpsRule, AddIgnoreTLSHost, UpdateThrottle, Cert, HAR, ToggleSystemProxy error when stopped.
	if err := mgr.AddHttpsRule("Api.Example.COM:443", "blacklist"); err != nil {
		t.Fatalf("AddHttpsRule blacklist: %v", err)
	}
	if err := mgr.AddHttpsRule("api.example.com", "blacklist"); err != nil {
		t.Fatalf("AddHttpsRule duplicate: %v", err)
	}
	if err := mgr.AddHttpsRule("debug.local", "whitelist"); err != nil {
		t.Fatalf("AddHttpsRule whitelist: %v", err)
	}
	if err := mgr.AddHttpsRule("bad.com", "unknown"); err == nil {
		t.Fatalf("expected error for invalid listType")
	}
	if err := mgr.AddIgnoreTLSHost("SelfSigned.Local:8443"); err != nil {
		t.Fatalf("AddIgnoreTLSHost: %v", err)
	}
	cfg := mgr.GetConfig()
	countBlack := 0
	for _, h := range cfg.HttpsBlacklist {
		if h == "api.example.com" {
			countBlack++
		}
	}
	if countBlack != 1 {
		t.Fatalf("expected deduplicated normalized host in blacklist, got %v", cfg.HttpsBlacklist)
	}
	if len(cfg.HttpsWhitelist) != 1 || cfg.HttpsWhitelist[0] != "debug.local" {
		t.Fatalf("unexpected whitelist: %v", cfg.HttpsWhitelist)
	}
	if len(cfg.IgnoreUpstreamTLSHosts) != 1 || cfg.IgnoreUpstreamTLSHosts[0] != "selfsigned.local" {
		t.Fatalf("unexpected ignore TLS hosts: %v", cfg.IgnoreUpstreamTLSHosts)
	}

	if err := mgr.UpdateThrottle(ThrottleConfig{Enabled: true, Preset: "3g"}); err != nil {
		t.Fatalf("UpdateThrottle: %v", err)
	}
	if mgr.GetConfig().Throttle.Preset != "3g" || !mgr.GetConfig().Throttle.Enabled {
		t.Fatalf("expected updated throttle config")
	}

	if _, err := mgr.ToggleSystemProxy(true); err == nil {
		t.Fatalf("expected ToggleSystemProxy(true) to fail when proxy is stopped")
	}

	if err := mgr.ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	certSt := mgr.GetCertStatus()
	if !certSt.Exists || certSt.CommonName != RootCACommonName {
		t.Fatalf("unexpected cert status: %+v", certSt)
	}
	exportPath := filepath.Join(t.TempDir(), "exported.crt")
	if err := mgr.ExportCert(exportPath); err != nil {
		t.Fatalf("ExportCert: %v", err)
	}
	if _, err := os.Stat(exportPath); err != nil {
		t.Fatalf("expected exported cert file: %v", err)
	}
	if _, err := mgr.RegenerateCert(); err != nil {
		t.Fatalf("RegenerateCert: %v", err)
	}
	if mgr.GetCertStatus().FingerprintSHA256 == certSt.FingerprintSHA256 {
		t.Fatalf("expected regenerated cert to have new fingerprint")
	}

	_ = mgr.GetLanAddresses()

	// HAR Import / Export / CopyCurl roundtrip
	harJSON := []byte(`{
	  "log": {
	    "version": "1.2",
	    "entries": [
	      {
	        "startedDateTime": "2026-12-15T00:00:00Z",
	        "time": 12,
	        "request": {
	          "method": "POST",
	          "url": "https://har.example.com/v1/login",
	          "httpVersion": "HTTP/1.1",
	          "cookies": [],
	          "headers": [{"name": "Content-Type", "value": "application/json"}],
	          "queryString": [],
	          "postData": {"mimeType": "application/json", "text": "{\"ok\":true}"},
	          "headersSize": -1,
	          "bodySize": 11
	        },
	        "response": {
	          "status": 200,
	          "statusText": "OK",
	          "httpVersion": "HTTP/1.1",
	          "cookies": [],
	          "headers": [],
	          "content": {"size": 2, "mimeType": "text/plain", "text": "ok"},
	          "redirectURL": "",
	          "headersSize": -1,
	          "bodySize": 2
	        }
	      }
	    ]
	  }
	}`)
	imported, err := mgr.ImportHAR(harJSON)
	if err != nil || len(imported) != 1 {
		t.Fatalf("ImportHAR: err=%v len=%d", err, len(imported))
	}
	detail, err := mgr.GetEntryDetail(imported[0].ID)
	if err != nil || detail.Host != "har.example.com" {
		t.Fatalf("GetEntryDetail: err=%v detail=%+v", err, detail)
	}
	curl, err := mgr.CopyCurl(imported[0].ID)
	if err != nil || !strings.Contains(curl, "https://har.example.com/v1/login") {
		t.Fatalf("CopyCurl: err=%v curl=%q", err, curl)
	}
	exported, err := mgr.ExportHAR(nil)
	if err != nil || !strings.Contains(string(exported), "har.example.com") {
		t.Fatalf("ExportHAR: err=%v", err)
	}
}

func TestManagerToggleSystemProxyAndIgnoreTLSHost(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("self-signed-ok"))
	}))
	defer tlsSrv.Close()

	dir := t.TempDir()
	driver := newThreadSafeSysProxyDriver(SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{Service: "Wi-Fi", Active: true, Web: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890}},
		},
	})
	mgr, err := newManagerWithDriver(dir, ManagerCallbacks{}, driver)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	cfg := mgr.GetConfig()
	cfg.Port = pickFreePort(t)
	cfg.SystemProxyOnStart = false
	cfg.VerifyUpstreamTLS = true
	cfg.Upstream = UpstreamConfig{Mode: UpstreamModeDirect}
	if err := mgr.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Self-signed TLS should fail when VerifyUpstreamTLS=true, and record UpstreamTLSError=true.
	failedDetail, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method: "GET",
		URL:    tlsSrv.URL + "/tls",
	})
	if err == nil || !failedDetail.HasError || !failedDetail.UpstreamTLSError {
		t.Fatalf("expected upstream TLS error detail, err=%v detail=%+v", err, failedDetail)
	}

	// Adding host via AddIgnoreTLSHost should allow subsequent request to succeed immediately.
	u := mustParseURL(t, tlsSrv.URL)
	if err := mgr.AddIgnoreTLSHost(u.Host); err != nil {
		t.Fatalf("AddIgnoreTLSHost: %v", err)
	}
	okDetail, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method: "GET",
		URL:    tlsSrv.URL + "/tls",
	})
	if err != nil || okDetail.Status != http.StatusOK || okDetail.ResBody != "self-signed-ok" {
		t.Fatalf("expected TLS bypass success after AddIgnoreTLSHost, err=%v detail=%+v", err, okDetail)
	}

	// Switch back to auto upstream and start without SystemProxyOnStart, then toggle system proxy on and off dynamically.
	cfg2 := mgr.GetConfig()
	cfg2.Upstream = UpstreamConfig{Mode: UpstreamModeAuto}
	if err := mgr.SaveConfig(cfg2); err != nil {
		t.Fatalf("SaveConfig auto: %v", err)
	}
	st, err := mgr.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if st.SystemProxyEnabled {
		t.Fatalf("expected SystemProxyEnabled=false initially")
	}

	stOn, err := mgr.ToggleSystemProxy(true)
	if err != nil || !stOn.SystemProxyEnabled || stOn.UpstreamKind != "http" {
		t.Fatalf("expected ToggleSystemProxy(true) to enable and chain upstream, err=%v st=%+v", err, stOn)
	}
	if !driver.IsPointingToPort(st.Port) {
		t.Fatalf("expected driver pointing to port %d", st.Port)
	}

	stOff, err := mgr.ToggleSystemProxy(false)
	if err != nil || stOff.SystemProxyEnabled {
		t.Fatalf("expected ToggleSystemProxy(false) to disable, err=%v st=%+v", err, stOff)
	}
	if driver.IsPointingToPort(st.Port) {
		t.Fatalf("expected driver restored after ToggleSystemProxy(false)")
	}
}

func TestManagerBreakpointsAndReplayValidation(t *testing.T) {
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("bp-edited:" + r.Header.Get("X-BP-Added")))
	}))
	defer upSrv.Close()

	dir := t.TempDir()
	driver := newThreadSafeSysProxyDriver(SystemProxySnapshot{OS: "darwin"})
	hitCh := make(chan BreakpointItem, 2)
	mgr, err := newManagerWithDriver(dir, ManagerCallbacks{
		OnBreakpointHit: func(item BreakpointItem) {
			hitCh <- item
		},
	}, driver)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	if err := mgr.SaveRuleGroups([]RuleGroup{
		{
			ID:      "g-bp",
			Name:    "BP",
			Enabled: true,
			Rules: []Rule{
				{
					ID:        "r-bp",
					Name:      "EditReq",
					Enabled:   true,
					Type:      RuleTypeBreakpointRequest,
					MatchType: MatchTypeContains,
					Pattern:   "/bp-target",
				},
			},
		},
	}); err != nil {
		t.Fatalf("SaveRuleGroups: %v", err)
	}

	done := make(chan EntryDetail, 1)
	errCh := make(chan error, 1)
	go func() {
		d, rErr := mgr.SendCustomRequest(context.Background(), ComposeRequest{
			Method:     "GET",
			URL:        upSrv.URL + "/bp-target",
			ApplyRules: true,
		})
		if rErr != nil {
			errCh <- rErr
			return
		}
		done <- d
	}()

	var hit BreakpointItem
	select {
	case hit = <-hitCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for breakpoint hit")
	}

	pending := mgr.GetPendingBreakpoints()
	if len(pending) != 1 || pending[0].ID != hit.ID {
		t.Fatalf("expected 1 pending breakpoint, got %+v", pending)
	}

	if err := mgr.ResolveBreakpoint(BreakpointDecision{
		ID:      hit.ID,
		Action:  BreakpointActionContinue,
		Headers: []KeyValue{{Key: "X-BP-Added", Value: "from-mgr"}},
	}); err != nil {
		t.Fatalf("ResolveBreakpoint: %v", err)
	}

	select {
	case d := <-done:
		if d.ResBody != "bp-edited:from-mgr" {
			t.Fatalf("expected edited header in response, got %q", d.ResBody)
		}
	case rErr := <-errCh:
		t.Fatalf("SendCustomRequest with breakpoint failed: %v", rErr)
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for resolved request")
	}

	// Validation errors for SendCustomRequest / Replay / CopyCurl / GetEntryDetail
	if _, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{URL: "ftp://example.com"}); err == nil {
		t.Fatalf("expected error for unsupported scheme")
	}
	if _, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{URL: upSrv.URL, BodyBase64: "!!!not-base64!!!"}); err == nil {
		t.Fatalf("expected error for invalid base64")
	}
	if _, err := mgr.Replay(context.Background(), "non-existent"); err == nil {
		t.Fatalf("expected error for missing replay ID")
	}
	if _, err := mgr.CopyCurl("non-existent"); err == nil {
		t.Fatalf("expected error for missing curl ID")
	}
	if _, err := mgr.GetEntryDetail("non-existent"); err == nil {
		t.Fatalf("expected error for missing entry detail")
	}
	tunnelSummary := mgr.store.Add(EntryDetail{Method: http.MethodConnect, URL: "https://example.com:443", IsTunnel: true})
	if _, err := mgr.Replay(context.Background(), tunnelSummary.ID); err == nil {
		t.Fatalf("expected error replaying CONNECT tunnel")
	}
	wsSummary := mgr.store.Add(EntryDetail{Method: http.MethodGet, URL: "wss://example.com/ws", IsWebSocket: true})
	if _, err := mgr.Replay(context.Background(), wsSummary.ID); err == nil {
		t.Fatalf("expected error replaying WebSocket entry")
	}
}

func TestManagerStopAndSaveConfigClearStaleUpstreamAndStoppedAuto(t *testing.T) {
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("direct-ok"))
	}))
	defer targetSrv.Close()

	var proxyHits atomic.Int32
	upstreamProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		resp, err := http.Get(r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer upstreamProxy.Close()
	upProxyAddr := strings.TrimPrefix(upstreamProxy.URL, "http://")

	pacSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `function FindProxyForURL(url, host) { return "PROXY %s"; }`, upProxyAddr)
	}))
	defer pacSrv.Close()

	dir := t.TempDir()
	driver := newThreadSafeSysProxyDriver(SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{
				Service:          "Wi-Fi",
				Active:           true,
				AutoProxyEnabled: true,
				AutoProxyURL:     pacSrv.URL + "/proxy.pac",
			},
		},
	})
	mgr, err := newManagerWithDriver(dir, ManagerCallbacks{}, driver)
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	// 1. Stopped-state SendCustomRequest with UpstreamModeAuto probes OS snapshot without mutating OS settings.
	resAutoStopped, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method:     "GET",
		URL:        targetSrv.URL + "/stopped-auto",
		ApplyRules: false,
	})
	if err != nil || resAutoStopped.Status != http.StatusOK || resAutoStopped.ResBody != "direct-ok" {
		t.Fatalf("stopped auto SendCustomRequest failed: err=%v detail=%+v", err, resAutoStopped)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected stopped auto SendCustomRequest to route via detected PAC proxy once, hits=%d", proxyHits.Load())
	}
	applyCalls, _, _ := driver.stats()
	if len(applyCalls) != 0 {
		t.Fatalf("expected no OS proxy mutation during stopped SendCustomRequest, applyCalls=%v", applyCalls)
	}

	// 2. Stopped SaveConfig switching to UpstreamModeDirect clears stale PAC/upstream on Server.
	cfg := mgr.GetConfig()
	cfg.Upstream = UpstreamConfig{Mode: UpstreamModeDirect}
	if err := mgr.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig direct while stopped: %v", err)
	}
	_, autoUp, pacEng, _ := mgr.server.snapshotConfig()
	if autoUp.Kind != UpstreamModeDirect || pacEng != nil {
		t.Fatalf("expected stopped SaveConfig to clear Server autoUpstream/pacEngine, got %+v pac=%v", autoUp, pacEng)
	}

	// 3. Start with UpstreamModeAuto + PAC -> Stop() must clear Server's PAC/autoUpstream!
	cfg.Port = pickFreePort(t)
	cfg.SystemProxyOnStart = true
	cfg.Upstream = UpstreamConfig{Mode: UpstreamModeAuto}
	if err := mgr.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig auto: %v", err)
	}
	st, err := mgr.Start()
	if err != nil || st.UpstreamKind != "pac" {
		t.Fatalf("Start PAC failed: err=%v st=%+v", err, st)
	}
	_, autoUpRun, pacEngRun, _ := mgr.server.snapshotConfig()
	if autoUpRun.Kind != "pac" || pacEngRun == nil {
		t.Fatalf("expected Server PAC engine active while running, got %+v pac=%v", autoUpRun, pacEngRun)
	}

	if _, err := mgr.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	_, autoUpStopped, pacEngStopped, _ := mgr.server.snapshotConfig()
	if autoUpStopped.Kind != UpstreamModeDirect || pacEngStopped != nil {
		t.Fatalf("expected Stop() to clear Server autoUpstream/pacEngine, got %+v pac=%v", autoUpStopped, pacEngStopped)
	}

	// Switch to direct while stopped and confirm subsequent SendCustomRequest does not hit stale PAC proxy.
	cfg.Upstream = UpstreamConfig{Mode: UpstreamModeDirect}
	if err := mgr.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig direct after stop: %v", err)
	}
	beforeHits := proxyHits.Load()
	resDirect, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method: "GET",
		URL:    targetSrv.URL + "/after-stop",
	})
	if err != nil || resDirect.ResBody != "direct-ok" {
		t.Fatalf("direct request after stop failed: err=%v detail=%+v", err, resDirect)
	}
	if proxyHits.Load() != beforeHits {
		t.Fatalf("expected direct request after Stop not to route through stale PAC proxy")
	}
}

func TestManagerSaveConfigSmoothRestartFailureSyncsSysProxyState(t *testing.T) {
	// Subcase A: sysProxy.Enable(newPort) fails during SaveConfig smooth restart -> rolls back & clears sysProxyEnabled/lastDetected.
	dirA := t.TempDir()
	driverA := newThreadSafeSysProxyDriver(SystemProxySnapshot{
		OS: "darwin",
		Services: []ServiceProxyState{
			{Service: "Wi-Fi", Active: true, Web: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: 7890}},
		},
	})
	mgrA, err := newManagerWithDriver(dirA, ManagerCallbacks{}, driverA)
	if err != nil {
		t.Fatalf("newManagerWithDriver A: %v", err)
	}
	defer mgrA.Shutdown()

	cfgA := mgrA.GetConfig()
	cfgA.Port = pickFreePort(t)
	cfgA.SystemProxyOnStart = true
	if err := mgrA.SaveConfig(cfgA); err != nil {
		t.Fatalf("SaveConfig A: %v", err)
	}
	stA, err := mgrA.Start()
	if err != nil || !stA.SystemProxyEnabled {
		t.Fatalf("Start A: err=%v st=%+v", err, stA)
	}

	driverA.mu.Lock()
	driverA.applyErr = errors.New("mock apply failed")
	driverA.mu.Unlock()

	cfgA.Port = pickFreePort(t)
	if err := mgrA.SaveConfig(cfgA); err == nil {
		t.Fatalf("expected SaveConfig smooth restart to return error when sysProxy.Enable fails")
	}
	if mgrA.sysProxy.HasBackup() {
		t.Fatalf("expected rollback to delete backup on ApplyGitDockProxy failure")
	}
	stAfterA := mgrA.GetStatus()
	if stAfterA.SystemProxyEnabled {
		t.Fatalf("expected SystemProxyEnabled=false after Enable rollback, got %+v", stAfterA)
	}
	mgrA.mu.RLock()
	lastDetA := mgrA.lastDetected
	mgrA.mu.RUnlock()
	if lastDetA != (DetectedUpstream{}) {
		t.Fatalf("expected lastDetected cleared after rollback, got %+v", lastDetA)
	}

	// Subcase B: bindErr during SaveConfig smooth restart when sysProxy.Disable() fails -> keeps sysProxyEnabled=true while backup exists.
	dirB := t.TempDir()
	driverB := newThreadSafeSysProxyDriver(SystemProxySnapshot{OS: "darwin"})
	mgrB, err := newManagerWithDriver(dirB, ManagerCallbacks{}, driverB)
	if err != nil {
		t.Fatalf("newManagerWithDriver B: %v", err)
	}
	defer func() {
		driverB.mu.Lock()
		driverB.restoreErr = nil
		driverB.mu.Unlock()
		mgrB.Shutdown()
	}()

	cfgB := mgrB.GetConfig()
	cfgB.Port = pickFreePort(t)
	cfgB.SystemProxyOnStart = true
	if err := mgrB.SaveConfig(cfgB); err != nil {
		t.Fatalf("SaveConfig B: %v", err)
	}
	stB, err := mgrB.Start()
	if err != nil || !stB.SystemProxyEnabled {
		t.Fatalf("Start B: err=%v st=%+v", err, stB)
	}

	// Occupy all 21 candidate ports [basePort..basePort+20] on 127.0.0.1.
	var basePort int
	var blockers []net.Listener
	for candidate := 42000; candidate <= 50000; candidate += 50 {
		var lns []net.Listener
		ok := true
		for off := 0; off <= 20; off++ {
			ln, lErr := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", candidate+off))
			if lErr != nil {
				ok = false
				for _, b := range lns {
					_ = b.Close()
				}
				break
			}
			lns = append(lns, ln)
		}
		if ok {
			basePort = candidate
			blockers = lns
			break
		}
	}
	defer func() {
		for _, ln := range blockers {
			_ = ln.Close()
		}
	}()
	if len(blockers) != 21 {
		t.Fatalf("could not reserve 21 consecutive ports on localhost")
	}

	driverB.mu.Lock()
	driverB.restoreErr = errors.New("mock restore fail")
	driverB.mu.Unlock()

	cfgB.Port = basePort
	if err := mgrB.SaveConfig(cfgB); err == nil {
		t.Fatalf("expected SaveConfig bindErr when all 21 ports are occupied")
	}
	stAfterB := mgrB.GetStatus()
	if stAfterB.Running {
		t.Fatalf("expected Running=false after bindErr")
	}
	if !stAfterB.SystemProxyEnabled {
		t.Fatalf("expected SystemProxyEnabled=true when Disable failed and backup still exists, got %+v", stAfterB)
	}
}

func TestMemResponseWriterCapsBufferedBytes(t *testing.T) {
	w := newMemResponseWriter()
	chunk := bytes.Repeat([]byte("A"), 64*1024)
	totalWritten := 0
	for i := 0; i < 48; i++ { // 3 MiB
		n, err := w.Write(chunk)
		if err != nil || n != len(chunk) {
			t.Fatalf("Write %d failed: n=%d err=%v", i, n, err)
		}
		totalWritten += n
	}
	if totalWritten != 3*1024*1024 {
		t.Fatalf("expected 3MiB reported written, got %d", totalWritten)
	}
	if w.body.Len() != maxMemResponseWriterBytes {
		t.Fatalf("expected buffered body capped at %d bytes, got %d", maxMemResponseWriterBytes, w.body.Len())
	}
	if !w.truncated {
		t.Fatalf("expected truncated=true")
	}

	// End-to-end SendCustomRequest(ApplyRules=true) with >2MB response streams safely without OOM.
	bigSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/octet-stream")
		for i := 0; i < 48; i++ {
			_, _ = rw.Write(chunk)
		}
	}))
	defer bigSrv.Close()

	mgr, err := newManagerWithDriver(t.TempDir(), ManagerCallbacks{}, newThreadSafeSysProxyDriver(SystemProxySnapshot{OS: "darwin"}))
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	detail, err := mgr.SendCustomRequest(context.Background(), ComposeRequest{
		Method:     "GET",
		URL:        bigSrv.URL + "/3mb",
		ApplyRules: true,
	})
	if err != nil {
		t.Fatalf("SendCustomRequest(ApplyRules=true) 3MB failed: %v", err)
	}
	if !detail.ResBodyTruncated || detail.ResSize != 3*1024*1024 {
		t.Fatalf("expected ResBodyTruncated=true and ResSize=3MB, got truncated=%v size=%d", detail.ResBodyTruncated, detail.ResSize)
	}
}

func TestManagerGetConfigSerializesEmptySlicesAsJSONArrays(t *testing.T) {
	mgr, err := newManagerWithDriver(t.TempDir(), ManagerCallbacks{}, newThreadSafeSysProxyDriver(SystemProxySnapshot{OS: "darwin"}))
	if err != nil {
		t.Fatalf("newManagerWithDriver: %v", err)
	}
	defer mgr.Shutdown()

	raw, err := json.Marshal(mgr.GetConfig())
	if err != nil {
		t.Fatalf("json.Marshal(GetConfig): %v", err)
	}
	if strings.Contains(string(raw), ":null") {
		t.Fatalf("expected all slice fields in GetConfig JSON to serialize as [] instead of null, got: %s", string(raw))
	}
}
