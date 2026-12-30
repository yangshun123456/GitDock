# GitDock Git Worktree（方案 C）设计文档

> 日期：2026-12-30  
> 状态：待审阅确认

## 1. 目的与背景

GitDock 是基于 Go + Wails v2 + Vue 3 的单窗口多工程可视化 Git 工作台。现有架构中，代码编辑缓冲、未保存草稿、提交草稿、文件树与保活 PTY 终端均已按 `repoPath` 完全隔离，`internal/git/snapshot.go` 中的 `hasDotGitInAncestors` 也已支持识别 `.git` worktree 文件。

但当前用户无法在应用内创建、查看、切换或清理 Git worktree；若手动通过 `openRepo` 打开 worktree 目录，顶栏 `TopRepoTabs` 会将其视为完全无关的平铺工程标签，且分支下拉、删除分支与 `⌘+P` 无法感知分支是否已被其他 worktree 检出。

本设计在**零额外纵向高度**的前提下，为 GitDock 增加完整的 Git worktree 切换、创建、管理与轻联动能力。

## 2. 目标、非目标与反目标

### 目标
- **零额外高度的顶栏归并**：同一仓库的所有 worktree 归并至同一个顶栏主仓标签下，通过标签下拉切换器快速切换，避免顶栏拥挤。
- **完整隔离的并行开发体验**：每个 worktree 切换后继续保持各自独立的代码标签、未保存编辑缓冲、提交草稿、文件树与真实 PTY 终端保活进程。
- **可感知的分支互斥联动**：在工具栏分支下拉、左侧本地分支列表中标注已被其他 worktree 占用的分支，点击跳转而非报错，并支持在 `⌘+P` 快切面板中搜索切换 worktree。
- **安全可控的生命周期管理**：覆盖新建（新分支 / 已有本地分支 / 远端追踪分支）、可选环境带入（`.env*` 复制 / 永不提交清单继承）、锁定/解锁、外部打开、清理失效记录（`prune`）及安全移除/强制移除（含可选删除本地分支）。

### 非目标
- 不实现 Wails 多系统原生窗口（项目使用 Wails v2 单主窗口结构）。
- 不在左侧 Git 栏新增 `WORKTREES` 折叠分区（用户已明确选择轻联动方案，管理操作集中于顶栏下拉与弹窗）。
- 不支持分离头指针（Detached HEAD）新建模式，也不内置创建后自动执行 `pnpm install` 等钩子命令。
- 不支持 `bare` 裸仓库 + 关联 worktree 的布局（用户已确认；遇到 `bare` 主仓时返回明确中文提示，仅处理常规工作树主仓）。
- 不实现强制移除前自动 `stash` 的机制。
- 不改动现有全局共用的 `leftTab`、面板宽度/折叠状态与 `fileClipboard` 语义。

### 反目标
- **把多个 worktree 平铺成顶栏标签**：顶栏已常开 6+ 个工程时会导致横向滚动且主副难辨。
- **静默破坏未保存改动或运行中进程**：关闭主仓标签或删除 worktree 时，不得无提示丢弃未保存代码缓冲、未提交改动或强杀运行中终端。
- **下拉菜单被 `overflow-x-auto` 裁切**：`TopRepoTabs` 存在横向滚动容器，菜单必须脱离其裁剪上下文渲染。

## 3. 关键约束

- **Wails v2 单主窗口**：`main.go` 通过 `wails.Run(opts)` 运行单窗口应用。
- **Git 机制约束**：同一仓库的所有 worktree 共享对象库、分支、标签、`stash` 和远端配置；同一本地分支不能同时被两个 worktree 检出；主工作树（main worktree）不可通过 `git worktree remove` 删除。
- **现有隔离模型**：`frontend/src/stores/workspace.ts` 中 `repoTabs[repoPath]`、`frontend/src/stores/terminal.ts` 中 `sessionsForRepo / activeByRepo / runningRepos`、`internal/terminal/manager.go` 中 PTY 启动目录 `cwd` 均按 `repoPath` 隔离。
- **现有可复用能力**：`app.go` 已提供 `RevealInFileManager(repoPath, relPath)`、`OpenExternalTerminal(repoPath)`、`CloseRepoTerminals(repoPath)`、`ListRunningRepos()`、`PickRepoDirectory()`；`internal/git/ops.go` 已有 `RunGit` 与 `OpResult` / `classifyGitError` 规范。
- **路径跨平台规范化**：macOS/Windows 路径比较（归并主仓、匹配激活项、判断分支占用）需统一清洗末尾分隔符并通过 `filepath.Clean`（在后端必要时解析符号链接或统一斜杠）避免重复条目。

