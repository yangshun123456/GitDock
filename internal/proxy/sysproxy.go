package proxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sysProxyBackupFileName = "sysproxy-backup.json"
	detectedUpstreamPAC    = "pac"
)

var defaultBypassDomains = []string{"localhost", "127.0.0.1", "::1", "*.local"}

// ProxyEndpoint captures a single protocol proxy configuration (HTTP, HTTPS, or SOCKS).
type ProxyEndpoint struct {
	Enabled       bool   `json:"enabled"`
	Server        string `json:"server"`
	Port          int    `json:"port"`
	Authenticated bool   `json:"authenticated,omitempty"`
}

// ServiceProxyState captures all proxy settings for one macOS network service.
type ServiceProxyState struct {
	Service          string        `json:"service"`
	Active           bool          `json:"active,omitempty"`
	Web              ProxyEndpoint `json:"web"`
	SecureWeb        ProxyEndpoint `json:"secureWeb"`
	SOCKS            ProxyEndpoint `json:"socks"`
	AutoProxyEnabled bool          `json:"autoProxyEnabled"`
	AutoProxyURL     string        `json:"autoProxyUrl,omitempty"`
	BypassDomains    []string      `json:"bypassDomains"`
}

// WinProxyState captures Windows HKCU Internet Settings proxy registry values.
type WinProxyState struct {
	ProxyEnable      bool   `json:"proxyEnable"`
	ProxyServer      string `json:"proxyServer"`
	ProxyOverride    string `json:"proxyOverride"`
	AutoConfigURL    string `json:"autoConfigUrl,omitempty"`
	HasProxyEnable   bool   `json:"hasProxyEnable,omitempty"`
	HasProxyServer   bool   `json:"hasProxyServer,omitempty"`
	HasProxyOverride bool   `json:"hasProxyOverride,omitempty"`
	HasAutoConfigURL bool   `json:"hasAutoConfigUrl,omitempty"`
}

// SystemProxySnapshot represents a persisted OS proxy snapshot captured before takeover.
type SystemProxySnapshot struct {
	OS          string              `json:"os"`
	GitDockPort int                 `json:"gitDockPort"`
	Services    []ServiceProxyState `json:"services,omitempty"`
	WinReg      *WinProxyState      `json:"winReg,omitempty"`
	CapturedAt  time.Time           `json:"capturedAt"`
}

// DetectedUpstream describes the pre-existing upstream proxy inferred from an OS snapshot.
// Kind is one of "direct", "http", "socks5", or "pac".
type DetectedUpstream struct {
	Kind    string `json:"kind"`
	Address string `json:"address,omitempty"`
	PACURL  string `json:"pacUrl,omitempty"`
}

type sysProxyDriver interface {
	CaptureSnapshot() (SystemProxySnapshot, error)
	ApplyGitDockProxy(port int, snap SystemProxySnapshot) error
	RestoreSnapshot(snap SystemProxySnapshot) error
	IsPointingToPort(port int) bool
}

// SystemProxyController safely takes over, restores, and crash-recovers OS proxy settings.
type SystemProxyController struct {
	mu         sync.Mutex
	dir        string
	backupPath string
	driver     sysProxyDriver
}

// NewSystemProxyController creates a controller storing sysproxy-backup.json inside dir.
// If dir is empty, DefaultProxyDir() is used when available.
func NewSystemProxyController(dir string) *SystemProxyController {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		if d, err := DefaultProxyDir(); err == nil {
			dir = d
		}
	}
	return newSystemProxyControllerWithDriver(dir, newPlatformSysProxyDriver())
}

func newSystemProxyControllerWithDriver(dir string, driver sysProxyDriver) *SystemProxyController {
	dir = strings.TrimSpace(dir)
	backupPath := ""
	if dir != "" {
		backupPath = filepath.Join(dir, sysProxyBackupFileName)
	}
	return &SystemProxyController{
		dir:        dir,
		backupPath: backupPath,
		driver:     driver,
	}
}

