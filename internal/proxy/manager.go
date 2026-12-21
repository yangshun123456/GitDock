package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const batchFlushInterval = 80 * time.Millisecond

// ManagerCallbacks defines event hooks emitted by Manager to UI layers (such as Wails).
type ManagerCallbacks struct {
	OnEntriesBatch       func([]EntrySummary)
	OnStatusChanged      func(ProxyStatus)
	OnBreakpointHit      func(BreakpointItem)
	OnBreakpointResolved func(id string)
	OnWSFrame            func(entryID string, frame WSFrame)
	OnSysProxyRecovered  func(message string)
}

// Manager is the unified lifecycle, config, capture, rule, breakpoint, and replay controller.
type Manager struct {
	dir       string
	callbacks ManagerCallbacks

	cfgStore    *ConfigStore
	ca          *CAManager
	store       *SessionStore
	rules       *RuleEngine
	breakpoints *BreakpointManager
	sysProxy    *SystemProxyController
	server      *Server

	opMu sync.Mutex

	mu              sync.RWMutex
	cfg             ProxyConfig
	running         bool
	closed          bool
	actualPort      int
	listenAddr      string
	sysProxyEnabled bool
	upstreamKind    string
	upstreamLabel   string
	pacError        string
	lastError       string
	lastDetected    DetectedUpstream

	batchMu      sync.Mutex
	pendingBatch []EntrySummary
	batchStopCh  chan struct{}
	batchDoneCh  chan struct{}

	shutdownOnce sync.Once
}

// NewManager initializes all proxy subsystems and starts the 80ms summary batch flusher.
func NewManager(dir string, callbacks ManagerCallbacks) (*Manager, error) {
	return newManagerWithDriver(dir, callbacks, newPlatformSysProxyDriver())
}

func newManagerWithDriver(dir string, callbacks ManagerCallbacks, driver sysProxyDriver) (*Manager, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		var err error
		dir, err = DefaultProxyDir()
		if err != nil {
			return nil, fmt.Errorf("resolve proxy dir: %w", err)
		}
	}

	cfgStore := NewConfigStore(dir)
	cfg, err := cfgStore.Load()
	if err != nil {
		return nil, fmt.Errorf("load proxy config: %w", err)
	}

	ca, err := NewCAManager(dir)
	if err != nil {
		return nil, fmt.Errorf("init CA manager: %w", err)
	}

	store := NewSessionStore(cfg.MaxEntries)
	rules := NewRuleEngine(cfg.RuleGroups)

	m := &Manager{
		dir:         dir,
		callbacks:   callbacks,
		cfgStore:    cfgStore,
		ca:          ca,
		store:       store,
		rules:       rules,
		cfg:         cloneProxyConfig(cfg),
		batchStopCh: make(chan struct{}),
		batchDoneCh: make(chan struct{}),
	}

	m.breakpoints = NewBreakpointManager(
		cfg.BreakpointTimeoutSec,
		func(item BreakpointItem) {
			if m.callbacks.OnBreakpointHit != nil {
				m.callbacks.OnBreakpointHit(item)
			}
			m.emitStatusChanged(m.GetStatus())
		},
		func(id string) {
			if m.callbacks.OnBreakpointResolved != nil {
				m.callbacks.OnBreakpointResolved(id)
			}
			m.emitStatusChanged(m.GetStatus())
		},
	)

	m.sysProxy = newSystemProxyControllerWithDriver(dir, driver)
	m.server = NewServer(ServerDeps{
		CA:          ca,
		Store:       store,
		Rules:       rules,
		Breakpoints: m.breakpoints,
		Config:      cloneProxyConfig(cfg),
		OnEntry:     m.enqueueEntry,
		OnWSFrame: func(entryID string, frame WSFrame) {
			if m.callbacks.OnWSFrame != nil {
				m.callbacks.OnWSFrame(entryID, frame)
			}
		},
	})

	m.server.SetAutoUpstream(DetectedUpstream{Kind: UpstreamModeDirect}, nil)

	kind, label := initialUpstreamLabel(cfg)
	m.upstreamKind = kind
	m.upstreamLabel = label

	go m.batchLoop()
	return m, nil
}

