# GitDock (Wails v2 + Go + Vue 3) v1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 构建一款全中文、1:1 仿 GitKraken Desktop 视觉与交互的单窗口多工程轻量 Git 桌面客户端（Wails v2 + Go + Vue 3），支持多项目秒切、完整高频可视化 Git 操作（含合并与冲突态闭环、安全强推、拉取策略、全历史搜索与分支过滤）、CodeMirror 6 轻代码编辑、以及跨 macOS/Windows 的项目级保活真实本机终端。

**Architecture:** 后端采用 Go（零 CGO 跨平台架构）直接通过参数数组调用本机 `git` CLI，配合 `creack/pty`（Unix）与纯 syscall `conpty`（Windows）管理按仓库隔离的真实本机 Shell 会话池，并通过 Wails v2 Bindings 与节流 Events 与前端通信。前端采用 Vue 3 + TypeScript + Pinia + Tailwind CSS + CodeMirror 6 + xterm.js，在内存中热驻留多工程标签状态，使用 `v-show` 保活各工程终端实例以实现毫秒级切换。

**Tech Stack:** Wails v2.17.1, Go 1.27, Vue 3, TypeScript, Vite, Pinia, Tailwind CSS, CodeMirror 6, xterm.js + @xterm/addon-fit, Vitest, `github.com/creack/pty` (Unix), `github.com/UserExistsError/conpty` (Windows).

**Spec:** `docs/superpowers/specs/2026-12-10-gitdock-wails-design.md`

## Global Constraints

- 支持含空格的工作区根目录路径（所有命令与路径参数必须正确转义/数组传参）。
- 全中文界面，1:1 仿 GitKraken Desktop 原版深色主题（支持切换浅色主题），参考交互稿 `gitkraken-replica-design.html`。
- 依赖本机已验证环境：`Go 1.27.4`、`Wails v2.17.1`、`Node v23 / pnpm`、`Git >= 2.25`。
- Windows 目标下严禁引入强制 CGO 依赖，确保在 macOS 上可通过 `wails build -platform windows/amd64` 零 CGO 交叉编译，且 Windows 执行 `git` 时必须 `HideWindow: true`。
- 非交互 Git 命令强制注入 `GIT_TERMINAL_PROMPT=0`、`LC_ALL=C` 与 `-c core.quotepath=false`；本地命令超时 15s，远端命令超时 60s。
- 文件读写严格限制在当前仓库根目录内（防 `..` 与符号链接穿越）；代码编辑器单文件上限 `2MB`（`2097152` 字节）且拦截二进制文件。
- macOS 采用 `TitleBarHiddenInset` 原生融合顶栏；Windows v1 采用原生系统标题栏（`Frameless: false`）+ 下方工程标签栏。
- 破坏性操作（丢弃文件、删除分支、安全强推 `--force-with-lease`、关闭未保存或运行中终端标签）必须经二次确认。

## Review Focus

1. **含空格/中文路径与文件名**：仓库路径含空格或文件名为中文时，`status`、`diff`、`stage`、`commit`、`fs` 均须原样返回未转义路径且不报错（归属 Task 2、Task 3、Task 4 测试）。
2. **空仓库（Unborn HEAD）与游离头指针（Detached HEAD）**：新建尚无 commit 的仓库或检出某个历史 SHA 后，`GetRepoSnapshot` 必须正常返回空图谱与安全状态，不得崩溃（归属 Task 2 测试）。
3. **路径穿越与 2MB/二进制文件拦截**：对 `../secret`、指向仓外的符号链接、大于 2MB 的大文件及含 NUL 字节的二进制文件，`internal/fs` 必须拒绝读写或返回拦截标记（归属 Task 4 测试）。
4. **冲突态持久化恢复**：合并/拣选触发冲突后，即使重新拉取快照或重启应用，仍能从 `.git/MERGE_HEAD` / `.git/CHERRY_PICK_HEAD` 与 `porcelain=v2` 冲突项还原冲突横幅、`PendingMessage` 与继续/中止能力（归属 Task 2、Task 3 测试）。
5. **多工程切换热驻留与 PTY 进程树清理**：切换工程标签不得销毁未保存编辑草稿或后台终端；关闭终端或退出应用时必须彻底终止子进程且不阻塞退出（归属 Task 5、Task 6 测试）。

---

## File Structure Overview

- **后端根与配置**：`wails.json`, `go.mod`, `main.go`, `app.go`, `.gitignore`
- **环境与状态**：`internal/env/env_unix.go`, `internal/env/env_windows.go`, `internal/state/store.go`
- **Git 引擎**：`internal/git/types.go`, `internal/git/runner.go`, `internal/git/cmd_unix.go`, `internal/git/cmd_windows.go`, `internal/git/status.go`, `internal/git/graph.go`, `internal/git/diff.go`, `internal/git/snapshot.go`, `internal/git/ops.go`
- **安全文件模块**：`internal/fs/fs.go`
- **跨平台终端模块**：`internal/terminal/manager.go`, `internal/terminal/pty_unix.go`, `internal/terminal/pty_windows.go`, `internal/terminal/external_unix.go`, `internal/terminal/external_windows.go`
- **前端工程**：`frontend/package.json`, `frontend/vite.config.ts`, `frontend/tsconfig.json`, `frontend/src/api/wails.ts`, `frontend/src/styles/theme.css`, `frontend/src/stores/workspace.ts`, `frontend/src/stores/terminal.ts`, `frontend/src/utils/graphLayout.ts`, `frontend/src/utils/platform.ts`, `frontend/src/components/*.vue`, `frontend/src/App.vue`

---

### Task 1: 初始化 Git 仓库、Wails v2 + Go + Vue 3 骨架与持久化状态模块

