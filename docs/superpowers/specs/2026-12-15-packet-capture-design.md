# GitDock 内置全能抓包工具（Packet Capture）设计文档

- **日期**：2026-12-15
- **状态**：已批准（Approved）
- **目标版本**：GitDock 下一功能版本
- **适用平台**：macOS（arm64 / amd64）与 Windows（amd64），保持 `CGO_ENABLED=0` 跨平台构建

---

## 1. 背景与目标（Intent & Why）

开发者在使用 GitDock 进行多工程开发、联调前端/小程序/移动端接口时，常常需要额外安装并切换 Proxyman、Charles、Reqable 等商业或外部抓包软件。GitDock 本身基于 Go + Wails v2 + Vue 3，天然具备高性能网络代理能力与现成的 CodeMirror 6、JSON 树、深浅双主题等组件。

本设计的目标是在 GitDock 内部嵌入一款**可替代日常主力抓包软件的全能型 HTTP/HTTPS/WebSocket 抓包与调试工具**，作为现有「离线工具箱」的第 6 个核心模块，零外部运行时依赖，双平台开箱即用。

---

## 2. 目标、非目标与反目标（Goals / Non-Goals / Anti-Goals）

### 2.1 目标（Goals）
1. **全协议代理抓包**：支持 HTTP/1.x、HTTP/2、HTTPS（MITM 解密）与 WebSocket 双向消息帧捕获。
2. **完整的查看与检索**：按域名/主机分组树、请求方法、状态码区间、内容类型（JSON/HTML/JS/CSS/图片/WS/错误）、关键词进行实时过滤；查看请求/响应的 Headers、Query、Cookies、Body（JSON 语法高亮与可折叠树、图片直接预览、Raw 原始报文）、时间线耗时与 WebSocket 消息帧。
3. **重发与导出**：一键重放（Replay）、编辑重发（Composer）、一键复制为 cURL、HAR 1.2 导入与导出。
4. **完整改包与调试能力**：支持 Map Local、Map Remote、Rewrite（修改请求/响应 Header/Query/Body）、Mock（自定义状态码/头/响应体）、实时断点拦截（Breakpoint，请求前与响应后均支持暂停修改并放行/中止）以及弱网限速（Throttle）。
5. **无痛接入与共存**：一键接管系统代理；自动备份原系统代理；自动探测本机已有代理（如 Clash/Surge）并串联为上游代理不冲断网络；支持手工/手机局域网扫码协同（配代理说明 + 一键下载根证书）与内置证书安装引导。
6. **与 GitDock 融合**：作为「工具箱」第 6 项接入，支持一键折叠工具箱左侧菜单进入全宽模式；**离开抓包页面时（切到工具箱其他工具、返回工作区或打开设置页）自动停止抓包并还原系统代理**（已捕获的内存列表保留供切回查看），避免后台遗忘代理；打通「一键发送到内置 JSON 转换」。

### 2.2 非目标（Non-Goals）
1. **不做网卡级底层抓包（类 Wireshark / libpcap / Npcap）**：不捕获非代理的裸 TCP/UDP/ICMP/DNS 包，不引入 CGO 或内核驱动。
2. **不做系统级 Hook / 绕过 SSL Pinning**：不对第三方原生 App 做二进制注入或逆向解密。
3. **不做脚本引擎（Python/JS Hook 脚本）**：V1 改包规则统一采用可视化表单管理，不内嵌脚本运行时。
4. **不做自动持久化历史数据库**：抓包记录不落盘 SQLite，需要归档时通过 HAR 导出/导入解决。
5. **暂不打通 TextDiff、终端代理自动注入和 AI 诊断**：用户明确 V1 仅打通「一键发送到内置 JSON 转换」，其余联动作为后续迭代项保留扩展点。

