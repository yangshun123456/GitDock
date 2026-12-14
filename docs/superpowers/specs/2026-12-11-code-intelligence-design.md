# GitDock 轻量代码提示与符号跳转设计（方案 A）

**日期**：2026-12-11  
**范围**：CodeMirror 6 代码编辑区（`FileDiffEditor.vue`）+ Pinia 工作区状态（`workspace.ts`）+ Wails Go 后端（`internal/fs` / `app.go`）

---

## 1. 背景与目标

当前 GitDock 内置的代码预览/编辑区基于 CodeMirror 6，支持语法高亮、中文搜索与多 Tab 编辑，但缺少基础的代码辅助与导航能力。用户希望在看代码或做轻量修改时获得类似 IDE 的顺手体验：

1. **写代码时的自动补全提示**：当前文件变量/函数/类、已 `import` 的外部导出符号、`import` 语句内的相对路径补全，以及 `import { ... }` 内的目标文件导出名补全。
2. **`import` 路径点击跳转**：点击 `import ... from './xxx'`、`require('./xxx')`、`import('./xxx')`、HTML `src/href`、CSS `@import` 等路径，直接打开目标文件 Tab。
3. **调用处跳转定义（支持跨文件）**：在函数/变量/类调用处触发跳转，优先定位当前文件定义；若来自 `import`，自动解析目标文件并定位到对应导出定义行；否则全仓检索定义。
4. **函数定义处跳转调用方（查引用）**：在函数/方法/符号定义处触发跳转，查找当前文件及全仓调用引用；仅 1 处直接跳转，多处时弹出悬浮引用列表供点选。
5. **跳转定位与返回历史**：跳转后自动滚动居中、移动光标并短暂高亮目标行，支持“返回上一处 / 前进”导航历史。

### 非目标与反目标

* **非目标**：不做完整 TypeScript 类型推导/泛型推断；不接入外部 LSP 进程（如 `tsserver`/`gopls`）；不替换 CodeMirror 6 为 Monaco；不做跨文件重命名重构。
* **反目标**：不能拖慢应用启动或打字流畅度；不能扫描 `.git`、`node_modules`、`dist`、`vendor` 等大目录、二进制文件或超大文件（>512KB）；不能允许路径穿越仓库根目录。

---

## 2. 方案选型回顾

| 方案 | 核心思路 | 权衡 | 结论 |
| :--- | :--- | :--- | :--- |
| **方案 A（采用）** | CodeMirror 6 轻量静态解析 + Go 后端并发路径/符号检索 | 零外部环境依赖、不增重包体积、多语言通用、响应快；同名方法可能出候选列表需用户点选 | **最契合 Git 客户端内置轻量编辑区** |
| 方案 B | 前端 Worker 跑 TypeScript Language Service | 仅覆盖 JS/TS，包体积大、Vue/Go 需另接方案 | 不采用 |
| 方案 C | Go 接外部 LSP 或整套重写为 Monaco Editor | 依赖用户本机语言服务，改动和运维复杂度过高 | 不采用 |

---

## 3. 交互与触发约定（默认方案）

* **鼠标跳转**：按住 **`Cmd + 点击`（macOS）** / **`Ctrl + 点击`（Windows/Linux）** 触发智能跳转；按住 `Cmd/Ctrl` 悬停在可跳转路径或标识符上时，显示下划线和手型光标。
  * *原因*：代码区支持直接编辑，保留普通左键单击用于定位光标与选区，避免误跳。
* **智能双向跳转规则**：
  * 点击 **`import` 路径字符串** → 直接打开对应文件。
  * 点击 **`import { foo }` 中的导入名** → 直接跳转到目标文件中 `foo` 的定义处。
  * 点击 **调用/使用处的符号** → 跳转定义（本文件定义 → `import` 目标文件定义 → 全仓定义）。
  * 点击 **定义处的符号**（如 `const nextSeat = ...`、`function foo()`、`func Bar()`）→ 查找引用（1 处直接跳，多处弹出悬浮引用列表）。
* **键盘快捷键**：
  * `F12`：触发当前光标处的智能跳转（与 `Cmd/Ctrl + 点击` 逻辑一致）。
  * `Shift + F12`：强制查找当前光标符号的所有调用/引用列表。
  * `Alt + ←` / `Alt + →`（及顶部工具栏小按钮）：跳转历史后退 / 前进。
* **多结果悬浮弹窗**：锚定在触发位置附近，支持 `↑`/`↓` 选条目、`Enter` 跳转、`Esc` 或点击外部关闭；当前文件结果排在最前，展示文件图标、`相对路径:行号` 与高亮的代码行预览。

---

## 4. 技术架构设计

### 4.1 Go 后端新增能力（`internal/fs/codeintel.go` + `app.go`）

全部复用现有 `resolveSafePath` 安全边界与 `ignoredDirs` 过滤规则，新增 4 个 Wails 绑定方法：