**Files:**
- Create: `.gitignore`, `go.mod`, `wails.json`, `main.go`, `app.go`
- Create: `internal/env/env_unix.go`, `internal/env/env_windows.go`
- Create: `internal/state/store.go`, `internal/state/store_test.go`
- Create: `frontend/package.json`, `frontend/vite.config.ts`, `frontend/tsconfig.json`, `frontend/index.html`, `frontend/src/main.ts`, `frontend/src/App.vue`, `frontend/src/styles/theme.css`

**Interfaces:**
- Produces (`internal/state`):
  - `type AppState struct { OpenRepos []string; ActiveRepo string; Theme string; DefaultScanDir string }`
  - `func NewStore(configPath string) *Store`
  - `func DefaultConfigPath() (string, error)`
  - `func (s *Store) Load() (AppState, error)`
  - `func (s *Store) Save(st AppState) error`
- Produces (`internal/env`):
  - `func HydrateLoginShellEnv()`（macOS 从 Finder 启动时同步登录 Shell 的 `PATH` 和 `SSH_AUTH_SOCK`；Windows 为空操作）

- [ ] **Step 1: 初始化仓库与 `.gitignore`，初始化 `go.mod` 与 `wails.json`**

在项目根目录中执行 `git init`，创建 `.gitignore`（忽略 `build/bin`, `frontend/node_modules`, `frontend/dist`, `*.exe`, `*.app`），创建 `go.mod`（module `gitdock`，Go `1.24+`，引入 `github.com/wailsapp/wails/v2`），配置 `wails.json`（`name: "GitDock"`, `outputfilename: "GitDock"`, `frontend:install: "pnpm install"`, `frontend:build: "pnpm build"`, `frontend:dev:watcher: "pnpm dev"`, `frontend:dev:serverUrl: "auto"`）。

- [ ] **Step 2: 编写 `internal/state/store_test.go` 失败测试**

```go
func TestStore_LoadDefaultAndRoundTrip(t *testing.T) {
    tmp := filepath.Join(t.TempDir(), "GitDock", "state.json")
    s := NewStore(tmp)

    got, err := s.Load()
    if err != nil { t.Fatalf("unexpected err: %v", err) }
    if got.Theme != "dark" || len(got.OpenRepos) != 0 {
        t.Fatalf("expected default dark theme and empty repos, got %+v", got)
    }

    want := AppState{
        OpenRepos:      []string{"/tmp/repo a", "/tmp/中文仓库"},
        ActiveRepo:     "/tmp/repo a",
        Theme:          "light",
        DefaultScanDir: "/tmp",
    }
    if err := s.Save(want); err != nil { t.Fatalf("save failed: %v", err) }

    got2, err := s.Load()
    if err != nil { t.Fatalf("reload failed: %v", err) }
    if !reflect.DeepEqual(got2, want) {
        t.Fatalf("mismatch: got %+v, want %+v", got2, want)
    }
}
```

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./internal/state -v`
Expected: FAIL (`NewStore` / `AppState` undefined)

- [ ] **Step 4: 实现 `internal/state/store.go` 与 `internal/env/env_*.go`**

- `internal/state/store.go`：实现 `DefaultConfigPath()`（`os.UserConfigDir()` + `GitDock/state.json`）、`Load()`（文件不存在时返回 `Theme: "dark"` 默认值，JSON 损坏时容错返回默认值并记录错误）、`Save()`（`os.MkdirAll` + 临时文件原子 `os.Rename`）。
- `internal/env/env_unix.go`（`//go:build !windows`）：仅当 `runtime.GOOS == "darwin"` 且缺失关键路径或 `SSH_AUTH_SOCK` 时，以 2s 超时运行登录 Shell 读取 `PATH`/`SSH_AUTH_SOCK` 并调用 `os.Setenv`。
- `internal/env/env_windows.go`（`//go:build windows`）：空实现。

- [ ] **Step 5: 搭建 `main.go`、`app.go` 骨架与 `frontend/`（Vue 3 + TS + Pinia + Tailwind + Vitest）**

- `main.go`：启动前调用 `env.HydrateLoginShellEnv()`；配置 Wails 选项：`mac.Options{TitleBar: mac.TitleBarHiddenInset()}`、`Frameless: false`（Windows 原生标题栏）、`MinWidth: 1024`、`MinHeight: 640`、`OnStartup`、`OnShutdown`。
- `frontend/package.json`：安装 `vue`, `pinia`, `tailwindcss`, `vite`, `@vitejs/plugin-vue`, `typescript`, `vitest`, `@xterm/xterm`, `@xterm/addon-fit`, `codemirror`, `@codemirror/view`, `@codemirror/state`, `@codemirror/language`, `@codemirror/commands`, `@codemirror/search`, `@codemirror/theme-one-dark`, `@codemirror/lang-javascript`, `@codemirror/lang-vue`, `@codemirror/lang-html`, `@codemirror/lang-css`, `@codemirror/lang-json`, `@codemirror/lang-go`, `@codemirror/lang-markdown`, `@codemirror/lang-yaml`。

- [ ] **Step 6: 运行后端、前端测试及跨平台编译验证**

Run: `go test ./... && GOOS=windows GOARCH=amd64 go build ./... && (cd frontend && pnpm install && pnpm build)`
Expected: 全部 PASS，无编译错误。

- [ ] **Step 7: Commit**

```bash
git add .gitignore go.mod go.sum wails.json main.go app.go internal/env internal/state frontend docs/superpowers
git commit -m "chore: 初始化 GitDock Wails v2 + Go + Vue 3 工程骨架与配置持久化"
```

---

### Task 2: Go Git CLI 执行器与只读解析引擎（状态机、分页/过滤/搜索图谱、Diff）