### 2.3 反目标（Anti-Goals — 绝对不能发生的失败红线）
1. **绝不允许导致系统断网**：任何退出路径（正常关闭窗口、菜单退出、收到 `SIGINT`/`SIGTERM`、乃至进程异常崩溃重启后）都不能留下失效的本机系统代理配置。
2. **绝不允许把现有代理工具冲断或造成自循环**：接管系统代理时不得把自己监听的端口误设成上游代理（回环死锁），也不得静默覆盖掉用户原有的 Clash/公司代理而无法访问外网。
3. **绝不允许因大流量或大文件把 GitDock 卡死或 OOM**：下载视频、安装包或高并发轮询时，不得无上限缓存 Body 或全量推送大载荷给 WebView。
4. **绝不允许断点永久卡死外部应用**：任何命中断点的请求必须有安全超时自动放行、以及关闭抓包/关闭断点时的一键全部放行保障。
5. **绝不允许硬编码或泄露 Root CA 私钥**：Root CA 必须在用户本机首次运行时随机生成，私钥权限 `0600`，且不随源码或构建产物分发。

---

## 3. 工程约束（Constraints）

- **零 CGO**：必须完全兼容现有 `CGO_ENABLED=0 wails build -platform windows/amd64` 及 macOS arm64/amd64 构建。
- **配置目录规范**：所有持久化数据存放于 `<os.UserConfigDir()>/GitDock/proxy/` 下，与现有 `state.json` 保持同一根目录：
  - `ca.crt` / `ca.key`（`0600`）：本机唯一 Root CA
  - `config.json`：端口、HTTPS 解密模式、黑白名单、规则分组、限速配置、上游代理配置、内存上限设置
  - `sysproxy-backup.json`：系统代理接管前的原始快照（仅接管期间存在，还原后删除）
- **依赖克制**：优先使用 Go 1.26 标准库与 `go.mod` 中已有依赖（`golang.org/x/net`、`github.com/gorilla/websocket`、`github.com/google/uuid`），新增轻量纯 Go 依赖仅限于 PAC 脚本引擎（`github.com/dop251/goja`，零 CGO）与 Brotli 解压（`github.com/andybalholm/brotli`，零 CGO）；前端复用现有 Vue 3 + Pinia + CodeMirror 6 + `JsonTreeNode` + 深浅主题 CSS 变量。

---

## 4. 架构方案对比与选型（Approaches）

| 方案 | 描述 | 权衡 | 结论 |
| :--- | :--- | :--- | :--- |
| **方案一：纯 Go 标准库自研轻量代理引擎（`internal/proxy`）** | 基于 `net/http`、`crypto/tls`、`crypto/x509`、`x/net/http2`、`gorilla/websocket` 自研 MITM 引擎、规则管线、系统代理与证书管理 | 零新增重型依赖、完全 `CGO_ENABLED=0`、体积增量极小；对 WebSocket 帧、2MB 截断流式透传、断点挂起唤醒、令牌桶限速和上游代理链式拨号 100% 可控；需自行严谨实现 `CONNECT` 劫持、编码解压与边界测试 | **已选定** |
| 方案二：基于第三方 Go MITM 库（`goproxy` / `go-mitmproxy`）二次封装 | 引入第三方 MITM 代理库并在其钩子上叠加业务 | `goproxy` 维护滞后且对 HTTP/2 与 WS 帧支持弱；`go-mitmproxy` 强耦合自有配置/插件体系，改造大流截断、断点超时与崩溃代理恢复反而受掣肘 | 放弃 |
| 方案三：打包外部代理 Sidecar（`mitmdump` / `whistle`） | 随应用分发 Python/Node 代理进程 | 破坏 GitDock 绿色单文件定位，包体积增加 30~80MB，且增加进程守护与杀软误报风险 | 放弃 |

---

## 5. 系统总体架构

### 5.1 后端模块划分（`internal/proxy/`）

