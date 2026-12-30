# GitDock Git Worktree（方案 C）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在零额外纵向高度的前提下，为 GitDock 增加顶栏主仓归并 + 下拉切换器、新建/管理/安全删除 Worktree 弹窗、以及分支下拉/左侧分支/`⌘+P` 的轻联动支持。

**Architecture:** 通过「`openRepos` 仅存主仓路径 `mainRepoPath`，`activeRepoPath` 存实际激活的 worktree 路径」这层薄抽象，复用现有按 `repoPath` 隔离的代码编辑缓冲、文件树、提交草稿与保活 PTY 终端。Go 后端新增 `internal/git/worktree.go` 并发并入 `RepoSnapshot`，扩展 `state.AppState` 记忆每个主仓上次激活的 worktree 与新建偏好；前端通过 `TopRepoTabs` 的 `<Teleport to="body">` 下拉和两个独立弹窗承载切换与管理，并在 `MainToolbar`、`LeftSidebar`、`QuickSwitchModal` 做轻联动。

**Tech Stack:** Go 1.26 (`wails/v2` v2.17.1) + native `git` CLI + Vue 3.5 + TypeScript 5.7 + Pinia + Tailwind CSS v4 + Vitest

**Spec:** [2026-12-30-git-worktree-design.md](../specs/2026-12-30-git-worktree-design.md)

## Global Constraints

- 单主窗口（Wails v2），不新增第二个 OS 原生窗口。
- 仅支持常规工作树主仓；若 `git worktree list --porcelain` 首条标记 `bare`，返回明确中文错误 `暂不支持 bare 裸仓库 Worktree 布局`。
- 受保护分支定义为 `main`、`master`、`origin/HEAD` 指向的默认分支以及主仓当前正检出的分支，不可随 worktree 移除一并删除。
- `BranchMerged` 统一在 `mainRepoPath` 上对 `HEAD` 执行 `git merge-base --is-ancestor <branch> HEAD`，与 `git branch -d` 语义一致。
- 默认存放路径为 `<主仓父目录>/<主仓名>.worktrees/<分支名将 / 替换为 ->`；拒绝 `..` 路径穿越及已存在且非空的目标目录。
- `.env*` 复制仅处理主仓根目录的 `.env` 与 `.env.*` 常规文件（跳过目录、符号链接、>1MB 文件，目标已存在时不覆盖）。
- 顶栏 Worktree 下拉必须使用 `<Teleport to="body">` + `fixed` 定位，防止被 `TopRepoTabs` 的 `overflow-x-auto` 裁切；样式复用 `--gk-*` CSS 变量以兼容深浅主题。
- 不在左侧 Git 栏新增 `WORKTREES` 折叠分区；不支持 Detached HEAD 新建、创建后钩子命令与强制移除前自动 `stash`。
- 当前工作区已存在其他未提交变更（`internal/ai/*`、`RightCommitPanel.vue`、`internal/state/store.go`、`frontend/src/App.vue`、`frontend/src/api/wails.ts`、`frontend/src/stores/workspace.ts` 等）：实施时**严禁覆盖或 `git add -A` 提交无关改动**，仅暂存并提交本任务改动（或在用户指示前暂缓 commit）。

## Review Focus

1. **分支名含斜杠与路径穿越（如 `feature/login/v2`、`../escape`）**：默认目录名将 `/` 替换为 `-`；含 `..` 或绝对路径越界的分支名/目标路径在执行 `git worktree add` 前被拦截并给出中文提示。（覆盖于 Task 1、Task 3）
2. **旧 `state.json` 同时包含主仓和从属 worktree 且 `activeRepo` 指向从属 worktree**：启动恢复后 `openRepos` 只保留唯一主仓路径，`activeRepoPath` 准确恢复为该从属 worktree。（覆盖于 Task 4）
3. **路径尾斜杠、反斜杠与 macOS 符号链接（`/var` vs `/private/var`）**：比较、归并、查找分支占用时均能匹配到同一 worktree，不产生重复标签。（覆盖于 Task 1、Task 3）
4. **`.env*` 复制遇到异常条目（`.env.d/` 目录、符号链接 `.env.local`、>1MB 的 `.env.big`、目标已存在的 `.env`）**：四类条目均被安全跳过，不中断 worktree 创建且不覆盖目标文件。（覆盖于 Task 1）
5. **删除锁定中的 worktree 或删除当前激活且有运行中终端的 worktree**：锁定项阻止删除并提示先解锁；删除当前激活 worktree 时先关闭其终端会话、清理内存 `repoTabs[targetPath]`，并自动切回 `mainRepoPath`。（覆盖于 Task 1、Task 4、Task 5）

---

### Task 1: Backend Git Worktree 类型、错误分类、核心操作与快照集成

**Files:**
- Modify: `internal/git/types.go`
- Modify: `internal/git/ops.go` (`classifyGitError`)
- Create: `internal/git/worktree.go`
- Modify: `internal/git/snapshot.go` (`GetRepoSnapshot`)
- Create: `internal/git/worktree_test.go`