**Files:**
- Create: `internal/git/types.go`, `internal/git/runner.go`, `internal/git/cmd_unix.go`, `internal/git/cmd_windows.go`
- Create: `internal/git/status.go`, `internal/git/graph.go`, `internal/git/diff.go`, `internal/git/snapshot.go`
- Test: `internal/git/read_test.go`

**Interfaces:**
- Produces (`internal/git`):
  - `type RepoState struct { Mode string; ConflictFiles []string; PendingMessage string }`（`Mode`: `"normal"|"merging"|"cherry-picking"|"rebasing"`）
  - `type BranchInfo struct { Name string; IsCurrent bool; IsRemote bool; Remote string; Upstream string; Ahead int; Behind int; Hash string }`
  - `type StashEntry struct { Ref string; Message string; Time string }`
  - `type ChangedFile struct { Path string; OldPath string; Status string; Staged bool; Unstaged bool; Conflicted bool }`
  - `type CommitNode struct { Hash string; ShortHash string; Parents []string; Author string; Email string; Timestamp int64; RelativeTime string; Subject string; Body string; Refs []RefBadge }`
  - `type GraphFilter struct { Refs []string; Query string; Limit int; Skip int }`
  - `type GraphPageResult struct { Commits []CommitNode; HasMore bool }`
  - `type RepoSnapshot struct { RepoPath string; RepoName string; CurrentBranch string; IsDetached bool; IsEmpty bool; Upstream string; Ahead int; Behind int; Remotes []string; State RepoState; LocalBranches []BranchInfo; RemoteBranches []BranchInfo; Stashes []StashEntry; Tags []string; Changes []ChangedFile; Graph GraphPageResult }`
  - `type FileDiffResult struct { Path string; OldPath string; Status string; IsBinary bool; Hunks []DiffHunk }`
  - `func DetectGitVersion() (string, error)`
  - `func ValidateRepoRoot(dir string) (string, error)`
  - `func ScanWorkspaceRepos(baseDir string) ([]RepoBrief, error)`
  - `func GetRepoSnapshot(ctx context.Context, repoPath string, filter GraphFilter) (RepoSnapshot, error)`
  - `func GetCommitGraphPage(ctx context.Context, repoPath string, filter GraphFilter) (GraphPageResult, error)`
  - `func GetCommitFiles(ctx context.Context, repoPath, hash string) ([]ChangedFile, error)`
  - `func GetDiff(ctx context.Context, repoPath, filePath, mode, commitHash string) (FileDiffResult, error)`

- [ ] **Step 1: 编写 `internal/git/read_test.go` 失败测试（覆盖 Review Focus 1, 2, 4）**

测试在临时目录用真实 `git` 构造以下场景并断言：
1. `TestGetRepoSnapshot_EmptyRepo`：`git init` 后尚无提交，断言 `IsEmpty == true`、`len(Graph.Commits) == 0` 且不报错。
2. `TestGetRepoSnapshot_SpacesAndChineseFileAndUntrackedDiff`：在路径含空格的仓库中创建中文文件名 `测试 文件.txt`（未跟踪）并修改已跟踪文件，断言 `Changes` 中路径为未转义原始中文名，`GetDiff(..., "unstaged", "")` 对未跟踪文件返回绿色新增行。
3. `TestGetCommitGraphPage_FilterRefsAndSearchQuery`：创建 `main` 与 `feat/a` 两个分支各提交若干 commit，断言 `GraphFilter{Refs: []string{"main"}}` 仅返回 `main` 祖先链，`GraphFilter{Query: "特殊关键字"}` 精准命中目标提交（支持按 SHA 前缀与作者搜索），且 `Limit`/`Skip` 分页准确返回 `HasMore`。
4. `TestGetRepoSnapshot_DetachedHeadAndMergeConflictState`：测试检出历史 SHA（`IsDetached == true`）以及触发合并冲突后 `State.Mode == "merging"`、`ConflictFiles` 非空且 `PendingMessage` 非空。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/git -v`
Expected: FAIL（包与方法未定义）

- [ ] **Step 3: 实现 `runner.go`, `cmd_unix.go`, `cmd_windows.go` 与 `types.go`**

- `runner.go`：`RunGit(ctx, repoPath, args...) (stdout, stderr string, exitCode int, err error)`，固定前置 `-c core.quotepath=false`，环境变量追加 `GIT_TERMINAL_PROMPT=0` 与 `LC_ALL=C`，调用 `configureCmd(cmd)`（Windows 设置 `HideWindow: true`）。
- `DetectGitVersion()` 执行 `git --version` 并返回版本号。

- [ ] **Step 4: 实现 `status.go`, `graph.go`, `diff.go`, `snapshot.go`**

- `status.go`：解析 `git status --porcelain=v2 -b -uall -z`（以 NUL 分隔彻底避免空格/特殊字符解析错误），同步检查 `git rev-parse --git-dir` 下是否存在 `MERGE_HEAD`、`CHERRY_PICK_HEAD`、`rebase-merge`/`rebase-apply` 及读取 `MERGE_MSG`。
- `graph.go`：使用自定义 ASCII 分隔符（`\x1e`/`\x1f`）执行 `git log --topo-order --parents --decorate=full`；`filter.Refs` 为空传 `--all`，非空传指定 ref 列表；`filter.Query` 非空时若像 4~40 位十六进制 SHA 先尝试 `git rev-parse --verify` 精确匹配，否则组合 `--regexp-ignore-case --grep` / `--author` 过滤；每次多取 `Limit+1` 条准确判定 `HasMore`。
- `diff.go`：解析 unified diff 为 `[]DiffHunk`（每行带 `OldLine`, `NewLine`, `Type: "ctx"|"add"|"del"`, `Content`）；对未跟踪纯文本文件直接读取内容合成单 hunk 全新增 diff（超 2MB 或含 NUL 字节标 `IsBinary: true`）。
- `snapshot.go`：并发拉取 status、branches（`for-each-ref`）、stashes、tags、remotes 与首批图谱，合并返回 `RepoSnapshot`；实现 `ValidateRepoRoot`（`rev-parse --show-toplevel`）与 `ScanWorkspaceRepos`（扫描一级子目录含 `.git`）。

- [ ] **Step 5: 运行全部测试与 Windows 交叉编译验证**

Run: `go test ./internal/git -v && GOOS=windows GOARCH=amd64 go build ./...`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/git
git commit -m "feat(git): 实现跨平台 Git 执行器与状态机、图谱分页过滤搜索、Diff 解析引擎"
```

