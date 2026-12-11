# GitDock（暂定名）— 仿 GitKraken 中文多工程 Git 工作台设计文档

- **日期**：2026-12-10
- **状态**：待审阅确认
- **项目结构**：跨平台单窗口桌面工程根目录 `gitdock/`
- **技术栈**：Wails v2 + Go 1.27 + Vue 3 (TypeScript) + Tailwind CSS + CodeMirror 6 + xterm.js

---

## 1. 产品意图与背景（Why & Intent）

日常同时开发和维护多个本地工程时，传统重型 IDE（如 WebStorm、VS Code）切换项目需要重开窗口或重新加载语言索引，切一次项目动辄数秒且桌面窗口凌乱。

本项目的目标是打造一款**全中文、仿 GitKraken Desktop 视觉与交互体验的单窗口原生桌面 Git 工作台**：
- 用**顶部多工程标签栏 + 快捷切换面板**在同一个窗口内毫秒级切换多个本地仓库，不重开窗口、不重载页面；
- 以 **GitKraken 经典左中右三栏 + 彩色多轨提交图谱（含 `// WIP` 节点）** 为视觉和操作核心，把高频 Git 操作可视化、直观化；
- 内置**轻量源码浏览与简单编辑**（无重型 LSP，改完保存立刻回流到 Git 变更区）；
- 内置**项目级常驻真实本机终端**（直接拉起系统真实 Shell，切走工程标签时 `pnpm dev` 等服务在后台持续保活，切回不断开、输出不丢失），并附带一键唤起外部系统终端；
- 原生支持 **macOS（主力）与 Windows 双端打包**。

---

## 2. 目标、非目标与反目标

### 2.1 第一版（v1）核心目标
1. **单窗口多工程流畅切换**
   - 顶部浏览器式多工程标签栏（支持导入本机任意 Git 仓库、快捷扫描常用工程目录、拖拽或关闭标签、`⌘P` / `Ctrl+P` 模糊快切）。
   - 每个工程标签的状态（选中提交、打开的文件与未保存编辑缓冲、Commit 输入草稿、终端会话与输出历史）在内存中独立驻留，切换响应在毫秒级。
   - 重启应用后自动恢复上次打开的工程标签列表与主题偏好。
2. **全中文、高还原度仿 GitKraken 界面**
   - 默认原版冷炭黑深色主题，支持一键切换浅色主题。
   - 完整还原核心布局结构：顶部多仓标签栏、文字在上图标在下的工具栏、左侧面板（`Git 分支` / `工程文件` 双模式切换 + 查看 Diff 时自动收起为精简图标轨）、中央主画布（带半透明横向色彩飘带、作者头像节点与顶部虚线 `// WIP` 节点的 SVG 提交图谱 / File & Diff 视图 / 轻代码编辑器）、右侧上下文联动面板（`// WIP` 暂存与 72 字计数提交框 / 历史提交详情）。
3. **真实可用的可视化 Git 操作**
   - 远端同步：抓取（Fetch）、拉取（Pull，顶部按钮带下拉策略：默认拉取 / 仅快进 `--ff-only` / 变基 `--rebase` / 合并 `--no-rebase`）、推送（Push，新建本地分支自动 `git push -u` 设置上游；Amend/软撤销导致历史改写时支持带强二次确认的安全强推 `--force-with-lease`），实时展示 ahead / behind 计数。
   - 分支管理与合并：切换分支、新建分支、删除本地分支（含保护提示）、**合并分支（Merge）**。
   - 冲突态图形化收尾：识别仓库状态机（`normal` / `merging` / `cherry-picking` / `rebasing`），当 `Pull` / `Merge` / `Cherry-pick` 发生冲突时，右侧面板展示冲突状态横幅、未解决冲突文件列表（支持点击原地编辑保存并暂存）以及「继续完成 / 中止操作」按钮，形成完整 GUI 闭环。
   - 工作区与提交：查看未暂存 / 已暂存文件列表（支持 Path / Tree 视图）、单个或全部暂存/取消暂存、丢弃单个文件改动（需二次确认）、提交（支持 `Amend` 修补上次提交与 72 字符标题计数）、软撤销上次本地提交（`git reset --soft HEAD~1`）。
   - 储藏、图谱检索与历史：储藏（Stash）、弹出（Pop）、行内/并排 Diff 对比、查看历史提交改动文件、拣选提交（Cherry-pick）；支持**左侧勾选/隐藏分支过滤提交图谱**以及**后端全历史提交搜索**（按提交说明 / SHA / 作者检索并定位）。
