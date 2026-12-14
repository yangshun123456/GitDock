# GitDock 轻量代码提示与符号跳转 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 GitDock 的 CodeMirror 6 代码编辑区添加轻量自动补全、import 路径跳转、调用处跳转定义（本文件/跨文件）、函数定义处查找引用弹窗，以及跳转高亮与前后导航历史。

**Architecture:** 采用方案 A（前端轻量静态解析 + Go 后端有界并发索引）。后端在 `internal/fs/codeintel.go` 提供路径解析、目录候选、文件导出提取和全仓符号检索 4 个 Wails API；前端通过纯函数静态分析模块 `codeIntel.ts` 结合 `tab.dirtyFiles` 处理当前缓冲区与未保存改动，经由 CodeMirror 6 扩展 `cmCodeIntel.ts` 和悬浮选择器 `SymbolPickerPopover.vue` 集成进 `FileDiffEditor.vue`。

**Tech Stack:** Go 1.23+, Wails v2, Vue 3 + Pinia, TypeScript, CodeMirror 6 (`@codemirror/autocomplete`, `@codemirror/view`, `@codemirror/state`), Vitest

**Spec:** [2026-12-11-code-intelligence-design.md](../specs/2026-12-11-code-intelligence-design.md)

## Global Constraints

- 保留现有 CodeMirror 6 编辑器架构与 `--gk-*` 暗黑/浅色主题变量，不引入外部 LSP 进程，不替换为 Monaco Editor。
- 所有 Go 后端路径解析与文件读取必须复用 `resolveSafePath` 安全边界，严禁越界访问仓库根目录之外或 `.git` 内部文件。
- 全仓扫描必须跳过 `ignoredDirs`（`.git`, `node_modules`, `dist`, `.nuxt`, `.next`, `vendor`, `target`）、隐藏目录、二进制文件及 >512KB 文件，单次扫描上限 2000 文件、返回上限 200 条。
- 所有面向用户的提示、弹窗标题和按钮文案均使用简体中文。
- 外部只读预览文件（`isCurrentExternal`）不得触发仓库扫描，优雅退化为当前文件内跳转与词法补全。

## Review Focus

- **Vue `<script setup>` 行号偏移**：在 `.vue` 文件中解析 `<script>` 块定义/导入时，行号必须对应整个 `.vue` 文件的真实行号（不能从 `<script>` 内部从 1 重算），且模板区不影响脚本导出提取（已在 Task 1 和 Task 2 测试中覆盖）。
- **带 `as` 别名的具名导入跳转**：如 `import { bestHand as calcBest } from './holdem-core.js'`，点击调用处的 `calcBest` 时应跳转到 `holdem-core.js` 中的 `bestHand` 定义，而非搜索 `calcBest`（已在 Task 2 测试中覆盖）。
- **未保存的 `dirtyFiles` 改动**：刚在内存里新增或重命名、尚未保存到磁盘的函数，必须能立刻被补全、跳转定义和查引用，且不能返回旧磁盘上的过期行号（已在 Task 2 测试中覆盖）。
- **相对路径穿越与缺失后缀/目录入口**：`import '../../outside'` 必须被后端拒绝；`import './utils'` 应依次尝试 `./utils.ts`、`./utils.js`、`./utils/index.ts` 等（已在 Task 1 测试中覆盖）。
- **多行 `import` 与同名定义/多处调用**：跨多行的 `import {\n  a,\n  b\n} from './x'` 必须能正确解析；定义处仅 1 处引用时直接跳转，多处时弹悬浮列表且支持键盘选择与 Esc 关闭（已在 Task 2 和 Task 5 中覆盖）。

---

## File Structure