---

### Task 3: Go Git 写操作引擎（暂存、提交、Amend、软撤销、分支、合并冲突闭环、拉取策略与安全强推）

**Files:**
- Create: `internal/git/ops.go`
- Test: `internal/git/ops_test.go`

**Interfaces:**
- Consumes (`internal/git`): `RunGit`, `GetRepoSnapshot`, `RepoState`
- Produces (`internal/git`):
  - `type OpResult struct { Success bool; Code string; Message string; Stdout string; Stderr string }`（`Code`: `"" | "auth_required" | "non_fast_forward" | "conflict" | "no_upstream" | "dirty_worktree" | "error"`）
  - `func StageFiles(ctx context.Context, repoPath string, paths []string) OpResult`
  - `func UnstageFiles(ctx context.Context, repoPath string, paths []string) OpResult`
  - `func DiscardFiles(ctx context.Context, repoPath string, paths []string) OpResult`
  - `func Commit(ctx context.Context, repoPath, summary, description string, amend bool) OpResult`
  - `func UndoLastCommitSoft(ctx context.Context, repoPath string) OpResult`
  - `func CheckoutBranch(ctx context.Context, repoPath, branch string) OpResult`
  - `func CreateBranch(ctx context.Context, repoPath, name, startPoint string) OpResult`
  - `func DeleteBranch(ctx context.Context, repoPath, name string, force bool) OpResult`
  - `func MergeBranch(ctx context.Context, repoPath, sourceBranch string) OpResult`
  - `func ContinueOperation(ctx context.Context, repoPath, message string) OpResult`
  - `func AbortOperation(ctx context.Context, repoPath string) OpResult`
  - `func Fetch(ctx context.Context, repoPath string) OpResult`
  - `func Pull(ctx context.Context, repoPath, strategy string) OpResult`
  - `func Push(ctx context.Context, repoPath, remote string, forceWithLease bool) OpResult`
  - `func StashPush(ctx context.Context, repoPath, message string) OpResult`
  - `func StashPop(ctx context.Context, repoPath, stashRef string) OpResult`
  - `func CherryPick(ctx context.Context, repoPath, hash string) OpResult`

- [ ] **Step 1: 编写 `internal/git/ops_test.go` 失败测试（覆盖 Review Focus 1, 4）**

构造带本地 bare remote 的临时仓库测试：
1. `TestOps_StageCommitAmendSoftUndo`：新增中文文件 -> `StageFiles` -> `Commit` -> `Commit(..., amend=true)` -> `UndoLastCommitSoft`，断言提交历史回退且改动保留在暂存区。
2. `TestOps_MergeConflictContinueAndAbort`：两分支修改同一行 -> `MergeBranch` 返回 `Code == "conflict"` -> `AbortOperation` 恢复 `normal`；再次 `MergeBranch` 冲突 -> 覆盖冲突文件 -> `StageFiles` -> `ContinueOperation` 成功生成合并提交且状态回到 `normal`。
3. `TestOps_NewBranchAutoPushUpstreamAndForceWithLease`：新建本地分支提交 -> `Push(ctx, repo, "", false)` 自动带 `-u` 推送成功并建立 upstream；Amend 改写历史后普通 `Push` 返回 `Code == "non_fast_forward"`，随后 `Push(ctx, repo, "", true)`（`--force-with-lease`）成功。
4. `TestOps_PullStrategiesAndStashAndCherryPick`：验证 `Pull(..., "ff-only")`、`Pull(..., "rebase")`、`StashPush` + `StashPop`、`CherryPick` 以及 `classifyGitError` 对 SSH/HTTPS 鉴权报错返回 `Code == "auth_required"`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/git -run TestOps -v`
Expected: FAIL

- [ ] **Step 3: 实现 `internal/git/ops.go`**

- `classifyGitError(stderr, stdout string) (code, zhMsg string)`：精准识别鉴权失败（`Authentication failed` / `Permission denied (publickey)` / `Host key verification failed` / `could not read Username` -> `auth_required`）、冲突（`CONFLICT` / `Merge conflict` -> `conflict`）、非快进拒绝（`non-fast-forward` / `fetch first` / `rejected` -> `non_fast_forward`），并输出可读中文提示。
- `Push`：检查当前分支是否有 upstream（`rev-parse --abbrev-ref --symbolic-full-name @{u}`）；无 upstream 时确定目标 remote（入参优先，其次 `origin` 或唯一 remote）并执行 `git push -u <remote> <branch>`；`forceWithLease == true` 时追加 `--force-with-lease`。
- `ContinueOperation`：按 `DetectRepoState` 分支执行：`merging` 时用 `git commit -m <msg>`（或 `--no-edit`）；`cherry-picking` / `rebasing` 时带 `GIT_EDITOR=true` 执行 `--continue`。
- `DiscardFiles`：对已跟踪文件执行 `git checkout -- <paths>`，对未跟踪文件校验安全路径后 `os.RemoveAll`。

- [ ] **Step 4: 运行测试确认全部通过**

Run: `go test ./internal/git -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/git/ops.go internal/git/ops_test.go
git commit -m "feat(git): 实现全量 Git 写操作、合并冲突收尾、拉取策略与安全强推"
```

---

### Task 4: 轻量安全文件系统模块（懒加载目录树与 2MB/二进制防护读写）

**Files:**
- Create: `internal/fs/fs.go`
- Test: `internal/fs/fs_test.go`

**Interfaces:**
- Produces (`internal/fs`):
  - `const MaxEditableBytes = 2 * 1024 * 1024`
  - `type FileEntry struct { Name string; RelPath string; IsDir bool; Size int64 }`
  - `type TextFileContent struct { RelPath string; Content string; Size int64; TooLarge bool; IsBinary bool }`
  - `func ListDirectory(repoPath, relPath string, showHidden bool) ([]FileEntry, error)`
  - `func ReadTextFile(repoPath, relPath string) (TextFileContent, error)`
  - `func WriteTextFile(repoPath, relPath, content string) error`

- [ ] **Step 1: 编写 `internal/fs/fs_test.go` 失败测试（覆盖 Review Focus 1, 3）**

1. `TestListDirectory_IgnoresHeavyDirsAndSortsDirsFirst`：在临时仓建 `.git`, `node_modules`, `src`, `README.md`, `.env`，断言默认忽略重目录与隐藏文件，且目录排在文件前；`showHidden=true` 时显示 `.env` 但仍隐藏 `.git`。
2. `TestReadWriteTextFile_RejectsTraversalAndSymlinkEscape`：断言 `../outside.txt` 及指向仓外文件的符号链接均返回安全错误。
3. `TestReadTextFile_GuardsBinaryAndOver2MB`：构造含 `\x00` 的文件断言 `IsBinary == true` 且 `Content == ""`；构造 `2MB + 10` 字节文本文件断言 `TooLarge == true` 且 `Content == ""`。
4. `TestWriteTextFile_RoundTripChineseContent`：写入中文路径与 UTF-8 内容后读取完全一致。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/fs -v`
Expected: FAIL

