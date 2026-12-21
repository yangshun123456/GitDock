package proxy

import (
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AppInfo identifies the local application or LAN client that initiated a proxied connection.
type AppInfo struct {
	PID        int    `json:"pid,omitempty"`
	Name       string `json:"name"`
	Process    string `json:"process,omitempty"`
	BundlePath string `json:"bundlePath,omitempty"`
}

type cachedPIDApp struct {
	info      AppInfo
	expiresAt time.Time
}

// ProcessResolver maps local TCP client ports to normalized application names with short-TTL PID caching.
type ProcessResolver struct {
	mu       sync.RWMutex
	pidCache map[int]cachedPIDApp
}

// NewProcessResolver creates a ProcessResolver.
func NewProcessResolver() *ProcessResolver {
	return &ProcessResolver{
		pidCache: make(map[int]cachedPIDApp),
	}
}

// ResolveRemoteAddr identifies the client application for a TCP remoteAddr (e.g. "127.0.0.1:54321").
func (pr *ProcessResolver) ResolveRemoteAddr(remoteAddr string, listenPort int) AppInfo {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		return AppInfo{Name: "未知应用"}
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return AppInfo{Name: "未知应用"}
	}
	if !ip.IsLoopback() {
		return AppInfo{
			Name:    "局域网设备 (" + ip.String() + ")",
			Process: "lan",
		}
	}
	clientPort, err := strconv.Atoi(portStr)
	if err != nil || clientPort <= 0 {
		return AppInfo{Name: "本机应用"}
	}

	pid := lookupLocalClientPID(clientPort, listenPort)
	if pid <= 0 {
		return AppInfo{Name: "本机应用"}
	}

	now := time.Now()
	pr.mu.RLock()
	if cached, ok := pr.pidCache[pid]; ok && now.Before(cached.expiresAt) {
		pr.mu.RUnlock()
		return cached.info
	}
	pr.mu.RUnlock()

	info := lookupAppInfoByPID(pid)
	if strings.TrimSpace(info.Name) == "" {
		info.Name = "本机应用"
	}
	info.PID = pid

	pr.mu.Lock()
	if len(pr.pidCache) > 512 {
		for k, v := range pr.pidCache {
			if now.After(v.expiresAt) {
				delete(pr.pidCache, k)
			}
		}
	}
	pr.pidCache[pid] = cachedPIDApp{
		info:      info,
		expiresAt: now.Add(10 * time.Second),
	}
	pr.mu.Unlock()
	return info
}

// NormalizeAppNameFromPath extracts a user-friendly application name from a macOS .app path or executable path.
func NormalizeAppNameFromPath(execPath string) (name string, bundlePath string) {
	p := strings.TrimSpace(execPath)
	if p == "" {
		return "", ""
	}
	slash := strings.ReplaceAll(p, "\\", "/")

	// Extract outermost macOS .app bundle name, e.g.
	// "/Applications/Google Chrome.app/Contents/Frameworks/.../Google Chrome Helper" -> "Google Chrome"
	if idx := strings.Index(slash, ".app/"); idx >= 0 {
		bundle := slash[:idx+4]
		base := bundle
		if lastSlash := strings.LastIndex(bundle, "/"); lastSlash >= 0 {
			base = bundle[lastSlash+1:]
		}
		appName := strings.TrimSuffix(base, ".app")
		return friendlyAppAlias(appName), bundle
	}
	if strings.HasSuffix(slash, ".app") {
		base := slash
		if lastSlash := strings.LastIndex(slash, "/"); lastSlash >= 0 {
			base = slash[lastSlash+1:]
		}
		return friendlyAppAlias(strings.TrimSuffix(base, ".app")), slash
	}

	base := slash
	if lastSlash := strings.LastIndex(slash, "/"); lastSlash >= 0 {
		base = slash[lastSlash+1:]
	}
	base = strings.TrimSuffix(base, ".exe")
	base = strings.TrimSuffix(base, ".EXE")
	return friendlyAppAlias(base), ""
}

func friendlyAppAlias(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "chrome", "google chrome helper", "google chrome helper (renderer)", "google chrome helper (gpu)":
		return "Google Chrome"
	case "msedge":
		return "Microsoft Edge"
	case "firefox":
		return "Firefox"
	case "safari", "com.apple.webkit.networking":
		return "Safari"
	case "wechat", "wechatappex":
		return "WeChat"
	case "wework", "wxwork":
		return "企业微信"
	case "apifox":
		return "Apifox"
	case "postman":
		return "Postman"
	case "code", "code helper", "visual studio code":
		return "Visual Studio Code"
	case "webstorm":
		return "WebStorm"
	case "gitdock":
		return "GitDock"
	default:
		return s
	}
}

// AppMatchesSelection checks whether appName matches any entry in selectedApps (case-insensitive substring/exact).
func AppMatchesSelection(appName string, selectedApps []string) bool {
	if len(selectedApps) == 0 {
		return true
	}
	norm := strings.ToLower(strings.TrimSpace(appName))
	if norm == "" {
		return false
	}
	for _, sel := range selectedApps {
		s := strings.ToLower(strings.TrimSpace(sel))
		if s == "" {
			continue
		}
		if norm == s || strings.Contains(norm, s) {
			return true
		}
	}
	return false
}