## 4. 方案对比与选型 (Approaches)

- **方案 A：顶栏平铺新标签 + 徽标**（未选）
  - 优点：实现最简单，单次点击切换。
  - 缺点：实际使用中顶栏常开 6+ 个工程，增加多个 worktree 后迅速溢出并横向滚动，主仓与副本难以区分。
- **方案 B：顶栏一仓一标签 + 按需展开 Worktree 子标签条**（未选）
  - 优点：≥2 个 worktree 时可一眼看全同仓各 worktree 绿点与改动数。
  - 缺点：会额外占用约 28px 纵向高度；用户明确改选零额外高度方案。
- **方案 C：顶栏一仓一标签 + 标签下拉切换器**（**已选**）
  - 优点：零额外纵向高度，顶栏清爽不爆满，主副归属清晰；管理操作收口于下拉底部与弹窗，配合轻联动减少界面负担。
  - 缺点：切换同仓 worktree 需两次点击（先点当前激活标签展开，再选目标），无法同时平铺看到多个 worktree 的绿点明细。

## 5. 交互与功能设计

### 5.1 顶栏主仓标签与下拉切换器（`TopRepoTabs.vue`）
- **归并规则**：
  - 顶栏每个标签代表一个**仓库组（主仓）**，标签标题固定显示主仓目录名，不随切换 worktree 跳变宽度。
  - 普通文件夹（`notGitRepo`）或只有 1 个 worktree 的 Git 仓库，标签外观与现有保持一致，不显示数量和箭头。
  - 当该仓库检测到 **≥2 个 worktree** 时，标签右侧额外显示 worktree 总数与下拉箭头（例如：`agent-gateway 3 ▾`）。
- **交互触发**：
  - 点击**未激活**的仓库标签：切换到该仓库组上次激活的 worktree（若未记录则为主仓）。
  - 点击**已激活**且 worktree 数 **≥2** 的仓库标签：展开 / 收起 Worktree 下拉切换器（使用 `<Teleport to="body">` + `fixed` 定位，防止被顶栏 `overflow-x-auto` 裁切；点击外部或 `Esc` 关闭）。
  - **右键**任意 Git 仓库标签（含单 worktree 仓库）：弹出紧凑菜单，提供「新建 Worktree...」「管理 / 清理 Worktrees...」「关闭该工程标签」。
- **下拉菜单内容**：
  - 顶部列表展示 `git worktree list --porcelain` 返回的全部真实 worktree（主仓置顶，其余按路径或分支稳定排序），每行包含：
    - 激活勾选 / 主仓标识（`主`）
    - 分支名（若为 Detached HEAD 显示短 hash + `分离头指针`）
    - 终端运行绿点（实时关联 `terminal.runningRepos`）
    - 状态提示：未保存代码黄点、工作区改动数（若该 worktree 已加载 snapshot 则实时展示，未加载可按需或后台轻量获取/不阻塞展开）、锁定图标（`已锁定`）、目录失效警告（`目录缺失` / `prunable`）
    - 目录路径副标题（超长省略，悬停 tooltip 显示完整路径）
  - 底部固定操作区：
    - `+ 新建 Worktree...`
    - `管理 / 清理...`
  - 点击失效（`prunable`）行不切换进入空目录，而是提示打开「管理 / 清理」弹窗执行清理。
- **组状态聚合与关闭 `×`**：
  - 顶栏标签终端绿点：整组任意 worktree 存在于 `runningRepos` 即亮起。
  - 顶栏标签未保存黄点：整组任意 worktree 有未保存代码缓冲（`dirtyFiles` 非空）即显示。
  - 顶栏标签改动数徽标：无未保存黄点时显示当前激活 worktree 的改动数，悬停 `title` 列出整组各 worktree 路径与状态摘要。
  - 点击关闭 `×`：检查整组**所有** worktree 是否存在未保存代码缓冲或运行中终端；若任一存在，弹窗列出受影响的 worktree 并提供确认关闭整组（关闭后同步释放整组终端会话并从 `openRepos` 移除）。
