<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { basicSetup, EditorView } from 'codemirror'
import { Compartment, EditorState } from '@codemirror/state'
import { oneDark } from '@codemirror/theme-one-dark'
import { json } from '@codemirror/lang-json'
import { javascript } from '@codemirror/lang-javascript'
import { go } from '@codemirror/lang-go'
import { useWorkspaceStore } from '../stores/workspace'
import { useProxyStore } from '../stores/proxy'
import { cmChineseSearchExtension } from '../utils/cmChineseSearch'
import JsonTreeNode from './JsonTreeNode.vue'
import ImageBase64Tool from './ImageBase64Tool.vue'
import SvgIconfontTool from './SvgIconfontTool.vue'
import NetProbeTool from './NetProbeTool.vue'
import TextDiffTool from './TextDiffTool.vue'
import {
  escapeJsonString,
  formatJson,
  jsonToGoStruct,
  jsonToTypeScript,
  minifyJson,
  sortJsonKeys,
  unescapeJsonString,
  validateJson
} from '../utils/jsonTools'

const props = defineProps<{
  open: boolean
  obscured?: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const ws = useWorkspaceStore()
const proxy = useProxyStore()

type ToolId = 'json' | 'text-diff' | 'image-base64' | 'svg-iconfont' | 'net-probe' | 'packet-capture'
type OutputLang = 'json' | 'ts' | 'go' | 'text'

interface ToolEntry {
  id: ToolId
  name: string
  badge: string
  badgeBg: string
  badgeColor: string
  desc: string
}

const tools: ToolEntry[] = [
  {
    id: 'json',
    name: 'JSON 转换',
    badge: '{}',
    badgeBg: 'rgba(168, 85, 247, 0.22)',
    badgeColor: '#d8b4fe',
    desc: '格式化、压缩、转义/去转义、Key 排序、转 TS / Go'
  },
  {
    id: 'text-diff',
    name: '文本 / JSON 对比',
    badge: 'DIFF',
    badgeBg: 'rgba(76, 139, 245, 0.22)',
    badgeColor: '#93c5fd',
    desc: '左右并排高亮行内差异、支持 JSON 自动排序 Key 语义对比、仅看差异与导出 Patch'
  },
  {
    id: 'image-base64',
    name: '图片转 Base64',
    badge: 'B64',
    badgeBg: 'rgba(63, 182, 198, 0.22)',
    badgeColor: '#67e8f9',
    desc: '图片与 Base64 双向互转、剪贴板粘贴、转 WebP/JPEG 与一键复制'
  },
  {
    id: 'svg-iconfont',
    name: 'SVG 规范化',
    badge: 'SVG',
    badgeBg: 'rgba(251, 146, 60, 0.22)',
    badgeColor: '#fdba74',
    desc: '批量处理 SVG 符合 iconfont 规范：1024 画布、描边转轮廓、去底框与 ZIP 导出'
  },
  {
    id: 'net-probe',
    name: '网络连通测试',
    badge: 'NET',
    badgeBg: 'rgba(56, 161, 105, 0.22)',
    badgeColor: '#86efac',
    desc: '检测 IP (Ping) 与 IP+端口 (TCP) 是否连通，支持 URL 解析、常用端口快捷测与批量并发探测'
  },
  {
    id: 'packet-capture',
    name: '抓包调试',
    badge: 'PKT',
    badgeBg: 'rgba(239, 68, 68, 0.2)',
    badgeColor: '#fca5a5',
    desc: 'HTTP/HTTPS/WS 抓包、规则改包、断点拦截、弱网限速与手机扫码协同'
  }
]

const activeTool = ref<ToolId>('json')
const sidebarCollapsed = ref(false)
const isPacketCaptureVisible = computed(
  () => props.open && !props.obscured && activeTool.value === 'packet-capture'
)

// JSON Converter state
const jsonInput = ref('')
const jsonOutput = ref('')
const jsonIndent = ref<2 | 4>(2)
const outputLabel = ref('转换结果')
const outputLang = ref<OutputLang>('json')
const outputViewMode = ref<'code' | 'tree'>('code')
const treeExpandSignal = ref(0)
const treeCollapseSignal = ref(0)
const actionError = ref('')
const copied = ref(false)
const copyTip = ref('✓ 已复制')
let copiedTimer: ReturnType<typeof setTimeout> | null = null

const validation = computed(() => validateJson(jsonInput.value))

const parsedOutputJson = computed<{ ok: boolean; value: unknown }>(() => {
  if (outputLang.value !== 'json' || !jsonOutput.value.trim()) {
    return { ok: false, value: null }
  }
  try {
    return { ok: true, value: JSON.parse(jsonOutput.value) }
  } catch {
    return { ok: false, value: null }
  }
})

const canShowTree = computed(() => parsedOutputJson.value.ok)

const sampleJson = `{
  "code": 200,
  "data": {
    "appName": "GitDock",
    "version": "1.0.0",
    "features": ["commit-graph", "code-editor", "pty-terminal", "ai-assistant"],
    "endpoint": "https://api.example.com/v1/workspaces",
    "darkMode": true
  },
  "success": true,
  "message": "ok"
}`

// CodeMirror 6 editors for Input & Output
const inputMount = ref<HTMLElement | null>(null)
const outputMount = ref<HTMLElement | null>(null)
let inputView: EditorView | null = null
let outputView: EditorView | null = null
const inputThemeComp = new Compartment()
const inputFontComp = new Compartment()
const outputThemeComp = new Compartment()
const outputFontComp = new Compartment()
const outputLangComp = new Compartment()
let ignoreInputSync = false

const cmBaseTheme = EditorView.theme({
  '&': {
    height: '100%',
    backgroundColor: 'transparent'
  },
  '.cm-scroller': {
    fontFamily: 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace'
  },
  '.cm-gutters': {
    backgroundColor: 'var(--gk-left)',
    color: 'var(--gk-dim)',
    borderRight: '1px solid var(--gk-divider)'
  }
})

function buildFontTheme(size: number) {
  const lh = Math.round(size * 1.65)
  return EditorView.theme({
    '&': { fontSize: `${size}px` },
    '.cm-scroller': { lineHeight: `${lh}px` },
    '.cm-line': { lineHeight: `${lh}px` }
  })
}

function resolveOutputLangExt(lang: OutputLang) {
  if (lang === 'json') return json()
  if (lang === 'ts') return javascript({ typescript: true })
  if (lang === 'go') return go()
  return []
}

function destroyEditors() {
  inputView?.destroy()
  inputView = null
  outputView?.destroy()
  outputView = null
}

function initEditors() {
  destroyEditors()
  if (inputMount.value) {
    inputView = new EditorView({
      state: EditorState.create({
        doc: jsonInput.value,
        extensions: [
          basicSetup,
          cmBaseTheme,
          json(),
          inputThemeComp.of(ws.theme === 'dark' ? oneDark : []),
          cmChineseSearchExtension,
          inputFontComp.of(buildFontTheme(ws.codeFontSize)),
          EditorView.updateListener.of((update) => {
            if (update.docChanged && !ignoreInputSync) {
              jsonInput.value = update.state.doc.toString()
            }
          })
        ]
      }),
      parent: inputMount.value
    })
  }
  if (outputMount.value) {
    outputView = new EditorView({
      state: EditorState.create({
        doc: jsonOutput.value,
        extensions: [
          basicSetup,
          cmBaseTheme,
          EditorState.readOnly.of(true),
          EditorView.editable.of(false),
          outputLangComp.of(resolveOutputLangExt(outputLang.value)),
          outputThemeComp.of(ws.theme === 'dark' ? oneDark : []),
          cmChineseSearchExtension,
          outputFontComp.of(buildFontTheme(ws.codeFontSize))
        ]
      }),
      parent: outputMount.value
    })
  }
}

function setInputDoc(text: string) {
  jsonInput.value = text
  if (inputView) {
    const cur = inputView.state.doc.toString()
    if (cur !== text) {
      ignoreInputSync = true
      inputView.dispatch({ changes: { from: 0, to: cur.length, insert: text } })
      ignoreInputSync = false
    }
  }
}

function setOutputDoc(text: string, lang: OutputLang) {
  jsonOutput.value = text
  outputLang.value = lang
  if (lang !== 'json') {
    outputViewMode.value = 'code'
  }
  if (outputView) {
    outputView.dispatch({
      effects: outputLangComp.reconfigure(resolveOutputLangExt(lang)),
      changes: { from: 0, to: outputView.state.doc.length, insert: text }
    })
  }
}

function runTransform(label: string, lang: OutputLang, fn: () => string) {
  actionError.value = ''
  if (!jsonInput.value.trim()) {
    actionError.value = '请先在左侧输入或粘贴 JSON 内容'
    return
  }
  try {
    const result = fn()
    outputLabel.value = label
    setOutputDoc(result, lang)
  } catch (err) {
    actionError.value = err instanceof Error ? err.message : String(err)
  }
}

function handleFormat() {
  runTransform(`格式化 JSON (${jsonIndent.value} 空格)`, 'json', () => formatJson(jsonInput.value, jsonIndent.value))
}

function handleMinify() {
  runTransform('压缩 JSON (Minify)', 'json', () => minifyJson(jsonInput.value))
}

function handleEscape() {
  runTransform('转义字符串 (Escape)', 'text', () => escapeJsonString(jsonInput.value))
}

function handleUnescape() {
  runTransform('去转义 (Unescape)', 'json', () => unescapeJsonString(jsonInput.value, jsonIndent.value))
}

function handleSortKeys() {
  runTransform(`Key 升序排序 (${jsonIndent.value} 空格)`, 'json', () => sortJsonKeys(jsonInput.value, jsonIndent.value))
}

function handleToTS() {
  runTransform('TypeScript 类型定义', 'ts', () => jsonToTypeScript(jsonInput.value, 'Root'))
}

function handleToGo() {
  runTransform('Go Struct 结构体', 'go', () => jsonToGoStruct(jsonInput.value, 'AutoGenerated'))
}

function loadSample() {
  setInputDoc(sampleJson)
  actionError.value = ''
  handleFormat()
}

function clearAll() {
  setInputDoc('')
  setOutputDoc('', 'json')
  actionError.value = ''
  outputLabel.value = '转换结果'
}

function swapInputOutput() {
  if (!jsonOutput.value) return
  setInputDoc(jsonOutput.value)
  setOutputDoc('', 'json')
  actionError.value = ''
}

async function copyText(text: string, tip = '✓ 已复制') {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copyTip.value = tip
    copied.value = true
    if (copiedTimer) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      copied.value = false
    }, 1800)
  } catch {
    actionError.value = '复制失败，请手动选中结果复制'
  }
}