func initialUpstreamLabel(cfg ProxyConfig) (string, string) {
	switch cfg.Upstream.Mode {
	case UpstreamModeDirect:
		return UpstreamModeDirect, "直连"
	case UpstreamModeHTTP:
		addr := normalizeUpstreamHostPort(cfg.Upstream.Address)
		if addr == "" {
			return UpstreamModeHTTP, "HTTP (未配置)"
		}
		return UpstreamModeHTTP, "HTTP " + addr
	case UpstreamModeSOCKS5:
		addr := normalizeUpstreamHostPort(cfg.Upstream.Address)
		if addr == "" {
			return UpstreamModeSOCKS5, "SOCKS5 (未配置)"
		}
		return UpstreamModeSOCKS5, "SOCKS5 " + addr
	default:
		return UpstreamModeDirect, "自动探测"
	}
}

func (m *Manager) batchLoop() {
	defer close(m.batchDoneCh)
	ticker := time.NewTicker(batchFlushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.flushBatch()
		case <-m.batchStopCh:
			m.flushBatch()
			return
		}
	}
}

func (m *Manager) enqueueEntry(summary EntrySummary) {
	m.batchMu.Lock()
	m.pendingBatch = append(m.pendingBatch, cloneSummary(summary))
	m.batchMu.Unlock()
}

func (m *Manager) flushBatch() {
	m.batchMu.Lock()
	if len(m.pendingBatch) == 0 {
		m.batchMu.Unlock()
		return
	}
	batch := m.pendingBatch
	m.pendingBatch = nil
	m.batchMu.Unlock()

	if m.callbacks.OnEntriesBatch != nil {
		m.callbacks.OnEntriesBatch(batch)
	}
}

func (m *Manager) emitStatusChanged(st ProxyStatus) {
	if m.callbacks.OnStatusChanged != nil {
		m.callbacks.OnStatusChanged(st)
	}
}

// StartupRecover checks for leftover system proxy backups from a crash and restores them.
func (m *Manager) StartupRecover() (bool, string) {
	recovered, detail, err := m.sysProxy.RecoverIfNeeded()
	if err != nil {
		m.mu.Lock()
		m.lastError = err.Error()
		m.mu.Unlock()
		return false, ""
	}
	if recovered && m.callbacks.OnSysProxyRecovered != nil {
		m.callbacks.OnSysProxyRecovered(detail)
	}
	return recovered, detail
}

// Start ensures the CA (if needed), binds the proxy listener (auto-retrying port..port+20),
// optionally enables the system proxy, and configures upstream proxy / PAC chaining.
func (m *Manager) Start() (ProxyStatus, error) {
	m.opMu.Lock()
	m.mu.RLock()
	closed := m.closed
	running := m.running
	cfg := cloneProxyConfig(m.cfg)
	m.mu.RUnlock()

	if closed {
		m.opMu.Unlock()
		return m.GetStatus(), errors.New("proxy manager is shut down")
	}
	if running {
		st := m.GetStatus()
		m.opMu.Unlock()
		return st, nil
	}

	if cfg.HttpsDecryptEnabled {
		if err := m.ca.EnsureCA(); err != nil {
			m.mu.Lock()
			m.lastError = err.Error()
			m.mu.Unlock()
			st := m.GetStatus()
			m.opMu.Unlock()
			m.emitStatusChanged(st)
			return st, err
		}
	}

	boundPort, listenAddr, err := m.startServerWithFallback(cfg)
	if err != nil {
		m.mu.Lock()
		m.lastError = err.Error()
		m.mu.Unlock()
		st := m.GetStatus()
		m.opMu.Unlock()
		m.emitStatusChanged(st)
		return st, err
	}

	sysProxyOK := false
	lastErr := ""
	var detected DetectedUpstream

	if cfg.SystemProxyOnStart {
		det, enableErr := m.sysProxy.Enable(boundPort)
		if enableErr != nil {
			lastErr = "系统代理接管失败: " + enableErr.Error()
			m.applyUpstreamForConfig(cfg, boundPort)
		} else {
			sysProxyOK = true
			detected = det
			m.applyUpstream(cfg, det, true)
		}
	} else {
		m.applyUpstreamForConfig(cfg, boundPort)
	}

	m.mu.Lock()
	m.running = true
	m.actualPort = boundPort
	m.listenAddr = listenAddr
	m.sysProxyEnabled = sysProxyOK
	m.lastError = lastErr
	m.lastDetected = detected
	m.mu.Unlock()

	st := m.GetStatus()
	m.opMu.Unlock()
	m.emitStatusChanged(st)
	return st, nil
}