4. **轻量代码浏览与编辑**
   - 左侧切至「工程文件」可按需懒加载浏览工程目录树（默认过滤 `.git`、`node_modules`、`dist`、`.next`、`target` 等超大目录，可切换显示隐藏文件）。
   - 通过 CodeMirror 6 提供轻量语法高亮、行号、页内查找与简单编辑；`⌘S` / `Ctrl+S` 保存后立即写盘并触发当前仓库 Git 状态与 Diff 刷新。
   - 在 Diff 视图点击「在工作区编辑」可直接原地切入编辑模式。
5. **项目级真实本机内置终端 + 一键外部终端**
   - 底部可折叠、可拖拽调高的多标签终端抽屉，直接拉起本机真实 Shell（macOS 默认 `$SHELL` / `/bin/zsh` 登录 Shell；Windows 支持 `pwsh.exe` / `powershell.exe` / `Git Bash` / `cmd.exe`）。
   - 终端会话按工程标签隔离保活：切到其他工程标签时，原工程中运行中的服务不中断，并在顶部标签以呼吸绿点提示。
   - 终端栏提供「在外部终端打开」按钮（macOS 打开 iTerm2/系统终端，Windows 打开 Windows Terminal/PowerShell）。

### 2.2 非目标（v1 明确不做）
- 不接入 GitHub / GitLab / Jira / Trello 在线平台（PR 列表、Issue 面板、CI Actions 留待 v2）。
- 不做重型 IDE 能力（LSP 语义跳转、类型诊断、智能重构、断点调试）。
- 不做三方合并冲突可视化合并器（v1 识别冲突文件并在工作区高亮标记，允许直接打开文本编辑或进终端处理后标记暂存，三方图形化合并留待 v2）。
- 不内置 AI Commit / AI Explain 后端服务（界面不放不可用的占位按钮）。

### 2.3 反目标（即使功能跑通也算失败的情况）
- 切换工程时发生整页刷新、卡顿超过 100ms、丢失未保存代码草稿或中断另一工程的终端服务。
- 同时打开 10+ 个工程时后台无节制轮询或全量扫描导致 CPU / 内存 / 文件句柄飙升。
- Windows 下执行任何 `git` 查询命令时频繁闪现黑色命令行窗口。
- 篡改用户本机 `.gitconfig` 或破坏用户现有 SSH / HTTPS 凭据链。

---

## 3. 备选方案与技术选型

| 维度 | 方案 A（已选定）：Wails v2 原生桌面应用（Go + Vue 3） | 方案 B（已放弃）：Go 本地服务 + 浏览器打开 Vue 3 |
|---|---|---|
| 运行形态 | 原生系统窗口（macOS WKWebView / Windows WebView2），打包为单个轻量应用 | Go 起本地 HTTP/WS 服务，在 Chrome/Safari 中打开 |
| 体积与性能 | 无需捆绑 Chromium，启动快、内存远低于 Electron | 依赖用户浏览器进程 |
| 桌面原生体验 | 原生文件夹选择框、独立窗口快捷键（`⌘P`/`⌘S`/`⌘W` 不与浏览器冲突） | `⌘W`/`⌘T`/`⌘P` 被浏览器抢占，选本地目录体验割裂 |
| 跨平台打包 | 原生支持 macOS `.app` 与 Windows `.exe`（零 CGO 方案支持 Mac 交叉编译 Win） | 需用户自行管理后台服务与浏览器入口 |

**选型结论**：用户已确认采用 **方案 A（Wails v2 + Go + Vue 3）**，本机已验证具备 `Go 1.27.4 (darwin/arm64)`、`Wails v2.17.1`、`Xcode CommandLineTools`、`Node v23 / pnpm` 和 `Git 2.39.2`。

---

## 4. 关键技术约束与跨平台规范

1. **零 CGO 跨平台编译约束**
   - Go 后端在 Windows 目标下不得引入强制 CGO 依赖，以保证在 macOS 上可通过 `wails build -platform windows/amd64` 顺畅交叉编译，同时在 Windows 原生环境也可直接编译。
   - **终端 PTY 抽象**（`internal/terminal`）：
     - 统一 `PTYSession` 接口：`Read([]byte) (int, error)`、`Write([]byte) (int, error)`、`Resize(cols, rows uint16) error`、`Close() error`、`HasForegroundChild() bool`。
     - `pty_unix.go`（`//go:build !windows`）：使用 `github.com/creack/pty`，拉起登录交互式 Shell（读取 `$SHELL`，回退 `/bin/zsh` 或 `/bin/bash`，携带 `-l` 以完整继承 `~/.zshrc`、`nvm`、`PATH` 与别名）。
     - `pty_windows.go`（`//go:build windows`）：使用基于纯 Windows `syscall` 的 ConPTY 实现（`github.com/UserExistsError/conpty`），自动探测本机可用 Shell（优先级：`pwsh.exe` > `powershell.exe` > `Git Bash` > `cmd.exe`），并允许新建终端时下拉选择。
