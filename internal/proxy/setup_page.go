package proxy

import (
	"fmt"
	"html"
	"net"
	"net/http"
	"sort"
	"strings"
)

// ListLanIPv4s returns non-loopback local IPv4 addresses sorted with Wi-Fi / private LAN interfaces first.
func ListLanIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	type cand struct {
		ip       string
		priority int
	}
	var cands []cand
	seen := make(map[string]struct{})
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, aErr := iface.Addrs()
		if aErr != nil {
			continue
		}
		nameLower := strings.ToLower(iface.Name)
		virtual := strings.HasPrefix(nameLower, "utun") ||
			strings.HasPrefix(nameLower, "docker") ||
			strings.HasPrefix(nameLower, "veth") ||
			strings.HasPrefix(nameLower, "vmnet") ||
			strings.HasPrefix(nameLower, "bridge") ||
			strings.HasPrefix(nameLower, "awdl") ||
			strings.HasPrefix(nameLower, "llw") ||
			strings.HasPrefix(nameLower, "tailscale")

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			ipStr := ip4.String()
			if _, dup := seen[ipStr]; dup {
				continue
			}
			seen[ipStr] = struct{}{}
			prio := 50
			if virtual {
				prio += 40
			}
			if strings.HasPrefix(nameLower, "en0") || strings.Contains(nameLower, "wi-fi") || strings.Contains(nameLower, "wlan") {
				prio -= 30
			}
			if ip4[0] == 192 && ip4[1] == 168 {
				prio -= 15
			} else if ip4[0] == 10 {
				prio -= 10
			} else if ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31 {
				prio -= 5
			}
			cands = append(cands, cand{ip: ipStr, priority: prio})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].priority != cands[j].priority {
			return cands[i].priority < cands[j].priority
		}
		return cands[i].ip < cands[j].ip
	})
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.ip)
	}
	return out
}

func serveCertDownload(w http.ResponseWriter, ca *CAManager) {
	if ca == nil {
		http.Error(w, "CA manager unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := ca.EnsureCA(); err != nil {
		http.Error(w, "Failed to ensure Root CA: "+err.Error(), http.StatusInternalServerError)
		return
	}
	pemBytes, err := ca.CertPEM()
	if err != nil {
		http.Error(w, "Failed to read Root CA: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="GitDock-Proxy-Root-CA.crt"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pemBytes)
}

func serveSetupPage(w http.ResponseWriter, r *http.Request, listenPort int) {
	host := r.Host
	if host == "" {
		host = fmt.Sprintf("127.0.0.1:%d", listenPort)
	}
	proxyHost, proxyPort, err := net.SplitHostPort(host)
	if err != nil {
		proxyHost = host
		proxyPort = fmt.Sprintf("%d", listenPort)
	}
	escapedHost := html.EscapeString(proxyHost)
	escapedPort := html.EscapeString(proxyPort)

	page := fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>GitDock 手机抓包配置引导</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif; background:#0f1419; color:#e6edf3; margin:0; padding:20px; line-height:1.6; }
  .card { max-width:520px; margin:0 auto; background:#161b22; border:1px solid #30363d; border-radius:14px; padding:20px; }
  h1 { font-size:20px; margin:0 0 8px; color:#58a6ff; }
  .sub { font-size:13px; color:#8b949e; margin:0 0 18px; }
  .box { background:#0d1117; border:1px solid #30363d; border-radius:10px; padding:12px 14px; margin-bottom:16px; font-family:ui-monospace, SFMono-Regular, Menlo, monospace; font-size:14px; }
  .btn { display:block; text-align:center; background:#238636; color:#fff; text-decoration:none; padding:12px 16px; border-radius:10px; font-weight:600; margin:16px 0; }
  h2 { font-size:15px; margin:18px 0 8px; color:#f0f6fc; }
  ol { padding-left:20px; margin:0; font-size:13px; color:#c9d1d9; }
  li { margin-bottom:6px; }
</style>
</head>
<body>
  <div class="card">
    <h1>GitDock 手机抓包协同</h1>
    <p class="sub">请确保手机与电脑处于同一局域网 Wi-Fi，按以下步骤配置即可抓取 HTTPS 接口。</p>
    <div class="box">
      代理服务器：<strong>%s</strong><br />
      代理端口：<strong>%s</strong>
    </div>
    <a class="btn" href="/cert">下载 GitDock 根证书 (.crt)</a>
    <h2>iOS 安装与信任步骤</h2>
    <ol>
      <li>使用 Safari 点击上方按钮下载描述文件，选择「允许」。</li>
      <li>打开「设置 → 通用 → VPN 与设备管理」，点击安装 <strong>GitDock Proxy Root CA</strong>。</li>
      <li>打开「设置 → 通用 → 关于本机 → 证书信任设置」，开启对 <strong>GitDock Proxy Root CA</strong> 的完全信任。</li>
      <li>在 Wi-Fi 详情中配置「HTTP 代理 → 手动」，填入上方服务器与端口。</li>
    </ol>
    <h2>Android 安装与配置步骤</h2>
    <ol>
      <li>点击上方按钮下载 <code>GitDock-Proxy-Root-CA.crt</code> 到手机。</li>
      <li>打开「设置 → 安全 / 隐私 → 加密与凭据 → 安装证书 → CA 证书」并选择该文件安装。</li>
      <li>在当前 Wi-Fi 高级设置中将代理改为「手动」，填入上方服务器与端口。</li>
    </ol>
  </div>
</body>
</html>`, escapedHost, escapedPort)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(page))
}
