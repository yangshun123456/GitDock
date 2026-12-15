# GitDock 内置全能抓包工具（Packet Capture）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 GitDock 内部嵌入一款跨平台（macOS + Windows）、零 CGO 的全能 HTTP/HTTPS/WebSocket 抓包与调试工具，挂接在「工具箱」第 6 项并支持侧栏折叠、离开抓包页自动停止抓包并还原系统代理、系统代理与 PAC/SOCKS5 自动串联、6 阶段改包管线、实时断点、手机扫码协同、HAR 1.2 导入导出以及一键发送到内置 JSON 转换工具。

**Architecture:** 后端基于 Go 1.26 标准库（`net/http`、`crypto/tls`、`crypto/x509`）+ 已有依赖（`golang.org/x/net`、`gorilla/websocket`）+ 纯 Go 的 `goja`（PAC 解析）与 `brotli` 解压，构建自研 `internal/proxy` 包；通过 `app.go` 挂载 `proxy.Manager` 并在 `startup`/`shutdown` 及进程信号中保障系统代理零残留。前端通过顶层常驻 Pinia Store (`stores/proxy.ts`) 接收 80ms 节流的摘要事件流，在 `ToolsModal.vue` 内渲染可全宽折叠的三栏工作台与调试抽屉/弹窗，按需拉取请求详情并复用 CodeMirror 6 与 `JsonTreeNode`。

**Tech Stack:** Go 1.26, Wails v2, `github.com/dop251/goja`, `github.com/andybalholm/brotli`, `github.com/gorilla/websocket`, `golang.org/x/net`, `golang.org/x/sys`, Vue 3.5, TypeScript, Pinia, CodeMirror 6, Vitest.

**Spec:** `docs/superpowers/specs/2026-12-15-packet-capture-design.md`

## Global Constraints