```text
internal/proxy/
├── types.go              # 数据模型：配置、请求摘要/详情、WS 帧、规则分组、断点、限速、统计
├── ca.go                 # Root CA 自动生成/加载 + 按域名动态签发叶证书（ECDSA P-256 + LRU 缓存）
├── cert_darwin.go        # macOS 证书导出、信任状态检测、osascript 提权安装信任
├── cert_windows.go       # Windows 证书导出、certutil -user -addstore Root 安装与状态检测
├── sysproxy.go           # 系统代理统一接口、快照落盘、回环校验、异常残留检测与恢复
├── sysproxy_darwin.go    # macOS networksetup 读取/备份/设置/还原（web/secure/socks/autoproxyurl）
├── sysproxy_windows.go   # Windows 注册表 HKCU\...\Internet Settings 读写 + WinINet 变更通知
├── pac.go                # 纯 Go PAC 脚本引擎（goja）：拉取原 PAC、注入标准 PAC 函数、按请求动态分流
├── rules.go              # 规则分组持久化、通配符/正则匹配、6 阶段管线调度与 Map/Rewrite/Mock 执行
├── breakpoint.go         # 实时断点管理器：挂起通道、请求/响应编辑修改、120s 超时自动放行、批量放行
├── throttle.go           # 令牌桶限速 Reader/Writer + 固定/抖动延迟模拟
├── store.go              # 线程安全环形会话存储（默认 3000 条）、2MB Body 截断、查询过滤、HAR 1.2 读写
├── ws.go                 # WebSocket 双向代理与消息帧捕获（文本/二进制/关闭帧）
├── replay.go             # 请求重放（Replay）、自定义编辑重发（Composer）、cURL 生成
├── setup_page.go         # 同端口内置手机协同引导页（/setup）与证书下载（/cert）、局域网 IP 探测
├── server.go             # 核心代理服务：HTTP 转发、HTTPS CONNECT MITM/透传、HTTP/2 支持、上游代理拨号
└── manager.go            # 面向 App 的统一控制器：启停、热更新配置、Wails 事件节流推送、Shutdown 清理
```

### 5.2 前端模块划分（`frontend/src/`）

- **状态层**：`frontend/src/stores/proxy.ts`（Pinia Store）
  - 独立维护抓包会话列表与配置状态（离开抓包页面时保留已抓取的记录不清空，方便切回查看或发往 JSON 转换）。
  - **页面离开自动停抓**：监听当前激活视图与工具页状态，一旦用户离开抓包页面（切到工具箱内其他工具、关闭工具箱返回工作区、或打开设置页），若 `status.running === true` 则自动调用 `stop()` 停止监听、放行全部挂起断点并还原系统代理。
  - 维护运行状态（`running`、`port`、`sysProxyEnabled`、`upstreamLabel`、`pendingBreakpointCount`），在抓包运行期间供状态展示。
- **界面层**：`frontend/src/components/proxy/`
  - `PacketCaptureTool.vue`：主三栏工作台容器（顶部控制栏 + 左域名/分组树 + 中请求虚拟列表 + 右请求/响应详情），支持触发父级 `ToolsModal.vue` 折叠/展开工具箱左侧菜单。
  - `RequestDetailPane.vue`：Request / Response 双标签详情（Overview、Headers、Query、Cookies、Body［复用 CodeMirror 6 + `JsonTreeNode` + 图片预览 + Raw］、WebSocket Frames），内置「复制 cURL」「重放」「编辑重发」「发送到 JSON 转换」。
  - `RulesDrawer.vue`：全局规则库抽屉/弹窗（分组管理、启用开关、Map Local / Map Remote / Rewrite / Mock / Breakpoint 表单编辑、优先级展示）。
  - `BreakpointDrawer.vue`：断点拦截面板（待放行队列、倒计时提示、可编辑 Method/URL/Headers/Status/Body、「放行」「中止（返回 502/自定义）」「全部放行」）。
  - `ComposerModal.vue`：请求编辑重发窗口（从任意抓包一键填充或空白新建，直接经 Go 后端发包并记录到抓包列表）。
  - `MobileConnectModal.vue`：手机扫码协同弹窗（局域网 IP 选择、监听开关提示、纯前端 SVG 二维码指向 `http://<LAN_IP>:<PORT>/setup`、Wi-Fi 代理参数与 iOS/Android 信任步骤）。
  - `CertAndProxyModal.vue`：根证书状态/一键安装/导出 + 上游代理（自动探测/手动/直连）+ HTTPS 解密模式（全部解密+黑名单 / 仅解密白名单）+ 弱网限速预设与自定义配置。