2. **隐藏 Windows 子进程黑框**
   - `internal/git/cmd_windows.go`（`//go:build windows`）统一为 `exec.Cmd` 设置 `SysProcAttr = &syscall.SysProcAttr{HideWindow: true}`；`cmd_unix.go` 为空实现。
3. **Git CLI 调用安全、远端鉴权与防卡死**
   - 直接调用系统 `git`（要求 `git >= 2.25`），启动时检测本机 `git --version`；缺失时给出清晰引导提示。
   - 所有非交互式 Git 命令统一注入 `GIT_TERMINAL_PROMPT=0` 与 `LC_ALL=C`（确保输出格式稳定可解析，不因系统语言变化导致解析失败），并设置合理超时（本地读写命令 15s，远端 `fetch/pull/push` 60s，且支持取消）。
   - **远端鉴权边界（Agent 默认方案）**：v1 复用本机已有的 `ssh-agent` 与系统凭据管理器（macOS Keychain / Windows Git Credential Manager）；macOS 从 Finder 启动 `.app` 时主动同步用户登录 Shell 环境变量（`PATH`、`SSH_AUTH_SOCK`）确保 SSH/工具链正常生效。若遇到未解锁私钥口令、未缓存凭据或首次陌生 Host Key 导致鉴权失败，界面展示可读中文原因并提供一键「在内置终端中执行」按钮完成交互鉴权。
   - 工作区路径包含空格（如本仓库路径含空格）或中文时，全程使用参数数组传参，禁止字符串拼接 shell 命令。
4. **跨平台窗口顶栏形态（Agent 默认方案）**
   - **macOS**：采用 Wails 原生融合顶栏（`TitleBarHiddenInset`），将系统红黄绿控制按钮自然融入顶部 36px 多工程标签栏（参考 GitKraken 视觉），标签容器之外区域声明 `--wails-draggable: drag` 保证窗口拖拽流畅且不与标签点击冲突。
   - **Windows**：v1 采用系统原生标题栏（`Frameless: false`）+ 紧贴其下的多工程标签栏，确保高分屏 DPI 缩放、边缘拖拽和 Aero Snap 原生稳定，规避无真机联调下的无边框兼容风险。
4. **文件系统安全边界**
   - 所有文件树枚举、读取与写入接口必须校验 `filepath.Clean` 解析后的目标路径严格位于当前仓库根目录之内（含符号链接防护），拒绝越界读写。
   - 编辑器只加载纯文本且大小 `<= 2MB` 的文件；二进制文件或超大文件在界面提示原因而非强行渲染导致卡死。
5. **前端快捷键双端适配**
   - 统一封装修饰键判断（macOS 显示并响应 `⌘`，Windows 显示并响应 `Ctrl`）：
     - `⌘/Ctrl + P`：快速切换工程/分支面板
     - `⌘/Ctrl + S`：保存当前编辑文件
     - `⌘/Ctrl + J`：折叠/展开左侧面板
     - ``Ctrl + ` ``：展开/收起底部终端抽屉

---

## 5. 系统架构与数据流设计

### 5.1 仓库目录结构（规划）
```text
gitdock/
├── wails.json                    # Wails v2 应用配置
├── main.go                       # Wails 启动入口与生命周期钩子（含退出时清理 PTY）
├── app.go                        # 暴露给前端的 Wails Bound Methods 门面层
├── go.mod / go.sum
├── internal/
│   ├── git/                      # Git CLI 封装、解析器（status/log/diff/branch/stash）
│   │   ├── runner.go
│   │   ├── cmd_unix.go
│   │   ├── cmd_windows.go
│   │   ├── status.go
│   │   ├── graph.go
│   │   ├── diff.go
│   │   └── ops.go
│   ├── fs/                       # 工程文件树懒加载与安全读写
│   │   └── fs.go
│   ├── terminal/                 # 跨平台 PTY 管理器、多会话池、外部终端唤起
│   │   ├── manager.go
│   │   ├── pty_unix.go
│   │   ├── pty_windows.go
│   │   ├── external_unix.go
│   │   └── external_windows.go
│   └── state/                    # 持久化配置（已打开仓库、主题、偏好）
│       └── store.go
└── frontend/                     # Vue 3 + TypeScript + Vite + Tailwind
    ├── package.json
    ├── src/
    │   ├── App.vue
    │   ├── styles/theme.css      # GitKraken 原版深色 / 浅色语义 Token
    │   ├── stores/
    │   │   ├── workspace.ts      # 多工程标签热驻留状态池
    │   │   └── terminal.ts       # 项目级终端 Tab 与活跃状态管理
    │   ├── utils/
    │   │   └── graphLayout.ts    # 多轨提交图谱拓扑与色彩飘带布局算法
    │   └── components/
    │       ├── TopRepoTabs.vue
    │       ├── MainToolbar.vue
    │       ├── LeftSidebar.vue
    │       ├── LeftIconRail.vue
    │       ├── CommitGraph.vue
    │       ├── FileDiffEditor.vue
    │       ├── RightCommitPanel.vue
    │       ├── TerminalDrawer.vue
    │       ├── QuickSwitchModal.vue
    │       └── ConfirmDialog.vue