func (m *Manager) startServerWithFallback(cfg ProxyConfig) (int, string, error) {
	host := "127.0.0.1"
	if cfg.AllowLAN {
		host = "0.0.0.0"
	}
	basePort := cfg.Port
	if basePort < 1 || basePort > 65535 {
		basePort = DefaultPort
	}

	var lastErr error
	for offset := 0; offset <= 20 && basePort+offset <= 65535; offset++ {
		candidatePort := basePort + offset
		addr := net.JoinHostPort(host, strconv.Itoa(candidatePort))
		boundPort, err := m.server.Start(addr)
		if err == nil {
			return boundPort, net.JoinHostPort(host, strconv.Itoa(boundPort)), nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no available port in range %d..%d", basePort, min(basePort+20, 65535))
	}
	return 0, "", fmt.Errorf("bind proxy listener failed: %w", lastErr)
}

func (m *Manager) applyUpstreamForConfig(cfg ProxyConfig, selfPort int) {
	if cfg.Upstream.Mode == UpstreamModeAuto && m.sysProxy != nil && m.sysProxy.driver != nil {
		if snap, err := m.sysProxy.driver.CaptureSnapshot(); err == nil {
			det := DetectUpstreamFromSnapshot(snap, selfPort)
			m.applyUpstream(cfg, det, false)
			return
		}
	}
	m.applyUpstream(cfg, DetectedUpstream{Kind: UpstreamModeDirect}, false)
}

func (m *Manager) applyUpstream(cfg ProxyConfig, detected DetectedUpstream, saveDetected bool) {
	var kind, label, pacErrMsg string
	var serverAuto DetectedUpstream
	var pacEngine *PACEngine

	switch cfg.Upstream.Mode {
	case UpstreamModeDirect:
		serverAuto = DetectedUpstream{Kind: UpstreamModeDirect}
		kind = UpstreamModeDirect
		label = "直连"
	case UpstreamModeHTTP:
		serverAuto = DetectedUpstream{Kind: UpstreamModeDirect}
		kind = UpstreamModeHTTP
		addr := normalizeUpstreamHostPort(cfg.Upstream.Address)
		if addr == "" {
			label = "HTTP (未配置)"
		} else {
			label = "HTTP " + addr
		}
	case UpstreamModeSOCKS5:
		serverAuto = DetectedUpstream{Kind: UpstreamModeDirect}
		kind = UpstreamModeSOCKS5
		addr := normalizeUpstreamHostPort(cfg.Upstream.Address)
		if addr == "" {
			label = "SOCKS5 (未配置)"
		} else {
			label = "SOCKS5 " + addr
		}
	default: // UpstreamModeAuto
		switch detected.Kind {
		case UpstreamModeHTTP:
			serverAuto = detected
			kind = UpstreamModeHTTP
			label = "自动串联 HTTP " + detected.Address
		case UpstreamModeSOCKS5:
			serverAuto = detected
			kind = UpstreamModeSOCKS5
			label = "自动串联 SOCKS5 " + detected.Address
		case detectedUpstreamPAC:
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			eng, err := NewPACEngineFromURL(ctx, detected.PACURL)
			cancel()
			if err != nil {
				serverAuto = DetectedUpstream{Kind: UpstreamModeDirect}
				kind = UpstreamModeDirect
				label = "直连 (PAC 降级)"
				pacErrMsg = "PAC 加载失败，已降级直连: " + err.Error()
			} else {
				serverAuto = detected
				pacEngine = eng
				kind = detectedUpstreamPAC
				label = "自动串联 PAC (" + detected.PACURL + ")"
			}
		default:
			serverAuto = DetectedUpstream{Kind: UpstreamModeDirect}
			kind = UpstreamModeDirect
			label = "直连"
		}
	}

	m.server.SetAutoUpstream(serverAuto, pacEngine)

	m.mu.Lock()
	m.upstreamKind = kind
	m.upstreamLabel = label
	m.pacError = pacErrMsg
	if saveDetected {
		m.lastDetected = detected
	}
	m.mu.Unlock()
}

// Stop releases all pending breakpoints, restores any active system proxy snapshot, and stops the listener.
// Safe to call repeatedly.
func (m *Manager) Stop() (ProxyStatus, error) {
	m.opMu.Lock()
	m.mu.RLock()
	wasActive := m.running || m.sysProxyEnabled
	m.mu.RUnlock()

	if m.breakpoints != nil {
		m.breakpoints.ReleaseAll()
	}

	disableErr := m.sysProxy.Disable()

	stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	srvErr := m.server.Stop(stopCtx)
	cancel()

	combinedErr := errors.Join(disableErr, srvErr)

	m.mu.Lock()
	m.running = false
	m.actualPort = 0
	m.listenAddr = ""
	m.pacError = ""
	m.lastDetected = DetectedUpstream{}
	if disableErr == nil {
		m.sysProxyEnabled = false
	}
	if combinedErr != nil {
		m.lastError = combinedErr.Error()
	} else {
		m.lastError = ""
	}
	cfg := m.cfg
	m.mu.Unlock()

	// Reset server and manager upstream state cleanly for idle state.
	m.server.SetAutoUpstream(DetectedUpstream{Kind: UpstreamModeDirect}, nil)
	kind, label := initialUpstreamLabel(cfg)
	m.mu.Lock()
	m.upstreamKind = kind
	m.upstreamLabel = label
	m.mu.Unlock()

	st := m.GetStatus()
	m.opMu.Unlock()

	if wasActive {
		m.emitStatusChanged(st)
	}
	return st, combinedErr
}

// Shutdown idempotently stops the proxy, releases all breakpoints, restores OS proxy, and stops the batch flusher.
func (m *Manager) Shutdown() {
	m.shutdownOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.mu.Unlock()

		_, _ = m.Stop()

		close(m.batchStopCh)
		<-m.batchDoneCh
	})
}