1. `ResolveImportPath(repoPath, fromRelPath, specifier string) (string, error)`
   * 支持相对路径（`./`、`../`）、仓库根路径（`/`）、以及常见前端别名（默认 `@/` → `src/`、`frontend/src/`，并自动读取仓库根或邻近目录的 `tsconfig.json`/`jsconfig.json` 中的 `compilerOptions.paths` 与 `baseUrl`）。
   * 自动补全常见后缀（`.ts`, `.tsx`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.vue`, `.css`, `.scss`, `.json`, `.html`, `.go`, `.svg`, `.md`）以及目录入口（`index.ts`, `index.tsx`, `index.js`, `index.jsx`, `index.vue`）。
   * 未命中返回空字符串而不报错，由前端友好提示。
2. `ListImportPathCandidates(repoPath, fromRelPath, prefix string) ([]ImportPathCandidate, error)`
   * 供 `import ... from './...'` 输入时进行路径自动补全，列出目标目录下的文件与子目录（过滤隐藏目录与 `ignoredDirs`）。
3. `ExtractFileExports(repoPath, relPath string) ([]ExportedSymbol, error)`
   * 读取目标文件并解析导出符号（JS/TS/Vue `<script>` 的 `export function/const/let/var/class/type/interface`、`export { ... }`、`export default`、`module.exports`；Go 的首字母大写 `func/type/const/var`），返回符号名、种类、行号、列号与精简签名。
   * 同时服务于 `import { | } from './xxx'` 补全、已导入符号补全，以及跨文件精准定位定义行。
4. `SearchCodeSymbols(repoPath, symbol, currentRelPath string) (SymbolSearchResult, error)`
   * 有界并发扫描仓库代码文件（跳过 `ignoredDirs`、隐藏目录、二进制文件及 >512KB 文件，单次最多扫描 2000 文件、返回上限 200 条），按整词匹配提取行/列位置，并结合轻量语法规则区分 `definition` / `import` / `reference`。
   * 结果按“当前文件优先 → 同目录优先 → 路径字母序”排序。

### 4.2 前端静态分析引擎（`frontend/src/utils/codeIntel.ts`）

纯 TypeScript 模块（配合 Vitest 单元测试），负责当前文档内存分析与未保存文件合并：

* **语言覆盖**：
  * **完整符号 + 导入导出解析**：JS / TS / JSX / TSX / MJS / CJS / Vue（自动识别 `<script>` / `<script setup>` 块偏移）/ Go。
  * **路径跳转 + 词法补全**：HTML（`src`/`href`）、CSS/SCSS（`@import`/`url()`）、JSON、Markdown、YAML。
* **核心解析函数**：
  * `parseDocumentImports(text, filePath)`：解析具名导入（含 `as` 别名）、默认导入、命名空间导入、副作用导入、`require()`、`import()` 及 HTML/CSS 资源引用，记录精确字符区间。
  * `parseDocumentSymbols(text, filePath)`：提取当前文件内的函数、箭头函数常量、类、方法、变量、接口/类型定义（含起始/结束偏移与参数签名）。
  * `inspectPosition(text, filePath, pos)`：判断点击/光标位置是“导入路径”“导入符号”“定义处符号”还是“调用/使用处符号”。
  * `mergeDirtySearchResults(...)`：把 Go 后端扫磁盘的结果与 Pinia `tab.dirtyFiles` 中已修改未保存的缓冲合并覆盖，确保刚写完还没保存的函数也能立刻跳转和查引用。

### 4.3 CodeMirror 6 扩展（`frontend/src/utils/cmCodeIntel.ts`）

* **自动补全**：直接接入 `@codemirror/autocomplete`（显式添加到 `frontend/package.json` 依赖），提供 3 个补全源：
  1. `import` / `require` 路径补全（支持触发字符 `./`、`/`、`@/`）。
  2. `import { ... } from '...'` 具名导出补全（读取目标文件导出列表，优先用 `dirtyFiles` 内存内容）。
  3. 代码标识符补全（当前文件定义符号 + 已导入外部符号 + 本文件词法词库 + 常见语言关键词），带类型标签与来源说明，适配暗黑/浅色主题。
* **悬停与跳转交互**：
  * 监听 `Meta`/`Ctrl` 按下状态与鼠标移动，通过 Decoration 给可点击 token 加上下划线样式。
  * `Cmd/Ctrl + Click` 与 `F12` / `Shift+F12` 调用统一跳转调度器。
* **目标行高亮反馈**：
  * 通过 CodeMirror `StateEffect` + `Decoration.line` 给刚跳转到的行添加 1.5 秒淡出高亮背景。

### 4.4 状态管理与组件集成（`workspace.ts` + `FileDiffEditor.vue`）

* `workspace.ts`：
  * 新增 `pendingCodeJump: { filePath: string; line: number; col: number; endCol?: number; token: number } | null` 与每仓库导航历史 `codeNavBack` / `codeNavForward`。
  * 新增 `openCodeTabAt(filePath, line, col, endCol?)`：先记录当前光标位置到后退栈，再复用 `openCodeTab` 打开/切换 Tab 并写入 `pendingCodeJump`。
* `FileDiffEditor.vue`：
  * 挂载 `cmCodeIntel` 扩展，监听 `pendingCodeJump` 执行滚动居中 + 定位光标 + 触发行高亮。
  * 渲染悬浮符号引用/定义选择器弹窗（`SymbolPickerPopover`）。
  * 在代码编辑器路径栏右侧增加轻量“后退 / 前进”按钮（有历史时可点）。

---

## 5. 测试与验证计划

* **Go 单元测试**（`internal/fs/codeintel_test.go`）：验证相对路径/扩展名/`index`/alias 解析、路径越界拦截、JS/TS/Vue/Go 导出提取、全仓定义与引用分类及 `ignoredDirs` 过滤。
* **前端单元测试**（`frontend/src/utils/codeIntel.spec.ts`）：验证 import/export 解析、箭头函数与具名函数定义识别、别名追踪、Vue `<script>` 行号映射、未保存 `dirtyFiles` 合并逻辑。
* **构建与类型检查**：`wails generate module`（或同步绑定）、`go test ./...`、`pnpm --dir frontend test`、`pnpm --dir frontend build`。