```

### 5.2 后端对外绑定接口（Wails Bindings）

#### A. 仓库与配置管理
- `LoadAppState() (AppState, error)`：读取已打开仓库路径、当前激活仓库、主题模式与常用根目录。
- `SaveAppState(state AppState) error`：异步防抖写入 `os.UserConfigDir()/GitDock/state.json`。
- `PickRepoDirectory() (string, error)`：调用 Wails 原生系统目录选择器并校验是否为有效 Git 仓库（支持子目录自动向上定位 `.git` 根）。
- `ScanWorkspaceRepos(baseDir string) ([]RepoBrief, error)`：扫描指定父目录下一级包含 `.git` 的工程列表，供一键批量导入。
- `GetEnvironmentInfo() EnvInfo`：返回操作系统（`darwin`/`windows`/`linux`）、`git` 版本、可用终端 Shell 列表及默认工作目录。

#### B. Git 读取与操作
- `GetRepoSnapshot(repoPath string, filter GraphFilter) (RepoSnapshot, error)`：一次性并发拉取当前仓库摘要（当前分支、upstream 信息、ahead/behind、仓库状态机 `RepoState{Mode, ConflictFiles, PendingMessage}`、本地/远端分支列表、储藏列表、标签列表、工作区变更列表与首批提交图谱），减少前端多次往返。
- `GetCommitGraphPage(repoPath string, filter GraphFilter) (GraphPageResult, error)`：`GraphFilter` 支持 `Refs []string`（为空查 `--all`，非空按左侧勾选的本地/远端分支过滤）、`Query string`（后端全历史按提交说明 / 作者 / SHA 检索）、`Limit int`（默认 150）、`Skip int`；返回提交列表与是否还有更多页。
- `GetCommitFiles(repoPath, hash string) ([]ChangedFile, error)`：获取某次历史提交的文件改动清单。
- `GetDiff(repoPath, filePath, mode, commitHash string) (FileDiffResult, error)`：`mode` 支持 `unstaged`、`staged`、`commit`，解析为结构化 Hunk + 行号数据，支持前端无缝切换行内/并排视图。
- 写操作（均返回结构化 `OpResult{Success, Code, Message, Stdout, Stderr}`，其中 `Code` 区分 `auth_required`、`non_fast_forward`、`conflict` 等常见错误以便前端提供精准引导）：
  - `StageFiles(repoPath string, paths []string)` / `UnstageFiles(repoPath string, paths []string)`
  - `DiscardFiles(repoPath string, paths []string)`（含未跟踪文件清理选项，需前端二次确认）
  - `Commit(repoPath, summary, description string, amend bool)`
  - `UndoLastCommitSoft(repoPath string)`（先校验 `HEAD` 存在父提交，执行 `git reset --soft HEAD~1`；若当前提交已推送至上游，前端先弹出明确风险提示）
  - `CheckoutBranch(repoPath, branch string)` / `CreateBranch(repoPath, name, startPoint string)` / `DeleteBranch(repoPath, name string, force bool)`
  - `MergeBranch(repoPath, sourceBranch string)`（将指定本地/远端分支合并到当前分支；若触发冲突返回 `conflict` 并自动更新 `RepoState`）
  - `ContinueOperation(repoPath, message string)` / `AbortOperation(repoPath string)`（按当前 `RepoState.Mode` 自动执行 merge/cherry-pick/rebase 的继续完成或安全中止）
  - `Fetch(repoPath string)`
  - `Pull(repoPath, strategy string)`（`strategy`: `default` | `ff-only` | `rebase` | `merge`）
  - `Push(repoPath, remote string, forceWithLease bool)`（当前分支无 upstream 时默认自动 `git push -u <remote> <branch>`；多 remote 时由前端弹窗选择；强推仅允许 `--force-with-lease` 且须强二次确认）
  - `StashPush(repoPath, message string)` / `StashPop(repoPath, stashRef string)`
  - `CherryPick(repoPath, hash string)`

#### C. 轻量文件树与代码编辑
- `ListDirectory(repoPath, relPath string, showHidden bool) ([]FileEntry, error)`：单层懒加载目录项，过滤预设大目录。
- `ReadTextFile(repoPath, relPath string) (TextFileContent, error)`：返回文本内容、字节大小、是否二进制/超限标志。
- `WriteTextFile(repoPath, relPath, content string) error`：原子写回磁盘；前端保存成功后立即刷新当前仓库 status 与打开的 Diff。

#### D. 项目级真实终端（PTY + Wails Events）
- `CreateTerminal(repoPath, shellId string, cols, rows int) (TerminalSessionInfo, error)`：在 `repoPath` 下启动真实本机 Shell PTY，注册到后端会话池。
- `WriteTerminal(sessionId, data string) error`：向 PTY 写入用户输入（按键、粘贴、`Ctrl+C` 等）。
- `ResizeTerminal(sessionId string, cols, rows int) error`：同步 `xterm.js` 尺寸变化至 PTY。
- `CloseTerminal(sessionId string) error`：关闭单个终端会话并终止其进程组。
- `CloseRepoTerminals(repoPath string) error`：关闭仓库标签时清理该仓库名下全部终端会话。
- `ListRunningRepos() []string`：定期/按需上报哪些仓库的终端当前存在活跃子进程（用于顶部工程标签页的运行状态绿点）。
- `OpenExternalTerminal(repoPath string) error`：唤起系统外部终端定位到该工程目录。
- **事件流（Go -> Vue）**：
  - `terminal:output`（payload `{sessionId, data}`）：后端对 PTY 输出做 16ms / 32KB 合并节流推送，避免高吞吐日志（如 `pnpm install`）撑爆前端渲染帧。
  - `terminal:exit`（payload `{sessionId, exitCode}`）：通知前端终端已退出。

### 5.3 关键交互与状态保活机制
1. **单窗口毫秒切换**：
   - 前端 `workspaceStore` 缓存每个打开仓库的 `RepoTabState`。点击顶部工程标签或通过 `⌘P` 切换时，UI **立即**渲染内存缓存中的状态（<16ms），随后在后台静默发起一次 `GetRepoSnapshot` 增量核对外部变更。
   - 若前一个仓库存在未保存的代码编辑（`dirtyFiles`），切换标签**不丢失**未保存内容，顶部标签显示柔和未保存圆点，切回后继续编辑；仅在用户关闭该仓库标签或退出应用时弹出未保存确认提示。
2. **终端跨工程保活**：
   - 前端将每个终端会话的 `xterm.js` 容器按 `sessionId` 独立挂载并用 `v-show` 控制显隐，切工程标签时只切换显示当前工程的终端，不卸载其他工程的 `xterm.js` 与后端 PTY 进程。
   - 当用户关闭带有运行中终端进程的工程标签或退出整个软件时，先提示确认，确认后再由 Go 后端 `OnShutdown` 统一清理所有 PTY 进程树。
3. **提交图谱（Commit Graph）视觉与布局规则**：
   - 严格复刻 GitKraken 视觉识别点：
     - 顶部挂虚线圆圈 `// WIP` 节点（工作区干净时可轻量化展示「工作区干净」，有改动时展示 `✎ M`、`+ A` 计数并虚线连向 `HEAD`）。
     - 左侧 `BRANCH / TAG` 列展示彩色描边胶囊标签，并用水平细线直连到对应图谱节点。
     - 中间 `GRAPH` 列为每个提交节点渲染**向右延伸至提交说明列分隔线的半透明同色水平飘带**、圆角贝塞尔分叉/合并曲线，以及带轨道颜色外环的作者缩写圆节点。
     - 点击 `// WIP` 时右侧显示未暂存/已暂存列表与 72 字计数提交框；点击任意历史提交时右侧切为提交详情（若工作区有改动，顶部显示蓝色快捷条「工作区有 N 处变更 · 查看变更」）。