// GetStatus returns a live snapshot of the proxy runtime status.
func (m *Manager) GetStatus() ProxyStatus {
	m.mu.RLock()
	running := m.running
	port := m.actualPort
	if !running {
		port = m.cfg.Port
	}
	st := ProxyStatus{
		Running:            running,
		Port:               port,
		ListenAddr:         m.listenAddr,
		AllowLAN:           m.cfg.AllowLAN,
		SystemProxyEnabled: m.sysProxyEnabled,
		UpstreamKind:       m.upstreamKind,
		UpstreamLabel:      m.upstreamLabel,
		PACError:           m.pacError,
		LastError:          m.lastError,
	}
	m.mu.RUnlock()

	if m.breakpoints != nil {
		st.PendingBreakpoints = m.breakpoints.PendingCount()
	}
	st.TotalCaptured = m.storeCount()
	return st
}

func (m *Manager) storeCount() int {
	if m.store == nil {
		return 0
	}
	m.store.mu.RLock()
	n := m.store.size
	m.store.mu.RUnlock()
	return n
}

// GetConfig returns a deep copy of the current runtime configuration.
func (m *Manager) GetConfig() ProxyConfig {
	return m.getConfigCopy()
}

func (m *Manager) getConfigCopy() ProxyConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneProxyConfig(m.cfg)
}

func (m *Manager) isRunning() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.running
}