// Enable captures and atomically persists the current OS proxy snapshot before configuring
// the system proxy to 127.0.0.1:<port>. If a backup already exists, it reuses the original
// snapshot without overwriting it with GitDock's own proxy settings.
func (c *SystemProxyController) Enable(port int) (DetectedUpstream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if port < 1 || port > 65535 {
		return DetectedUpstream{}, fmt.Errorf("invalid proxy port %d", port)
	}
	if c.driver == nil {
		return DetectedUpstream{}, errors.New("system proxy driver is nil")
	}
	if c.backupPath == "" {
		return DetectedUpstream{}, errors.New("proxy data directory is empty")
	}

	snap, exists, err := c.readBackupLocked()
	if err != nil {
		return DetectedUpstream{}, fmt.Errorf("read existing system proxy backup: %w", err)
	}

	if !exists {
		snap, err = c.driver.CaptureSnapshot()
		if err != nil {
			return DetectedUpstream{}, fmt.Errorf("capture system proxy snapshot: %w", err)
		}
		if snap.OS == "" {
			snap.OS = runtime.GOOS
		}
		if snap.CapturedAt.IsZero() {
			snap.CapturedAt = time.Now().UTC()
		}
	}

	snap.GitDockPort = port
	if err := writeJSONAtomic(c.dir, c.backupPath, snap, 0o600); err != nil {
		return DetectedUpstream{}, fmt.Errorf("write system proxy backup: %w", err)
	}

	detected := DetectUpstreamFromSnapshot(snap, port)
	if err := c.driver.ApplyGitDockProxy(port, snap); err != nil {
		if rbErr := c.driver.RestoreSnapshot(snap); rbErr == nil {
			_ = os.Remove(c.backupPath)
			return DetectedUpstream{}, fmt.Errorf("apply system proxy: %w", err)
		} else {
			return DetectedUpstream{}, fmt.Errorf("apply system proxy: %w (rollback failed: %v)", err, rbErr)
		}
	}

	return detected, nil
}

// Disable restores the original system proxy from sysproxy-backup.json and deletes the
// backup file only after RestoreSnapshot succeeds. Calling Disable without a backup is a no-op.
func (c *SystemProxyController) Disable() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.driver == nil {
		return errors.New("system proxy driver is nil")
	}
	if c.backupPath == "" {
		return nil
	}

	snap, exists, err := c.readBackupLocked()
	if err != nil {
		return fmt.Errorf("read system proxy backup: %w", err)
	}
	if !exists {
		return nil
	}

	if err := c.driver.RestoreSnapshot(snap); err != nil {
		return fmt.Errorf("restore system proxy: %w", err)
	}

	if err := os.Remove(c.backupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove system proxy backup: %w", err)
	}
	return nil
}

// RecoverIfNeeded checks for a leftover sysproxy-backup.json from a previous crash.
// If the OS proxy still points to GitDock's recorded port, it restores the original snapshot
// and deletes the backup. If the OS proxy was already changed externally, it cleans up the
// stale backup without overwriting the user's current proxy settings.
func (c *SystemProxyController) RecoverIfNeeded() (recovered bool, detail string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.driver == nil {
		return false, "", errors.New("system proxy driver is nil")
	}
	if c.backupPath == "" {
		return false, "", nil
	}

	snap, exists, err := c.readBackupLocked()
	if err != nil {
		return false, "", fmt.Errorf("read leftover system proxy backup: %w", err)
	}
	if !exists {
		return false, "", nil
	}

	if snap.GitDockPort <= 0 || !c.driver.IsPointingToPort(snap.GitDockPort) {
		if rmErr := os.Remove(c.backupPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return false, "", fmt.Errorf("remove stale system proxy backup: %w", rmErr)
		}
		return false, "", nil
	}

	if err := c.driver.RestoreSnapshot(snap); err != nil {
		return false, "", fmt.Errorf("recover system proxy from backup: %w", err)
	}

	if err := os.Remove(c.backupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, "", fmt.Errorf("remove recovered system proxy backup: %w", err)
	}

	return true, fmt.Sprintf("已自动修复上次异常退出残留的系统代理设置（原端口 %d）", snap.GitDockPort), nil
}

