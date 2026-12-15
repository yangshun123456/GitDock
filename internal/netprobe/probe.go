package netprobe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ParsedTarget describes a normalized host and optional TCP port.
type ParsedTarget struct {
	Raw  string `json:"raw"`
	Mode string `json:"mode"` // "tcp" | "ping"
	Host string `json:"host"`
	Port int    `json:"port"`
}

// ProbeResult carries the connectivity check outcome for a single target.
type ProbeResult struct {
	Input      string  `json:"input"`
	Mode       string  `json:"mode"` // "tcp" | "ping" | "invalid"
	Host       string  `json:"host"`
	Port       int     `json:"port"`
	ResolvedIP string  `json:"resolvedIp"`
	Reachable  bool    `json:"reachable"`
	LatencyMs  float64 `json:"latencyMs"`
	PacketLoss string  `json:"packetLoss"`
	Message    string  `json:"message"`
	Detail     string  `json:"detail"`
	CheckedAt  int64   `json:"checkedAt"`
}

var schemeDefaultPorts = map[string]int{
	"http":       80,
	"https":      443,
	"ws":         80,
	"wss":        443,
	"ssh":        22,
	"ftp":        21,
	"mysql":      3306,
	"postgres":   5432,
	"postgresql": 5432,
	"redis":      6379,
	"rediss":     6379,
	"mongodb":    27017,
}

var (
	reValidHost     = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)
	reUnixPingAvg   = regexp.MustCompile(`(?:round-trip|rtt)\s+min/avg/max(?:/[a-z]+)?\s*=\s*[\d.]+/([\d.]+)/`)
	reUnixPingTime  = regexp.MustCompile(`time[=<]\s*([\d.]+)\s*ms`)
	reUnixLoss      = regexp.MustCompile(`(\d+(?:\.\d+)?)%\s+packet loss`)
	reWindowsAvg    = regexp.MustCompile(`(?:Average|平均)\s*=\s*(\d+)\s*ms`)
	reWindowsLoss   = regexp.MustCompile(`\((\d+)%`)
)

func parsePort(s string) (int, error) {
	p, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("端口号无效（需在 1~65535 之间）：%s", s)
	}
	return p, nil
}

func validateHost(host string) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return errors.New("主机或 IP 不能为空")
	}
	if strings.HasPrefix(h, "-") {
		return fmt.Errorf("无效的主机名：%s", h)
	}
	if strings.ContainsAny(h, " \t\r\n/\\@") {
		return fmt.Errorf("主机名包含非法字符：%s", h)
	}
	if net.ParseIP(h) != nil {
		return nil
	}
	if !reValidHost.MatchString(h) {
		return fmt.Errorf("主机名格式无效：%s", h)
	}
	return nil
}

// ParseTarget parses IP, host, IP:port, "IP port", [IPv6]:port, or full URL into a normalized target.
func ParseTarget(raw string) (ParsedTarget, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ParsedTarget{}, errors.New("请输入要检测的 IP、域名或 IP:端口")
	}

	// 1. URL form: http://..., https://..., redis://..., etc.
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return ParsedTarget{}, fmt.Errorf("无法解析链接：%s", s)
		}
		host := u.Hostname()
		if err := validateHost(host); err != nil {
			return ParsedTarget{}, err
		}
		port := 0
		if pStr := u.Port(); pStr != "" {
			p, err := parsePort(pStr)
			if err != nil {
				return ParsedTarget{}, err
			}
			port = p
		} else if defPort, ok := schemeDefaultPorts[strings.ToLower(u.Scheme)]; ok {
			port = defPort
		}
		mode := "ping"
		if port > 0 {
			mode = "tcp"
		}
		return ParsedTarget{Raw: s, Mode: mode, Host: host, Port: port}, nil
	}

	// 2. Space-separated "host port" (e.g. "192.168.1.10 3306")
	fields := strings.Fields(s)
	if len(fields) == 2 {
		if err := validateHost(fields[0]); err != nil {
			return ParsedTarget{}, err
		}
		port, err := parsePort(fields[1])
		if err != nil {
			return ParsedTarget{}, err
		}
		return ParsedTarget{Raw: s, Mode: "tcp", Host: fields[0], Port: port}, nil
	}
	if len(fields) > 2 {
		return ParsedTarget{}, fmt.Errorf("无法识别的目标格式：%s", s)
	}

	// 3. Bare IPv6 address (e.g. "::1" or "2400:3200::1")
	if ip := net.ParseIP(s); ip != nil {
		return ParsedTarget{Raw: s, Mode: "ping", Host: s, Port: 0}, nil
	}

	// 4. [IPv6]:port or host:port
	if host, portStr, err := net.SplitHostPort(s); err == nil {
		if err := validateHost(host); err != nil {
			return ParsedTarget{}, err
		}
		port, err := parsePort(portStr)
		if err != nil {
			return ParsedTarget{}, err
		}
		return ParsedTarget{Raw: s, Mode: "tcp", Host: host, Port: port}, nil
	}

	// Handle Chinese full-width colon accidentally typed (e.g. 192.168.1.1：8080)
	if strings.Contains(s, "：") {
		replaced := strings.Replace(s, "：", ":", 1)
		if host, portStr, err := net.SplitHostPort(replaced); err == nil {
			if err := validateHost(host); err != nil {
				return ParsedTarget{}, err
			}
			port, err := parsePort(portStr)
			if err != nil {
				return ParsedTarget{}, err
			}
			return ParsedTarget{Raw: s, Mode: "tcp", Host: host, Port: port}, nil
		}
	}

	// 5. Bare hostname or IPv4
	if err := validateHost(s); err != nil {
		return ParsedTarget{}, err
	}
	return ParsedTarget{Raw: s, Mode: "ping", Host: s, Port: 0}, nil
}