- [ ] **Step 3: 实现 `internal/fs/fs.go`**

实现 `resolveSafePath(repoRoot, relPath string)`（解析真实 `filepath.EvalSymlinks(repoRoot)` 并校验目标路径及其父目录不越界），实现 `ListDirectory`、`ReadTextFile`（嗅探前 8KB 是否含 `0x00` 判定二进制）、`WriteTextFile`（同目录临时文件写入后原子替换）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/fs -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/fs
git commit -m "feat(fs): 实现轻量懒加载目录树与路径穿越/大文件/二进制安全读写"
```

---

### Task 5: 跨平台真实 PTY 终端管理器与外部终端唤起（零 CGO Windows 兼容）

**Files:**
- Create: `internal/terminal/manager.go`, `internal/terminal/pty_unix.go`, `internal/terminal/pty_windows.go`, `internal/terminal/external_unix.go`, `internal/terminal/external_windows.go`
- Test: `internal/terminal/manager_test.go`

**Interfaces:**
- Produces (`internal/terminal`):
  - `type ShellOption struct { ID string; Name string; Path string }`
  - `type SessionInfo struct { SessionID string; RepoPath string; Title string; ShellName string; Running bool }`
  - `type OutputEvent struct { SessionID string; Data string }`
  - `type ExitEvent struct { SessionID string; ExitCode int }`
  - `func NewManager(onOutput func(OutputEvent), onExit func(ExitEvent)) *Manager`
  - `func (m *Manager) AvailableShells() []ShellOption`
  - `func (m *Manager) Create(repoPath, shellID string, cols, rows int) (SessionInfo, error)`
  - `func (m *Manager) Write(sessionID, data string) error`
  - `func (m *Manager) Resize(sessionID string, cols, rows int) error`
  - `func (m *Manager) Close(sessionID string) error`
  - `func (m *Manager) CloseRepo(repoPath string) error`
  - `func (m *Manager) CloseAll()`
  - `func (m *Manager) RunningRepos() []string`
  - `func OpenExternal(repoPath string) error`

- [ ] **Step 1: 安装依赖 `github.com/creack/pty` 与 `github.com/UserExistsError/conpty`**

Run: `go get github.com/creack/pty github.com/UserExistsError/conpty`

- [ ] **Step 2: 编写 `internal/terminal/manager_test.go` 失败测试（覆盖 Review Focus 5）**

1. `TestManager_CreateWriteOutputResizeAndClose`：在临时目录创建真实 PTY 会话，写入 `echo __GITDOCK_OK__\n`，在 3 秒内通过 `onOutput` 回调收到 `__GITDOCK_OK__`；调用 `Resize(100, 30)` 成功；调用 `Close` 后在 2 秒内正常退出且会话从管理器移除。
2. `TestManager_MultiRepoIsolationAndCloseAll`：为两个不同临时目录各开会话，断言 `CloseRepo(repoA)` 不影响 `repoB` 会话；最后 `CloseAll()` 清空所有会话无残留。

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./internal/terminal -v`
Expected: FAIL

- [ ] **Step 4: 实现跨平台 PTY 与外部终端唤起**