// SaveConfig persists cfg (stripping AllowLAN on disk), applies runtime settings,
// and smoothly restarts the listener when Port or AllowLAN changes while running.
func (m *Manager) SaveConfig(cfg ProxyConfig) error {
	m.opMu.Lock()

	runtimeCfg, err := m.persistConfigPreservingLANLocked(cfg)
	if err != nil {
		m.opMu.Unlock()
		return err
	}

	m.mu.RLock()
	prevCfg := cloneProxyConfig(m.cfg)
	wasRunning := m.running
	wasSysProxy := m.sysProxyEnabled
	curPort := m.actualPort
	lastDet := m.lastDetected
	m.mu.RUnlock()

	if runtimeCfg.HttpsDecryptEnabled {
		if caErr := m.ca.EnsureCA(); caErr != nil {
			m.opMu.Unlock()
			return caErr
		}
	}

	m.applyRuntimeConfigLocked(runtimeCfg)

	needRestart := wasRunning && (prevCfg.AllowLAN != runtimeCfg.AllowLAN || prevCfg.Port != runtimeCfg.Port)
	if needRestart {
		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = m.server.Stop(stopCtx)
		cancel()

		newPort, listenAddr, bindErr := m.startServerWithFallback(runtimeCfg)
		if bindErr != nil {
			sysEnabled := false
			errMsg := bindErr.Error()
			if wasSysProxy {
				if disErr := m.sysProxy.Disable(); disErr != nil {
					sysEnabled = m.sysProxy.HasBackup()
					errMsg = fmt.Sprintf("%s; 还原系统代理失败: %v", errMsg, disErr)
				}
			}
			m.server.SetAutoUpstream(DetectedUpstream{Kind: UpstreamModeDirect}, nil)
			kind, label := initialUpstreamLabel(runtimeCfg)
			m.mu.Lock()
			m.running = false
			m.actualPort = 0
			m.listenAddr = ""
			m.sysProxyEnabled = sysEnabled
			if !sysEnabled {
				m.lastDetected = DetectedUpstream{}
			}
			m.pacError = ""
			m.upstreamKind = kind
			m.upstreamLabel = label
			m.lastError = errMsg
			m.mu.Unlock()
			st := m.GetStatus()
			m.opMu.Unlock()
			m.emitStatusChanged(st)
			return bindErr
		}

		m.mu.Lock()
		m.actualPort = newPort
		m.listenAddr = listenAddr
		m.lastError = ""
		m.mu.Unlock()

		if wasSysProxy {
			// Reuse the existing original backup snapshot while updating the active OS port.
			det, enErr := m.sysProxy.Enable(newPort)
			if enErr != nil {
				sysEnabled := m.sysProxy.HasBackup()
				m.mu.Lock()
				m.sysProxyEnabled = sysEnabled
				if !sysEnabled {
					m.lastDetected = DetectedUpstream{}
				}
				m.lastError = "系统代理端口更新失败: " + enErr.Error()
				m.mu.Unlock()
				m.applyUpstreamForConfig(runtimeCfg, newPort)
				st := m.GetStatus()
				m.opMu.Unlock()
				m.emitStatusChanged(st)
				return enErr
			}
			m.mu.Lock()
			m.sysProxyEnabled = true
			m.mu.Unlock()
			m.applyUpstream(runtimeCfg, det, true)
		} else {
			m.applyUpstreamForConfig(runtimeCfg, newPort)
		}
	} else if wasRunning {
		if wasSysProxy {
			m.applyUpstream(runtimeCfg, lastDet, false)
		} else {
			m.applyUpstreamForConfig(runtimeCfg, curPort)
		}
	} else {
		m.server.SetAutoUpstream(DetectedUpstream{Kind: UpstreamModeDirect}, nil)
		kind, label := initialUpstreamLabel(runtimeCfg)
		m.mu.Lock()
		m.upstreamKind = kind
		m.upstreamLabel = label
		m.pacError = ""
		m.lastDetected = DetectedUpstream{}
		m.mu.Unlock()
	}

	st := m.GetStatus()
	m.opMu.Unlock()
	m.emitStatusChanged(st)
	return nil
}

func (m *Manager) persistConfigPreservingLANLocked(cfg ProxyConfig) (ProxyConfig, error) {
	wantAllowLAN := cfg.AllowLAN
	if err := m.cfgStore.Save(cfg); err != nil {
		return ProxyConfig{}, err
	}
	runtimeCfg := cloneProxyConfig(cfg)
	NormalizeConfig(&runtimeCfg)
	runtimeCfg.AllowLAN = wantAllowLAN
	return runtimeCfg, nil
}