- **工具箱改造**：
  - `ToolsModal.vue` 新增第 6 项 `packet-capture`（徽标 `PKT`）；新增左侧工具栏折叠按钮（进入抓包工具时提供明显的一键折叠/展开入口）；暴露给子组件的 `sendToJsonTool(jsonText: string)` 回调，用于从抓包响应一键切到「JSON 转换」并自动填入格式化。

---

## 6. 核心机制详细设计

### 6.1 根证书（CA）与 HTTPS MITM 策略

1. **Root CA 生命周期**
   - 首次开启 HTTPS 解密或点击证书管理时，若 `<configDir>/proxy/ca.crt` 不存在，自动生成 **ECDSA P-256**（或 RSA-2048，兼容老旧 Android 建议 RSA-2048 根证书 + ECDSA P-256 叶证书）自签名 Root CA：
     - CN：`GitDock Proxy Root CA`
     - 有效期：10 年，`BasicConstraintsValid: true`，`IsCA: true`
     - 私钥以 `0600` 写入 `ca.key`，支持用户随时「重新生成证书」。
   - **叶证书动态签发**：收到 HTTPS `CONNECT host:port` 且命中解密策略时，按 `host` 查内存 LRU 缓存（上限 1024 个域名，有效期 365 天，含对应 `DNSNames`/`IPAddresses` SAN），无缓存则即时由 Root CA 签发（耗时 < 2ms）。
2. **双平台证书信任安装**
   - **macOS**：检测系统/登录钥匙串中是否存在指纹匹配的 `GitDock Proxy Root CA`；提供「一键安装并信任」（通过 `osascript` 调用系统原生管理员授权对话框执行 `security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain <ca.crt>`）以及「导出证书手动安装」备用方案。
   - **Windows**：通过 `certutil -user -verifystore Root` 检测状态；「一键安装」执行 `certutil -user -addstore Root <ca.crt>`（装入当前用户受信任根证书，无需管理员提权，弹系统标准确认窗即可）。
3. **默认解密策略与黑白名单**
   - 配置字段：`httpsDecryptMode` 为 `"all_except_blacklist"`（默认）或 `"whitelist_only"`。
   - **内置默认排除黑名单（可编辑/恢复默认）**：跳过已知强 SSL Pinning 或系统关键服务域名，例如 `*.apple.com`、`*.icloud.com`、`*.mzstatic.com`、`ocsp.*`、`*.digicert.com`、`*.verisign.com`、`*.push.apple.com`、`*.alipay.com`、`*.tenpay.com` 等（仅走 TCP 隧道透传，在列表标为 `TUNNEL` 仍展示域名与耗时）。
   - **便捷交互**：工具栏一键切换「全部解密 / 仅白名单」；请求列表右键任意记录支持「加入解密黑名单（透传）」或「加入解密白名单」，即时生效；当某个域名连续 TLS 握手失败（客户端主动断开 `bad_certificate`）时，在详情区给出醒目提示「检测到 SSL Pinning 或证书未信任」并提供一键「将该域名加入透传黑名单」按钮。
4. **上游服务器 TLS 校验策略** *(设计默认决定)*
   - GitDock 连接上游目标服务器时，**默认严格校验 TLS 证书**，确保生产/公网流量安全。
   - 在设置中提供「忽略上游自签名证书」全局开关与按域名忽略列表（方便联调本地/测试环境自签 HTTPS 服务）；当详情页捕获到上游证书校验错误时，提供一键「忽略该域名证书错误」按钮。