**Interfaces:**
- Consumes: `RunGit(ctx context.Context, dir string, args ...string)`、`opOK` / `opErr` / `classifyGitError`（已有）。
- Produces:
  - Types in `internal/git/types.go`:
    - `WorktreeInfo { Path, Head, Branch, BranchRef string; IsMain, IsCurrent, IsDetached, IsLocked bool; LockReason string; IsPrunable bool; PruneReason string }`
    - `WorktreeCreateRequest { RepoPath, TargetPath, Mode, BranchName, StartPoint string; CopyEnvFiles bool }` (`Mode`: `"new-branch" | "existing-local" | "remote-tracking"`)
    - `WorktreeCreateResult { Result OpResult; Path, Branch string; CopiedEnvFiles []string }`
    - `WorktreeRemoveRequest { MainRepoPath, TargetPath string; Force, DeleteBranch, ForceDeleteBranch bool }`
    - `WorktreeStatusSummary { Exists bool; ChangeCount, UntrackedCount int; BranchMerged, IsProtectedBranch bool; Branch string }`
    - `RepoSnapshot` adds `MainRepoPath string` (`json:"mainRepoPath"`) and `Worktrees []WorktreeInfo` (`json:"worktrees"`)
  - Functions in `internal/git/worktree.go`:
    - `NormalizePath(p string) string` (cleaned abs path + `filepath.EvalSymlinks` fallback for comparison)
    - `SanitizeWorktreeDirName(branch string) (string, error)`
    - `DefaultWorktreeTargetPath(mainRepoPath, branch string) (string, error)`
    - `ListWorktrees(ctx context.Context, repoPath string) ([]WorktreeInfo, string, error)` (returns `list, mainRepoPath, err`; rejects `bare` layout with `暂不支持 bare 裸仓库 Worktree 布局`)
    - `ResolveMainRepoPath(ctx context.Context, repoPath string) (string, error)`
    - `CreateWorktree(ctx context.Context, req WorktreeCreateRequest) WorktreeCreateResult`
    - `InspectWorktreeRemoval(ctx context.Context, mainRepoPath, targetPath string) (WorktreeStatusSummary, error)`
    - `RemoveWorktree(ctx context.Context, req WorktreeRemoveRequest) OpResult`
    - `LockWorktree(ctx context.Context, repoPath, targetPath, reason string) OpResult`
    - `UnlockWorktree(ctx context.Context, repoPath, targetPath string) OpResult`
    - `PruneWorktrees(ctx context.Context, repoPath string) OpResult`
  - `classifyGitError` returns `("worktree_branch_in_use", ...)` when stderr/stdout matches `already checked out at` or `already used by worktree at`.

- [ ] **Step 1: 编写失败的 Go 单元测试 `internal/git/worktree_test.go`**

覆盖以下测试用例与断言：
- `TestWorktree_ListAndMainRepoResolution`：在主仓创建分支并 `worktree add` 链接 worktree 后，从主仓和链接 worktree 分别调用 `ListWorktrees`，均返回 2 条记录、`MainRepoPath` 规范化相等（兼容 macOS `/var` ↔ `/private/var` 与尾斜杠），且 `IsMain`/`IsCurrent`/`Branch`/`BranchRef` 准确。
- `TestWorktree_RejectBareRepo`：对 `git init --bare` 仓库调用 `ListWorktrees` 和 `ResolveMainRepoPath`，断言返回错误包含 `暂不支持 bare 裸仓库 Worktree 布局`。
- `TestWorktree_SanitizeAndDefaultPath`：断言 `SanitizeWorktreeDirName("feature/login/v2") == "feature-login-v2"`；断言 `"../escape"`、`"a/../b"`、`"/abs/path"` 返回错误；断言 `DefaultWorktreeTargetPath("/tmp/demo", "feat/a")` 生成 `/tmp/demo.worktrees/feat-a`（经 `filepath.FromSlash` 跨平台）。
- `TestWorktree_CreateModesAndEnvCopy`：
  - `new-branch` 从指定起点创建新分支 worktree，成功返回 `Path`/`Branch`。
  - `existing-local` 检出未占用本地分支成功；再次尝试检出已被占用分支失败且 `Result.Code == "worktree_branch_in_use"`。
  - `remote-tracking`（复用 `setupRemotePair`）对 `origin/feat-x` 创建本地追踪分支 worktree；若本地同名分支已存在且未占用则返回明确中文提示引导改用「检出已有分支」。
  - 目标目录已存在且非空时拦截返回 `Result.Success == false`。
  - `.env*` 复制测试：在主仓放置 `.env`（复制）、`.env.development`（复制）、`.env.d/` 目录（跳过）、符号链接 `.env.local`（跳过）、超过 1MB 的 `.env.big`（跳过），验证仅复制 `.env` 与 `.env.development` 且返回 `CopiedEnvFiles`；当目标目录已有同名 `.env` 时不覆盖。