// HasBackup reports whether the atomic system proxy backup file currently exists.
func (c *SystemProxyController) HasBackup() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.backupPath == "" {
		return false
	}
	_, err := os.Stat(c.backupPath)
	return err == nil
}

func (c *SystemProxyController) readBackupLocked() (SystemProxySnapshot, bool, error) {
	data, err := os.ReadFile(c.backupPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SystemProxySnapshot{}, false, nil
		}
		return SystemProxySnapshot{}, false, err
	}
	var snap SystemProxySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return SystemProxySnapshot{}, true, err
	}
	return snap, true, nil
}

// DetectUpstreamFromSnapshot infers the upstream proxy from a captured OS snapshot while
// guaranteeing that GitDock's own selfPort on any loopback/unspecified host is never returned.
// Priority: HTTP/HTTPS -> SOCKS5 -> PAC -> direct.
func DetectUpstreamFromSnapshot(snap SystemProxySnapshot, selfPort int) DetectedUpstream {
	switch strings.ToLower(strings.TrimSpace(snap.OS)) {
	case "windows":
		return detectUpstreamFromWindows(snap.WinReg, selfPort)
	case "darwin":
		return detectUpstreamFromDarwin(snap.Services, selfPort)
	default:
		if len(snap.Services) > 0 {
			if up := detectUpstreamFromDarwin(snap.Services, selfPort); up.Kind != UpstreamModeDirect {
				return up
			}
		}
		if snap.WinReg != nil {
			return detectUpstreamFromWindows(snap.WinReg, selfPort)
		}
		return DetectedUpstream{Kind: UpstreamModeDirect}
	}
}

func detectUpstreamFromDarwin(services []ServiceProxyState, selfPort int) DetectedUpstream {
	candidates := filterDarwinServices(services)

	// 1. HTTP / HTTPS proxy has highest priority.
	for _, svc := range candidates {
		if addr := validNonSelfEndpoint(svc.Web, selfPort); addr != "" {
			return DetectedUpstream{Kind: UpstreamModeHTTP, Address: addr}
		}
		if addr := validNonSelfEndpoint(svc.SecureWeb, selfPort); addr != "" {
			return DetectedUpstream{Kind: UpstreamModeHTTP, Address: addr}
		}
	}

	// 2. SOCKS5 proxy when HTTP/HTTPS is disabled or self.
	for _, svc := range candidates {
		if addr := validNonSelfEndpoint(svc.SOCKS, selfPort); addr != "" {
			return DetectedUpstream{Kind: UpstreamModeSOCKS5, Address: addr}
		}
	}

	// 3. PAC URL when neither HTTP/HTTPS nor SOCKS5 is active.
	for _, svc := range candidates {
		if !svc.AutoProxyEnabled {
			continue
		}
		pac := strings.TrimSpace(svc.AutoProxyURL)
		if pac == "" || strings.EqualFold(pac, "(null)") || isSelfPACURL(pac, selfPort) {
			continue
		}
		return DetectedUpstream{Kind: detectedUpstreamPAC, PACURL: pac}
	}

	return DetectedUpstream{Kind: UpstreamModeDirect}
}

func filterDarwinServices(services []ServiceProxyState) []ServiceProxyState {
	hasActive := false
	for _, svc := range services {
		if svc.Active {
			hasActive = true
			break
		}
	}
	if !hasActive {
		return services
	}
	active := make([]ServiceProxyState, 0, len(services))
	for _, svc := range services {
		if svc.Active {
			active = append(active, svc)
		}
	}
	return active
}

func validNonSelfEndpoint(ep ProxyEndpoint, selfPort int) string {
	server := strings.TrimSpace(ep.Server)
	if !ep.Enabled || server == "" || ep.Port <= 0 {
		return ""
	}
	addr := net.JoinHostPort(strings.Trim(server, "[]"), strconv.Itoa(ep.Port))
	if isSelfProxyAddr(addr, selfPort) {
		return ""
	}
	return addr
}