- **外部打开与重启持久化**：
  - 通过 `openRepo`（文件选择器、`⌘+P`、扫描导入或上次状态恢复）打开任意**从属 worktree 目录**时，后端 `ResolveWorkspaceDir` 或前端归并逻辑自动解析其主仓路径 `mainRepoPath`：顶栏只保留一个主仓标签，并自动切换激活该 worktree。
  - `state.AppState` 持久化时，顶栏主仓标签列表与每个主仓上次选中的 worktree 路径均保持一致，重启后不平铺分裂。

### 5.2 新建 Worktree 弹窗（`CreateWorktreeModal.vue`）
- **入口**：顶栏下拉底部 `+ 新建 Worktree...`、顶栏标签右键、管理弹窗内新建按钮、`MainToolbar` 分支下拉 `+ 新建分支` 旁/右键菜单，以及左侧本地分支 / 远端分支右键「基于此分支新建 Worktree...」。
- **创建模式**（单选切换）：
  1. **新建分支**：输入新分支名 + 选择基准起点（默认当前 `HEAD` / 当前分支，可从本地分支、远端分支、标签中选择）。
  2. **检出已有分支**：下拉选择**未被任何 worktree 占用**的本地分支或远端分支；选择远端分支（如 `origin/feat-x`）时自动按同名创建本地追踪分支（若本地同名分支已存在且未占用，给出清晰提示或引导切回本地分支选择）。
- **存放路径**：
  - 默认自动生成主仓同级路径：`<主仓父目录>/<主仓名>.worktrees/<分支名将 / 替换为 ->`。
  - 支持直接编辑输入框，或点击「浏览...」调用目录选择器选择父目录/目标目录。
  - 实时校验分支名合法性与目标目录是否已存在/非空，存在冲突时给出中文错误提示并禁用提交。
- **可选环境带入**（默认均不勾选，通过 `state.AppState` 记忆用户上次勾选状态）：
  - `复制主仓 .env* 文件`：复制主仓根目录下的 `.env` 及 `.env.*` 常规文件（跳过目录、符号链接与超大文件，例如 >1MB；若目标已存在则不覆盖），并在结果提示中反馈实际复制文件数。
  - `继承主仓永不提交清单`：将主仓当前的 `neverCommitFiles[mainRepoPath]` 复制到新建 worktree 对应的 `neverCommitFiles[newWorktreePath]`（去重合并）。
- **创建后行为**：成功创建后自动刷新当前仓库组 worktree 列表与快照，并切换到新建的 worktree（保持当前视图或切至 Git/代码视图由实现保持自然连续，默认维持当前主仓激活视图）。

### 5.3 管理 / 清理 Worktree 弹窗（`ManageWorktreesModal.vue`）
- **入口**：顶栏下拉底部 `管理 / 清理...`、顶栏标签右键、`⌘+P` 可选快捷操作。
- **列表与状态展示**：表格/卡片展示全部真实 worktree（含失效 `prunable` 记录）：
  - 主仓标识 / 分支名（或 Detached HEAD）/ 完整路径 / 锁定状态及锁定原因 / 失效警告 / 当前改动数 / 终端运行状态。
- **单行操作**：
  - **切换**：激活该 worktree 并关闭弹窗（失效项禁用）。
  - **在文件管理器打开**：复用现有 `RevealInFileManager(wt.path, "")`（失效项禁用）。
  - **在外部终端打开**：复用现有 `OpenExternalTerminal(wt.path)`（失效项禁用）。
  - **锁定 / 解锁**：`git worktree lock [--reason <text>] <path>` / `git worktree unlock <path>`；锁定弹出简短输入支持填写可选原因（主仓不可锁定/解锁或由 Git 报错透传）。
  - **移除**：主仓禁用；锁定项提示须先解锁；非主仓打开移除确认流程（见 5.4）。
- **全局操作**：
  - **+ 新建 Worktree...**：跳转到 `CreateWorktreeModal`。
  - **清理失效记录（Prune）**：执行 `git worktree prune`，仅清理磁盘目录已不存在的失效 Git 元数据，并在按钮旁或结果横幅中反馈清理结果（若有 `prunable` 条目可高亮提示）。
  - **刷新**：重新拉取 `git worktree list --porcelain` 与状态。