- `pty_unix.go`（`//go:build !windows`）：使用 `creack/pty` 启动 `$SHELL -l`（回退 `/bin/zsh -l`、`/bin/bash -l`），设置 `TERM=xterm-256color`，关闭时向进程组发送 `SIGHUP`/`SIGTERM` 并在宽限后 `SIGKILL` 彻底清理子进程树；通过检查前台进程组或近期子进程状态判定活跃运行态。
- `pty_windows.go`（`//go:build windows`）：纯 syscall 调用 `github.com/UserExistsError/conpty`，自动探测 `pwsh.exe`、`powershell.exe`、`Git\bin\bash.exe`、`cmd.exe`。
- `manager.go`：对每个会话读协程做 16ms / 32KB 缓冲合并后再回调 `onOutput`，防止高频刷屏压垮事件桥。
- `external_unix.go`（macOS 优先 `open -a iTerm <dir>` 失败回退 `open -a Terminal <dir>`）与 `external_windows.go`（优先 `wt -d <dir>` 回退 `powershell`）。

- [ ] **Step 5: 运行单测并验证 Windows 零 CGO 交叉编译**

Run: `go test ./internal/terminal -v && GOOS=windows GOARCH=amd64 go build ./...`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add go.mod go.sum internal/terminal
git commit -m "feat(terminal): 实现跨平台零 CGO PTY 终端池与外部终端唤起"
```

---

### Task 6: Wails 绑定门面层（`app.go`）与前端状态池 / 提交图谱布局算法

**Files:**
- Modify: `app.go`, `main.go`
- Create: `frontend/src/api/wails.ts`, `frontend/src/utils/platform.ts`, `frontend/src/utils/graphLayout.ts`, `frontend/src/utils/graphLayout.spec.ts`
- Create: `frontend/src/stores/workspace.ts`, `frontend/src/stores/terminal.ts`, `frontend/src/stores/workspace.spec.ts`

**Interfaces:**
- Produces (`app.go` Wails Bound Methods): 完整暴露 Spec 5.2 中 A/B/C/D 全部方法，并通过 `runtime.EventsEmit` 派发 `terminal:output` 与 `terminal:exit`。
- Produces (`frontend/src/utils/graphLayout.ts`):
  - `export interface GraphRowLayout { commit: CommitNode; lane: number; colorIndex: number; activeLanes: number[]; edges: Array<{ fromLane: number; toLane: number; colorIndex: number; isMerge: boolean }> }`
  - `export function layoutCommitGraph(commits: CommitNode[]): GraphRowLayout[]`
- Produces (`frontend/src/stores/workspace.ts`):
  - `useWorkspaceStore()`：管理 `openRepos`, `activeRepoPath`, `repoTabs: Record<string, RepoTabState>`, `theme`, `openRepo`, `closeRepo`, `switchRepo`, `refreshActiveRepo`, `loadMoreCommits`, `toggleBranchFilter`, `setSearchQuery`, `openFileView`, `updateDirtyBuffer`, `saveOpenedFile`, `runGitOp`。

- [ ] **Step 1: 完成 `app.go` 全部绑定方法与 `main.go` 生命周期接线**

在 `app.go` 中组合 `state.Store`、`terminal.Manager`、`internal/git` 与 `internal/fs`；`PickRepoDirectory` 调用 Wails `runtime.OpenDirectoryDialog` + `git.ValidateRepoRoot`；`OnShutdown` 调用 `termMgr.CloseAll()` 清理所有子进程。执行 `wails generate module` 或同步类型定义到 `frontend/src/api/wails.ts`。

- [ ] **Step 2: 编写前端核心单元测试 `graphLayout.spec.ts` 与 `workspace.spec.ts`（覆盖 Review Focus 5）**

- `graphLayout.spec.ts`：测试线性历史、分叉再合并（merge commit 含 2 parents）、多分支并行时轨道号正确分配且合并后及时回收空轨道（避免轨道索引无限递增）。
- `workspace.spec.ts`：Mock `api/wails.ts`，测试打开两个仓库 A、B -> 在 A 修改代码产生 `dirtyFiles` -> 切换到 B -> 再切回 A，断言 A 的 `dirtyFiles`、选中节点、Commit 草稿完好无损且切换零丢失。

- [ ] **Step 3: 运行前端测试确认失败**

Run: `cd frontend && pnpm vitest run`
Expected: FAIL

- [ ] **Step 4: 实现 `frontend/src/api/wails.ts`, `platform.ts`, `graphLayout.ts`, `stores/workspace.ts`, `stores/terminal.ts`**

- `graphLayout.ts`：维护活跃轨道数组 `lanes: (string | null)[]`（按期望的下一父 hash 占位），匹配首个父节点沿用原轨道、其余父节点分配最左空闲轨道，合并后释放已收敛轨道，为每条轨道分配稳定色彩索引（0: teal, 1: blue, 2: purple, 3: amber, 4: green）。
- `stores/workspace.ts`：切工程时先立即切 `activeRepoPath` 展示内存缓存，再后台静默 `refreshRepo(path, true)`；任何写操作完成后自动刷新 snapshot 并按 `OpResult.Code` 分类通知（`auth_required` 附带一键终端命令、`non_fast_forward` 提示安全强推确认）。

- [ ] **Step 5: 运行前后端全部测试确认通过**

Run: `go test ./... && (cd frontend && pnpm vitest run)`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add app.go main.go frontend/src/api frontend/src/utils frontend/src/stores frontend/wailsjs
git commit -m "feat: 接通 Wails 后端全量接口并实现多工程热驻留 Store 与图谱布局算法"
```

---

### Task 7: 中文仿 GitKraken 壳层 UI（多工程顶栏、工具栏、左侧分支/文件树、中央提交图谱与快切面板）

**Files:**
- Modify: `frontend/src/styles/theme.css`
- Create: `frontend/src/components/TopRepoTabs.vue`
- Create: `frontend/src/components/MainToolbar.vue`
- Create: `frontend/src/components/LeftSidebar.vue`
- Create: `frontend/src/components/LeftIconRail.vue`
- Create: `frontend/src/components/CommitGraph.vue`
- Create: `frontend/src/components/QuickSwitchModal.vue`
- Create: `frontend/src/components/ConfirmDialog.vue`