function copyOutput() {
  void copyText(jsonOutput.value, '✓ 已复制')
}

function handleSendToJson(jsonText: string) {
  activeTool.value = 'json'
  setInputDoc(jsonText)
  actionError.value = ''
  handleFormat()
  void nextTick(() => {
    inputView?.requestMeasure()
    outputView?.requestMeasure()
  })
}

defineExpose({
  sendToJsonTool: handleSendToJson
})

watch(isPacketCaptureVisible, (visible, prevVisible) => {
  if (prevVisible && !visible) {
    void proxy.handlePageVisibilityChange(false)
  }
})

watch(
  () => [props.open, activeTool.value] as const,
  async ([isOpen, tool]) => {
    if (isOpen && tool === 'json') {
      await nextTick()
      if (!inputView || !outputView) {
        initEditors()
      } else {
        inputView.requestMeasure()
        outputView.requestMeasure()
      }
    }
  },
  { immediate: true }
)

watch(
  () => ws.theme,
  (theme) => {
    const ext = theme === 'dark' ? oneDark : []
    inputView?.dispatch({ effects: inputThemeComp.reconfigure(ext) })
    outputView?.dispatch({ effects: outputThemeComp.reconfigure(ext) })
  }
)

watch(
  () => ws.codeFontSize,
  (size) => {
    const ext = buildFontTheme(size)
    inputView?.dispatch({ effects: inputFontComp.reconfigure(ext) })
    outputView?.dispatch({ effects: outputFontComp.reconfigure(ext) })
  }
)