4. **Diff 与轻代码编辑联动**：
   - 点击右侧任意改动文件，中央区域平滑切为 GitKraken 风格文件顶栏（`文件路径 | UTF-8 | ×`）与二级栏（`在工作区编辑` | `文件视图 / 差异对比` | `行内 / 并排`），同时左侧分支栏自动折叠为精简图标轨以释放阅读宽度。
   - 点击「在工作区编辑」或顶部工具栏「代码」，直接在原地用 CodeMirror 6 编辑；`⌘S` 保存后立即写盘并刷新右侧 `Unstaged Files` 与 Diff 视图。

---

## 6. 决策分工记录

### 6.1 用户已确认决策
- **技术栈与形态**：方案 A — Wails v2 + Go + Vue 3 原生桌面应用，支持 macOS 与 Windows 双端打包。
- **界面语言与视觉风格**：全中文界面，参考现代深色/浅色双主题 Git 桌面客户端的布局结构与视觉设计。
- **终端策略**：内置基于本机真实 Shell 的 PTY + xterm.js 终端（非模拟命令），并附带一键唤起外部系统终端。
- **核心定位**：多工程同窗丝滑切换 + 可视化 Git 操作 + 轻量代码浏览与简单编辑 + 项目级保活终端。
- **v1 功能增强确认**：
  - 纳入「合并分支（Merge）」与冲突态图形化收尾（「继续 / 中止」横幅 + 原地编辑冲突文件闭环）；
  - 纳入带强二次确认的「安全强推（`--force-with-lease`）」与「拉取下拉策略（默认 / 快进 / 变基 / 合并）」；
  - 纳入后端「全历史提交搜索（说明 / SHA / 作者）」与「左侧分支显隐过滤图谱」。