- `TestWorktree_InspectAndRemoveSafety`：
  - 脏工作区与未跟踪文件：`InspectWorktreeRemoval` 准确返回 `ChangeCount`/`UntrackedCount`；`RemoveWorktree` 非强制模式失败，`Force: true` 成功移除。
  - 受保护分支：`main` 与主仓当前检出分支返回 `IsProtectedBranch == true`；`RemoveWorktree` 传 `DeleteBranch: true` 时拒绝删受保护分支。
  - 合并状态检测：未合并分支 `BranchMerged == false`（不传 `ForceDeleteBranch` 时 `git branch -d` 失败并保留分支；传 `ForceDeleteBranch: true` 时 `-D` 删除成功）；已合并分支 `BranchMerged == true` 并安全 `-d` 删除。
- `TestWorktree_LockUnlockAndPrune`：锁定带原因后 `ListWorktrees` 反映 `IsLocked == true` 与 `LockReason`，此时 `RemoveWorktree` 失败并返回中文锁定提示；解锁后可移除；手动 `os.RemoveAll` 删掉某 worktree 目录后 `ListWorktrees` 标记 `IsPrunable == true`，`PruneWorktrees` 后列表移除该条目。
- `TestWorktree_SnapshotIncludesWorktrees`：验证 `GetRepoSnapshot` 返回填充后的 `MainRepoPath` 与 `Worktrees`，且非 Git 目录返回空切片 `[]WorktreeInfo{}`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/git -run TestWorktree -v`  
Expected: FAIL（`ListWorktrees` 等符号未定义）。

- [ ] **Step 3: 实现 `internal/git/types.go`、`internal/git/ops.go`、`internal/git/worktree.go` 与 `internal/git/snapshot.go`**

- `internal/git/types.go`：追加 Interfaces 块定义的 5 个结构体并在 `RepoSnapshot` 添加 `MainRepoPath` 与 `Worktrees`。
- `internal/git/ops.go`：`classifyGitError` 新增 `already checked out at` / `already used by worktree at` 分支返回 `("worktree_branch_in_use", "该分支已被其他 Worktree 检出，请直接切换到对应 Worktree")`。
- `internal/git/worktree.go`：
  - 解析 `git worktree list --porcelain`（按空行分隔 block，识别 `worktree`、`HEAD`、`branch`、`detached`、`bare`、`locked [reason]`、`prunable [reason]`）。
  - `CreateWorktree` 先校验参数/目录/分支合法性，再按 `Mode` 执行 `worktree add -b <branch> <target> <start>` / `worktree add <target> <branch>` / `worktree add --track -b <branch> <target> <start>`；仅 `Mode == "remote-tracking"` 先用 `show-ref --verify --quiet refs/heads/<branch>` 防止误覆盖。
  - `copyRootEnvFiles(mainRepoPath, targetPath string) ([]string, error)` 仅遍历主仓顶层 `os.ReadDir`，筛选 `name == ".env" || strings.HasPrefix(name, ".env.")`，用 `os.Lstat` 跳过目录、符号链接与 `size > 1<<20`，目标已存在时跳过。
  - `InspectWorktreeRemoval` 检查目录是否存在、`git status --porcelain=v1 -uall` 统计 `ChangeCount`/`UntrackedCount`、调用 `detectProtectedBranches`（`main`、`master`、`origin/HEAD` 符号引用短名及主仓当前分支）及 `git merge-base --is-ancestor <branch> HEAD`。
  - `RemoveWorktree` 先查目标是否在 `ListWorktrees` 中且非 `IsMain`、非 `IsLocked`；再执行 `git worktree remove [--force] <target>`；仅当移除成功且 `DeleteBranch` 为 true 且非受保护分支时在 `mainRepoPath` 执行 `git branch -d`（或 `ForceDeleteBranch` 时 `-D`）。
- `internal/git/snapshot.go`：`GetRepoSnapshot` 初始化 `Worktrees: []WorktreeInfo{}`，并发数由 `wg.Add(7)` 改为 `wg.Add(8)` 调用 `ListWorktrees(ctx, repoPath)`（非 Git 路径提前返回空切片）。

- [ ] **Step 4: 运行测试确认全部通过**

Run: `go test ./internal/git -v`  
Expected: PASS。

---

### Task 2: 后端状态持久化与 Wails `App` 导出接口

**Files:**
- Modify: `internal/state/store.go`
- Modify: `internal/state/store_test.go`
- Modify: `app.go`

**Interfaces:**
- Consumes: Task 1 `internal/git` 全部 worktree 类型与函数。
- Produces:
  - `internal/state`:
    - `type WorktreePrefs struct { CopyEnvFiles bool `json:"copyEnvFiles"`; InheritNeverCommit bool `json:"inheritNeverCommit"` }`
    - `AppState` 新增 `ActiveWorktreeByMainRepo map[string]string` (`json:"activeWorktreeByMainRepo"`) 与 `WorktreePrefs WorktreePrefs` (`json:"worktreePrefs"`)
  - `app.go`:
    - `WorkspaceDirInfo` 新增 `MainRepoPath string` (`json:"mainRepoPath"`)
    - Exported methods: `ListWorktrees(repoPath string) ([]git.WorktreeInfo, error)`、`CreateWorktree(req git.WorktreeCreateRequest) git.WorktreeCreateResult`、`InspectWorktreeRemoval(mainRepoPath, targetPath string) (git.WorktreeStatusSummary, error)`、`RemoveWorktree(req git.WorktreeRemoveRequest) git.OpResult`、`LockWorktree(repoPath, targetPath, reason string) git.OpResult`、`UnlockWorktree(repoPath, targetPath string) git.OpResult`、`PruneWorktrees(repoPath string) git.OpResult`、`PickWorktreeParentDirectory(defaultDir string) (string, error)`

- [ ] **Step 1: 在 `internal/state/store_test.go` 新增失败测试**

添加 `TestStore_WorktreeStateDefaultsAndRoundTrip`：
- 旧版 JSON（无 `activeWorktreeByMainRepo` 与 `worktreePrefs` 字段）读取后，`ActiveWorktreeByMainRepo` 为非 `nil` 空 map，`WorktreePrefs` 为 `{CopyEnvFiles: false, InheritNeverCommit: false}`。
- 保存含 `ActiveWorktreeByMainRepo` 与 `WorktreePrefs: {CopyEnvFiles: true, InheritNeverCommit: true}` 的状态后重新 `Load()`，字段完整保留。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/state -run TestStore_WorktreeState -v`  
Expected: FAIL（`WorktreePrefs` / `ActiveWorktreeByMainRepo` 未定义）。