### 6.2 系统代理安全接管、上游代理串联与崩溃恢复

1. **接管流程**
   - 开启「系统代理」前，先读取当前系统原始代理状态并持久化写入 `sysproxy-backup.json`：
     - **macOS**：遍历活跃网络服务（`networksetup -listallnetworkservices` 过滤禁用项，结合 `scutil` 定位当前活跃接口如 `Wi-Fi`、`Ethernet`），完整备份每个服务的 `webproxy`、`securewebproxy`、`socksfirewallproxy`、`autoproxyurl`（PAC）与 `proxybypassdomains`。
     - **Windows**：读取 `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings` 下的 `ProxyEnable`、`ProxyServer`、`ProxyOverride`、`AutoConfigURL`。
   - **上游代理自动串联与 PAC 动态解析（核心防冲突）**：
     - 若用户上游代理模式为 `"auto"`（默认）：
       1. **已有 HTTP/HTTPS 系统代理**：若检测到原本启用了其他代理（如 `127.0.0.1:7890`）且**不等于 GitDock 自身端口**，自动将其设为上游 HTTP 代理链式转发。
       2. **仅有 SOCKS5 系统代理**：若未启用 HTTP 代理但启用了 SOCKS5（macOS `socksfirewallproxy` / Windows `socks=`），接管时临时关闭系统 SOCKS5 并自动串联为 SOCKS5 上游代理，退出时恢复。
       3. **原有 PAC 脚本（`AutoConfigURL` / `autoproxyurl`）**：接管时备份并临时关闭系统 PAC（防止浏览器绕过 GitDock），同时由内置纯 Go PAC 引擎（`pac.go`，基于 `github.com/dop251/goja`）拉取原 PAC 脚本并注入标准 PAC 辅助函数（`isPlainHostName`、`dnsDomainIs`、`shExpMatch`、`isInNet`、`myIpAddress`、`dnsResolve` 等），按请求动态执行 `FindProxyForURL(url, host)` 决定走 `DIRECT` / `PROXY` / `SOCKS5`（带结果 LRU 缓存与单次执行超时保护，解析失败则降级直连并在状态栏提示），实现 PAC 用户无感抓包且不破坏原有分流。
     - 若探测到原始代理就是 GitDock 自己（异常残留），绝不将其设为上游代理，直接跳过并采用直连/用户手动上游配置，彻底杜绝自循环死锁。
     - 同时支持用户手动指定 HTTP / SOCKS5 上游代理（支持用户名/密码认证）或强制直连。
   - **写入系统代理**：将 HTTP/HTTPS 代理指向 `127.0.0.1:<port>`，Bypass 保留原有列表并确保包含 `localhost, 127.0.0.1, ::1, *.local`。Windows 写入注册表后调用 `wininet.dll` 的 `InternetSetOptionW`（`INTERNET_OPTION_SETTINGS_CHANGED` + `INTERNET_OPTION_REFRESH`）立即生效（纯 `golang.org/x/sys/windows` LazyDLL 调用，零 CGO）。
2. **三层安全还原保障**
   - **正常关闭**：关闭系统代理开关或停止抓包时，按 `sysproxy-backup.json` 原样还原，成功后删除备份文件。
   - **应用退出**：在 `app.go` 的 `shutdown(ctx)` 中同步调用 `proxyMgr.Shutdown()`，同时在 `main.go` 监听 `SIGINT`/`SIGTERM` 触发同样清理逻辑。
   - **异常崩溃兜底**：GitDock 每次 `startup(ctx)` 启动时检查是否存在遗留的 `sysproxy-backup.json`；若存在且当前系统代理仍指向 GitDock 旧端口，自动执行一次安全还原（并删除残留备份），同时向前端发射提示通知「已自动修复上次异常退出残留的系统代理设置」。