### 5.4 删除（移除）Worktree 安全流程
- 点击移除某从属 worktree 时：
  1. 若 `locked === true`：阻止移除，提示「该 Worktree 已被锁定，请先解锁后再移除」。
  2. 检查该 worktree 是否存在**未提交/未跟踪改动**、**未保存的代码编辑缓冲**、以及**运行中的终端会话**，并在确认弹窗中逐项展示清晰摘要。
  3. 默认执行非强制 `git worktree remove <path>`；若检测到存在未提交/未跟踪改动（或首次 `remove` 因脏工作区失败），展示改动摘要并提供显式勾选框「强制移除（`--force`，将丢弃未提交和未跟踪文件）」。
  4. 提供可选勾选框「同时删除对应本地分支（`<branch>`）」（**默认不勾选**；若分支为 Detached HEAD 或受保护分支则不展示/禁用。*设计决策*：受保护分支定义为 `main`、`master`、`origin/HEAD` 指向的默认分支以及主仓当前正检出的分支；`BranchMerged` 统一以主仓 `HEAD` 为基准执行 `git merge-base --is-ancestor <branch> HEAD`，与随后的 `git branch -d` 语义一致，未合并时弹窗二次警示并走 `-D`）。
  5. 确认后：
     - 若该 worktree 有运行中终端，先调用 `CloseRepoTerminals(wt.path)` 关闭并清理前端 `terminal` 会话。
     - 执行 `git worktree remove [--force] <path>`。
     - 若成功且用户勾选删除本地分支，再在主仓执行 `git branch -d`（或二次确认后的 `-D`）。
     - 清理 `repoTabs[wt.path]`、更新 `neverCommitFiles`（可选移除已删路径条目或保留，建议保留以防误删或随用户决策；由实现者在确认无副作用下决定清理内存 `repoTabs` 即可）。
     - 若被删的是当前激活的 worktree，自动切换回该组的主仓 `mainRepoPath` 并刷新。

### 5.5 轻联动设计
- **`MainToolbar.vue` 分支下拉**：
  - 本地分支列表中，若某分支已被**其他** worktree 检出，在右侧展示紧凑徽标（如 `已开` 或 `⎇` + 目录简名提示）。
  - 点击该分支不再调用 `checkoutBranch`，而是直接切换到对应的 worktree（同时刷新提示「已切换到该分支所在的 Worktree」）。
  - 菜单顶部「+ 新建分支」旁可加轻入口「+ 新建 Worktree」。
- **`LeftSidebar.vue` 本地与远端分支**：
  - 本地分支行若被其他 worktree 检出，显示紧凑占用徽标，双击/右键菜单项变为「跳转到所在 Worktree」（保留复制名称、合并、变基、删除分支禁用的提示，避免直接操作报错）。
  - *设计决策*：远端分支行（双击与右键「检出为本地分支」）若对应同名本地分支已被其他 worktree 占用，同样展示占用徽标并直接跳转到所在 worktree，防止触发 `CheckoutRemoteBranch` 的互斥报错。
  - 本地分支与远端分支右键菜单增加「基于此分支新建 Worktree...」。
- **`internal/git/ops.go` 报错分类补齐**：
  - *设计决策*：`classifyGitError` 增加对 `already checked out at` / `already used by worktree at` 的识别，返回 `worktree_branch_in_use` 错误码与清晰中文提示，兜底命令行或竞态场景。
- **`QuickSwitchModal.vue`（`⌘+P` / `Ctrl+P`）**：
  - 展示已打开仓库组下的**其他 worktree**（带 `Worktree` 徽标，副标题显示 `<主仓名> · <分支名> · <路径>`），选中后切换至对应主仓标签并激活该 worktree。
  - 原先的「切分支」条目若目标分支已被其他 worktree 占用，改为显示 `跳转 WT` 并执行切换，避免触发 Git 互斥错误。

## 6. 数据模型与前后端接口

### 6.1 Go 后端（`internal/git/worktree.go` 与 `internal/git/types.go`）
新增结构体：
- `WorktreeInfo`：
  - `Path string`（规范化绝对路径）
  - `Head string`（提交哈希）
  - `Branch string`（短分支名，Detached HEAD 为空）
  - `BranchRef string`（完整引用如 `refs/heads/feat-a`）
  - `IsMain bool`（`git worktree list --porcelain` 首条即主工作树）
  - `IsCurrent bool`（是否等于传入的 `repoPath`）
  - `IsDetached bool`
  - `IsLocked bool`
  - `LockReason string`
  - `IsPrunable bool`
  - `PruneReason string`
- `WorktreeCreateRequest`：
  - `RepoPath string`（组内任意 worktree 或主仓路径）
  - `TargetPath string`
  - `Mode string`（`new-branch` | `existing-local` | `remote-tracking`）
  - `BranchName string`（新分支名，或目标本地分支名）
  - `StartPoint string`（`new-branch` 的起点，或 `remote-tracking` 的远端引用如 `origin/feat`）
  - `CopyEnvFiles bool`