watch(
  () => outputViewMode.value,
  (mode) => {
    if (mode === 'code') {
      void nextTick(() => outputView?.requestMeasure())
    }
  }
)

onBeforeUnmount(() => {
  if (isPacketCaptureVisible.value) {
    void proxy.handlePageVisibilityChange(false)
  }
  destroyEditors()
  if (copiedTimer) clearTimeout(copiedTimer)
})
</script>

<template>
  <div
    v-show="open"
    class="flex-1 flex flex-col min-h-0 overflow-hidden"
    style="background: var(--gk-right); color: var(--gk-text);"
  >
    <!-- Header -->
    <div
      class="px-5 py-2.5 border-b flex items-center justify-between gap-3 shrink-0"
      style="background: var(--gk-toolbar); border-color: var(--gk-border);"
    >
      <div class="flex items-center gap-2.5 min-w-0">
        <span
          class="w-7 h-7 rounded-lg flex items-center justify-center shrink-0"
          style="background: rgba(63, 182, 198, 0.18); color: var(--gk-teal);"
        >
          <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z" />
          </svg>
        </span>
        <span class="text-sm font-semibold">实用工具箱</span>
        <button
          v-if="sidebarCollapsed"
          type="button"
          class="px-2 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer inline-flex items-center gap-1 shrink-0"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          title="展开左侧工具列表"
          @click="sidebarCollapsed = false"
        >
          <svg class="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="m9 18 6-6-6-6" />
          </svg>
          <span>工具列表</span>
        </button>
        <span class="text-xs hidden sm:inline" style="color: var(--gk-dim);">
          本地离线运行，支持语法高亮、行号折叠与交互树形浏览（切换视图不丢失已粘贴内容）
        </span>
      </div>

        <button
          type="button"
          class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          title="返回之前的 Git / 代码视图"
          @click="emit('close')"
        >
          返回工作区
        </button>
      </div>

      <!-- Body: Extensible Left Tool Sidebar + Active Tool Workspace -->
      <div class="flex-1 flex min-h-0 overflow-hidden">
        <!-- Left Tool List -->
        <aside
          v-show="!sidebarCollapsed"
          class="w-44 shrink-0 border-r p-2.5 flex flex-col gap-1 overflow-y-auto select-none"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div class="px-2 py-1 flex items-center justify-between gap-1">
            <span class="text-[11px] font-semibold" style="color: var(--gk-dim);">工具列表</span>
            <button
              type="button"
              class="p-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
              style="color: var(--gk-muted);"
              title="折叠左侧工具列表"
              @click="sidebarCollapsed = true"
            >
              <svg class="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="m15 18-6-6 6-6" />
              </svg>
            </button>
          </div>
          <button
            v-for="tool in tools"
            :key="tool.id"
            type="button"
            class="w-full text-left px-2.5 py-2 rounded-lg flex items-center gap-2 cursor-pointer transition-colors"
            :style="
              activeTool === tool.id
                ? 'background: var(--gk-select); color: var(--gk-text); border: 1px solid var(--gk-border);'
                : 'color: var(--gk-muted); border: 1px solid transparent;'
            "
            :title="tool.desc"
            @click="activeTool = tool.id"
          >
            <span
              class="w-6 h-6 rounded font-mono-code text-[10px] font-bold flex items-center justify-center shrink-0"
              :style="{ background: tool.badgeBg, color: tool.badgeColor }"
            >
              {{ tool.badge }}
            </span>
            <span class="text-[13px] font-medium truncate">{{ tool.name }}</span>
            <span
              v-if="tool.id === 'packet-capture' && (proxy.status.running || proxy.pendingBreakpointCount > 0)"
              class="ml-auto flex items-center gap-1 shrink-0"
            >
              <span
                v-if="proxy.status.running"
                class="w-1.5 h-1.5 rounded-full animate-pulse"
                style="background: #22c55e;"
              />
              <span
                v-if="proxy.pendingBreakpointCount > 0"
                class="min-w-[14px] h-3.5 px-1 rounded-full text-[10px] leading-[14px] font-bold text-center"
                style="background: #ef4444; color: #fff;"
              >
                {{ proxy.pendingBreakpointCount }}
              </span>
            </span>
          </button>
        </aside>

        <!-- Tool Workspace: JSON Converter -->
        <section v-show="activeTool === 'json'" class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden">
          <!-- Action Toolbar -->
          <div
            class="px-4 py-2.5 border-b flex flex-wrap items-center justify-between gap-2 shrink-0 select-none"
            style="background: var(--gk-canvas); border-color: var(--gk-divider);"
          >
            <div class="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                class="px-3 py-1 rounded text-xs font-semibold cursor-pointer"
                style="background: var(--gk-blue); color: #fff;"
                @click="handleFormat"
              >
                格式化
              </button>
              <button
                type="button"
                class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                @click="handleMinify"
              >
                压缩
              </button>
              <button
                type="button"
                class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                @click="handleEscape"
              >
                转义
              </button>
              <button
                type="button"
                class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                @click="handleUnescape"
              >
                去转义
              </button>
              <button
                type="button"
                class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                @click="handleSortKeys"
              >
                Key 排序
              </button>
              <div class="w-px h-4 mx-0.5" style="background: var(--gk-border);" />
              <button
                type="button"
                class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid rgba(76,139,245,0.45); color: var(--gk-blue); background: rgba(76,139,245,0.08);"
                @click="handleToTS"
              >
                转 TS 接口
              </button>
              <button
                type="button"
                class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid rgba(63,182,198,0.45); color: var(--gk-teal); background: rgba(63,182,198,0.08);"
                @click="handleToGo"
              >
                转 Go Struct
              </button>
            </div>

            <div class="flex items-center gap-2 text-xs">
              <div class="flex items-center p-0.5 rounded border" style="background: var(--gk-inset); border-color: var(--gk-border);">
                <button
                  type="button"
                  class="px-2 py-0.5 rounded cursor-pointer"
                  :style="jsonIndent === 2 ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                  @click="jsonIndent = 2"
                >
                  2 空格
                </button>
                <button
                  type="button"
                  class="px-2 py-0.5 rounded cursor-pointer"
                  :style="jsonIndent === 4 ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                  @click="jsonIndent = 4"
                >
                  4 空格
                </button>
              </div>
              <button
                type="button"
                class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                @click="loadSample"
              >
                示例
              </button>
              <button
                type="button"
                class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                @click="clearAll"
              >
                清空
              </button>
            </div>
          </div>

          <!-- Error Banner -->
          <div
            v-if="actionError"
            class="px-4 py-2 border-b text-xs shrink-0"
            style="background: rgba(229,83,75,0.14); border-color: rgba(229,83,75,0.45); color: #ffb4ae;"
          >
            转换失败：{{ actionError }}
          </div>

          <!-- Split Input & Output Panes -->
          <div class="flex-1 min-h-0 grid grid-cols-1 md:grid-cols-2 divide-y md:divide-y-0 md:divide-x overflow-hidden" style="border-color: var(--gk-border);">
            <!-- Left: CodeMirror 6 JSON Input -->
            <div class="flex flex-col min-h-0 overflow-hidden" style="background: var(--gk-inset);">
              <div
                class="px-3.5 py-2 border-b flex items-center justify-between gap-2 text-xs shrink-0"
                style="background: var(--gk-left); border-color: var(--gk-divider);"
              >
                <span class="font-medium" style="color: var(--gk-muted);">输入内容</span>
                <span v-if="jsonInput.trim() && validation.valid" class="font-mono-code" style="color: #68d391;">
                  ✓ {{ validation.summary }}
                </span>
                <span
                  v-else-if="jsonInput.trim() && validation.error"
                  class="font-mono-code truncate max-w-[260px]"
                  style="color: var(--gk-amber);"
                  :title="validation.error"
                >
                  ✕ {{ validation.error }}
                </span>
              </div>
              <div ref="inputMount" class="flex-1 min-h-0 overflow-hidden" />
            </div>

            <!-- Right: Syntax-Highlighted CodeMirror 6 OR Collapsible JSON Tree -->
            <div class="flex flex-col min-h-0 overflow-hidden" style="background: var(--gk-canvas);">
              <div
                class="px-3.5 py-2 border-b flex flex-wrap items-center justify-between gap-2 text-xs shrink-0"
                style="background: var(--gk-left); border-color: var(--gk-divider);"
              >
                <div class="flex items-center gap-2 min-w-0">
                  <span class="font-medium truncate" style="color: var(--gk-muted);">{{ outputLabel }}</span>

                  <div
                    v-if="canShowTree"
                    class="flex items-center p-0.5 rounded border text-[11px] shrink-0"
                    style="background: var(--gk-inset); border-color: var(--gk-border);"
                  >
                    <button
                      type="button"
                      class="px-2 py-0.5 rounded cursor-pointer"
                      :style="outputViewMode === 'code' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                      @click="outputViewMode = 'code'"
                    >
                      高亮代码
                    </button>
                    <button
                      type="button"
                      class="px-2 py-0.5 rounded cursor-pointer"
                      :style="outputViewMode === 'tree' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                      @click="outputViewMode = 'tree'"
                    >
                      树形视图
                    </button>
                  </div>
                </div>

                <div class="flex items-center gap-1.5 shrink-0">
                  <template v-if="canShowTree && outputViewMode === 'tree'">
                    <button
                      type="button"
                      class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                      style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                      @click="treeExpandSignal++"
                    >
                      全展开
                    </button>
                    <button
                      type="button"
                      class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                      style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                      @click="treeCollapseSignal++"
                    >
                      全收起
                    </button>
                  </template>
                  <button
                    type="button"
                    class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
                    style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                    :disabled="!jsonOutput"
                    title="将右侧结果回填到左侧继续转换"
                    @click="swapInputOutput"
                  >
                    回填
                  </button>
                  <button
                    type="button"
                    class="px-2.5 py-0.5 rounded font-medium cursor-pointer disabled:opacity-40"
                    :style="
                      copied
                        ? 'background: rgba(56,161,105,0.22); color: #86efac; border: 1px solid rgba(56,161,105,0.5);'
                        : 'background: var(--gk-toolbar); color: var(--gk-text); border: 1px solid var(--gk-border);'
                    "
                    :disabled="!jsonOutput"
                    @click="copyOutput"
                  >
                    {{ copied ? copyTip : '复制' }}
                  </button>
                </div>
              </div>

              <!-- CodeMirror 6 Syntax-Highlighted Output -->
              <div
                v-show="outputViewMode === 'code' || !canShowTree"
                ref="outputMount"
                class="flex-1 min-h-0 overflow-hidden"
              />

              <!-- Interactive Collapsible JSON Tree Output -->
              <div
                v-if="canShowTree && outputViewMode === 'tree'"
                class="flex-1 min-h-0 overflow-auto p-3.5"
                style="background: var(--gk-canvas);"
              >
                <JsonTreeNode
                  :value="parsedOutputJson.value"
                  :depth="0"
                  :expand-signal="treeExpandSignal"
                  :collapse-signal="treeCollapseSignal"
                  :is-last="true"
                  @copy-value="copyText($event, '✓ 已复制节点')"
                />
              </div>
            </div>
          </div>
        </section>

        <!-- Tool Workspace: Text / JSON Diff -->
        <TextDiffTool v-show="activeTool === 'text-diff'" />

        <!-- Tool Workspace: Image <-> Base64 -->
        <ImageBase64Tool v-show="activeTool === 'image-base64'" :active="open && activeTool === 'image-base64'" />

        <!-- Tool Workspace: SVG Iconfont Normalizer (Batch) -->
        <SvgIconfontTool v-show="activeTool === 'svg-iconfont'" />

        <!-- Tool Workspace: IP & Port Reachability Probe -->
        <NetProbeTool v-show="activeTool === 'net-probe'" />

        <!-- Tool Workspace: HTTP / HTTPS / WS Packet Capture (mounted by PacketCaptureTool in Task 12) -->
        <section
          v-show="activeTool === 'packet-capture'"
          class="flex-1 flex flex-col items-center justify-center min-w-0 min-h-0 overflow-hidden p-6 gap-3"
          data-tool-slot="packet-capture"
        >
          <div class="text-sm font-semibold">抓包调试工作台</div>
          <div class="text-xs" style="color: var(--gk-muted);">
            HTTP / HTTPS / WS 抓包面板将在下一步挂载（当前已就绪 Store、离页自动停抓与 JSON 联动接口）
          </div>
          <button
            type="button"
            class="px-2.5 py-1 rounded text-xs cursor-pointer hover:bg-[var(--gk-hover)]"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            @click="sidebarCollapsed = !sidebarCollapsed"
          >
            {{ sidebarCollapsed ? '展开工具侧栏' : '折叠工具侧栏' }}
          </button>
        </section>
      </div>
  </div>
</template>