### 6.3 规则引擎与 6 阶段请求处理管线

1. **分组与匹配模型**
   - 规则存储在 `config.json` 中，按 `RuleGroup` 组织（如「默认分组」「联调环境 A」「Mock 异常态」），支持整组启停、单条规则启停与拖拽/上下调整优先级。
   - 匹配条件：`enabled`、`methods`（ALL 或指定 GET/POST/...）、`matchType`（`wildcard` 通配符如 `https://api.example.com/v1/*` | `regex` 正则 | `contains` 包含）、`pattern`。
2. **固定 6 阶段执行管线**（每个 HTTP/HTTPS 请求依次经过，命中后在抓包详情中记录命中的规则标签，方便排查「为什么这个包被改了」）：
   1. **Map Remote** *(First-match-wins)*：按匹配规则重写目标 Scheme / Host / Port / Path（支持保留原始路径与 Query）。**列表与域名树仍展示原始请求 URL**（详情区标注 `Mapped Remote → <target>`），且后续 Stage 2–6 统一基于**原始 URL** 匹配规则，防止原接口的 Mock/Rewrite/Breakpoint 因转发到本地而失效 *(设计默认决定)*。
   2. **Breakpoint (Request)**：若全局断点总开关打开且命中请求断点规则，挂起当前 goroutine，向前端发射断点事件；等待用户编辑并点击「放行」或「中止」，超过超时时间（默认 120 秒，可配置）自动原样放行。
   3. **Map Local / Mock** *(共用统一优先级，First-match-wins)*：
      - **Map Local**：支持**单文件映射**与**目录映射**（如 `https://cdn.example.com/assets/*` → `/local/dist/assets/`，对子路径执行 `filepath.Clean` 与目录前缀校验防止路径穿越），自动推断 `Content-Type`，**跳过发往远端服务器**，直接进入阶段 4（仅响应部分）和阶段 5 *(设计默认决定)*。
      - **Mock**：直接返回规则配置的自定义 StatusCode、Headers 与 Body，跳过远端请求。
   4. **Rewrite (Request → 远端发包 → Response)** *(多条匹配规则按优先级顺序依次叠加组合)*：
      - 发包前应用 Request Rewrite（增/改/删 Header、Query 参数、Body 正则/全文替换）。
      - 经上游代理（含 PAC 动态分流）或直连请求远端服务器。
      - 收到响应后应用 Response Rewrite（改状态码、增/改/删 Header、Body 替换；若响应为 gzip/deflate/br，需改写 Body 时先解压修改再更新 `Content-Length` 并移除旧 `Content-Encoding`）。
   5. **Breakpoint (Response)**：若命中响应断点规则，挂起响应并通知前端编辑，等待放行/中止/超时自动放行。
   6. **Throttle（弱网限速）** *(包装在面向客户端的读写层)*：支持全局预设（不限速 / Wi-Fi / 4G / 弱 3G / 自定义上行 kbps、下行 kbps、固定延迟 ms），可对全部或匹配域名的流量生效；由于包在客户端侧 I/O，对真实上游响应和 Map Local / Mock 响应同样生效 *(设计默认决定)*。
3. **WebSocket 规则边界** *(设计默认决定)*
   - 初始 HTTP `Upgrade: websocket` 握手阶段走 HTTP 管线（支持 Map Remote 转发 `wss://prod/ws` → `ws://localhost/ws` 与握手 Header/Query Rewrite）。
   - 建立连接后的 **WebSocket 消息帧在 V1 为只读捕获与查看**（每个连接最多缓存最近 1000 帧，单帧截断 256KB），V1 不做帧级断点与帧级改包。

### 6.4 内存会话、大流保护与前后端通信协议

