# Git Blame 标注、选区历史与文件 Git 历史 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 GitDock 编辑器与工程文件树补齐行号列 Git Blame 标注、代码框选区域 Git 历史与文件 Git 历史记录弹窗，并打包替换本机 `/Applications/GitDock.app`。

**Architecture:** 后端在 `internal/git/history.go` 实现 `GetFileBlame`（`git blame --porcelain --contents -`）、`GetFileHistory`（`git log --follow --name-status`）与 `GetLineRangeHistory`（`git log -L`）并通过 Wails 绑定暴露；前端通过 CodeMirror 6 自定义 `gutter` 扩展（`cmGitBlame.ts`）呈现 Blame 列，在 `FileDiffEditor.vue` 中接入行号列与正文右键菜单，在 `LeftSidebar.vue` 与文件标签栏增加「Git 历史记录」入口，由统一分栏弹窗 `GitHistoryModal.vue` 承载两类历史查询与 Diff 查看。

**Tech Stack:** Go (`internal/git`), Wails v2, Vue 3 + TypeScript + Pinia, CodeMirror 6 (`@codemirror/view`, `@codemirror/state`), Vitest.

**Spec:** `docs/superpowers/specs/2026-12-22-git-blame-and-history-design.md`

## Global Constraints

- 所有界面文案与错误提示使用简体中文。
- 复用现有 CSS 变量（`--gk-*`）与弹窗/右键菜单风格，兼顾深浅色主题。
- 外部预览文件（`isExternalFileKey(fp)`）不提供 Git Blame / Git 历史菜单。
- 完成后需通过全部 Go/前端测试与构建，打包并替换 `/Applications/GitDock.app` 且清理 quarantine 属性。

## Review Focus

- **未保存缓冲区行号对齐**：文件有未保存编辑时，`GetFileBlame` 通过 stdin `--contents -` 传入最新文本，未提交行标记 `IsUncommitted=true`。
- **连续同提交 Blame 行**：`git blame --porcelain` 仅在首次出现某 commit hash 时输出作者/时间/主题，后续行必须继承缓存元数据且正常显示。
- **文件重命名历史追踪**：`GetFileHistory` 使用 `--follow --name-status`，历史提交使用该提交时的路径（`FilePath`）查看 Diff，且 `Status=R` 记录 `OldPath`。
- **未跟踪文件与选区越界**：未纳入 Git 的文件或选区超出 `HEAD` 行数时，返回可读中文提示而非原始 fatal 报错。
- **浏览器默认右键覆盖**：编辑器正文自定义右键菜单保留复制/剪切/粘贴/全选，且框选末行偏移恰好落在行首（列 0）时不误把下一行计入选区行范围。

---

### Task 1: 后端 `internal/git` Blame、文件历史与行范围历史

**Files:**
- Modify: `internal/git/runner.go`
- Modify: `internal/git/types.go`
- Modify: `internal/git/diff.go`
- Create: `internal/git/history.go`
- Create: `internal/git/history_test.go`

**Interfaces:**
- Produces:
  - `RunGitWithStdin(ctx context.Context, repoPath string, stdin string, args ...string) (string, string, int, error)`
  - `GetFileBlame(ctx context.Context, repoPath, filePath, unsavedContent string, hasUnsaved bool) ([]BlameLine, error)`
  - `GetFileHistory(ctx context.Context, repoPath, filePath string, limit, skip int) (FileHistoryResult, error)`
  - `GetLineRangeHistory(ctx context.Context, repoPath, filePath string, startLine, endLine, limit, skip int) (FileHistoryResult, error)`

- [ ] **Step 1:** 在 `internal/git/history_test.go` 编写失败测试，覆盖多提交 Blame（含未保存内容 `--contents -` 与同 commit 连续行）、文件重命名 `--follow` 历史与分页、`git log -L` 选区历史及未跟踪/越界错误处理。
- [ ] **Step 2:** 运行 `go test ./internal/git/... -run "TestGetFileBlame|TestGetFileHistory|TestGetLineRangeHistory"` 确认测试失败。
- [ ] **Step 3:** 在 `runner.go` 新增 `RunGitWithStdin`，在 `types.go` 定义 `BlameLine`、`FileHistoryEntry`、`FileHistoryResult`，在 `history.go` 实现解析与查询逻辑；并在 `diff.go` 中确保 `commit` 模式传递 `-M` 支持重命名 Diff。
- [ ] **Step 4:** 重新运行 `go test -v ./internal/git/... -run "TestGetFileBlame|TestGetFileHistory|TestGetLineRangeHistory"` 确认全部通过。