### 6.2 Agent 建议默认项（交由用户审阅确认，随时可调整）
- **应用暂定名称**：`GitDock`（窗口标题、配置文件目录与打包名称，可随时改为你喜欢的名字）。
- **远端鉴权边界**：复用本机 `ssh-agent` 与系统凭据管理器（macOS 启动 `.app` 时同步登录 Shell 环境变量）；鉴权失败时展示清晰中文提示并提供一键「在内置终端中执行」入口，不做自建 `ASKPASS` 密码弹窗。
- **跨平台窗口顶栏**：macOS 用 `TitleBarHiddenInset` 融合式顶栏（红黄绿灯融进标签栏）；Windows v1 用原生系统标题栏 + 下方工程标签栏，保障 DPI 与窗口缩放零风险。
- **新分支首次推送**：当前分支无 upstream 时，「推送」默认自动执行 `git push -u <remote> <branch>`（多远端时弹窗选 remote）。
- **代码编辑器组件**：选用 **CodeMirror 6**（而非重型 Monaco），兼顾语法高亮与极速启动、低内存占用。
- **提交图谱首批加载量**：默认首次加载最近 **150 条**提交，滚动到底部按需分页追加，搜索与分支过滤在后端实时执行。
- **大文件与目录过滤**：代码树默认忽略 `.git`、`node_modules`、`dist`、`.nuxt`、`.next`、`vendor`、`target`；编辑器单文件上限 **2MB**。
- **状态持久化位置**：使用系统标准配置目录（`os.UserConfigDir()/GitDock/state.json`），不污染各业务仓库目录。
- **交付与验证边界**：在当前 macOS 环境完成完整开发、运行实测与 `wails build`（macOS `.app`），同时执行 `wails build -platform windows/amd64` 验证 Windows 交叉编译通过；Windows 真机 WebView2 / ConPTY 交互验收需在 Windows 环境或 GitHub Actions `windows-latest` 中进行。

---

## 7. 留待实现计划阶段细化的内容
- `git log` / `git status --porcelain=v2 -b` / `git diff` 的具体格式化参数与边界单测（空仓库、无远端分支、detached HEAD、含空格和中文文件名）。
- `layoutCommitGraph` 的轨道回收算法细节（避免多分支合并后轨道宽度无限右漂）。
- CodeMirror 6 语言包按常用前端/后端语言精简打包（TS/JS/Vue/HTML/CSS/JSON/Go/Markdown/YAML/Shell）。
- 图标系统与快捷键提示文案的统一封装。