1. **环形缓冲与大流保护**
   - 默认保留最近 `3000` 条记录（用户可在设置中调整范围 `500 ~ 10000`），超限时淘汰最旧记录。
   - **Body 捕获上限与规则冲突策略** *(设计默认决定)*：单条 Request/Response Body 在内存中最多缓存 `2MB`（可配置）；超过 2MB 或属于流式/大二进制媒体类型（如 `video/*`、`audio/*`、`application/octet-stream` 大文件下载、`text/event-stream` SSE）时：
     - **透传绝不阻塞**：数据边收边转发给客户端，不影响真实下载/播放体验；
     - 内存中仅保留前 2MB 预览片段（或对纯大二进制流仅保留元信息与大小）并标记 `bodyTruncated: true`；
     - 若该流同时命中了 Body Rewrite 或 Response Breakpoint，在判定为流式 MIME 或缓冲达到 2MB 仍未结束时，**自动放弃该条 Body 改包/响应断点并即时切为流式透传**，并在抓包条目的 `skippedRules` 字段中记录原因（如「超出 2MB 或流式响应，已自动跳过改包」），确保绝不突破内存防线。
   - 自动识别 `gzip` / `deflate` / `br`（纯 Go `compress/gzip`、`compress/flate` + 纯 Go `brotli` 解码器或按需引入轻量纯 Go brotli 库），详情查看时自动展示解压后的可读文本，同时保留原始压缩字节大小统计。
2. **事件推送与按需拉取（防 WebView 卡顿）**
   - 后端通过 `wailsruntime.EventsEmit` 推送**批量节流后的轻量摘要**（每 80ms 合并推送一批 `proxy:entries-batch`，每条仅含 `id, seq, method, scheme, host, path, status, contentType, reqSize, resSize, durationMs, startedAt, protocol, isTunnel, matchedRules, hasError`，不含 Body）。
   - 前端请求列表采用**虚拟滚动**（或轻量定高切片渲染），用户点击某条记录时再调用 `ProxyGetEntryDetail(id)` 拉取完整 Headers / Query / Cookies / Body / WS 帧。
   - 额外事件：
     - `proxy:status-changed`：运行状态、端口、系统代理状态、串联的上游代理、待放行断点数（供顶栏角标实时更新）。
     - `proxy:breakpoint-hit` / `proxy:breakpoint-resolved`：实时断点通知。
     - `proxy:ws-frame`：当前选中的 WebSocket 连接收到新帧时增量推送。
     - `proxy:sysproxy-recovered`：启动时自动修复上次异常残留代理的提示。
3. **HAR 1.2 导入导出**
   - 导出：调用系统保存文件对话框导出标准 HAR 1.2 `.har` JSON 文件（支持导出全部或当前筛选结果）。
   - 导入：选择 `.har` 文件解析加载到当前会话列表（标记来源为 `imported`），支持查看、搜索、重放和发送到 JSON 工具。

### 6.5 手机局域网扫码协同

1. **局域网监听开关与自动回落**：代理默认仅监听 `127.0.0.1:<port>`（安全默认，避免局域网他人误连）；手动开启「允许局域网设备连接（手机抓包）」后切换监听 `0.0.0.0:<port>`（默认端口 `8899`，若被占用自动顺延并提示），允许同网段设备接入及联调本机 `localhost` 服务。该开关**不持久化**，重启 GitDock 后自动回落到仅监听 `127.0.0.1`。
2. **内置引导页与二维码**：
   - 后端自动列举本机非回环 IPv4 局域网地址（供多网卡时手动切换，默认优先选 Wi-Fi 对应私网 IP）。
   - 前端在 `MobileConnectModal` 中使用纯前端轻量 SVG 二维码生成器渲染 `http://<LAN_IP>:<PORT>/setup`（不依赖外网 QR API）。
   - 代理服务收到直接指向自身监听地址的 `/setup` 和 `/cert` 请求时，直接返回内置的中文手机配置引导 HTML 页面（显示当前代理 IP、端口、一键下载 `GitDock-Proxy-Root-CA.crt` 按钮、以及 iOS「设置 → 通用 → 关于本机 → 证书信任设置」与 Android「安装 CA 证书」图文步骤）。