- [ ] **Step 3: 更新 `internal/state/store.go` 与 `app.go`**

- `internal/state/store.go`：追加 `WorktreePrefs` 与 `AppState` 两字段；`defaultState()` 与 `normalizeState()` 中确保 `ActiveWorktreeByMainRepo` 非 `nil`。保留该文件内已有的未提交变更。
- `app.go`：
  - `ResolveWorkspaceDir` 在 `isGit == true` 时调用 `git.ResolveMainRepoPath(a.getCtx(), resolved)` 填充 `WorkspaceDirInfo.MainRepoPath`（若返回 bare 仓错误则透传给前端提示；普通文件夹 `MainRepoPath` 为 `resolved`）。
  - 添加 Interfaces 块列出的 8 个 Wails 导出方法，其中 `PickWorktreeParentDirectory` 复用 `wailsruntime.OpenDirectoryDialog`（设置 `DefaultDirectory` 为 `defaultDir`）。

- [ ] **Step 4: 运行 Go 后端全量测试**

Run: `go test ./internal/state ./internal/git ./...`  
Expected: PASS（且 `app.go` 编译通过）。

---

### Task 3: 前端 Wails 绑定同步与纯工具函数

**Files:**
- Modify: `frontend/wailsjs/go/models.ts`
- Modify: `frontend/wailsjs/go/main/App.d.ts`
- Modify: `frontend/wailsjs/go/main/App.js`
- Modify: `frontend/src/api/wails.ts`
- Create: `frontend/src/utils/worktreeHelpers.ts`
- Create: `frontend/src/utils/worktreeHelpers.spec.ts`

**Interfaces:**
- Consumes: Task 2 后端导出签名与 JSON 字段名。
- Produces:
  - `frontend/src/api/wails.ts`: 导出 `WorktreeInfo`、`WorktreeCreateRequest`、`WorktreeCreateResult`、`WorktreeRemoveRequest`、`WorktreeStatusSummary`、`WorktreePrefs`、扩展 `AppState` / `WorkspaceDirInfo` / `RepoSnapshot`，以及包装函数 `listWorktrees`、`createWorktree`、`inspectWorktreeRemoval`、`removeWorktree`、`lockWorktree`、`unlockWorktree`、`pruneWorktrees`、`pickWorktreeParentDirectory`。
  - `frontend/src/utils/worktreeHelpers.ts`:
    - `normalizeRepoPathKey(path: string): string`（统一 `/`、去除多余尾斜杠；Windows 盘符路径小写化）
    - `pathsEqual(a: string, b: string): boolean`
    - `sanitizeWorktreeBranchDir(branch: string): string`（`/` → `-`）
    - `isSafeWorktreeBranchDir(branch: string): boolean`（拒绝空串、`..` 段、绝对路径）
    - `buildDefaultWorktreePath(mainRepoPath: string, branch: string): string`
    - `remoteRefToLocalBranch(remoteRef: string): string`（如 `origin/feat/a` → `feat/a`）
    - `findWorktreeForBranch(worktrees: WorktreeInfo[], branchName: string, excludePath?: string): WorktreeInfo | null`
    - `formatWorktreeLabel(wt: WorktreeInfo): string`（分支名，或 `分离头指针 (shortHash)`）
    - `buildCloseGroupSummary(mainName: string, items: Array<{ label: string; dirty: boolean; running: boolean }>): string`