- `WorktreeCreateResult`：
  - `Result OpResult`
  - `Path string`
  - `Branch string`
  - `CopiedEnvFiles []string`
- `WorktreeRemoveRequest`：
  - `MainRepoPath string`
  - `TargetPath string`
  - `Force bool`
  - `DeleteBranch bool`
  - `ForceDeleteBranch bool`
- `WorktreeStatusSummary`（用于移除前预检，避免用户盲目强制删除）：
  - `Exists bool`
  - `ChangeCount int`
  - `UntrackedCount int`
  - `BranchMerged bool`（相对于主仓 `HEAD` 执行 `git merge-base --is-ancestor <branch> HEAD` 的结果，与主仓执行 `git branch -d` 语义一致）
  - `Branch string`
- `RepoSnapshot` 扩展字段：
  - `MainRepoPath string`（所属主仓规范化根路径）
  - `Worktrees []WorktreeInfo`（并发与其它快照信息一同通过 `git worktree list --porcelain` 获取；非 Git 目录为空切片）

`internal/git/worktree.go` 职责：
- `ListWorktrees(ctx, repoPath) ([]WorktreeInfo, string, error)`：解析 `git worktree list --porcelain`，稳定判定 `MainRepoPath`（首条条目路径；若检测到 `bare` 标记则返回明确中文错误提示不支持 bare 布局，并做好路径清洗）。
- `CreateWorktree(ctx, req WorktreeCreateRequest) WorktreeCreateResult`：校验参数与目标目录、执行对应 `git worktree add` 变体、按需复制主仓根目录 `.env*` 文件。
- `InspectWorktreeRemoval(ctx, mainRepoPath, targetPath) (WorktreeStatusSummary, error)`：检测改动数/未跟踪数与分支是否已合并。
- `RemoveWorktree(ctx, req WorktreeRemoveRequest) OpResult`：执行 `git worktree remove [--force]` 与可选分支删除（`branch -d` / `-D`），并复用 `classifyGitError` 与中文提示。
- `LockWorktree(ctx, repoPath, targetPath, reason string) OpResult` / `UnlockWorktree(ctx, repoPath, targetPath string) OpResult`
- `PruneWorktrees(ctx, repoPath string) OpResult`

### 6.2 Wails 导出方法（`app.go`）
- `ListWorktrees(repoPath string) ([]git.WorktreeInfo, error)`
- `CreateWorktree(req git.WorktreeCreateRequest) git.WorktreeCreateResult`
- `InspectWorktreeRemoval(mainRepoPath, targetPath string) (git.WorktreeStatusSummary, error)`
- `RemoveWorktree(req git.WorktreeRemoveRequest) git.OpResult`
- `LockWorktree(repoPath, targetPath, reason string) git.OpResult`
- `UnlockWorktree(repoPath, targetPath string) git.OpResult`
- `PruneWorktrees(repoPath string) git.OpResult`
- `PickWorktreeParentDirectory(defaultDir string) (string, error)`（或复用/扩展目录选择框）
- 扩展 `ResolveWorkspaceDir` 或复用 `ListWorktrees`：让打开任意从属 worktree 时返回 `MainRepoPath` 供前端自动归并。

### 6.3 持久化状态（`internal/state/store.go`）
在 `AppState` 中增加轻量可选字段（向后兼容旧 `state.json`）：
- `ActiveWorktreeByMainRepo map[string]string`（记录每个主仓上次激活的 worktree 路径）
- `WorktreePrefs struct { CopyEnvFiles bool; InheritNeverCommit bool }`（记住新建弹窗的勾选偏好，默认均 `false`）

### 6.4 前端状态归并（`frontend/src/stores/workspace.ts`）
- 保持 `openRepos` 只存**主仓路径（`mainRepoPath`）**（普通文件夹仍存自身路径），保持 `activeRepoPath` 存**当前实际激活的 worktree `repoPath`**（单 worktree 时两者相等）。
- 这样**所有现有按 `activeRepoPath` / `repoTabs[repoPath]` 工作的代码编辑、文件树、Git 操作、终端保活代码几乎零改动即可自然隔离**。
- 新增清晰辅助 getter / action：
  - `repoGroups` / `activeMainRepoPath`
  - `worktreesForMainRepo(mainRepoPath)`
  - `worktreeForBranch(mainRepoPath, branchName)`（供分支下拉、左侧栏、`⌘+P` 判断占用）
  - `switchWorktree(mainRepoPath, targetPath)`（切换 `activeRepoPath`、更新 `activeWorktreeByMainRepo`、懒加载 snapshot 与同步 `leftTab`）
  - `hasRunningInGroup(mainRepoPath)` / `hasDirtyInGroup(mainRepoPath)` / `closeRepoGroup(mainRepoPath)`