### 6.6 Replay、Composer 与 JSON 工具联动

- **Replay（一键重发）与 Composer（编辑重发）** *(设计默认决定)*：
  - **独立可用**：即使代理监听当前处于停止状态（例如导入 HAR 后或暂停抓包时），Replay 与 Composer 依然可以发包，底层使用独立 HTTP 客户端（继承当前上游代理/PAC 与上游 TLS 策略），发包结果直接写入会话列表。
  - **规则开关**：默认**绕过本地拦截规则**（避免编辑重发时被旧 Mock/Breakpoint 二次拦截），Composer 窗口提供可选勾选框「应用当前抓包规则」按需走 6 阶段管线。
  - **Composer**：支持从任意抓包一键填充或空白新建，修改 Method、URL、Headers、Body 后发送并即时展示响应。
- **复制为 cURL**：正确转义单引号与二进制/换行，生成标准 `curl -X ... -H ... --data-raw ...` 命令复制到剪贴板。
- **发送到内置 JSON 转换**：当选中请求的 Request Body 或 Response Body 为合法 JSON（或 `Content-Type` 含 `json`）时，提供「发送到 JSON 转换」按钮，点击后切换到 `ToolsModal` 的 `json` 工具、自动填入该 JSON 文本并触发格式化，方便用户立刻执行「转 TS / Go Struct」或树形浏览。

---

## 7. Wails 后端暴露接口清单（摘要）

在 `app.go` 上挂载 `proxyMgr *proxy.Manager`，对外暴露清晰分组的方法：
- **生命周期与配置**：`ProxyGetStatus()`, `ProxyStart()`, `ProxyStop()`, `ProxyGetConfig()`, `ProxySaveConfig(cfg)`, `ProxyToggleSystemProxy(enable)`
- **证书与手机协同**：`ProxyGetCertStatus()`, `ProxyInstallCert()`, `ProxyExportCert()`, `ProxyRegenerateCert()`, `ProxyGetLanAddresses()`
- **抓包会话**：`ProxyListEntries()`, `ProxyGetEntryDetail(id)`, `ProxyClearEntries()`, `ProxyExportHAR(ids)`, `ProxyImportHAR()`
- **调试与改包**：`ProxyReplay(id)`, `ProxySendRequest(req)`, `ProxyCopyCurl(id)`, `ProxyGetPendingBreakpoints()`, `ProxyResolveBreakpoint(decision)`
- **规则与限速**：`ProxySaveRuleGroups(groups)`, `ProxyUpdateThrottle(cfg)`, `ProxyAddHttpsRule(host, listType)`

---

## 8. 留给构建阶段决定的实现细节（Left to the Builder）

以下细节不改变产品行为和架构方向，交由实现阶段自行做最合理的工程决定：
- 虚拟滚动的轻量自研实现细节与每行高度数值。
- 前端纯 SVG 二维码编码器的具体工具函数或轻量零依赖库选型（`qrcode-generator` 或自写 TypeScript 版本）。
- Brotli 解压库选型（纯 Go `github.com/andybalholm/brotli`，确认 `CGO_ENABLED=0` 兼容）。
- 单元测试的具体测试用例组织（需覆盖：CA 签发与校验、通配符/正则规则匹配、6 阶段管线、断点超时放行、令牌桶限速、2MB 截断透传、环形缓冲淘汰、系统代理快照序列化与回环防护、HAR 1.2 往返一致性、cURL 转义）。
- HTTP/2 具体采用「客户端 ALPN 协商 h2 + 服务端 `x/net/http2` 处理」或「MITM 阶段优先协商 HTTP/1.1 同时兼容下游 HTTP/2」的具体落地细节，只要能正常抓取主流 HTTP/2 站点且不破坏连接即可。