- [ ] **Step 1: 编写失败的单测 `frontend/src/utils/worktreeHelpers.spec.ts`**

测试：`normalizeRepoPathKey`（尾斜杠、Windows 反斜杠与盘符大小写）、`sanitizeWorktreeBranchDir` / `isSafeWorktreeBranchDir`（`feature/login/v2` → `feature-login-v2`，拒绝 `../escape` 与 `a/../b`）、`buildDefaultWorktreePath`（`/Users/me/demo` + `feat/a` → `/Users/me/demo.worktrees/feat-a`，以及 Windows `C:\src\demo` 保留分隔符）、`remoteRefToLocalBranch`、`findWorktreeForBranch`（跳过 `excludePath` 与 `isDetached`）、`formatWorktreeLabel`、`buildCloseGroupSummary`。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm test src/utils/worktreeHelpers.spec.ts`  
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现绑定文件与 `frontend/src/utils/worktreeHelpers.ts`**

同步更新 `models.ts`、`App.d.ts`、`App.js`（保持已有未提交修改不丢失）及 `frontend/src/api/wails.ts` 的类型与 8 个调用封装，并实现 `worktreeHelpers.ts`。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd frontend && pnpm test src/utils/worktreeHelpers.spec.ts`  
Expected: PASS。

---

### Task 4: `workspace.ts` 仓库组归并、恢复与关闭状态逻辑

**Files:**
- Modify: `frontend/src/stores/workspace.ts`
- Modify: `frontend/src/stores/workspace.spec.ts`

**Interfaces:**
- Consumes: Task 3 `api/wails.ts` 与 `utils/worktreeHelpers.ts`。
- Produces（`useWorkspaceStore` 新增状态 / getters / actions）:
  - State: `activeWorktreeByMainRepo: Record<string, string>`、`worktreePrefs: WorktreePrefs`、`repoWorktrees: Record<string, WorktreeInfo[]>`、`mainRepoByWorktree: Record<string, string>`（key 经 `normalizeRepoPathKey`）
  - Getters:
    - `activeMainRepoPath`: string
    - `mainRepoPathFor(repoPath: string)`: string
    - `worktreesForMainRepo(mainRepoPath: string)`: `WorktreeInfo[]`
    - `worktreeForBranch(branchName: string, excludeCurrent?: boolean)`: `WorktreeInfo | null`
    - `worktreeForRemoteBranch(remoteRef: string)`: `WorktreeInfo | null`
    - `hasDirtyInGroup(mainRepoPath: string)`: boolean
    - `groupWorktreePaths(mainRepoPath: string)`: `string[]`
  - Actions:
    - `syncWorktreesFromSnapshot(snap: RepoSnapshot)`: 更新 `repoWorktrees` 与 `mainRepoByWorktree`
    - `refreshWorktrees(repoPath?: string)`: 调用 `api.listWorktrees` 更新组列表
    - `switchWorktree(mainRepoPath: string, targetPath: string)`: 设置 `activeRepoPath = targetPath`、记录 `activeWorktreeByMainRepo[mainRepoPath]`、懒加载 snapshot 与同步 `leftTab`
    - `setWorktreePrefs(partial: Partial<WorktreePrefs>)`: 更新并 `persistState()`
    - `inheritNeverCommitFiles(mainRepoPath: string, targetPath: string)`: 去重合并主仓 `neverCommitFiles` 至目标 worktree 并持久化
    - `handleWorktreeRemoved(mainRepoPath: string, targetPath: string)`: 清理内存 `repoTabs[targetPath]` 与映射，若删除的是当前激活 worktree 则自动 `switchWorktree(mainRepoPath, mainRepoPath)` 并刷新
    - `closeRepoGroup(mainRepoPath: string)`: 从 `openRepos` 移除主仓并清理整组所有 worktree 的 `repoTabs` 与映射（保留 `activeWorktreeByMainRepo` 或移除对应项），切换到相邻主仓组并持久化

- [ ] **Step 1: 在 `frontend/src/stores/workspace.spec.ts` 新增失败测试**