> **关键设计优点**：通过「`openRepos` 存 `mainRepoPath`，`activeRepoPath` 存实际 `worktreePath`」这一层薄抽象，现有 `FileDiffEditor`、`RightCommitPanel`、`TerminalDrawer`、`LeftSidebar` 文件树等全部继续读写 `activeRepoPath` 与 `activeTab`，天然隔离且改动面极小。

## 7. 边界情况与错误处理

- **目录已存在或非空**：新建前后端均校验；若目录已存在且非空，拦截并给出中文提示。
- **分支名含 `/`**：默认路径自动把 `/` 转换为 `-`，并防止产生路径穿越（如 `..`）。
- **`.env*` 复制安全**：仅匹配主仓根目录下的 `.env` 及 `.env.*` 常规文件（忽略目录、符号链接与 >1MB 文件）；目标目录已有同名文件时跳过且不覆盖；单文件复制失败不影响已完成创建的 worktree，只在通知中提示。
- **旧 `state.json` 与现有入口衔接**：
  - 启动恢复 `loadState` 时，对每个已打开路径调用解析归并去重：把从属 worktree 归并回其 `mainRepoPath`，并将其写入该主仓的 `activeWorktreeByMainRepo`（原 `workspace.ts:446` 的 `validRepos.includes(saved.activeRepo)` 校验需同步调整为按主仓组与 `activeWorktreeByMainRepo` 恢复）。
  - `openExternalLocation`（`workspace.ts:1365, 1401`）需同时匹配各已打开仓库组内的全部 worktree 路径，而非仅扫描 `this.openRepos`（仅含主仓路径）。
- **`bare` 主仓拒绝策略**：若 `git worktree list --porcelain` 首条标记为 `bare`，后端明确返回中文提示「暂不支持 bare 裸仓库 Worktree 布局」，避免误走 `parseStatus` 或 `.env*` 复制。
- **外部终端/命令行删掉或移动了某个 worktree**：刷新快照时 `git worktree list --porcelain` 会将其标记为 `prunable`；下拉中提示「目录缺失」，可在管理弹窗一键「清理失效记录」。
- **路径大小写与分隔符**：前后端统一规范化路径比较辅助函数（Windows 兼容反斜杠与盘符，macOS 兼容符号链接如 `/var` vs `/private/var` 的 `EvalSymlinks` 兜底）。
- **删除当前激活 worktree**：成功移除后自动 `switchWorktree(mainRepoPath, mainRepoPath)`；若同时关闭了运行中终端，前端 `terminal.ts` 同步清理对应 `sessionId` 与 `outputListeners`。
- **未提交改动与 `git status`**：当前仓库存在其他未提交变更，设计文档与后续实现需注意与已有改动隔离。

## 8. 留给实现者的细节

- `TopRepoTabs.vue` 下拉浮层的具体 Tailwind 视觉尺寸、阴影与键盘导航细节（复用现有 `--gk-*` CSS 变量以同时适配深浅主题）。
- `CreateWorktreeModal.vue` 与 `ManageWorktreesModal.vue` 的内部表单布局、加载态与动画（对齐现有 `CloneRepoModal.vue` / `ActionPreviewDialog.vue` 视觉风格）。
- 切换 worktree 或展开下拉时，非当前激活 worktree 的 `changeCount` 是否按需轻量并发拉取还是仅显示已加载 `repoTabs` 中的缓存值（若拉取需控制并发且不阻塞菜单展开）。
- `git worktree` 测试组织（Go 侧复用 `t.TempDir()` + `initTestRepo` 覆盖 `list` / `add` / `remove` / `force` / `lock` / `unlock` / `prune` / `.env*` 复制 / 分支互斥错误；前端 `vitest` 覆盖组归并、关闭确认汇总、分支占用跳转与路径生成工具函数）。
- Wails Go-TS 绑定（`frontend/wailsjs/go/models.ts` 与 `frontend/src/api/wails.ts`）按项目现有规范同步更新。