---

### Task 2: Wails 绑定与前端 API 封装

**Files:**
- Modify: `app.go`
- Modify: `frontend/wailsjs/go/main/App.js`
- Modify: `frontend/wailsjs/go/main/App.d.ts`
- Modify: `frontend/wailsjs/go/models.ts`
- Modify: `frontend/src/api/wails.ts`

**Interfaces:**
- Consumes: Task 1 Go methods
- Produces:
  - `api.getFileBlame(repoPath, filePath, unsavedContent, hasUnsaved): Promise<BlameLine[]>`
  - `api.getFileHistory(repoPath, filePath, limit, skip): Promise<FileHistoryResult>`
  - `api.getLineRangeHistory(repoPath, filePath, startLine, endLine, limit, skip): Promise<FileHistoryResult>`

- [ ] **Step 1:** 在 `app.go` 暴露 `GetFileBlame`、`GetFileHistory`、`GetLineRangeHistory`。
- [ ] **Step 2:** 同步更新 `frontend/wailsjs/go/main/App.js`、`App.d.ts`、`models.ts` 与 `frontend/src/api/wails.ts`。

---

### Task 3: CodeMirror 6 Git Blame 扩展与选区辅助工具

**Files:**
- Create: `frontend/src/utils/gitHistoryHelpers.ts`
- Create: `frontend/src/utils/gitHistoryHelpers.spec.ts`
- Create: `frontend/src/utils/cmGitBlame.ts`

**Interfaces:**
- Produces:
  - `formatBlameDate(timestamp: number): string`
  - `resolveSelectionLineRange(docLineAt, from, to): { startLine: number; endLine: number } | null`
  - `pickBlameAccentColor(hash: string, isUncommitted: boolean): string`
  - `createGitBlameExtension(options): Extension`

- [ ] **Step 1:** 在 `gitHistoryHelpers.spec.ts` 编写失败测试，验证日期格式化、行首归属边界（末行光标在行首不把下一行算入）、作者截断与哈希色板稳定性。
- [ ] **Step 2:** 运行 `cd frontend && npx vitest run src/utils/gitHistoryHelpers.spec.ts` 确认失败。
- [ ] **Step 3:** 实现 `gitHistoryHelpers.ts` 与 `cmGitBlame.ts`（CodeMirror 6 `gutter` + `GutterMarker` + 悬停卡片/点击回调）。
- [ ] **Step 4:** 重新运行 Vitest 确认全部通过。

---

### Task 4: 统一 Git 历史记录弹窗、编辑器右键菜单与文件树集成

**Files:**
- Create: `frontend/src/components/GitHistoryModal.vue`
- Modify: `frontend/src/components/FileDiffEditor.vue`
- Modify: `frontend/src/components/LeftSidebar.vue`
- Modify: `frontend/src/App.vue`

- [ ] **Step 1:** 新建 `GitHistoryModal.vue`，支持 `mode: 'file' | 'range'`，左侧展示提交时间线与加载更多，右侧展示统一 Diff 视图、复制 Hash 与「在提交图谱中查看」按钮。
- [ ] **Step 2:** 在 `FileDiffEditor.vue` 中接入 `blameGutterCompartment`、行号列右键菜单（开关 Blame / 查看文件历史）、代码区右键菜单（查看所选区域历史 / 查看文件历史 / 开关 Blame / 复制剪切粘贴全选）、文件标签右键「Git 历史记录」，以及 Blame 点击悬浮详情卡片。
- [ ] **Step 3:** 在 `LeftSidebar.vue` 文件右键菜单（仅文件）新增「Git 历史记录」并向 `App.vue` emit `requestFileHistory`；在 `App.vue` 统一挂载 `GitHistoryModal` 并联动文件树与编辑器事件。

---

### Task 5: 全量验证、打包并替换 `/Applications/GitDock.app`

- [ ] **Step 1:** 运行 `go test ./...`、`cd frontend && npm test`、`cd frontend && npm run build`、`go build ./...`。
- [ ] **Step 2:** 使用 `wails build` 构建最新 macOS `build/bin/GitDock.app`。
- [ ] **Step 3:** 若本机正在运行旧 `GitDock` 进程则平稳退出后，用新构建的 `build/bin/GitDock.app` 替换 `/Applications/GitDock.app` 并执行 `xattr -cr /Applications/GitDock.app` 验证签包完整可用。