func detectUpstreamFromWindows(w *WinProxyState, selfPort int) DetectedUpstream {
	if w == nil {
		return DetectedUpstream{Kind: UpstreamModeDirect}
	}

	if w.ProxyEnable {
		parsed := parseWindowsProxyServer(w.ProxyServer)
		for _, candidate := range []string{parsed.HTTP, parsed.HTTPS, parsed.Bare} {
			if candidate != "" && !isSelfProxyAddr(candidate, selfPort) {
				return DetectedUpstream{Kind: UpstreamModeHTTP, Address: candidate}
			}
		}
		if parsed.SOCKS != "" && !isSelfProxyAddr(parsed.SOCKS, selfPort) {
			return DetectedUpstream{Kind: UpstreamModeSOCKS5, Address: parsed.SOCKS}
		}
	}

	pac := strings.TrimSpace(w.AutoConfigURL)
	if pac != "" && !isSelfPACURL(pac, selfPort) {
		return DetectedUpstream{Kind: detectedUpstreamPAC, PACURL: pac}
	}

	return DetectedUpstream{Kind: UpstreamModeDirect}
}

type parsedWindowsProxy struct {
	Bare  string
	HTTP  string
	HTTPS string
	SOCKS string
}

func parseWindowsProxyServer(proxyServer string) parsedWindowsProxy {
	raw := strings.TrimSpace(proxyServer)
	if raw == "" {
		return parsedWindowsProxy{}
	}
	if !strings.Contains(raw, "=") {
		return parsedWindowsProxy{Bare: normalizeProxyAddr(raw)}
	}

	var out parsedWindowsProxy
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		scheme, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		scheme = strings.ToLower(strings.TrimSpace(scheme))
		addr := normalizeProxyAddr(val)
		if addr == "" {
			continue
		}
		switch scheme {
		case "http":
			out.HTTP = addr
		case "https":
			out.HTTPS = addr
		case "socks", "socks5":
			if out.SOCKS == "" || scheme == "socks5" {
				out.SOCKS = addr
			}
		}
	}
	return out
}

func windowsProxyPointsToPort(w *WinProxyState, port int) bool {
	if w == nil || !w.ProxyEnable || port <= 0 {
		return false
	}
	parsed := parseWindowsProxyServer(w.ProxyServer)
	return isSelfProxyAddr(parsed.Bare, port) ||
		isSelfProxyAddr(parsed.HTTP, port) ||
		isSelfProxyAddr(parsed.HTTPS, port) ||
		isSelfProxyAddr(parsed.SOCKS, port)
}

func darwinServicePointsToPort(svc ServiceProxyState, port int) bool {
	if port <= 0 {
		return false
	}
	return (svc.Web.Enabled && svc.Web.Port == port && isLoopbackOrWildcardHost(svc.Web.Server)) ||
		(svc.SecureWeb.Enabled && svc.SecureWeb.Port == port && isLoopbackOrWildcardHost(svc.SecureWeb.Server))
}

func normalizeProxyAddr(addr string) string {
	s := strings.TrimSpace(addr)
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

func isSelfProxyAddr(addr string, selfPort int) bool {
	if selfPort <= 0 {
		return false
	}
	host, port, ok := splitProxyHostPort(addr)
	if !ok || port != selfPort {
		return false
	}
	return isLoopbackOrWildcardHost(host)
}

func isSelfPACURL(pacURL string, selfPort int) bool {
	if selfPort <= 0 {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(pacURL))
	if err != nil {
		return false
	}
	if u.Host == "" {
		return false
	}
	if isSelfProxyAddr(u.Host, selfPort) {
		return true
	}
	if u.Port() == "" {
		defaultPort := 0
		switch strings.ToLower(u.Scheme) {
		case "http":
			defaultPort = 80
		case "https":
			defaultPort = 443
		}
		if defaultPort == selfPort && isLoopbackOrWildcardHost(u.Hostname()) {
			return true
		}
	}
	return false
}

func splitProxyHostPort(addr string) (string, int, bool) {
	s := normalizeProxyAddr(addr)
	if s == "" {
		return "", 0, false
	}
	host, portStr, err := net.SplitHostPort(s)
	if err != nil {
		if strings.HasPrefix(s, "::1:") {
			host = "::1"
			portStr = strings.TrimPrefix(s, "::1:")
		} else {
			return "", 0, false
		}
	}
	port, err := strconv.Atoi(strings.TrimSpace(portStr))
	if err != nil || port <= 0 {
		return "", 0, false
	}
	return host, port, true
}

func isLoopbackOrWildcardHost(host string) bool {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return false
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsUnspecified()
}

func mergeBypassDomains(existing []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(defaultBypassDomains))
	merged := make([]string, 0, len(existing)+len(defaultBypassDomains))
	add := func(domain string) {
		d := strings.TrimSpace(domain)
		if d == "" {
			return
		}
		key := strings.ToLower(d)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		merged = append(merged, d)
	}
	for _, d := range existing {
		add(d)
	}
	for _, d := range defaultBypassDomains {
		add(d)
	}
	return merged
}