- 更新 mock，加入 `listWorktrees` 等新 API（按现有 `vi.mock` 风格）。
- 新增测试用例：
  1. `openRepo` 打开从属 worktree（`resolveWorkspaceDir` 返回 `{ path: wtPath, isGitRepo: true, mainRepoPath: mainPath }`）时，`openRepos` 仅含 `mainPath` 一项，且 `activeRepoPath === wtPath`、`activeWorktreeByMainRepo[mainPath] === wtPath`。
  2. `loadState` 传入旧版 `openRepos: [mainPath, wtPath]`、`activeRepo: wtPath` 时，恢复后 `openRepos` 去重为 `[mainPath]`，`activeRepoPath` 为 `wtPath`。
  3. `worktreeForBranch` / `worktreeForRemoteBranch` 命中其他 worktree，排除当前激活 worktree。
  4. `hasDirtyInGroup` 在仅非当前激活的从属 worktree 有 `dirtyFiles` 时仍返回 `true`。
  5. `closeRepoGroup` 移除主仓及整组全部 `repoTabs` 并切换到相邻主仓。
  6. `handleWorktreeRemoved` 删除当前激活 worktree 后清理对应 `repoTabs` 并回退至 `mainRepoPath`。
  7. `openExternalLocation` 命中已打开主仓组下的从属 worktree 目录/文件时，自动切换到该 worktree 而不是新开平铺标签。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && pnpm test src/stores/workspace.spec.ts`  
Expected: FAIL（新增 getters/actions 未定义）。

- [ ] **Step 3: 实现 `frontend/src/stores/workspace.ts` 归并逻辑**

- `openRepo`：依据 `info.mainRepoPath || info.path` 归并到 `openRepos`，若目标不同于主仓则调用 `switchWorktree(groupKey, info.path)`。
- `switchRepo`：若传入的是主仓路径且 `activeWorktreeByMainRepo[mainPath]` 指向组内有效 worktree，切换到该上次激活的 worktree。
- `loadState`：对每个 `saved.openRepos` 经 `resolveWorkspaceDir` 归并去重写入 `openRepos`，并将遇到的从属 worktree 记入 `activeWorktreeByMainRepo`；恢复 `saved.activeRepo` 时同样先归并查找主仓组，再激活其对应的 worktree。
- `persistState`：一并写入 `activeWorktreeByMainRepo` 与 `worktreePrefs`。
- `openExternalLocation`：遍历所有已打开主仓组的 `groupWorktreePaths(mp)` 而非仅 `openRepos`（保持最长前缀优先）。
- `refreshRepo` 拿到 `snap` 后调用 `syncWorktreesFromSnapshot(snap)`。
- 保留该文件内已有的未提交变更。

- [ ] **Step 4: 运行前端 store 测试**

Run: `cd frontend && pnpm test src/stores/workspace.spec.ts`  
Expected: PASS。

---

### Task 5: 新建与管理 / 安全移除 Worktree 弹窗组件

**Files:**
- Create: `frontend/src/components/CreateWorktreeModal.vue`
- Create: `frontend/src/components/ManageWorktreesModal.vue`

**Interfaces:**
- Consumes: Task 3 `api/wails.ts` + `worktreeHelpers.ts`、Task 4 `useWorkspaceStore`、`useTerminalStore`（`hasRunningInRepo`、`closeRepoSessions`）。
- Produces:
  - `CreateWorktreeModal.vue`:
    - Props: `open: boolean`, `mainRepoPath: string`, `initialMode?: 'new-branch' | 'existing-local' | 'remote-tracking'`, `initialBranch?: string`, `initialStartPoint?: string`
    - Emits: `(e: 'close'): void`, `(e: 'created', payload: { path: string; branch: string; copiedEnvCount: number }): void`
  - `ManageWorktreesModal.vue`:
    - Props: `open: boolean`, `mainRepoPath: string`
    - Emits: `(e: 'close'): void`, `(e: 'openCreate'): void`

- [ ] **Step 1: 创建 `frontend/src/components/CreateWorktreeModal.vue`**

- 视觉对齐 `CloneRepoModal.vue`（复用 `--gk-*` CSS 变量，支持 `Esc` 关闭）。
- 支持 3 种模式切换：`new-branch`（输入分支名 + 下拉选基准起点：默认当前分支/HEAD，可选本地分支、远端分支、标签）、`existing-local`（仅列未被任何 worktree 占用的本地分支）、`remote-tracking`（列远端分支，标注对应本地分支是否已存在/已占用）。
- 默认路径由 `buildDefaultWorktreePath` 自动派生（可手动编辑 +「浏览...」调用 `api.pickWorktreeParentDirectory`）；提交前使用 `isSafeWorktreeBranchDir` 做前置校验并显示中文报错。
- 两个可选复选框（初始化读取 `ws.worktreePrefs`，提交成功时调用 `ws.setWorktreePrefs` 记住上次选择）：
  - `复制主仓 .env* 文件`
  - `继承主仓永不提交清单`（勾选且创建成功时调用 `ws.inheritNeverCommitFiles`）
- 创建成功后调用 `ws.switchWorktree(props.mainRepoPath, res.path)`、刷新 worktrees 与快照、发 notice（含复制的 `.env*` 文件数）并 emit `created`。

- [ ] **Step 2: 创建 `frontend/src/components/ManageWorktreesModal.vue`**

- 展示 `ws.worktreesForMainRepo(props.mainRepoPath)` 全部条目（主仓标识 `主`、分支/Detached HEAD、完整路径、锁定图标+原因、失效警告 `目录缺失`、缓存改动数、终端绿点）。
- 顶部操作：`+ 新建 Worktree...`（emit `openCreate`）、`清理失效记录 (Prune)`（存在 `prunable` 时高亮显示数量，调用 `api.pruneWorktrees`）、`刷新`。
- 单行操作：`切换`（失效禁用）、`访达/文件管理器打开`（`api.revealInFileManager(wt.path, '')`）、`外部终端打开`（`api.openExternalTerminal(wt.path)`）、`锁定 / 解锁`（锁定提供简短原因输入，调用 `api.lockWorktree` / `api.unlockWorktree`）、`移除`（主仓禁用，锁定项提示先解锁）。
- 安全移除流程（内嵌确认面板/子弹窗）：打开时调 `api.inspectWorktreeRemoval(mainRepoPath, wt.path)`，同时汇总 `ws.hasDirtyInRepo(wt.path)` 与 `term.hasRunningInRepo(wt.path)`；默认非强制移除；若有未提交/未跟踪改动或首次移除报错，展示摘要并允许显式勾选「强制移除（`--force`）」；若非 Detached HEAD 且 `!summary.isProtectedBranch`，提供「同时删除对应本地分支（`<branch>`）」勾选（默认不勾）；若勾选且 `!summary.branchMerged`，展示二次警示并需显式确认强制删分支（`forceDeleteBranch: true`）。确认后：若终端运行中先调 `term.closeRepoSessions(wt.path)`，再调 `api.removeWorktree(...)`，成功后调用 `ws.handleWorktreeRemoved(mainRepoPath, wt.path)`。

- [ ] **Step 3: 运行前端类型检查确认两个组件编译无误**

Run: `cd frontend && pnpm build`  
Expected: PASS（`vue-tsc --noEmit && vite build` 无错误）。

---

### Task 6: `TopRepoTabs.vue` 归并下拉切换器与 `App.vue` 整组关闭联动

**Files:**
- Modify: `frontend/src/components/TopRepoTabs.vue`
- Modify: `frontend/src/App.vue`

**Interfaces:**
- Consumes: Task 4 `useWorkspaceStore` 归并 getters/actions、Task 5 `CreateWorktreeModal` & `ManageWorktreesModal`、现有 `useTerminalStore`。
- Produces:
  - `TopRepoTabs.vue` emits 新增：`openCreateWorktree(mainRepoPath: string)`、`openManageWorktrees(mainRepoPath: string)`（保持既有 `openPalette`、`openClone`、`requestCloseRepo`、`toggleSettings`、`closeSettings`）。

- [ ] **Step 1: 改造 `frontend/src/components/TopRepoTabs.vue`**

- 每个顶栏标签仍遍历 `ws.openRepos`（现已只含主仓路径 / 普通文件夹路径），标题固定显示主仓目录名。
- 激活态判断：`path === ws.activeMainRepoPath`。
- 当 `!isNonGit && ws.worktreesForMainRepo(path).length >= 2` 时，标签右侧展示数量与下拉箭头（如 `3 ▾`）。
- 聚合状态点：
  - 终端运行绿点：`ws.groupWorktreePaths(path).some((p) => term.hasRunningInRepo(p))`
  - 未保存黄点：`ws.hasDirtyInGroup(path)`
  - 否则显示当前激活 worktree 的 `changes.length`（若 >0），悬停 `title` 汇总整组各 worktree 分支与状态。
- 点击行为：未激活标签调用 `ws.switchRepo(path)` + `emit('closeSettings')`；已激活且 `worktrees.length >= 2` 的标签 toggle Worktree 下拉菜单。
- 下拉菜单使用 `<Teleport to="body">` + `fixed` 定位（按按钮 `getBoundingClientRect()` 计算，防止右侧溢出屏幕），支持点击外部与 `Esc` 关闭；展示全部真实 worktree（主仓标识、分支名/Detached HEAD、绿点、未保存黄点、改动数、锁定/失效标签、路径副标题）+ 底部 `+ 新建 Worktree...` 与 `管理 / 清理...`；点击失效行提示并打开管理弹窗。
- 右键任意 Git 仓库标签（含单 worktree）通过 `<Teleport to="body">` 弹出紧凑菜单：`新建 Worktree...`、`管理 / 清理 Worktrees...`、`关闭该工程标签`。

- [ ] **Step 2: 在 `frontend/src/App.vue` 接入弹窗与整组关闭确认**

- 引入并挂载 `CreateWorktreeModal` 与 `ManageWorktreesModal`，维护响应式开关状态与初始参数（`mainRepoPath`、`initialMode`、`initialBranch`、`initialStartPoint`）。
- 改造 `requestCloseRepo(mainRepoPath)`：遍历 `ws.groupWorktreePaths(mainRepoPath)` 检查未保存代码缓冲与运行中终端；若全无则直接关闭整组（逐个 `term.closeRepoSessions` + `ws.closeRepoGroup`）；若任一存在则调用 `buildCloseGroupSummary` 在 `ConfirmDialog` 中列出受影响的 worktree 明细，确认后关闭整组全部终端会话与标签。
- 透传 `TopRepoTabs`、`MainToolbar`、`LeftSidebar` 触发的 `openCreateWorktree` 与 `openManageWorktrees` 事件：统一支持载荷 `{ mainRepoPath: string; initialMode?: 'new-branch' | 'existing-local' | 'remote-tracking'; initialBranch?: string; initialStartPoint?: string }`（`TopRepoTabs` / `MainToolbar` 仅传 `mainRepoPath` 即可，默认 `new-branch`）。
- 保留 `App.vue` 内已有的未提交变更。

- [ ] **Step 3: 运行前端测试与构建**

Run: `cd frontend && pnpm test && pnpm build`  
Expected: PASS。

---

### Task 7: 轻联动（`MainToolbar` / `LeftSidebar` / `QuickSwitchModal`）与全量验证

**Files:**
- Modify: `frontend/src/components/MainToolbar.vue`
- Modify: `frontend/src/components/LeftSidebar.vue`
- Modify: `frontend/src/components/QuickSwitchModal.vue`

**Interfaces:**
- Consumes: Task 4 `ws.worktreeForBranch` / `ws.worktreeForRemoteBranch` / `ws.switchWorktree` / `ws.worktreesForMainRepo` / `ws.activeMainRepoPath`、Task 6 `App.vue` 的 `openCreateWorktree` 监听。

- [ ] **Step 1: 改造 `frontend/src/components/MainToolbar.vue`**

- 分支下拉顶部 `+ 新建分支` 旁增加轻入口 `+ 新建 Worktree`（emit `openCreateWorktree`）。
- 本地分支行若 `const wt = ws.worktreeForBranch(br.name, true)` 命中：右侧展示紧凑徽标（如 `⎇ 已开`，tooltip 含目录路径），点击改为调用 `ws.switchWorktree(ws.activeMainRepoPath, wt.path)` 并弹出轻提示 `已切换到分支 ${br.name} 所在的 Worktree`。

- [ ] **Step 2: 改造 `frontend/src/components/LeftSidebar.vue`**

- 本地分支行：若 `ws.worktreeForBranch(b.name, true)` 命中，显示紧凑占用徽标；双击改为跳转对应 worktree；右键菜单替换为「跳转到所在 Worktree」，禁用直接切分支/删分支（避免触发报错），并新增「基于此分支新建 Worktree...」（emit `openCreateWorktree` 传 `{ mainRepoPath: ws.activeMainRepoPath, initialMode: 'new-branch', initialStartPoint: b.name }`）。
- 远端分支行：若 `ws.worktreeForRemoteBranch(rb.name)` 命中，显示紧凑占用徽标；双击与右键「检出为本地分支」改为跳转到对应 worktree；右键菜单新增「基于此分支新建 Worktree...」（emit `openCreateWorktree` 传 `{ mainRepoPath: ws.activeMainRepoPath, initialMode: 'remote-tracking', initialStartPoint: rb.name }`）。
- 保留 `LeftSidebar.vue` 内已有的未提交变更；不新增 `WORKTREES` 分区。

- [ ] **Step 3: 改造 `frontend/src/components/QuickSwitchModal.vue`**

- 为所有已打开主仓组补充其他 worktree 条目（badge: `Worktree`，副标题: `<主仓名> · <formatWorktreeLabel(wt)> · <wt.path>`，执行 `ws.switchWorktree(mp, wt.path)`）。
- 当前仓库的 `切分支` 条目：若目标分支已被其他 worktree 占用，badge 改为 `跳转 WT` 并执行 `ws.switchWorktree`，不再直接调 `checkoutBranch`。

- [ ] **Step 4: 全量回归验证（Go + 前端单测 + 类型构建）**

Run: `go test ./... && (cd frontend && pnpm test && pnpm build)`  
Expected: 全部 PASS，无 TS 类型错误或构建错误。

- [ ] **Step 5: 检查 `git status` 并汇报结果**

Run: `git status -s`  
Expected: 仅包含本功能相关改动及事先已存在的无关未提交变更；未误修改无关逻辑。

---

## Self-Review Check

1. **Spec coverage**：§5.1（Task 4、6）、§5.2（Task 1、5）、§5.3（Task 1、2、5）、§5.4（Task 1、4、5）、§5.5（Task 1、7）、§6.1–6.4（Task 1–4）、§7（Task 1、3、4、5）。全部覆盖。
2. **Type consistency**：`WorktreeInfo`、`WorktreeCreateRequest`、`WorktreeCreateResult`、`WorktreeRemoveRequest`、`WorktreeStatusSummary`、`WorktreePrefs`、`ActiveWorktreeByMainRepo`、`MainRepoPath`、`worktree_branch_in_use`、`switchWorktree`、`closeRepoGroup`、`handleWorktreeRemoved`、`worktreeForBranch`、`worktreeForRemoteBranch` 在 Go / TS / Vue 各任务间完全一致。
3. **Review Focus**：5 项边界场景均已映射到对应任务的测试断言中。
4. **Proportion**：计划仅包含接口签名、边界值、测试断言与命令，未冗长粘贴实现函数体。