func (m *Manager) applyRuntimeConfigLocked(cfg ProxyConfig) {
	m.mu.Lock()
	m.cfg = cloneProxyConfig(cfg)
	m.mu.Unlock()

	if m.store != nil {
		m.store.SetMaxEntries(cfg.MaxEntries)
	}
	if m.rules != nil {
		m.rules.Update(cfg.RuleGroups)
	}
	if m.breakpoints != nil {
		m.breakpoints.SetTimeout(cfg.BreakpointTimeoutSec)
		if !cfg.BreakpointsEnabled {
			m.breakpoints.ReleaseAll()
		}
	}
	if m.server != nil {
		m.server.UpdateConfig(cloneProxyConfig(cfg))
	}
}

// ToggleSystemProxy enables or disables OS system proxy pointing to the active proxy listener.
func (m *Manager) ToggleSystemProxy(enable bool) (ProxyStatus, error) {
	m.opMu.Lock()
	m.mu.RLock()
	running := m.running
	port := m.actualPort
	cfg := cloneProxyConfig(m.cfg)
	m.mu.RUnlock()

	if enable {
		if !running || port <= 0 {
			st := m.GetStatus()
			m.opMu.Unlock()
			return st, errors.New("请先启动抓包监听后再开启系统代理")
		}
		det, err := m.sysProxy.Enable(port)
		if err != nil {
			m.mu.Lock()
			m.lastError = err.Error()
			m.mu.Unlock()
			st := m.GetStatus()
			m.opMu.Unlock()
			m.emitStatusChanged(st)
			return st, err
		}
		m.mu.Lock()
		m.sysProxyEnabled = true
		m.lastError = ""
		m.mu.Unlock()
		m.applyUpstream(cfg, det, true)
		st := m.GetStatus()
		m.opMu.Unlock()
		m.emitStatusChanged(st)
		return st, nil
	}

	if err := m.sysProxy.Disable(); err != nil {
		m.mu.Lock()
		m.lastError = err.Error()
		m.mu.Unlock()
		st := m.GetStatus()
		m.opMu.Unlock()
		m.emitStatusChanged(st)
		return st, err
	}

	m.mu.Lock()
	m.sysProxyEnabled = false
	m.lastError = ""
	m.lastDetected = DetectedUpstream{}
	m.mu.Unlock()

	if running {
		m.applyUpstreamForConfig(cfg, port)
	}
	st := m.GetStatus()
	m.opMu.Unlock()
	m.emitStatusChanged(st)
	return st, nil
}

// GetCertStatus returns the Root CA existence, trust status, and metadata.
func (m *Manager) GetCertStatus() CertStatus {
	return m.ca.Status()
}

// InstallCert ensures the Root CA exists and installs it into the OS trusted root store.
func (m *Manager) InstallCert() error {
	return m.ca.InstallTrusted()
}

// ExportCert exports the Root CA PEM certificate to destPath.
func (m *Manager) ExportCert(destPath string) error {
	return m.ca.ExportTo(destPath)
}

// RegenerateCert generates a fresh Root CA and returns the updated CertStatus.
func (m *Manager) RegenerateCert() (CertStatus, error) {
	if err := m.ca.RegenerateCA(); err != nil {
		return m.ca.Status(), err
	}
	return m.ca.Status(), nil
}

// ListRunningApps returns currently running desktop apps and common dev CLI tools for app-based capture selection.
func (m *Manager) ListRunningApps() []string {
	return ListRunningApps()
}

// UpdateAppFilter updates which applications are captured/decrypted and persists the selection.
func (m *Manager) UpdateAppFilter(mode string, apps []string) error {
	m.opMu.Lock()
	cfg := m.getConfigCopy()
	if mode == AppFilterModeSelectedOnly {
		cfg.AppFilterMode = AppFilterModeSelectedOnly
	} else {
		cfg.AppFilterMode = AppFilterModeAll
	}
	cfg.SelectedApps = cloneStringsNonNil(apps)
	runtimeCfg, err := m.persistConfigPreservingLANLocked(cfg)
	if err != nil {
		m.opMu.Unlock()
		return err
	}
	m.applyRuntimeConfigLocked(runtimeCfg)
	m.opMu.Unlock()
	return nil
}

