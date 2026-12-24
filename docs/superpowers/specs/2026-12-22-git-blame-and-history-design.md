# Git Blame 标注、选区历史与文件 Git 历史设计

## 目的与背景

在 GitDock 的「工程文件」代码查看与编辑场景中，补齐类 JetBrains IDE 的三项 Git 溯源能力，帮助开发者快速定位某一行代码的作者与修改时间、追踪一段选区代码的演变过程以及查看单文件完整提交历史。

## 需求与范围

1. **编辑器行号列右键 → Git Blame 标注**
   - 在 CodeMirror 6 行号列（`.cm-gutters`）右键弹出菜单，支持开启/关闭「使用 Git Blame 标注」、查看当前文件 Git 历史。
   - 开启后在行号列旁显示 Blame 标注列：每行展示修改日期与作者（同一提交连续行弱化重复文本以保持整洁，未提交行标记为“未提交”），按提交哈希稳定着色；悬停展示提交 Hash、作者、完整时间与提交主题；点击单行标注弹出该提交操作/详情或打开文件历史。
   - 当文件存在未保存修改时，使用 `git blame --porcelain --contents -` 传入当前缓冲区文本，避免行号错位。
2. **编辑器正文框选右键 → 所选区域修改历史**
   - 在代码区右键弹出菜单；若存在文本框选（覆盖 `startLine..endLine`），展示「Git: 查看所选区域历史记录 (第 X–Y 行)」，通过 `git log -L startLine,endLine:<file>` 拉取该区域历次提交与精确 Patch Diff。
   - 正文右键菜单同时提供常用编辑操作（复制、剪切、粘贴、全选）以及「查看此文件 Git 历史记录」「使用/关闭 Git Blame 标注」，确保替换浏览器默认菜单后不影响日常编辑。
3. **文件右键菜单 → Git 历史记录**
   - 在左侧工程文件树（`LeftSidebar.vue`）的文件节点右键菜单及编辑器顶部文件标签右键菜单新增「Git 历史记录」，通过 `git log --follow --name-status` 追踪该文件含重命名在内的修改记录。
4. **统一 Git 历史查看弹窗（`GitHistoryModal.vue`）**
   - 文件历史与所选区域历史复用同一个分栏弹窗：左侧为提交列表（短 Hash、主题、作者、时间、重命名标记、加载更多分页），右侧为对应提交的统一 Diff 视图（选区历史直接渲染 `git log -L` 精准 Diff，文件历史按需拉取提交 Diff），支持复制 Hash、展开完整提交信息与跳转至 Git 图谱定位该提交。
5. **非目标与边界**
   - 外部拖入预览文件（非当前仓库内文件）不展示 Git Blame 与 Git 历史菜单项。
   - 未跟踪文件或选区行号超出 `HEAD` 行数时返回明确中文提示，不崩溃。

## 方案选择

- **已选方案**：复用现有 CodeMirror 6 `Compartment + gutter`（同 `cmPackageScripts.ts`）实现 Blame 列；新增 `internal/git/history.go` 复用 `RunGit` 与 `parseUnifiedDiff`；新建独立分栏弹窗 `GitHistoryModal.vue`（同 `ProjectSearchModal.vue` 视觉体系）统一承载文件历史与选区历史。
- **未选方案**：将历史嵌入右侧提交面板或为文件历史与选区历史分别建独立页面——会打断当前代码/暂存区工作流且造成 Diff 渲染与分页逻辑重复。
