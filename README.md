<div align="center">
  <img src="build/appicon.png" alt="GitDock Logo" width="88" height="88" />
  <h1>GitDock</h1>
  <p><strong>轻量跨平台中文多工程可视化 Git 工作台</strong></p>
  <p>单窗口秒切多个本地项目 · 可视化提交图谱与冲突解决 · 轻量代码编辑与文件管理 · 按工程保活真实终端 · 多协议 AI 助手 · 离线开发工具箱</p>

  <p>
    <img src="https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go&logoColor=white" alt="Go" />
    <img src="https://img.shields.io/badge/Vue-3.5-4FC08D?logo=vuedotjs&logoColor=white" alt="Vue 3" />
    <img src="https://img.shields.io/badge/Wails-v2-DF0000" alt="Wails v2" />
    <img src="https://img.shields.io/badge/Platform-macOS%20(arm64%20%2F%20x64)%20%7C%20Windows-blue" alt="Platform" />
    <img src="https://img.shields.io/badge/License-MIT-green" alt="MIT License" />
  </p>
</div>

---

## 下载安装

前往 [GitHub Releases](https://github.com/yangshun123456/GitDock/releases/latest) 下载对应系统的安装包：

| 平台与架构 | 安装包 | 说明 |
| --- | --- | --- |
| **macOS Apple Silicon (M1 / M2 / M3 / M4)** | `GitDock-v1.0.0-macos-arm64.dmg` | 打开 DMG 后拖入「应用程序」文件夹 |
| **macOS Intel (x86_64)** | `GitDock-v1.0.0-macos-amd64.dmg` | 打开 DMG 后拖入「应用程序」文件夹 |
| **Windows (64-bit)** | `GitDock-v1.0.0-windows-amd64.exe` | 绿色单文件，双击即用（依赖系统 WebView2） |

> **macOS 首次打开提示「已损坏 / 无法验证开发者」解决方法**：
> 由于开源版本暂未购买 Apple 商业公证证书，将 `GitDock.app` 拖入「应用程序」后，在终端执行一次以下命令即可正常打开：
> ```bash
> xattr -cr /Applications/GitDock.app
> ```

---

## 界面与功能预览

### 1. 多工程秒切与可视化 Git 提交图谱（深色主题）
单窗口顶部多标签毫秒级切换工程，支持彩色分支合并泳道、本地/远端同步状态徽标、分支与作者多选筛选、右侧更改/未放入 Git/永不提交分组，以及一键 AI 生成中文规范提交说明。

![Git 提交图谱与变更提交面板](docs/screenshots/01-git-graph.png)

### 2. 工程文件管理、多标签代码编辑与 Markdown 分屏预览
左侧支持文件树右键新建文件/文件夹、复制/剪切/粘贴（含粘贴系统访达/资源管理器剪贴板文件）、重命名与删除；右侧支持 CodeMirror 6 语法高亮、顶部中文查找替换、Markdown 实时预览/分屏、图片/SVG 缩放预览、标签栏右键分类关闭，以及从外部文件夹直接拖入只读预览（与本工程文件视觉区分）。

![代码编辑与 Markdown 分屏预览](docs/screenshots/02-code-markdown.png)

### 3. 整屏离线工具箱 — JSON 语法高亮、折叠与交互树形浏览
与 Git / 代码 / 终端平级切换，保留输入状态不丢失；支持格式化、压缩、转义/去转义、Key 升序排序、转 TypeScript 接口 / Go Struct，并内置语法高亮与可折叠树形视图。

![离线工具箱 JSON 转换](docs/screenshots/03-tools-json.png)

### 4. 离线工具箱 — 批量 SVG 规范化（适配 iconfont）与图片转 Base64
支持一次拖入多个 `.svg` 文件，自动归一化到 `1024×1024` 画布、将 `stroke` 描边转为闭合填充轮廓、剔除透明占位底框防黑块、烘焙 `transform`、单色着色模拟，并支持一键复制全部 SVG 或打包导出 ZIP；同时内置「图片 ↔ Base64」双向互转与离线 WebP/JPEG 压缩。

![批量 SVG 规范化工具](docs/screenshots/04-tools-svg.png)

### 5. 多协议 AI 模型配置与个性化设置
原生支持 **OpenAI 兼容接口（DeepSeek / OpenAI / 通义千问 / 硅基流动 / 智谱 / Ollama 本地）**、**Anthropic Claude 原生协议** 与 **Google Gemini 原生协议**，API Key 仅以 `0600` 权限保存在本机，由 Go 后端直接请求；同时支持深浅双主题与界面/代码字号实时调节。

![AI 模型配置与设置中心](docs/screenshots/05-settings-ai.png)

### 6. 清爽浅色主题
完整适配深色与浅色两套高对比度主题，工作区、图谱、代码编辑器与弹窗统一切换。

![浅色主题工作台](docs/screenshots/06-light-theme.png)

---

## 核心特性

- **多工程单窗口工作台**
  - 顶部多工程标签秒切，保留每个工程的提交草稿、打开的文件标签、滚动状态与未保存缓冲。
  - `⌘+P` / `Ctrl+P` 极速切换已打开工程、工作区扫描仓库与本地分支。
  - 支持导入 HTTPS / SSH Git 链接，带 4 步进度条、耗时与实时 Git 输出日志自动克隆并打开。
- **可视化 Git 全流程**
  - 彩色多泳道提交图谱，支持本地/远端同步状态显示、分支/作者多选组合筛选与全历史搜索。
  - 左侧本地分支、远端分支、命名储藏（支持查看文件与日期）、标签均提供完整右键菜单（切换、检出追踪分支、重命名、合并预览、变基、推送/删除标签、删除远端分支等）。
  - 推送与合并前提供差异与文件列表二次确认，推送时实时展示上传阶段与百分比进度；定时静默检测远端更新并展示角标。
  - 内置三栏可视化冲突解决器，支持逐块采用己方/对方/双向合并与手工微调。
  - 支持「永不提交文件」清单，提交与 AI 审查自动排除。
- **轻量代码查看、编辑与文件管理**
  - 基于 CodeMirror 6，支持语法高亮、顶部中文化查找替换、多标签右键分类关闭（按同类文件、图片/SVG、同目录、未修改、外部预览等）。
  - 原生支持 Markdown 预览/分屏（含相对路径图片渲染）与 PNG/JPG/WebP/GIF/SVG 缩放预览。
  - 左侧文件树支持右键新建文件/文件夹、应用内复制/剪切/粘贴、粘贴系统剪贴板文件、拖入外部文件复制、重命名、删除与在访达/资源管理器中定位。
  - 将外部其他文件夹的文件拖入右侧编辑区，可以**只读外部预览标签**打开（琥珀色虚线边框 + `外部` 徽标），绝不误改当前工程，并可一键复制到本工程。
- **按工程保活的真实本机终端**
  - 集成真实 PTY + `xterm.js` 整屏终端（macOS `zsh`/`bash`，Windows `PowerShell`/`cmd`），切工程不中断后台服务进程，顶部实时指示保活状态。
- **内置 AI 助手与实用工具箱**
  - AI 一键生成中文 Conventional Commits、提交前代码审查、提交记录解读、Git 报错原因分析与多条建议命令一键顺序执行。
  - 整屏离线工具箱内置「JSON 转换」「图片转 Base64」「批量 SVG 规范化（iconfont）」。

---

## 技术栈

- **桌面壳与后端**：Go 1.24 + [Wails v2](https://wails.io/) + 原生系统 `git` CLI + 本机 PTY（`creack/pty` / ConPTY）
- **前端界面**：Vue 3 + TypeScript + Pinia + Tailwind CSS v4 + CodeMirror 6 + xterm.js

---

## 本地开发与构建

### 环境要求
- Go `1.24+`
- Node.js `20+` 与 `pnpm`
- [Wails CLI v2](https://wails.io/docs/gettingstarted/installation)
- 系统已安装 `git`

### 本地启动开发模式
```bash
wails dev
```

### 运行测试
```bash
# Go 后端测试
go test ./...

# 前端单元测试与类型构建
cd frontend && pnpm test && pnpm build
```

### 多平台打包
```bash
# Windows 64-bit (.exe)
CGO_ENABLED=0 wails build -platform windows/amd64

# macOS Apple Silicon (.app)
wails build -platform darwin/arm64

# macOS Intel (.app)
wails build -platform darwin/amd64
```

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