// GetLanAddresses returns sorted local IPv4 LAN addresses suitable for mobile device pairing.
func (m *Manager) GetLanAddresses() []string {
	return ListLanIPv4s()
}

// ListEntries returns snapshots of all captured session summaries in capture order.
func (m *Manager) ListEntries() []EntrySummary {
	return m.store.ListSummaries()
}

// GetEntryDetail returns the full EntryDetail for id.
func (m *Manager) GetEntryDetail(id string) (EntryDetail, error) {
	detail, ok := m.store.GetDetail(id)
	if !ok {
		return EntryDetail{}, fmt.Errorf("entry %s not found", id)
	}
	return detail, nil
}

// ClearEntries clears the session ring buffer and discards any unflushed batch items.
func (m *Manager) ClearEntries() {
	m.batchMu.Lock()
	m.pendingBatch = nil
	m.batchMu.Unlock()
	m.store.Clear()
	m.emitStatusChanged(m.GetStatus())
}

// ExportHAR serializes matching entries (or all entries if ids is empty) to HAR 1.2 JSON.
func (m *Manager) ExportHAR(ids []string) ([]byte, error) {
	return m.store.ExportHAR(ids)
}

// ImportHAR parses HAR 1.2 JSON into the session store and returns the imported summaries.
func (m *Manager) ImportHAR(data []byte) ([]EntrySummary, error) {
	summaries, err := m.store.ImportHAR(data)
	if err != nil {
		return nil, err
	}
	m.emitStatusChanged(m.GetStatus())
	return summaries, nil
}

// CopyCurl builds a POSIX-safe curl command for the captured session identified by id.
func (m *Manager) CopyCurl(id string) (string, error) {
	detail, ok := m.store.GetDetail(id)
	if !ok {
		return "", fmt.Errorf("entry %s not found", id)
	}
	return BuildCurlCommand(detail), nil
}

// GetPendingBreakpoints returns all currently suspended breakpoints sorted by creation time.
func (m *Manager) GetPendingBreakpoints() []BreakpointItem {
	return m.breakpoints.Pending()
}

// ResolveBreakpoint resumes a paused breakpoint with the supplied decision.
func (m *Manager) ResolveBreakpoint(dec BreakpointDecision) error {
	return m.breakpoints.Resolve(dec)
}

// ReleaseAllBreakpoints immediately continues all currently paused breakpoints.
func (m *Manager) ReleaseAllBreakpoints() {
	m.breakpoints.ReleaseAll()
}

// SaveRuleGroups persists and hot-reloads interception rule groups.
func (m *Manager) SaveRuleGroups(groups []RuleGroup) error {
	m.opMu.Lock()
	cfg := m.getConfigCopy()
	cfg.RuleGroups = cloneRuleGroups(groups)
	runtimeCfg, err := m.persistConfigPreservingLANLocked(cfg)
	if err != nil {
		m.opMu.Unlock()
		return err
	}
	m.applyRuntimeConfigLocked(runtimeCfg)
	m.opMu.Unlock()
	return nil
}

// UpdateThrottle persists and hot-reloads bandwidth throttling settings.
func (m *Manager) UpdateThrottle(throttle ThrottleConfig) error {
	m.opMu.Lock()
	cfg := m.getConfigCopy()
	cfg.Throttle = throttle
	cfg.Throttle.MatchDomains = cloneStringsNonNil(throttle.MatchDomains)
	runtimeCfg, err := m.persistConfigPreservingLANLocked(cfg)
	if err != nil {
		m.opMu.Unlock()
		return err
	}
	m.applyRuntimeConfigLocked(runtimeCfg)
	m.opMu.Unlock()
	return nil
}