func mergeWindowsProxyOverride(existing string) string {
	parts := strings.Split(existing, ";")
	return strings.Join(mergeBypassDomains(parts), ";")
}

// macOS networksetup output parsers (kept platform-independent for cross-platform unit testing).

func parseDarwinNetworkServices(output string) []string {
	lines := strings.Split(output, "\n")
	services := make([]string, 0, len(lines))
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "An asterisk") || strings.Contains(line, "denotes that a network service is disabled") {
			continue
		}
		if strings.HasPrefix(line, "*") {
			continue
		}
		services = append(services, line)
	}
	return services
}

func parseDarwinProxyEndpoint(output string) ProxyEndpoint {
	var ep ProxyEndpoint
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		switch key {
		case "enabled":
			ep.Enabled = parseDarwinBool(val)
		case "server":
			if val != "" && !strings.EqualFold(val, "(null)") {
				ep.Server = val
			}
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 {
				ep.Port = p
			}
		case "authenticated proxy enabled":
			ep.Authenticated = parseDarwinBool(val)
		}
	}
	return ep
}

func parseDarwinAutoProxyURL(output string) (enabled bool, pacURL string) {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		switch key {
		case "url":
			if val != "" && !strings.EqualFold(val, "(null)") {
				pacURL = val
			}
		case "enabled":
			enabled = parseDarwinBool(val)
		}
	}
	return enabled, pacURL
}

func parseDarwinBypassDomains(output string) []string {
	domains := []string{}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "there aren't any bypass domains") {
			return []string{}
		}
		domains = append(domains, line)
	}
	return domains
}

func parseDarwinServiceOrder(output string) map[string]string {
	devToSvc := make(map[string]string)
	currentSvc := ""
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "An asterisk") {
			continue
		}
		if strings.HasPrefix(line, "(") && !strings.HasPrefix(line, "(Hardware Port:") {
			if _, after, ok := strings.Cut(line, ")"); ok {
				svc := strings.TrimSpace(after)
				if strings.HasPrefix(svc, "*") {
					currentSvc = ""
				} else {
					currentSvc = svc
				}
			}
			continue
		}
		if currentSvc != "" && strings.HasPrefix(line, "(Hardware Port:") {
			if _, devPart, ok := strings.Cut(line, "Device:"); ok {
				dev := strings.TrimSpace(strings.TrimSuffix(devPart, ")"))
				if dev != "" {
					devToSvc[dev] = currentSvc
				}
			}
		}
	}
	return devToSvc
}

func parseDarwinDefaultRouteInterface(output string) string {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(strings.ToLower(line), "interface:") {
			_, val, ok := strings.Cut(line, ":")
			if ok {
				return strings.TrimSpace(val)
			}
		}
	}
	return ""
}

func parseDarwinBool(val string) bool {
	return strings.EqualFold(val, "Yes") ||
		strings.EqualFold(val, "On") ||
		strings.EqualFold(val, "true") ||
		val == "1"
}

func writeJSONAtomic(dir, targetPath string, v any, perm os.FileMode) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("proxy data directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(targetPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