**Interfaces:**
- Consumes: `useWorkspaceStore`, `useTerminalStore`, `layoutCommitGraph`, `platform.ts`
- Produces: 完整的 GitKraken 顶部多仓标签栏、文字在上图标在下工具栏、左栏双模式与折叠轨、中央彩色飘带提交图谱、以及 `⌘P`/`Ctrl+P` 极速切仓与确认弹窗组件。

- [ ] **Step 1: 定义 `frontend/src/styles/theme.css`（GitKraken 原版深色 + 浅色 Token）**

精确配置 `--gk-tabbar`, `--gk-toolbar`, `--gk-left`, `--gk-canvas`, `--gk-right`, `--gk-inset`, `--gk-term`, `--gk-border`, `--gk-teal` (`#3fb6c6`), `--gk-blue` (`#4c8bf5`), `--gk-purple` (`#b15ce6`), `--gk-green`, `--gk-amber`, `--gk-red` 与 diff 背景色，以及 macOS `--wails-draggable: drag / no-drag` 样式类。

- [ ] **Step 2: 实现 `TopRepoTabs.vue` 与 `MainToolbar.vue`**

- `TopRepoTabs.vue`：macOS 下左侧自动留出 `74px` 红黄绿灯融合留白；渲染打开目录按钮、多工程标签（带运行中终端呼吸绿点、未保存代码圆点、变更数提示、关闭 `×`）、`+` 新开标签按钮、深/浅色切换按钮与运行中终端汇总指示。
- `MainToolbar.vue`：左侧 `仓库 > 分支` 堆叠面包屑与分支快切下拉；居中复刻 GitKraken **文字在上、图标在下**按钮组：`撤销` | `拉取`（带右侧小箭头下拉：默认拉取 / 仅快进 / 变基拉取 / 合并拉取 / 仅抓取）| `推送` | `分支`（新建分支弹窗）| `储藏` | `弹出` | 分隔线 | `终端`（`>_`）| `代码`（`</>`）；右侧为切换右侧面板与触发搜索按钮。

- [ ] **Step 3: 实现 `LeftSidebar.vue` 与 `LeftIconRail.vue`**

- 顶部圆角折叠按钮 `‹` + 分段切换 `Git 分支 | 工程文件`。
- **Git 分支模式**：`显示中 N` + 筛选框 + 可折叠手风琴 `本地分支`、`远端分支`、`储藏`、`标签`。每个本地/远端分支支持：① 单击选中/双击检出；② **眼睛/勾选开关过滤提交图谱**；③ 悬停快捷操作按钮（合并到当前分支 `Merge`、删除分支）。储藏项支持一键 `弹出`。
- **工程文件模式**：调用 `ListDirectory` 单层懒加载目录树，点击文件直接在中央打开；已修改/未保存文件带状态标记。
- `LeftIconRail.vue`：左侧折叠或打开 Diff 时展示 40px 精简竖条图标轨与数量徽标，一键展开。

- [ ] **Step 4: 实现 `CommitGraph.vue`**

- 表头 `分支 / 标签 | 图谱 | 提交说明 | 时间`，顶部集成全历史提交搜索条（输入说明/作者/SHA 实时触发后端检索，支持清除筛选恢复全量图谱）。
- 顶部固定 `// WIP` 虚线圆圈行（有冲突时高亮红色冲突标识，有改动显示 `✎ M + A`），点击选中 `WIP`。
- 每条提交行渲染：左侧带轨道色描边与水平连线的分支/标签胶囊、中间带**GitKraken 标志性半透明横向色彩飘带** + 圆角贝塞尔分叉合并线 + 彩色外环作者头像圆节点的 SVG、右侧提交标题与摘要预览、底部滚动自动触发 `loadMoreCommits()`。

- [ ] **Step 5: 实现 `QuickSwitchModal.vue` 与 `ConfirmDialog.vue`**

- `QuickSwitchModal.vue`（`⌘P`/`Ctrl+P`）：支持模糊切换已打开工程、浏览系统目录导入新工程、一键扫描常用工作区（如 `~/WebstormProjects`）导入仓库、以及切换当前仓库分支。
- `ConfirmDialog.vue`：统一承载危险操作二次确认（丢弃改动、删除分支、安全强推 `--force-with-lease`、关闭含未保存/运行中终端的仓库标签）。

- [ ] **Step 6: 构建检查 TypeScript 与 Vite**

Run: `cd frontend && pnpm tsc --noEmit && pnpm build`
Expected: PASS，零类型与构建错误。

- [ ] **Step 7: Commit**

```bash
git add frontend/src/styles frontend/src/components/TopRepoTabs.vue frontend/src/components/MainToolbar.vue frontend/src/components/LeftSidebar.vue frontend/src/components/LeftIconRail.vue frontend/src/components/CommitGraph.vue frontend/src/components/QuickSwitchModal.vue frontend/src/components/ConfirmDialog.vue
git commit -m "feat(ui): 实现中文仿 GitKraken 顶栏、工具栏、左侧栏、提交图谱与快切面板"
```

---

### Task 8: 右侧上下文面板（WIP 暂存/提交/冲突收尾/历史详情）、Diff/CodeMirror 6 编辑器与 xterm.js 保活终端

**Files:**
- Create: `frontend/src/components/RightCommitPanel.vue`
- Create: `frontend/src/components/FileDiffEditor.vue`
- Create: `frontend/src/components/TerminalDrawer.vue`

**Interfaces:**
- Consumes: `useWorkspaceStore`, `useTerminalStore`, `api/wails.ts`
- Produces: 完整闭环的右侧 Git 操作栏、原地 Diff 与 CodeMirror 6 轻量编辑器、以及项目级保活多标签真实终端抽屉。