// AddHttpsRule appends a normalized host pattern to the HTTPS blacklist or whitelist and persists config.
func (m *Manager) AddHttpsRule(host, listType string) error {
	norm := normalizeRuleHost(host)
	if norm == "" {
		return errors.New("host must not be empty")
	}

	lt := strings.ToLower(strings.TrimSpace(listType))
	if lt != "blacklist" && lt != "whitelist" {
		return fmt.Errorf("invalid listType %q: must be blacklist or whitelist", listType)
	}

	m.opMu.Lock()
	cfg := m.getConfigCopy()
	if lt == "blacklist" {
		cfg.HttpsBlacklist = appendUniqueHost(cfg.HttpsBlacklist, norm)
	} else {
		cfg.HttpsWhitelist = appendUniqueHost(cfg.HttpsWhitelist, norm)
	}
	runtimeCfg, err := m.persistConfigPreservingLANLocked(cfg)
	if err != nil {
		m.opMu.Unlock()
		return err
	}
	m.applyRuntimeConfigLocked(runtimeCfg)
	m.opMu.Unlock()
	return nil
}

// AddIgnoreTLSHost appends a normalized host to IgnoreUpstreamTLSHosts and persists config.
func (m *Manager) AddIgnoreTLSHost(host string) error {
	norm := normalizeRuleHost(host)
	if norm == "" {
		return errors.New("host must not be empty")
	}

	m.opMu.Lock()
	cfg := m.getConfigCopy()
	cfg.IgnoreUpstreamTLSHosts = appendUniqueHost(cfg.IgnoreUpstreamTLSHosts, norm)
	runtimeCfg, err := m.persistConfigPreservingLANLocked(cfg)
	if err != nil {
		m.opMu.Unlock()
		return err
	}
	m.applyRuntimeConfigLocked(runtimeCfg)
	m.opMu.Unlock()
	return nil
}

func normalizeRuleHost(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if strings.Contains(h, "://") {
		if u, err := url.Parse(h); err == nil && u.Host != "" {
			h = u.Host
		}
	}
	h = stripHostPort(h)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return strings.ToLower(strings.TrimSpace(h))
}

func appendUniqueHost(list []string, host string) []string {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), host) {
			return list
		}
	}
	return append(list, host)
}

func cloneStringsNonNil(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneKVNonNil(in []KeyValue) []KeyValue {
	out := make([]KeyValue, len(in))
	copy(out, in)
	return out
}

func cloneHeaderModsNonNil(in []HeaderMod) []HeaderMod {
	out := make([]HeaderMod, len(in))
	copy(out, in)
	return out
}

func cloneProxyConfig(cfg ProxyConfig) ProxyConfig {
	cp := cfg
	cp.HttpsBlacklist = cloneStringsNonNil(cfg.HttpsBlacklist)
	cp.HttpsWhitelist = cloneStringsNonNil(cfg.HttpsWhitelist)
	cp.IgnoreUpstreamTLSHosts = cloneStringsNonNil(cfg.IgnoreUpstreamTLSHosts)
	cp.Throttle.MatchDomains = cloneStringsNonNil(cfg.Throttle.MatchDomains)
	cp.SelectedApps = cloneStringsNonNil(cfg.SelectedApps)
	cp.RuleGroups = cloneRuleGroups(cfg.RuleGroups)
	return cp
}

func cloneRuleGroups(groups []RuleGroup) []RuleGroup {
	if groups == nil {
		return []RuleGroup{}
	}
	out := make([]RuleGroup, len(groups))
	for i, g := range groups {
		cg := g
		if g.Rules == nil {
			cg.Rules = []Rule{}
		} else {
			cg.Rules = make([]Rule, len(g.Rules))
			for j, r := range g.Rules {
				cr := r
				cr.Methods = cloneStringsNonNil(r.Methods)
				if r.MockHeaders != nil {
					cr.MockHeaders = cloneKVNonNil(r.MockHeaders)
				}
				if r.HeaderMods != nil {
					cr.HeaderMods = cloneHeaderModsNonNil(r.HeaderMods)
				}
				if r.QueryMods != nil {
					cr.QueryMods = cloneHeaderModsNonNil(r.QueryMods)
				}
				cg.Rules[j] = cr
			}
		}
		out[i] = cg
	}
	return out
}