func friendlyNetError(err error) string {
	if err == nil {
		return ""
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "connection refused"):
		return "主机可达，但端口未开放或服务未启动 (Connection refused)"
	case strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "deadline exceeded"):
		return "连接超时（可能被防火墙拦截、网络不可达或主机离线）"
	case strings.Contains(lower, "no such host"):
		return "DNS 解析失败，找不到该主机名"
	case strings.Contains(lower, "network is unreachable"):
		return "网络不可达 (Network is unreachable)"
	case strings.Contains(lower, "no route to host"):
		return "无可用路由，无法到达目标主机 (No route to host)"
	case strings.Contains(lower, "connection reset"):
		return "连接被远端重置 (Connection reset by peer)"
	default:
		return err.Error()
	}
}

func resolveFirstIP(ctx context.Context, host string) string {
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupHost(resolveCtx, host)
	if err != nil || len(addrs) == 0 {
		return ""
	}
	return addrs[0]
}

func probeTCP(ctx context.Context, target ParsedTarget, timeout time.Duration) ProbeResult {
	res := ProbeResult{
		Input:     target.Raw,
		Mode:      "tcp",
		Host:      target.Host,
		Port:      target.Port,
		CheckedAt: time.Now().UnixMilli(),
	}
	addr := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
	dialer := &net.Dialer{Timeout: timeout}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	conn, err := dialer.DialContext(dialCtx, "tcp", addr)
	elapsed := float64(time.Since(start).Microseconds()) / 1000.0
	res.LatencyMs = float64(int(elapsed*10+0.5)) / 10.0

	if err != nil {
		res.ResolvedIP = resolveFirstIP(ctx, target.Host)
		res.Reachable = false
		res.Message = friendlyNetError(err)
		res.Detail = err.Error()
		return res
	}
	defer conn.Close()

	if tcpAddr, ok := conn.RemoteAddr().(*net.TCPAddr); ok && tcpAddr.IP != nil {
		res.ResolvedIP = tcpAddr.IP.String()
	} else {
		res.ResolvedIP = resolveFirstIP(ctx, target.Host)
	}
	res.Reachable = true
	res.Message = fmt.Sprintf("TCP 端口 %d 连接成功", target.Port)
	res.Detail = fmt.Sprintf("成功与 %s (%s:%d) 建立 TCP 连接，耗时 %.1f ms", target.Host, res.ResolvedIP, target.Port, res.LatencyMs)
	return res
}