- [ ] **Step 1: 实现 `RightCommitPanel.vue`**

- **冲突态横幅（当 `repo.state.mode !== 'normal'`）**：顶部展示醒目警示卡（正在合并 / 正在拣选 / 正在变基），列出所有未解决冲突文件（点文件名直接原地编辑解决并保存，点「标记已解决」执行暂存），提供「继续完成」与「中止操作」按钮。
- **WIP 模式**：头部丢弃确认按钮 + `N 个文件变更于 [branch]`、`路径 | 树形` 视图切换、`未暂存文件`（含绿色描边「全部暂存」按钮、单文件暂存/丢弃）、`已暂存文件`（含「全部取消」、单文件取消暂存）、底部 GitKraken 风格 `-o- 提交` 框（`修补上次提交 (Amend)` 勾选、带实时 72 字倒计数的标题输入框、补充说明框、全宽绿色提交主按钮）。
- **历史提交详情模式**：若工作区有改动顶部展示蓝色提示条「工作区有 N 处变更 · 查看变更」；展示 `commit: <shortHash>`、提交标题/正文、作者/时间/`parent`、一键「拣选此提交 (Cherry-pick)」、以及可点击的改动文件列表。

- [ ] **Step 2: 实现 `FileDiffEditor.vue`（Diff 对比 + CodeMirror 6 轻编辑）**

- 顶部文件栏（`文件路径 | UTF-8 | × 关闭返回图谱`）+ 二级操作栏（蓝色描边「在工作区编辑」开关 + `保存修改 (⌘S)`、居中 `文件视图 | 差异对比` 分段切换、右侧 `行内 | 并排` 切换）。
- 差异对比区：支持行内与并排双视图，渲染 hunk 头、双行号、绿/红增删底色，并在最右侧提供红绿变更标记的迷你地图条；二进制或超 2MB 文件展示清晰友好提示。
- 轻编辑区：挂载 **CodeMirror 6**，按文件后缀动态加载语言高亮（TS/JS/Vue/HTML/CSS/JSON/Go/MD/YAML），同步深/浅色主题，编辑即时写入 `workspaceStore.dirtyFiles`，按 `⌘S`/`Ctrl+S` 或点保存写盘并自动刷新右侧 `// WIP` 列表与 Diff。

- [ ] **Step 3: 实现 `TerminalDrawer.vue`（多标签真实 `xterm.js` + 跨工程 `v-show` 保活）**

- 顶部支持拖拽调高边框 + 精简 GitKraken 终端栏（当前工程的终端标签、活跃绿点、关闭 `×`、`+` 新建终端与 Shell 下拉选择、一键「在外部终端打开」、「清屏」、「收起」）。
- 监听 Wails `terminal:output` 与 `terminal:exit` 事件，按 `sessionId` 将数据精准写入对应 `xterm.js` 实例。
- **关键保活渲染**：遍历所有已打开仓库的全部终端会话渲染容器，用 `v-show="session.repoPath === activeRepoPath && session.sessionId === activeSessionId"` 控制显隐，并用 `ResizeObserver` + `FitAddon` 在可见/调高时同步终端行列尺寸到后端 PTY。

- [ ] **Step 4: 构建检查 TypeScript 与 Vite**

Run: `cd frontend && pnpm tsc --noEmit && pnpm build`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add frontend/src/components/RightCommitPanel.vue frontend/src/components/FileDiffEditor.vue frontend/src/components/TerminalDrawer.vue
git commit -m "feat(ui): 实现右侧暂存提交与冲突收尾面板、Diff/CodeMirror6 轻编辑器与保活终端"
```

---

### Task 9: `App.vue` 全局装配、快捷键与错误引导、双端构建与端到端验收

**Files:**
- Modify: `frontend/src/App.vue`, `frontend/src/main.ts`

**Interfaces:**
- Consumes: Task 6–8 全部 Store 与组件
- Produces: 完整可运行 macOS `.app` 与 Windows 交叉编译验证产物。

- [ ] **Step 1: 在 `App.vue` 装配完整三栏布局、空状态欢迎页与全局交互**

- 首次无打开仓库时展示简洁中文欢迎页（「打开本地仓库」按钮 + 「扫描常用工程目录」快捷导入列表，自动检测 `~/WebstormProjects` 等常用目录）。
- 全局快捷键监听：`⌘/Ctrl+P` 打开快切面板、`⌘/Ctrl+S` 保存当前打开文件、`⌘/Ctrl+J` 折叠/展开左栏、``Ctrl+` `` 展开/收起底部终端。
- 窗口 `focus` 事件静默刷新当前激活仓库状态；鉴权失败（`auth_required`）Toast/弹窗附带一键「在内置终端中执行」按钮，自动展开终端并填入对应命令；非快进推送失败（`non_fast_forward`）弹出带风险提示的「使用安全强推 (`--force-with-lease`)」二次确认弹窗。

- [ ] **Step 2: 运行全量后端单测与前端单测**

Run: `go test -race ./... && (cd frontend && pnpm vitest run && pnpm tsc --noEmit)`
Expected: 全部 PASS，无 race 与类型错误。

- [ ] **Step 3: 执行 macOS 原生应用打包与 Windows 交叉编译验证**

Run: `wails build && wails build -platform windows/amd64`
Expected: 均退出码 0，在 `build/bin/` 下产出 macOS `GitDock.app` 与 Windows `GitDock.exe`。

- [ ] **Step 4: Commit 最终集成成果**

```bash
git add frontend/src/App.vue frontend/src/main.ts
git commit -m "feat: 完成 GitDock 全链路装配与 macOS/Windows 双端构建验证"
```