- Create: `internal/fs/codeintel.go` — Go 后端路径解析、导入候选、文件导出提取与全仓并发符号检索。
- Create: `internal/fs/codeintel_test.go` — Go 后端单元测试。
- Modify: `app.go` — 暴露 4 个 Wails 绑定方法。
- Modify: `frontend/wailsjs/go/main/App.js`, `frontend/wailsjs/go/main/App.d.ts`, `frontend/wailsjs/go/models.ts` — 同步 Wails 前端绑定。
- Modify: `frontend/src/api/wails.ts` — 封装新增 4 个前端 API 类型与调用函数。
- Create: `frontend/src/utils/codeIntel.ts` — 前端静态导入/符号/位置解析器、未保存缓冲区结果合并与补全词库提取。
- Create: `frontend/src/utils/codeIntel.spec.ts` — 前端静态分析引擎单元测试。
- Modify: `frontend/src/stores/workspace.ts` — 新增代码跳转定位状态与每仓库前后导航历史栈。
- Modify: `frontend/src/stores/workspace.spec.ts` — 新增导航历史与跳转状态单元测试。
- Modify: `frontend/package.json` — 显式声明 `@codemirror/autocomplete` 依赖。
- Create: `frontend/src/utils/cmCodeIntel.ts` — CodeMirror 6 补全源、Cmd/Ctrl+悬停下划线与点击跳转、快捷键、目标行高亮反馈扩展。
- Create: `frontend/src/components/SymbolPickerPopover.vue` — 悬浮多结果定义/引用选择弹窗组件。
- Modify: `frontend/src/components/FileDiffEditor.vue` — 接入 `cmCodeIntel`、智能跳转调度、目标行定位与高亮、后退/前进按钮与 `SymbolPickerPopover`。

---

### Task 1: Go 后端代码导航与符号检索服务

**Files:**
- Create: `internal/fs/codeintel.go`
- Test: `internal/fs/codeintel_test.go`
- Modify: `app.go:335-350`
- Modify: `frontend/wailsjs/go/main/App.js`, `frontend/wailsjs/go/main/App.d.ts`, `frontend/wailsjs/go/models.ts`
- Modify: `frontend/src/api/wails.ts`

**Interfaces:**
- Consumes: `resolveSafePath`, `ignoredDirs` in `internal/fs/fs.go`
- Produces:
  - Go (`package fs`):
    - `ImportPathCandidate { Label, InsertText, RelPath string; IsDir bool }`
    - `ExportedSymbol { Name, Kind, Detail string; Line, Col int }`
    - `SymbolLocation { RelPath, Preview, Kind string; Line, Col, EndCol int }`
    - `SymbolSearchResult { Definitions, References []SymbolLocation; Truncated bool }`
    - `ResolveImportPath(repoPath, fromRelPath, specifier string) (string, error)`
    - `ListImportPathCandidates(repoPath, fromRelPath, prefix string) ([]ImportPathCandidate, error)`
    - `ExtractFileExports(repoPath, relPath string) ([]ExportedSymbol, error)`
    - `SearchCodeSymbols(repoPath, symbol, currentRelPath string) (SymbolSearchResult, error)`
  - Wails (`app.go` & `frontend/src/api/wails.ts`):
    - `resolveImportPath(repoPath, fromRelPath, specifier): Promise<string>`
    - `listImportPathCandidates(repoPath, fromRelPath, prefix): Promise<ImportPathCandidate[]>`
    - `extractFileExports(repoPath, relPath): Promise<ExportedSymbol[]>`
    - `searchCodeSymbols(repoPath, symbol, currentRelPath): Promise<SymbolSearchResult>`

- [ ] **Step 1: Write failing Go unit tests in `internal/fs/codeintel_test.go`**

Create tests asserting:
1. `TestResolveImportPath`:
   - relative direct file `./holdem-core.js` from `holdem.js` → `holdem-core.js`
   - extensionless `./utils` → `src/utils.ts`
   - directory index `./components` → `src/components/index.ts`
   - alias `@/utils` with `tsconfig.json` `paths: {"@/*": ["src/*"]}` → `src/utils.ts`
   - path traversal `../../../etc/passwd` → returns `""` or error, never escapes repo
2. `TestListImportPathCandidates`:
   - prefix `./` in `src/app.ts` lists sibling `.ts`/`.vue` files and subdirs, omits `.git`/`node_modules`