func probePing(ctx context.Context, target ParsedTarget, timeout time.Duration) ProbeResult {
	res := ProbeResult{
		Input:      target.Raw,
		Mode:       "ping",
		Host:       target.Host,
		Port:       0,
		ResolvedIP: resolveFirstIP(ctx, target.Host),
		CheckedAt:  time.Now().UnixMilli(),
	}

	pingCount := 3
	overallTimeout := timeout + time.Duration(pingCount)*time.Second
	if overallTimeout < 4*time.Second {
		overallTimeout = 4 * time.Second
	}
	if overallTimeout > 15*time.Second {
		overallTimeout = 15 * time.Second
	}
	pingCtx, cancel := context.WithTimeout(ctx, overallTimeout)
	defer cancel()

	var cmd *exec.Cmd
	timeoutMs := int(timeout.Milliseconds())
	if timeoutMs < 1000 {
		timeoutMs = 1000
	}
	timeoutSec := (timeoutMs + 999) / 1000

	switch runtime.GOOS {
	case "windows":
		cmd = exec.CommandContext(pingCtx, "ping", "-n", strconv.Itoa(pingCount), "-w", strconv.Itoa(timeoutMs), target.Host)
	case "darwin":
		if ip := net.ParseIP(target.Host); ip != nil && ip.To4() == nil {
			cmd = exec.CommandContext(pingCtx, "ping6", "-c", strconv.Itoa(pingCount), target.Host)
		} else {
			cmd = exec.CommandContext(pingCtx, "ping", "-c", strconv.Itoa(pingCount), "-W", strconv.Itoa(timeoutMs), target.Host)
		}
	default:
		cmd = exec.CommandContext(pingCtx, "ping", "-c", strconv.Itoa(pingCount), "-W", strconv.Itoa(timeoutSec), target.Host)
	}
	configureProbeCmd(cmd)

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	start := time.Now()
	err := cmd.Run()
	rawOut := strings.TrimSpace(out.String())
	res.Detail = rawOut

	// Extract average latency and packet loss
	if m := reUnixPingAvg.FindStringSubmatch(rawOut); len(m) == 2 {
		if v, pErr := strconv.ParseFloat(m[1], 64); pErr == nil {
			res.LatencyMs = float64(int(v*10+0.5)) / 10.0
		}
	} else if m := reWindowsAvg.FindStringSubmatch(rawOut); len(m) == 2 {
		if v, pErr := strconv.ParseFloat(m[1], 64); pErr == nil {
			res.LatencyMs = v
		}
	} else if m := reUnixPingTime.FindStringSubmatch(rawOut); len(m) == 2 {
		if v, pErr := strconv.ParseFloat(m[1], 64); pErr == nil {
			res.LatencyMs = float64(int(v*10+0.5)) / 10.0
		}
	}

	if m := reUnixLoss.FindStringSubmatch(rawOut); len(m) == 2 {
		res.PacketLoss = m[1] + "%"
	} else if m := reWindowsLoss.FindStringSubmatch(rawOut); len(m) == 2 {
		res.PacketLoss = m[1] + "%"
	}

	if err == nil {
		res.Reachable = true
		if res.LatencyMs <= 0 {
			res.LatencyMs = float64(int(float64(time.Since(start).Microseconds())/100.0)) / 10.0
		}
		if res.PacketLoss != "" && res.PacketLoss != "0%" && res.PacketLoss != "0.0%" {
			res.Message = fmt.Sprintf("Ping 可达（平均 %.1f ms，丢包 %s）", res.LatencyMs, res.PacketLoss)
		} else {
			res.Message = fmt.Sprintf("Ping 可达（平均 %.1f ms）", res.LatencyMs)
		}
		return res
	}

	res.Reachable = false
	lowerOut := strings.ToLower(rawOut)
	switch {
	case pingCtx.Err() == context.DeadlineExceeded:
		res.Message = "Ping 超时，目标不可达或禁 Ping（可尝试加 :端口 测试 TCP 连通性）"
	case strings.Contains(lowerOut, "cannot resolve") || strings.Contains(lowerOut, "unknown host") || strings.Contains(lowerOut, "name or service not known") || strings.Contains(lowerOut, "could not find host"):
		res.Message = "DNS 解析失败，找不到该主机名"
	case strings.Contains(lowerOut, "100.0% packet loss") || strings.Contains(lowerOut, "100% packet loss") || strings.Contains(lowerOut, "100%"):
		res.Message = "Ping 全部超时丢包（主机不可达或禁 Ping，可尝试加 :端口 测试）"
	default:
		res.Message = "Ping 失败，目标不可达"
	}
	return res
}

// ProbeTarget tests connectivity to a single IP/host (ICMP Ping) or IP:port / URL (TCP dial).
func ProbeTarget(ctx context.Context, rawTarget string, timeoutMs int) ProbeResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeoutMs <= 0 {
		timeoutMs = 3000
	}
	if timeoutMs > 15000 {
		timeoutMs = 15000
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond

	parsed, err := ParseTarget(rawTarget)
	if err != nil {
		return ProbeResult{
			Input:     strings.TrimSpace(rawTarget),
			Mode:      "invalid",
			Reachable: false,
			Message:   err.Error(),
			CheckedAt: time.Now().UnixMilli(),
		}
	}

	if parsed.Mode == "tcp" {
		return probeTCP(ctx, parsed, timeout)
	}
	return probePing(ctx, parsed, timeout)
}

// ProbeBatch tests multiple targets concurrently (up to 10 in parallel) while preserving input order.
func ProbeBatch(ctx context.Context, targets []string, timeoutMs int) []ProbeResult {
	cleaned := make([]string, 0, len(targets))
	for _, t := range targets {
		if s := strings.TrimSpace(t); s != "" {
			cleaned = append(cleaned, s)
		}
	}
	results := make([]ProbeResult, len(cleaned))
	if len(cleaned) == 0 {
		return results
	}

	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	for i, raw := range cleaned {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, target string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[idx] = ProbeTarget(ctx, target, timeoutMs)
		}(i, raw)
	}
	wg.Wait()
	return results
}