- **零 CGO 双平台构建**：必须通过 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...` 与本机 `go test ./...`，不得引入任何 CGO 依赖或系统驱动。
- **配置目录规范**：所有持久化数据存放于 `<os.UserConfigDir()>/GitDock/proxy/` 下（`ca.crt`、`ca.key` 权限 `0600`、`config.json`、`sysproxy-backup.json`）。
- **系统代理防断网红线**：开启系统代理前必须原子落盘 `sysproxy-backup.json`；**离开抓包页面**、关闭抓包、应用正常退出、收到 `SIGINT`/`SIGTERM` 及崩溃后下次启动均必须完整还原原代理（含 macOS `webproxy`/`securewebproxy`/`socksfirewallproxy`/`autoproxyurl` 与 Windows 注册表 `ProxyEnable`/`ProxyServer`/`ProxyOverride`/`AutoConfigURL`）。
- **防回环与局域网安全**：绝不把 GitDock 自身监听端口串联为上游代理；默认监听 `127.0.0.1:8899`，局域网模式（`0.0.0.0:<port>`）不持久化、重启自动回落本机。
- **内存与大流红线**：默认保留最近 `3000` 条记录（可调 `500~10000`），单条 Body 捕获上限 `2MB`；WS 单连接上限 `1000` 帧、单帧截断 `256KB`；列表仅推送摘要、点选再拉详情。
- **规则与断点红线**：断点默认超时 `120s` 自动放行，停抓或关闭断点开关时立刻全量放行；Map Local 目录映射必须防路径穿越；V1 与现有模块仅打通「一键发送到内置 JSON 转换」。
- **界面规范**：中文 UI，完整适配深浅双主题（复用 `--gk-*` CSS 变量）。

## Review Focus

以下 5 类高危边界场景已在对应任务的测试步骤中强制锁定：
1. **系统代理自循环回环与崩溃残留修复**（Task 5）：上次异常退出导致系统代理仍指向 `127.0.0.1:8899` 时，重启 `RecoverIfNeeded` 自动恢复旧快照，且 `auto` 上游探测绝不将自身监听端口设为上游造成死循环。
2. **Map Local 目录映射路径穿越攻击**（Task 6）：请求 URL 含 `/assets/../../secret.txt` 或 `%2e%2e%2f` 命中目录规则时，必须拒绝读取根目录以外的文件并返回 403/回退错误。
3. **压缩响应（gzip / br）经 Body Rewrite 后的编码与长度一致性**（Task 6 & Task 8）：上游返回 `Content-Encoding: gzip` 或 `br` 且命中 Response Body Rewrite 后，必须先解压改写，再移除 `Content-Encoding` 并更新 `Content-Length`，防止客户端解码报错。
4. **超 2MB 响应或 SSE/视频流命中 Body Rewrite / Breakpoint 的非阻塞降级**（Task 8）：当匹配了 Body 改包或响应断点的流超过 2MB 或 MIME 为 `text/event-stream` / `video/*` 时，必须无缝切回流式透传、交付完整原始字节，并在条目 `skippedRules` 记录原因。
5. **断点挂起期间触发超时、停抓或应用退出**（Task 7 & Task 9）：挂起的断点必须在超时（120s，测试用 50ms）或调用 `ReleaseAll()` / `Shutdown()` 时立即解除阻塞原样放行，无 goroutine 泄漏。

---

## File Structure Map

- **后端新增（`internal/proxy/`）**：`types.go`, `config.go`, `ca.go`, `cert_darwin.go`, `cert_windows.go`, `store.go`, `pac.go`, `sysproxy.go`, `sysproxy_darwin.go`, `sysproxy_windows.go`, `rules.go`, `breakpoint.go`, `throttle.go`, `ws.go`, `setup_page.go`, `server.go`, `replay.go`, `manager.go` 及配套 `*_test.go`。
- **后端修改**：`go.mod`, `go.sum`, `app.go`, `main.go`。
- **前端新增**：`frontend/src/stores/proxy.ts`, `frontend/src/utils/qrSvg.ts`, `frontend/src/utils/qrSvg.spec.ts`, `frontend/src/components/proxy/PacketCaptureTool.vue`, `RequestDetailPane.vue`, `RulesDrawer.vue`, `BreakpointDrawer.vue`, `ComposerModal.vue`, `CertAndProxyModal.vue`, `MobileConnectModal.vue`。
- **前端修改**：`frontend/wailsjs/go/main/App.js`, `frontend/wailsjs/go/main/App.d.ts`, `frontend/wailsjs/go/models.ts`, `frontend/src/api/wails.ts`, `frontend/src/App.vue`, `frontend/src/components/MainToolbar.vue`, `frontend/src/components/ToolsModal.vue`。

---

### Task 1: 依赖接入、核心数据模型与配置持久化

**Files:**
- Modify: `go.mod`, `go.sum`
- Create: `internal/proxy/types.go`
- Create: `internal/proxy/config.go`
- Test: `internal/proxy/config_test.go`

**Interfaces:**
- Consumes: 标准库、`os.UserConfigDir`
- Produces:
  - `ProxyConfig`, `UpstreamConfig`, `ThrottleConfig`, `RuleGroup`, `Rule`, `HeaderMod`, `BodyMod`, `EntrySummary`, `EntryDetail`, `WSFrame`, `BreakpointItem`, `BreakpointDecision`, `ProxyStatus`, `CertStatus`, `SkippedRuleInfo` in `internal/proxy/types.go`
  - `DefaultProxyDir() (string, error)`, `DefaultConfig() ProxyConfig`, `NormalizeConfig(cfg *ProxyConfig)`, `NewConfigStore(dir string) *ConfigStore`, `(*ConfigStore).Load() (ProxyConfig, error)`, `(*ConfigStore).Save(cfg ProxyConfig) error` in `internal/proxy/config.go`

- [ ] **Step 1: 引入纯 Go 依赖 `goja` 与 `brotli`**

Run: `go get github.com/dop251/goja github.com/andybalholm/brotli`
Expected: `go.mod` 与 `go.sum` 更新成功，无 CGO 依赖。

- [ ] **Step 2: 编写配置默认化与持久化失败测试 `internal/proxy/config_test.go`**

```go
func TestConfigStoreDefaultsAndNormalization(t *testing.T) {
    dir := t.TempDir()
    st := NewConfigStore(dir)
    cfg, err := st.Load()
    // 断言默认端口 8899、HttpsDecryptMode == "all_except_blacklist"、MaxEntries == 3000、
    // MaxBodyBytes == 2*1024*1024、BreakpointTimeoutSec == 120、AllowLAN == false、
    // Upstream.Mode == "auto"、VerifyUpstreamTLS == true、DefaultBlacklist 包含 "*.apple.com"。
    // 保存一个 AllowLAN=true 且 MaxEntries=999999 的配置后重新 Load：
    // 断言 MaxEntries 被裁剪为 10000，AllowLAN 强制重置为 false（不持久化局域网开关）。
}
```

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestConfigStoreDefaultsAndNormalization -v`
Expected: FAIL (`undefined: NewConfigStore`).

- [ ] **Step 4: 实现 `internal/proxy/types.go` 与 `internal/proxy/config.go`**

在 `types.go` 中定义全部结构体与常量（`DefaultPort = 8899`, `DefaultMaxEntries = 3000`, `MinMaxEntries = 500`, `MaxMaxEntries = 10000`, `DefaultMaxBodyBytes = 2 << 20`, `DefaultBreakpointTimeoutSec = 120`, `MaxWSFramesPerConn = 1000`, `MaxWSFrameBytes = 256 << 10`, `DefaultHTTPSBlacklist`）。
在 `config.go` 中实现原子写盘（写临时文件再 `os.Rename`，权限 `0600`）及 `NormalizeConfig`（范围裁剪并始终令落盘/加载时 `AllowLAN = false`）。

- [ ] **Step 5: 运行测试确认通过并提交**

Run: `go test ./internal/proxy -v`
Expected: PASS.

```bash
git add go.mod go.sum internal/proxy/types.go internal/proxy/config.go internal/proxy/config_test.go
git commit -m "feat(proxy): add core proxy types, dependencies and config store"
```

---

### Task 2: Root CA 生成、动态叶证书 LRU 签发与双平台证书信任管理

**Files:**
- Create: `internal/proxy/ca.go`
- Create: `internal/proxy/cert_darwin.go`
- Create: `internal/proxy/cert_windows.go`
- Test: `internal/proxy/ca_test.go`

**Interfaces:**
- Consumes: `CertStatus` from Task 1
- Produces:
  - `NewCAManager(dir string) (*CAManager, error)`
  - `(*CAManager).EnsureCA() error`, `(*CAManager).RegenerateCA() error`
  - `(*CAManager).CertPath() string`, `(*CAManager).CertPEM() ([]byte, error)`, `(*CAManager).FingerprintSHA256() string`
  - `(*CAManager).GetCertForHost(host string) (*tls.Certificate, error)`
  - `(*CAManager).Status() CertStatus`, `(*CAManager).InstallTrusted() error`, `(*CAManager).ExportTo(destPath string) error`

- [ ] **Step 1: 编写 CA 签发、私钥权限、SAN 匹配与 LRU 缓存失败测试 `internal/proxy/ca_test.go`**

```go
func TestCAManagerGenerateSignAndLRU(t *testing.T) {
    // 1. EnsureCA 生成 RSA-2048 Root CA（CN="GitDock Proxy Root CA", IsCA=true），校验 ca.key 权限为 0600（非 Windows）
    // 2. GetCertForHost("api.example.com") 与 GetCertForHost("127.0.0.1") 返回叶证书，用 Root CA Pool Verify 通过
    // 3. 相同 host 第二次调用返回缓存指针（命中 LRU），RegenerateCA 后指纹变更且缓存清空
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestCAManagerGenerateSignAndLRU -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `ca.go`, `cert_darwin.go`, `cert_windows.go`**

- `ca.go`: RSA-2048 Root CA（有效期 10 年）+ ECDSA P-256 动态叶证书（有效期 365 天，自动区分 IP 与 DNS SAN，1024 容量 LRU 缓存，并发安全）。
- `cert_darwin.go`: `//go:build darwin`，通过 `security find-certificate -a -c "GitDock Proxy Root CA" -Z` 比对指纹判断信任状态；`InstallTrusted` 通过 `osascript` 调用原生管理员授权框执行 `security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain`。
- `cert_windows.go`: `//go:build windows`，通过 `certutil -user -verifystore Root` 检测；`InstallTrusted` 执行 `certutil -user -addstore Root`（隐藏控制台窗）。

- [ ] **Step 4: 验证单元测试与跨平台编译并提交**

Run: `go test ./internal/proxy -v && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./internal/proxy/...`
Expected: PASS 且 Windows 交叉编译零报错。

```bash
git add internal/proxy/ca.go internal/proxy/cert_darwin.go internal/proxy/cert_windows.go internal/proxy/ca_test.go
git commit -m "feat(proxy): implement root CA, dynamic leaf cert LRU and platform cert trust"
```

---

### Task 3: 环形内存会话存储、过滤查询与 HAR 1.2 导入导出

**Files:**
- Create: `internal/proxy/store.go`
- Test: `internal/proxy/store_test.go`

**Interfaces:**
- Consumes: `EntrySummary`, `EntryDetail`, `WSFrame` from Task 1
- Produces:
  - `NewSessionStore(maxEntries int) *SessionStore`
  - `(*SessionStore).Add(detail EntryDetail) EntrySummary`
  - `(*SessionStore).Update(id string, fn func(*EntryDetail)) (EntrySummary, bool)`
  - `(*SessionStore).AppendWSFrame(id string, frame WSFrame) bool`
  - `(*SessionStore).ListSummaries() []EntrySummary`
  - `(*SessionStore).GetDetail(id string) (EntryDetail, bool)`
  - `(*SessionStore).SetMaxEntries(n int)`
  - `(*SessionStore).Clear()`
  - `(*SessionStore).ExportHAR(ids []string) ([]byte, error)`
  - `(*SessionStore).ImportHAR(data []byte) ([]EntrySummary, error)`

- [ ] **Step 1: 编写环形淘汰、WS 帧上限裁剪与 HAR 1.2 往返一致性失败测试 `internal/proxy/store_test.go`**

```go
func TestSessionStoreRingAndHARRoundTrip(t *testing.T) {
    // 1. maxEntries=3 写入 5 条，验证仅剩最新 3 条（FIFO 淘汰）且 GetDetail 查不到旧 ID
    // 2. AppendWSFrame 写入 1005 帧，验证上限裁剪到 1000 帧且单帧 >256KB 被截断
    // 3. ExportHAR 导出含请求头、JSON 响应体、二进制 Base64 响应体的条目，再 ImportHAR 到新 Store，
    //    验证 Method/URL/Status/Headers/Body 还原一致且 Imported==true
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestSessionStoreRingAndHARRoundTrip -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `internal/proxy/store.go`**

使用 `sync.RWMutex` + 顺序切片/索引映射实现环形淘汰；HAR 1.2 遵循标准 `log.version = "1.2"`, `log.creator.name = "GitDock"`, `entries[].request/response/timings`，对非 UTF-8 二进制响应体采用 `encoding: "base64"` 编码。

- [ ] **Step 4: 运行测试确认通过并提交**

Run: `go test ./internal/proxy -run TestSessionStore -v`
Expected: PASS.

```bash
git add internal/proxy/store.go internal/proxy/store_test.go
git commit -m "feat(proxy): add ring session store with WS frame caps and HAR 1.2 import/export"
```

---

### Task 4: 纯 Go PAC 脚本解析引擎（goja）

**Files:**
- Create: `internal/proxy/pac.go`
- Test: `internal/proxy/pac_test.go`

**Interfaces:**
- Consumes: `github.com/dop251/goja`
- Produces:
  - `type PACRoute struct { Type string; Address string }` (`"DIRECT"` | `"PROXY"` | `"SOCKS5"`)
  - `NewPACEngineFromScript(script string, sourceURL string) (*PACEngine, error)`
  - `NewPACEngineFromURL(ctx context.Context, pacURL string) (*PACEngine, error)`
  - `(*PACEngine).Resolve(rawURL, host string) ([]PACRoute, error)`
  - `(*PACEngine).SourceURL() string`

- [ ] **Step 1: 编写标准 PAC 函数、返回值解析、缓存与死循环超时保护失败测试 `internal/proxy/pac_test.go`**

```go
func TestPACEngineStandardFunctionsAndTimeout(t *testing.T) {
    // 1. 测试 shExpMatch / dnsDomainIs / isPlainHostName / isInNet / multi-route "PROXY 127.0.0.1:7890; DIRECT"
    // 2. 测试 SOCKS5 路由 "SOCKS5 127.0.0.1:7891; DIRECT" 解析结果
    // 3. 测试恶意死循环 PAC `function FindProxyForURL(){ while(true){} }` 在 150ms 内被 Interrupt 终止并返回错误（不卡死）
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestPACEngineStandardFunctionsAndTimeout -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `internal/proxy/pac.go`**

使用 `goja.New()` 注入标准 PAC 辅助函数（`isPlainHostName`, `dnsDomainIs`, `localHostOrDomainIs`, `isResolvable`, `isInNet`, `dnsResolve`, `myIpAddress`, `dnsDomainLevels`, `shExpMatch`, `weekdayRange`, `dateRange`, `timeRange`）；通过串行互斥锁或池化 VM 执行 `FindProxyForURL`（配合 `time.AfterFunc(150ms, vm.Interrupt)` 防死循环）并加 512 项 LRU 结果缓存。

- [ ] **Step 4: 运行测试确认通过并提交**

Run: `go test ./internal/proxy -run TestPACEngine -v`
Expected: PASS.

```bash
git add internal/proxy/pac.go internal/proxy/pac_test.go
git commit -m "feat(proxy): add pure-Go goja PAC script evaluation engine"
```

---

### Task 5: 跨平台系统代理接管、快照备份、防回环串联与崩溃恢复

**Files:**
- Create: `internal/proxy/sysproxy.go`
- Create: `internal/proxy/sysproxy_darwin.go`
- Create: `internal/proxy/sysproxy_windows.go`
- Test: `internal/proxy/sysproxy_test.go`

**Interfaces:**
- Consumes: `UpstreamConfig` from Task 1
- Produces:
  - `type SystemProxySnapshot struct { OS string; GitDockPort int; Services []ServiceProxyState; WinReg *WinProxyState; CapturedAt time.Time }`
  - `type DetectedUpstream struct { Kind string; Address string; PACURL string }` (`"direct"` | `"http"` | `"socks5"` | `"pac"`)
  - `NewSystemProxyController(dir string) *SystemProxyController`
  - `(*SystemProxyController).Enable(port int) (DetectedUpstream, error)`
  - `(*SystemProxyController).Disable() error`
  - `(*SystemProxyController).RecoverIfNeeded() (recovered bool, detail string, err error)`
  - `DetectUpstreamFromSnapshot(snap SystemProxySnapshot, selfPort int) DetectedUpstream`

- [ ] **Step 1: 编写系统代理快照解析、自循环回环防护（Review Focus #1）与崩溃恢复失败测试 `internal/proxy/sysproxy_test.go`**

```go
func TestDetectUpstreamAndLoopbackGuard(t *testing.T) {
    // 1. 原代理为 127.0.0.1:7890 -> 识别为 Kind="http", Address="127.0.0.1:7890"
    // 2. 原代理仅 SOCKS5 127.0.0.1:1080 -> 识别为 Kind="socks5", Address="127.0.0.1:1080"
    // 3. 原代理启用 PAC http://127.0.0.1:7890/pac -> 识别为 Kind="pac", PACURL="http://127.0.0.1:7890/pac"
    // 4. [Review Focus #1] 原代理为 127.0.0.1:8899 且 selfPort==8899 -> 绝不返回自身，降级为 Kind="direct"
    // 5. 模拟存在残留 sysproxy-backup.json，调用 RecoverIfNeeded(mockDriver) 校验还原原值并删除备份文件
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestDetectUpstreamAndLoopbackGuard -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `sysproxy.go`, `sysproxy_darwin.go`, `sysproxy_windows.go`**

抽象 `sysProxyDriver` 接口以便单测 mock；
- `sysproxy_darwin.go`: 通过 `networksetup` 读写活跃服务的 `webproxy`、`securewebproxy`、`socksfirewallproxy`、`autoproxyurl`、`proxybypassdomains`；接管时关闭 `socksfirewallproxy` 与 `autoproxyurl` 并开启 HTTP/HTTPS 指向 `127.0.0.1:<port>`，还原时原样恢复所有字段。
- `sysproxy_windows.go`: 使用 `golang.org/x/sys/windows/registry` 读写 `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`，并用 `LazyDLL("wininet.dll")` 调用 `InternetSetOptionW` 广播 `INTERNET_OPTION_SETTINGS_CHANGED(39)` 与 `INTERNET_OPTION_REFRESH(37)`。

- [ ] **Step 4: 验证单元测试与 Windows 交叉编译并提交**

Run: `go test ./internal/proxy -run TestDetectUpstream -v && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./internal/proxy/...`
Expected: PASS。

```bash
git add internal/proxy/sysproxy.go internal/proxy/sysproxy_darwin.go internal/proxy/sysproxy_windows.go internal/proxy/sysproxy_test.go
git commit -m "feat(proxy): implement cross-platform system proxy takeover, loop guard and crash recovery"
```

---

### Task 6: 规则引擎（分组匹配、Map Remote / Local 防穿越、Mock、Rewrite 解压重算）

**Files:**
- Create: `internal/proxy/rules.go`
- Test: `internal/proxy/rules_test.go`

**Interfaces:**
- Consumes: `RuleGroup`, `Rule`, `HeaderMod`, `BodyMod` from Task 1
- Produces:
  - `NewRuleEngine(groups []RuleGroup) *RuleEngine`
  - `(*RuleEngine).Update(groups []RuleGroup)`
  - `(*RuleEngine).MatchMapRemote(method, origURL string) (targetURL string, ruleName string, ok bool)`
  - `(*RuleEngine).MatchBreakpoint(stage, method, origURL string) (ruleName string, ok bool)`
  - `(*RuleEngine).MatchLocalOrMock(method, origURL string) (*LocalOrMockResult, string, bool)`
  - `(*RuleEngine).ApplyRequestRewrite(origURL string, req *http.Request, body []byte) (newBody []byte, matched []string)`
  - `(*RuleEngine).ApplyResponseRewrite(origURL string, method string, status int, headers http.Header, rawBody []byte) (newStatus int, newHeaders http.Header, newBody []byte, matched []string, err error)`
  - `DecodeBody(contentEncoding string, raw []byte) ([]byte, error)`

- [ ] **Step 1: 编写规则匹配、目录穿越防护（Review Focus #2）与压缩响应重写（Review Focus #3）失败测试 `internal/proxy/rules_test.go`**

```go
func TestRuleEnginePipelineAndSecurity(t *testing.T) {
    // 1. 通配符/正则/分组禁用跳过测试；Map Remote 返回目标 URL，并确认多条时 First-match-wins
    // 2. Map Local 单文件与目录映射正常读取并推断 Content-Type
    // 3. [Review Focus #2] 目录映射命中 https://cdn.test/assets/../../secret.txt 或 %2e%2e%2f 时拒绝越界读取（返回 403 错误结果）
    // 4. [Review Focus #3] 上游返回 gzip 与 brotli 压缩 JSON，命中 2 条 Response Rewrite 规则（叠加顺序执行）：
    //    断言先解压后按顺序叠加改写，最终 Header 移除 Content-Encoding 且 Content-Length == len(newBody)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestRuleEnginePipelineAndSecurity -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `internal/proxy/rules.go`**

实现通配符转正则与正则编译缓存；目录映射使用 `url.PathUnescape` + `filepath.Clean` + `filepath.Rel(root, joined)` 校验不得以 `..` 开头；`DecodeBody` 支持 `gzip`、`deflate`、`br`（`github.com/andybalholm/brotli`）；Response Rewrite 修改 Body 后强制 `headers.Del("Content-Encoding")` 与 `headers.Set("Content-Length", strconv.Itoa(len(newBody)))`。

- [ ] **Step 4: 运行测试确认通过并提交**

Run: `go test ./internal/proxy -run TestRuleEngine -v`
Expected: PASS.

```bash
git add internal/proxy/rules.go internal/proxy/rules_test.go
git commit -m "feat(proxy): implement 6-stage rule engine with path traversal guard and compressed rewrite"
```

---

### Task 7: 实时断点管理器与客户端侧令牌桶限速器

**Files:**
- Create: `internal/proxy/breakpoint.go`
- Create: `internal/proxy/throttle.go`
- Test: `internal/proxy/breakpoint_throttle_test.go`

**Interfaces:**
- Consumes: `BreakpointItem`, `BreakpointDecision`, `ThrottleConfig` from Task 1
- Produces:
  - `NewBreakpointManager(timeoutSec int, onHit func(BreakpointItem), onResolved func(id string)) *BreakpointManager`
  - `(*BreakpointManager).SetTimeout(sec int)`
  - `(*BreakpointManager).Pause(ctx context.Context, item BreakpointItem) BreakpointDecision`
  - `(*BreakpointManager).Resolve(dec BreakpointDecision) error`
  - `(*BreakpointManager).ReleaseAll()`
  - `(*BreakpointManager).Pending() []BreakpointItem`
  - `WrapThrottledReader(r io.Reader, kbps int, latencyMs int) io.Reader`
  - `WrapThrottledWriter(w io.Writer, kbps int, latencyMs int) io.Writer`

- [ ] **Step 1: 编写断点放行/修改/中止、超时与全量释放（Review Focus #5）以及限速测试 `internal/proxy/breakpoint_throttle_test.go`**

```go
func TestBreakpointLifecycleAndThrottle(t *testing.T) {
    // 1. Pause 挂起后 Resolve(action="continue", modifiedBody) 立即唤醒并返回修改值
    // 2. [Review Focus #5] 超时（设置 60ms）自动返回 action="continue" 原样放行
    // 3. [Review Focus #5] 2 个并发 Pause 挂起，调用 ReleaseAll() 瞬间全部解除阻塞且 Pending()==0
    // 4. WrapThrottledReader(10KB, 50kbps, 40ms latency) 验证耗时符合预期下界且字节完整无损
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestBreakpointLifecycleAndThrottle -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `internal/proxy/breakpoint.go` 与 `internal/proxy/throttle.go`**

`breakpoint.go` 为每个挂起项创建带缓冲为 1 的结果通道，监听 `ctx.Done()`、超时定时器与 `releaseCh`；`throttle.go` 实现单次首包附加延迟 + 令牌桶分片限速，对 Map Local / Mock 与上游流量均可直接包裹面向客户端的流。

- [ ] **Step 4: 运行测试确认通过并提交**

Run: `go test ./internal/proxy -run TestBreakpointLifecycleAndThrottle -v`
Expected: PASS.

```bash
git add internal/proxy/breakpoint.go internal/proxy/throttle.go internal/proxy/breakpoint_throttle_test.go
git commit -m "feat(proxy): implement breakpoint pause/release manager and client-side throttler"
```

---

### Task 8: 核心 MITM 代理服务器、WebSocket 帧捕获与手机内置引导页

**Files:**
- Create: `internal/proxy/ws.go`
- Create: `internal/proxy/setup_page.go`
- Create: `internal/proxy/server.go`
- Test: `internal/proxy/server_test.go`

**Interfaces:**
- Consumes: `CAManager` (Task 2), `SessionStore` (Task 3), `PACEngine` (Task 4), `RuleEngine` (Task 6), `BreakpointManager` & Throttle (Task 7)
- Produces:
  - `NewServer(deps ServerDeps) *Server`
  - `(*Server).Start(listenAddr string) (actualPort int, err error)`
  - `(*Server).Stop(ctx context.Context) error`
  - `(*Server).UpdateConfig(cfg ProxyConfig)`
  - `(*Server).SetAutoUpstream(up DetectedUpstream, pac *PACEngine)`
  - `ListLanIPv4s() []string` in `setup_page.go`

- [ ] **Step 1: 编写端到端 HTTP/HTTPS MITM、透传黑名单、2MB/SSE 降级（Review Focus #4）、WebSocket 与手机引导页失败测试 `internal/proxy/server_test.go`**

```go
func TestProxyServerEndToEnd(t *testing.T) {
    // 1. 普通 HTTP 与 HTTPS MITM 抓包（客户端信任临时 Root CA），验证记录写入 SessionStore
    // 2. 命中 HTTPS 黑名单域名时走纯 TCP 隧道透传（isTunnel==true，证书保持上游原证书）
    // 3. 6 阶段管线联调：Map Remote 到本地测试服 + 基于原始 URL 的 Response Rewrite 同时生效
    // 4. [Review Focus #4] 上游返回 3MB 响应与 text/event-stream 流，均命中 Response Body Rewrite：
    //    验证客户端收到完整 3MB / SSE 事件流不阻塞，Store 中 bodyTruncated==true 且 skippedRules 非空
    // 5. WebSocket Upgrade 经过 Map Remote 握手改写后，双向收发文本帧被捕获到 EntryDetail.WSFrames
    // 6. 直接访问 http://127.0.0.1:<port>/setup 与 /cert 返回中文引导 HTML 与 Root CA PEM
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestProxyServerEndToEnd -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `ws.go`, `setup_page.go`, `server.go`**

- `server.go`:
  - 统一处理代理请求与自身直连 `/setup`、`/cert` 路由。
  - `CONNECT` 握手：按 `httpsDecryptMode` + 黑/白名单决定 MITM 或透传；MITM 时执行 TLS 握手（支持捕获客户端 TLS 告警并标记 `sslPinningSuspected`），读出请求后完整执行 6 阶段管线；客户端响应写出包裹 `WrapThrottledWriter`；超过 `MaxBodyBytes` 或流式 MIME 时立刻 flush 已缓冲字节并 `io.Copy` 透传，记录 `SkippedRuleInfo`。
  - 上游拨号支持直连、HTTP 上游、SOCKS5 上游（`golang.org/x/net/proxy`）及 PAC 动态逐请求分流，并遵守 `VerifyUpstreamTLS` + 忽略域名列表。
- `ws.go`: 识别 `Upgrade: websocket`，先执行握手阶段 Map Remote / Request Rewrite，随后建立上下游连接并用双向帧解析循环转发并异步追加 `WSFrame`（触发回调通知前端）。
- `setup_page.go`: `ListLanIPv4s()` 过滤回环/虚拟网卡并优先 Wi-Fi 私网地址；渲染中文手机配置引导页与 `application/x-x509-ca-cert` 下载头。

- [ ] **Step 4: 运行端到端代理测试并提交**

Run: `go test ./internal/proxy -v`
Expected: 全部 PASS（无 race：同步运行 `go test -race ./internal/proxy`）。

```bash
git add internal/proxy/ws.go internal/proxy/setup_page.go internal/proxy/server.go internal/proxy/server_test.go
git commit -m "feat(proxy): implement MITM proxy server, WS frame capture and mobile setup page"
```

---

### Task 9: Replay、Composer、cURL 导出与统一 Manager 控制器

**Files:**
- Create: `internal/proxy/replay.go`
- Create: `internal/proxy/manager.go`
- Test: `internal/proxy/manager_test.go`

**Interfaces:**
- Consumes: Task 1–8 全部模块
- Produces:
  - `BuildCurlCommand(detail EntryDetail) string`
  - `(*Manager).SendCustomRequest(ctx context.Context, req ComposeRequest) (EntryDetail, error)`
  - `(*Manager).Replay(ctx context.Context, id string) (EntryDetail, error)`
  - `NewManager(dir string, callbacks ManagerCallbacks) (*Manager, error)`
  - `(*Manager).StartupRecover() (bool, string)`
  - `(*Manager).Start() (ProxyStatus, error)`, `(*Manager).Stop() (ProxyStatus, error)`, `(*Manager).Shutdown()`
  - `(*Manager).GetStatus() ProxyStatus`, `(*Manager).GetConfig() ProxyConfig`, `(*Manager).SaveConfig(cfg ProxyConfig) error`
  - `(*Manager).ToggleSystemProxy(enable bool) (ProxyStatus, error)`
  - `(*Manager).AddHttpsRule(host, listType string) error`
  - `(*Manager).AddIgnoreTLSHost(host string) error`

- [ ] **Step 1: 编写 cURL 转义、停抓状态 Replay/Composer、规则勾选开关与 80ms 节流推送失败测试 `internal/proxy/manager_test.go`**

```go
func TestManagerReplayCurlAndShutdown(t *testing.T) {
    // 1. BuildCurlCommand 正确转义含单引号/换行 JSON Body 与 Header
    // 2. 代理处于停止状态时调用 SendCustomRequest(applyRules=false) 仍可直连测试服并写入 SessionStore
    // 3. 短时间产生 20 条记录，验证 ManagerCallbacks.OnEntriesBatch 在 80ms 窗口内合并推送（回调次数 << 20）
    // 4. [Review Focus #5] 存在挂起断点时调用 Shutdown()，立即放行断点并还原系统代理，不死锁
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/proxy -run TestManagerReplayCurlAndShutdown -v`
Expected: FAIL.

- [ ] **Step 3: 实现 `internal/proxy/replay.go` 与 `internal/proxy/manager.go`**

`manager.go` 管理 80ms 批量推送 ticker、热更新规则/限速/黑白名单、端口冲突自动顺延（`8899..8919`）、切换 `AllowLAN` 时平滑重启监听并保持系统代理状态，以及幂等 `Shutdown()`。

- [ ] **Step 4: 运行全包测试含竞态检查并提交**

Run: `go test -race ./internal/proxy/...`
Expected: PASS，无数据竞态。

```bash
git add internal/proxy/replay.go internal/proxy/manager.go internal/proxy/manager_test.go
git commit -m "feat(proxy): add replay, composer, cURL export and proxy lifecycle manager"
```

---

### Task 10: Wails 后端集成、信号安全退出与前端 API 绑定封装

**Files:**
- Modify: `app.go` (`App` 结构体、`NewApp`、`startup`、`shutdown` 及末尾新增 `Proxy*` 方法组)
- Modify: `main.go` (注册 `SIGINT`/`SIGTERM` 信号监听确保异常中断时调用 `app.proxyMgr.Shutdown()`)
- Modify: `frontend/wailsjs/go/main/App.js`, `frontend/wailsjs/go/main/App.d.ts`, `frontend/wailsjs/go/models.ts`
- Modify: `frontend/src/api/wails.ts` (新增 Proxy 类型与全部绑定封装 + 事件订阅函数)

**Interfaces:**
- Consumes: `internal/proxy.Manager` from Task 9
- Produces:
  - `App.ProxyGetStatus/Start/Stop/GetConfig/SaveConfig/ToggleSystemProxy/GetCertStatus/InstallCert/ExportCert/RegenerateCert/GetLanAddresses/ListEntries/GetEntryDetail/ClearEntries/ExportHAR/ImportHAR/Replay/SendRequest/CopyCurl/GetPendingBreakpoints/ResolveBreakpoint/SaveRuleGroups/UpdateThrottle/AddHttpsRule/AddIgnoreTLSHost/PickLocalFile/PickLocalDir`
  - Wails 事件：`proxy:entries-batch`, `proxy:status-changed`, `proxy:breakpoint-hit`, `proxy:breakpoint-resolved`, `proxy:ws-frame`, `proxy:sysproxy-recovered`
  - `frontend/src/api/wails.ts` 中的完整 TypeScript API

- [ ] **Step 1: 在 `app.go` 接入 `proxyMgr` 并补全导出/导入文件对话框封装**

在 `NewApp()` 初始化 `proxyMgr`（目录 `<UserConfigDir>/GitDock/proxy`，绑定 6 个 Wails `EventsEmit` 回调）；`startup()` 调用 `proxyMgr.StartupRecover()` 并在恢复残留时发送 `proxy:sysproxy-recovered`；`shutdown()` 优先调用 `proxyMgr.Shutdown()`；`ProxyExportCert` / `ProxyExportHAR` / `ProxyImportHAR` / `ProxyPickLocalFile` / `ProxyPickLocalDir` 使用 `wailsruntime.SaveFileDialog` / `OpenFileDialog` / `OpenDirectoryDialog`。

- [ ] **Step 2: 在 `main.go` 注册系统中断信号兜底清理**

监听 `os.Interrupt` 与 `syscall.SIGTERM`，收到信号时先同步执行 `app.proxyMgr.Shutdown()` 再退出，确保开发模式 `Ctrl+C` 也不残留系统代理。

- [ ] **Step 3: 生成/同步 Wails 前端绑定并在 `frontend/src/api/wails.ts` 封装全部接口与事件**

运行 `wails generate module`（若本机无 wails CLI 则手工同步 `frontend/wailsjs/go/main/App.js`、`App.d.ts` 与 `models.ts` 并与 `app.go` 方法签名逐一核对），再在 `frontend/src/api/wails.ts` 中导出强类型 TS 接口与调用函数。

- [ ] **Step 4: 验证前后端类型与编译通过并提交**

Run: `go test ./... && cd frontend && pnpm build`
Expected: Go 测试全部通过，Vue/TS 类型检查与 Vite 打包成功。

```bash
git add app.go main.go frontend/wailsjs frontend/src/api/wails.ts
git commit -m "feat(proxy): wire proxy manager into Wails lifecycle and frontend API bindings"
```

---

### Task 11: 前端 Pinia Store、离开抓包页自动停抓、工具箱折叠侧栏与 JSON 联动

**Files:**
- Create: `frontend/src/stores/proxy.ts`
- Test: `frontend/src/stores/proxy.spec.ts`
- Modify: `frontend/src/App.vue` (挂载初始化 `useProxyStore().init()`、监听系统代理恢复提示 toast，并将 `settingsOpen` 或页面可见状态传给 `ToolsModal` 触发离页自动停抓)
- Modify: `frontend/src/components/MainToolbar.vue` (在「工具」按钮展示抓包状态/断点角标)
- Modify: `frontend/src/components/ToolsModal.vue` (新增 `packet-capture` 第 6 项、左侧工具栏可折叠状态、监听 `isPacketCaptureVisible` 从 `true -> false` 时自动调用 `proxy.stop()` 并保留已有列表、暴露 `sendToJsonTool` 切换并格式化)

**Interfaces:**
- Consumes: Proxy API & events from Task 10
- Produces:
  - `useProxyStore()`：状态 `status`, `config`, `certStatus`, `entries`, `selectedId`, `selectedDetail`, `pendingBreakpoints`, `filters`；动作 `init()`, `start()`, `stop()`, `handlePageVisibilityChange(visible: boolean)`, `toggleSystemProxy()`, `selectEntry(id)`, `clear()`, `addHttpsRule()`, `resolveBreakpoint()`, `replay()`, `sendCustomRequest()`
  - `ToolsModal.vue` 内 `sidebarCollapsed` 控制与 `@send-to-json` 事件处理

- [ ] **Step 1: 编写 `frontend/src/stores/proxy.spec.ts` 失败测试**

```ts
// 验证：
// 1. 收到 proxy:entries-batch 事件时按 maxEntries 上限裁剪，并正确计算 domainTree 聚合计数
// 2. 多条件过滤（域名、方法、状态码区间 2xx/4xx/5xx、内容类型、关键字）准确返回子集
// 3. 收到 proxy:breakpoint-hit / proxy:breakpoint-resolved 时正确维护 pendingBreakpoints 数量
// 4. 正在抓包（status.running===true）时调用 handlePageVisibilityChange(false) 自动触发 ProxyStop()，且保留 entries 不清空；未抓包时调用不触发多余停止请求
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm test src/stores/proxy.spec.ts`
Expected: FAIL.

- [ ] **Step 3: 实现 `frontend/src/stores/proxy.ts` 并接入 `App.vue`, `MainToolbar.vue`, `ToolsModal.vue`**

- `proxy.ts`: 实现 `handlePageVisibilityChange(visible: boolean)`——当 `visible === false && status.running` 时自动调用 `stop()` 停止监听、释放断点并还原系统代理，但保留内存中的 `entries` 列表供切回查看。
- `ToolsModal.vue`: 计算 `isPacketCaptureActive = open && !settingsOpen && activeTool === 'packet-capture'`，用 `watch` 监听其变为 `false` 时立即触发 `proxy.handlePageVisibilityChange(false)`；添加第 6 项 `packet-capture`（`badge: 'PKT'`）；侧栏支持折叠按钮（折叠后收起 `w-44` 工具菜单，顶部保留快速展开按钮）；提供 `handleSendToJson(text: string)` 切到 `activeTool = 'json'`（同步自动停抓）、填入文本并立即调用 `handleFormat()`。
- `MainToolbar.vue`: 当 `proxy.status.running` 为真在「工具」按钮右上角显示绿色录制点；当 `proxy.pendingBreakpoints.length > 0` 显示红色闪烁数字角标。

- [ ] **Step 4: 运行前端测试与构建确认通过并提交**

Run: `cd frontend && pnpm test && pnpm build`
Expected: PASS。

```bash
git add frontend/src/stores/proxy.ts frontend/src/stores/proxy.spec.ts frontend/src/App.vue frontend/src/components/MainToolbar.vue frontend/src/components/ToolsModal.vue
git commit -m "feat(ui): add persistent proxy store, collapsible tools sidebar and toolbar badge"
```

---

### Task 12: 抓包主三栏工作台与请求/响应详情面板

**Files:**
- Create: `frontend/src/components/proxy/PacketCaptureTool.vue`
- Create: `frontend/src/components/proxy/RequestDetailPane.vue`
- Modify: `frontend/src/components/ToolsModal.vue` (挂载 `PacketCaptureTool` 并连接 `send-to-json` 与侧栏折叠切换)

**Interfaces:**
- Consumes: `useProxyStore()` from Task 11, `CodeMirror 6`, `JsonTreeNode.vue`
- Produces:
  - `PacketCaptureTool.vue` (props: `sidebarCollapsed: boolean`; emits: `toggle-sidebar`, `send-to-json`)
  - `RequestDetailPane.vue` (props: `detail: EntryDetail | null`, `loading: boolean`; emits: `replay`, `compose`, `copy-curl`, `send-to-json`, `add-https-rule`, `ignore-upstream-tls`)

- [ ] **Step 1: 实现 `RequestDetailPane.vue`**

- 顶部展示请求方法、完整 URL、状态码、协议、耗时、大小、命中规则标签与跳过规则提示；若存在 `sslPinningSuspected` 或上游 TLS 错误，展示一键加入黑名单 / 一键忽略自签名域名按钮。
- Request / Response 切换标签，内置子视图：`Headers`、`Query`、`Cookies`、`Body`（JSON 模式支持 CodeMirror 6 高亮与 `JsonTreeNode` 树形切换；图片类型直接渲染 `<img>` 预览；其余文本用对应语法高亮；超 2MB 展示截断提示条）、`Raw` 以及 `WebSocket 帧`（仅 WS 连接展示，按方向着色展示发送/接收消息）。
- 底部/右上动作条：「重发」「编辑重发」「复制 cURL」「发送到 JSON 转换」（JSON 响应/请求体可用）。

- [ ] **Step 2: 实现 `PacketCaptureTool.vue`**

- 顶部紧凑控制栏：开始/停止抓包、系统代理一键开关（悬停/标签展示串联上游或 PAC 状态）、HTTPS 模式一键切换（全部解密/仅白名单）、断点总开关与待放行红色按钮、规则管理按钮、限速快捷选择、手机扫码、证书与设置、HAR 导入/导出、清空、折叠工具箱侧栏按钮。
- 左侧栏：域名分组树（全部 / 按 Host 聚合计数，点击筛选）+ 规则分组快速启停开关列表。
- 中间栏：过滤条（关键字 + 方法 + 状态码 + 类型快捷筛选）+ 轻量虚拟滚动请求表（定高切片渲染支持 3000+ 条丝滑滚动）+ 右键菜单（重发、编辑重发、复制 cURL、加入解密黑名单、加入解密白名单、以此创建 Map Local/Mock/断点规则）。
- 在 `ToolsModal.vue` 中接入组件并连接 `@send-to-json` 与 `@toggle-sidebar`。

- [ ] **Step 3: 运行前端类型检查与构建确认通过并提交**

Run: `cd frontend && pnpm test && pnpm build`
Expected: PASS，深浅双主题均复用 `--gk-*` 变量无硬编码冲突。

```bash
git add frontend/src/components/proxy/PacketCaptureTool.vue frontend/src/components/proxy/RequestDetailPane.vue frontend/src/components/ToolsModal.vue
git commit -m "feat(ui): build three-pane packet capture workbench and request detail inspector"
```

---

### Task 13: 高级调试抽屉与手机扫码协同弹窗（Rules / Breakpoint / Composer / Cert / Mobile QR）

**Files:**
- Create: `frontend/src/utils/qrSvg.ts`
- Test: `frontend/src/utils/qrSvg.spec.ts`
- Create: `frontend/src/components/proxy/RulesDrawer.vue`
- Create: `frontend/src/components/proxy/BreakpointDrawer.vue`
- Create: `frontend/src/components/proxy/ComposerModal.vue`
- Create: `frontend/src/components/proxy/CertAndProxyModal.vue`
- Create: `frontend/src/components/proxy/MobileConnectModal.vue`
- Modify: `frontend/src/components/proxy/PacketCaptureTool.vue` (挂载并连通 5 个弹窗/抽屉)

**Interfaces:**
- Consumes: `useProxyStore()` from Task 11, Proxy APIs from Task 10
- Produces:
  - `generateQrSvg(text: string): string` in `frontend/src/utils/qrSvg.ts`
  - 5 个交互面板组件，覆盖全部规则、断点、编辑重发、证书/上游/限速配置与手机扫码协同

- [ ] **Step 1: 编写纯前端离线 SVG 二维码生成器失败测试 `frontend/src/utils/qrSvg.spec.ts`**

```ts
// 验证 generateQrSvg('http://192.168.1.10:8899/setup') 输出合法 <svg ...> 字符串，
// 包含定位角图案矩阵，且不同长度 URL（含短串与 80 字符串）均不抛错。
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm test src/utils/qrSvg.spec.ts`
Expected: FAIL.

- [ ] **Step 3: 实现 `qrSvg.ts` 与 5 个调试/配置面板并接入 `PacketCaptureTool.vue`**

- `qrSvg.ts`: 零外网依赖的纯 TypeScript QR Code Version 1–6 Byte-mode SVG 编码器（支持纠错等级 L/M，足够编码局域网 URL）。
- `RulesDrawer.vue`: 规则分组新建/删除/启停、规则表单（支持 Map Remote、Map Local 文件/目录选择器、Mock、Rewrite 请求/响应 Header/Query/Body、Breakpoint 请求/响应）与优先级上下调整；标注 6 阶段执行顺序说明。
- `BreakpointDrawer.vue`: 待放行断点列表 + 剩余自动放行倒计时 + 可编辑 Method/URL/Status/Headers/Body +「放行」「中止」「全部放行」；当收到新断点且当前在抓包页时可一键切出。
- `ComposerModal.vue`: 支持新建或从某条抓包预填，提供「应用当前抓包规则」勾选框（默认不勾选），发包后展示结果并支持定位到列表。
- `CertAndProxyModal.vue`: Root CA 状态检测、一键安装信任、导出、重签；上游代理模式（自动串联含 PAC / 手动 HTTP·SOCKS5 / 直连）；上游 TLS 校验开关与忽略域名管理；HTTPS 解密黑白名单编辑；弱网限速预设与自定义 kbps/ms；会话上限与 Body 截断配置。
- `MobileConnectModal.vue`: 开启/关闭「允许局域网设备连接」（注明重启后自动回落本机）、局域网 IP 选择、离线 SVG 二维码指向 `http://<LAN_IP>:<PORT>/setup`、Wi-Fi 代理参数一键复制以及 iOS/Android 信任步骤。

- [ ] **Step 4: 运行前端测试与构建确认通过并提交**

Run: `cd frontend && pnpm test && pnpm build`
Expected: PASS。

```bash
git add frontend/src/utils/qrSvg.ts frontend/src/utils/qrSvg.spec.ts frontend/src/components/proxy/
git commit -m "feat(ui): add rules, breakpoint, composer, cert settings and mobile QR modals"
```

---

### Task 14: 全链路集成验证与双平台构建门禁

**Files:**
- Verify only (修复验证中发现的任何问题)

**Interfaces:**
- Consumes: Task 1–13 全部代码

- [ ] **Step 1: 运行 Go 全量单元测试与竞态检测**

Run: `go test -race ./...`
Expected: 所有包 PASS，无 data race。

- [ ] **Step 2: 验证双平台 `CGO_ENABLED=0` 交叉编译**

Run: `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./... && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...`
Expected: 双平台构建退出码 0，无任何编译或平台条件编译错误。

- [ ] **Step 3: 运行前端全量 Vitest 单测与生产打包**

Run: `cd frontend && pnpm test && pnpm build`
Expected: 所有单测 PASS，`vue-tsc --noEmit && vite build` 退出码 0。

- [ ] **Step 4: 对照设计文档 Anti-Goals 与 Review Focus 做最终逐项核查并提交收尾**

确认 5 条 Anti-Goals 与 5 条 Review Focus 均有对应自动化测试绿灯；若有微调则补交最后一次收尾 commit。