3. `TestExtractFileExports`:
   - JS/TS file with `export function bestHand(cards)`, `export const MAX = 5`, `export { helper }`, `export default class Game` → extracts all with accurate 1-based `Line`
   - Vue SFC file with `<template>` (lines 1-5) + `<script setup lang="ts">` (line 6+) exporting `export interface Props` → `Line` reflects real file line number (> 5)
   - Go file with `func ExportedFn()`, `func unexportedFn()`, `type Config struct{}` → extracts `ExportedFn` and `Config`, skips `unexportedFn`
4. `TestSearchCodeSymbols`:
   - Multi-file repo with `bestHand` defined in `holdem-core.js`, imported & called in `holdem.js`, plus a decoy copy inside `node_modules/pkg/index.js` → `Definitions` contains `holdem-core.js`, `References` contains call site in `holdem.js` (sorted with `currentRelPath` first), `node_modules` is excluded.

- [ ] **Step 2: Run Go tests to verify failure**

Run: `go test ./internal/fs -run "TestResolveImportPath|TestListImportPathCandidates|TestExtractFileExports|TestSearchCodeSymbols" -v`
Expected: FAIL with undefined functions/types.

- [ ] **Step 3: Implement `internal/fs/codeintel.go`**

Implement the 4 exported functions and types using:
- `resolveSafePath` for every path probe;
- `tsconfig.json` / `jsconfig.json` lightweight JSONC comment-stripping parser for `compilerOptions.baseUrl` and `paths`, plus default `@/` → `src/` & `frontend/src/` fallback;
- Extension probe order: exact path → `.ts`, `.tsx`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.vue`, `.css`, `.scss`, `.json`, `.html`, `.go`, `.svg`, `.md` → `/index.ts`, `/index.tsx`, `/index.js`, `/index.jsx`, `/index.vue`;
- Bounded worker pool (`runtime.NumCPU()`, max 8 workers) in `SearchCodeSymbols` walking repo files up to `maxCodeIntelFiles = 2000`, `maxCodeIntelFileBytes = 512 * 1024`, `maxCodeIntelMatches = 200`, skipping `ignoredDirs`, hidden directories, and binary files (NUL byte in first 4KB).

- [ ] **Step 4: Run Go tests to verify they pass**

Run: `go test ./internal/fs -v`
Expected: PASS for all new and existing `internal/fs` tests.

- [ ] **Step 5: Expose Wails bindings in `app.go` and wrap in `frontend/src/api/wails.ts`**

Add `ResolveImportPath`, `ListImportPathCandidates`, `ExtractFileExports`, `SearchCodeSymbols` on `*App` in `app.go`, run `wails generate module` (or update `frontend/wailsjs/go/main/App.{js,d.ts}` and `models.ts` to match), and export the typed wrappers in `frontend/src/api/wails.ts`. Verify `go test ./...` passes.

---

### Task 2: 前端轻量静态解析器与未保存缓冲合并（`codeIntel.ts`）

**Files:**
- Create: `frontend/src/utils/codeIntel.ts`
- Test: `frontend/src/utils/codeIntel.spec.ts`

**Interfaces:**
- Consumes: `SymbolLocation`, `SymbolSearchResult`, `ExportedSymbol` from `../api/wails`
- Produces:
  - `ParsedImport { specifier, rawStart, rawEnd, isDefault, isNamespace, localName, importedName, nameStart, nameEnd }`
  - `ParsedSymbolDef { name, kind, detail, line, col, start, end }`
  - `InspectedTarget = { kind: 'import-path'; specifier: string; from: number; to: number } | { kind: 'import-symbol'; localName: string; importedName: string; specifier: string; isDefault: boolean; from: number; to: number } | { kind: 'definition'; symbol: string; line: number; col: number; from: number; to: number } | { kind: 'usage'; symbol: string; line: number; col: number; from: number; to: number }`
  - `parseDocumentImports(text: string, filePath: string): ParsedImport[]`
  - `parseDocumentSymbols(text: string, filePath: string): ParsedSymbolDef[]`
  - `extractLocalExports(text: string, filePath: string): ExportedSymbol[]`
  - `inspectCodePosition(text: string, filePath: string, pos: number): InspectedTarget | null`
  - `findLocalSymbolLocations(text: string, filePath: string, symbol: string): { definitions: SymbolLocation[]; references: SymbolLocation[] }`
  - `mergeDirtySearchResults(backend: SymbolSearchResult, dirtyFiles: Record<string, string>, symbol: string, currentRelPath: string): SymbolSearchResult`
  - `extractDocumentWords(text: string): string[]`
  - `getLanguageKeywords(filePath: string): string[]`

- [ ] **Step 1: Write failing Vitest tests in `frontend/src/utils/codeIntel.spec.ts`**

Assert:
1. Single-line and multi-line ES imports (`import { bestHand, compareHands as cmp } from './holdem-core.js'`, `import App from './App.vue'`, `import './style.css'`, `require('./a')`, `import('./lazy')`, HTML `<script src="./holdem.js">`, CSS `@import './base.css'`) return accurate `specifier`, `localName`, `importedName`, and offsets.
2. `parseDocumentSymbols` extracts `function foo()`, `const nextSeat = (from, pred) =>`, `class Deck`, object/class methods, and Go `func (a *App) ReadTextFile(...)` with accurate 1-based line/col.
3. Vue `<script setup>` file: line numbers match full `.vue` file lines (including `<template>` lines above).
4. `inspectCodePosition`:
   - cursor on `'./holdem-core.js'` → `{ kind: 'import-path', specifier: './holdem-core.js' }`
   - cursor on `cmp` inside `import { compareHands as cmp }` → `{ kind: 'import-symbol', localName: 'cmp', importedName: 'compareHands', specifier: './holdem-core.js' }`
   - cursor on `nextSeat` in `const nextSeat = (...) =>` → `{ kind: 'definition', symbol: 'nextSeat' }`
   - cursor on `nextSeat` in `const idx = nextSeat(0, fn)` → `{ kind: 'usage', symbol: 'nextSeat' }`
   - cursor on keyword (`const`, `return`) or inside plain comment → returns `null`.
5. `mergeDirtySearchResults`: replaces stale disk locations for a file present in `dirtyFiles` with freshly parsed in-memory definitions/references and keeps `currentRelPath` sorted first.

- [ ] **Step 2: Run Vitest to verify failure**

Run: `pnpm --dir frontend test src/utils/codeIntel.spec.ts`
Expected: FAIL with module not found.

- [ ] **Step 3: Implement `frontend/src/utils/codeIntel.ts`**

Implement all exported parsers, position inspector, local export extractor, dirty-buffer merger, and language keyword list. Strip/mask comments and non-import string literals when scanning symbol occurrences so comments do not produce false references.

- [ ] **Step 4: Run Vitest to verify pass**

Run: `pnpm --dir frontend test src/utils/codeIntel.spec.ts`
Expected: PASS.

---

### Task 3: Pinia 代码跳转定位与前后导航历史

**Files:**
- Modify: `frontend/src/stores/workspace.ts`
- Test: `frontend/src/stores/workspace.spec.ts`

**Interfaces:**
- Consumes: `openCodeTab`, `selectCodeTab` in `frontend/src/stores/workspace.ts`
- Produces:
  - `CodeLocation { filePath: string; line: number; col: number }`
  - `PendingCodeJump { filePath: string; line: number; col: number; endCol?: number; token: number }`
  - On `RepoTabState`: `pendingCodeJump: PendingCodeJump | null`, `codeNavBack: CodeLocation[]`, `codeNavForward: CodeLocation[]`
  - Store getters: `canNavigateCodeBack: boolean`, `canNavigateCodeForward: boolean`
  - Store actions:
    - `openCodeTabAt(filePath: string, line: number, col?: number, endCol?: number, fromLoc?: CodeLocation): Promise<void>`
    - `navigateCodeBack(currentLoc?: CodeLocation): Promise<void>`
    - `navigateCodeForward(currentLoc?: CodeLocation): Promise<void>`
    - `clearPendingCodeJump(token: number): void`

- [ ] **Step 1: Add failing unit tests in `frontend/src/stores/workspace.spec.ts`**

Test:
- `openCodeTabAt` records `fromLoc` into `codeNavBack`, clears `codeNavForward`, sets `pendingCodeJump` with incrementing `token`, and caps history stack at 50 entries.
- `navigateCodeBack` pops from `codeNavBack`, pushes `currentLoc` onto `codeNavForward`, and sets `pendingCodeJump`.
- `navigateCodeForward` pops from `codeNavForward`, pushes `currentLoc` onto `codeNavBack`, and sets `pendingCodeJump`.
- `clearPendingCodeJump` clears only when `token` matches.

- [ ] **Step 2: Run Vitest to verify failure**

Run: `pnpm --dir frontend test src/stores/workspace.spec.ts`
Expected: FAIL with undefined actions/fields.

- [ ] **Step 3: Implement navigation state & actions in `frontend/src/stores/workspace.ts`**

Add the fields to `RepoTabState` / `createEmptyTabState`, getters, and actions. When `filePath` is already the active file (same-file jump or external file), update `pendingCodeJump` directly without re-fetching disk content.

- [ ] **Step 4: Run Vitest to verify pass**

Run: `pnpm --dir frontend test src/stores/workspace.spec.ts`
Expected: PASS.

---

### Task 4: CodeMirror 6 补全、悬停链接与行高亮扩展（`cmCodeIntel.ts`）

**Files:**
- Modify: `frontend/package.json`
- Create: `frontend/src/utils/cmCodeIntel.ts`

**Interfaces:**
- Consumes: `@codemirror/autocomplete`, `codeIntel.ts` (`inspectCodePosition`, `parseDocumentImports`, `parseDocumentSymbols`, `extractDocumentWords`, `getLanguageKeywords`), `ImportPathCandidate` & `ExportedSymbol` from `../api/wails`
- Produces:
  - `CodeIntelExtensionOptions { getFilePath: () => string; isExternal: () => boolean; getImportPathCandidates: (prefix: string) => Promise<ImportPathCandidate[]>; getImportTargetExports: (specifier: string) => Promise<ExportedSymbol[]>; onSmartJump: (view: EditorView, pos: number, coords: { x: number; y: number }) => void; onFindReferences: (view: EditorView, pos: number, coords: { x: number; y: number }) => void; onNavigateBack: () => void; onNavigateForward: () => void }`
  - `flashCodeLineEffect`: `StateEffectType<number>` (1-based line number, or 0 to clear)
  - `createCodeIntelExtension(options: CodeIntelExtensionOptions): Extension`

- [ ] **Step 1: Add `@codemirror/autocomplete` to `frontend/package.json`**

Add `"@codemirror/autocomplete": "^6.18.0"` (matching installed version in pnpm lock/store) to `frontend/package.json` and run `pnpm --dir frontend install` to ensure clean pnpm resolution.

- [ ] **Step 2: Implement `frontend/src/utils/cmCodeIntel.ts`**

Implement:
1. **3 Autocompletion Sources**:
   - Import path completion inside `from '...'` / `require('...')` / `import('...')` (calls `getImportPathCandidates`).
   - Named import completion inside `import { ... } from '...'` (calls `getImportTargetExports`).
   - General symbol completion: local file symbols (`function`/`class`/`variable`/`method`) + imported symbols (detail = `来自 <specifier>`) + file identifiers + language keywords.
2. **Cmd/Ctrl + Hover Decoration & Click Handler**:
   - `ViewPlugin` tracking modifier key (`Meta` on macOS, `Ctrl` on non-macOS) + mousemove to apply `.cm-codeintel-link` underline/pointer decoration on valid `inspectCodePosition` tokens; clears cleanly on keyup / mouseleave / blur.
   - `mousedown` handler: when modifier held and left-click hits a valid token, `preventDefault()` and invoke `onSmartJump(view, pos, coords)`.
3. **Keymap**:
   - `F12` → `onSmartJump` at cursor head.
   - `Shift-F12` → `onFindReferences` at cursor head.
   - `Alt-ArrowLeft` → `onNavigateBack`, `Alt-ArrowRight` → `onNavigateForward`.
4. **Target Line Flash Highlight**:
   - `StateField` reacting to `flashCodeLineEffect` applying `.cm-codeintel-flash-line` line decoration.
5. **Scoped Editor Theme**:
   - Styles `.cm-tooltip-autocomplete`, `.cm-codeintel-link`, and `.cm-codeintel-flash-line` using existing `--gk-*` CSS variables.

- [ ] **Step 3: Verify TypeScript compilation**

Run: `pnpm --dir frontend exec vue-tsc --noEmit`
Expected: PASS (0 errors).

---

### Task 5: 悬浮引用/定义选择器与 `FileDiffEditor.vue` 集成

**Files:**
- Create: `frontend/src/components/SymbolPickerPopover.vue`
- Modify: `frontend/src/components/FileDiffEditor.vue`

**Interfaces:**
- Consumes: `SymbolLocation` from `../api/wails`, `getFileIconSpec` from `../utils/fileIcons`, `codeIntel.ts`, `cmCodeIntel.ts`, `workspace.ts` (`openCodeTabAt`, `navigateCodeBack`, `navigateCodeForward`, `pendingCodeJump`, `clearPendingCodeJump`)
- Produces:
  - `SymbolPickerPopover.vue` props: `{ visible: boolean; title: string; subtitle?: string; items: SymbolLocation[]; anchorX: number; anchorY: number; currentFile: string; symbol: string }`, emits: `select(item: SymbolLocation)`, `close()`

- [ ] **Step 1: Create `frontend/src/components/SymbolPickerPopover.vue`**

Build a crisp, compact floating popover matching GitDock's `--gk-*` design tokens:
- Auto-clamps position inside viewport bounds;
- Header showing title (e.g. `“nextSeat” 的 4 处引用` or `“render” 的 2 处定义`) + result count + `Esc` hint;
- Scrollable list with file icon, relative path + `:line`, current-file badge, and trimmed code preview with matched symbol highlighted;
- Full keyboard navigation (`ArrowDown`, `ArrowUp`, `Enter`, `Escape`) and click-outside dismissal.

- [ ] **Step 2: Integrate code intelligence into `frontend/src/components/FileDiffEditor.vue`**

Wire up:
1. Mount `createCodeIntelExtension` inside `createEditor()` alongside existing extensions.
2. Implement smart jump orchestrator (`handleSmartJump` & `handleFindReferences`):
   - `import-path`: call `api.resolveImportPath` → `ws.openCodeTabAt(resolved, 1, 1, undefined, curLoc)`.
   - `import-symbol`: resolve import target file → read `dirtyFiles` or `api.extractFileExports` / `api.readTextFile` → jump directly to matching exported symbol line (or line 1 if not located).
   - `usage`:
     1. Check local file definitions first (`parseDocumentSymbols`) → jump directly.
     2. Check `parseDocumentImports` (handles `as` alias via `importedName`) → resolve file & locate exported definition → jump directly.
     3. If repo file (not external), call `api.searchCodeSymbols` + `mergeDirtySearchResults` → if 1 definition jump directly, if >1 open `SymbolPickerPopover`; if 0 definitions found, check references or show a subtle toast.
   - `definition` (or explicit `Shift+F12`):
     - Collect local references + (if not external) `api.searchCodeSymbols` + `mergeDirtySearchResults` (filtering out the exact clicked definition line itself).
     - If 1 reference → jump directly; if >1 → open `SymbolPickerPopover`; if 0 → subtle info notice (`未找到“xxx”的调用引用`).
3. Implement `pendingCodeJump` watcher: once the target file is loaded into `cmView`, convert 1-based `(line, col)` safely to document offset, dispatch cursor selection + `EditorView.scrollIntoView(..., { y: 'center' })` + `flashCodeLineEffect.of(line)` (cleared after 1500ms), and call `ws.clearPendingCodeJump(token)`.
4. Add compact Back / Forward (`←` / `→`) navigation buttons in the active code file sub-toolbar (disabled when history stack is empty, tooltip shows `返回上一位置 (Alt+←)` / `前进 (Alt+→)`).
5. Add subtle status hint in the editor footer/header or tooltip without cluttering the existing UI.

- [ ] **Step 3: Run full test suite and production build verification**

Run:
1. `go test ./...`
2. `pnpm --dir frontend test`
3. `pnpm --dir frontend build`

Expected: All Go tests PASS, all Vitest tests PASS, `vue-tsc --noEmit && vite build` exits 0 with no errors.
