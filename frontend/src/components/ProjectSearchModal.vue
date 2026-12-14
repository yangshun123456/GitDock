<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { ProjectSearchMatch } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { getFileIconSpec } from '../utils/fileIcons'
import { modKeyLabel } from '../utils/platform'

const props = defineProps<{
  open: boolean
  initialQuery?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const ws = useWorkspaceStore()
const mod = computed(() => modKeyLabel(ws.envInfo?.os))
const repoPath = computed(() => ws.activeRepoPath)
const tab = computed(() => ws.activeTab)

const queryInputRef = ref<HTMLInputElement | null>(null)
const listContainerRef = ref<HTMLElement | null>(null)

const query = ref('')
const fileGlob = ref('')
const caseSensitive = ref(false)
const useRegex = ref(false)

const loading = ref(false)
const searchError = ref('')
const matches = ref<ProjectSearchMatch[]>([])
const fileCount = ref(0)
const scannedFiles = ref(0)
const truncated = ref(false)
const activeIdx = ref(0)

const filePreviewCache = reactive<Record<string, string[]>>({})
let searchTimer: ReturnType<typeof setTimeout> | null = null
let searchSeq = 0

const selectedMatch = computed<ProjectSearchMatch | null>(() => {
  if (matches.value.length === 0) return null
  return matches.value[Math.min(activeIdx.value, matches.value.length - 1)] || null
})

interface PreviewLineItem {
  lineNo: number
  text: string
  isTarget: boolean
}

const previewLines = computed<PreviewLineItem[]>(() => {
  const m = selectedMatch.value
  if (!m || !repoPath.value) return []
  const key = `${repoPath.value}::${m.relPath}`
  const dirtyText = tab.value?.dirtyFiles[m.relPath]
  const lines = typeof dirtyText === 'string' ? dirtyText.split('\n') : filePreviewCache[key]
  if (!lines || lines.length === 0) return []
  const start = Math.max(1, m.line - 7)
  const end = Math.min(lines.length, m.line + 9)
  const out: PreviewLineItem[] = []
  for (let ln = start; ln <= end; ln++) {
    out.push({
      lineNo: ln,
      text: (lines[ln - 1] ?? '').replace(/\r$/, ''),
      isTarget: ln === m.line
    })
  }
  return out
})

function fileBaseName(relPath: string): string {
  const parts = relPath.split('/')
  return parts[parts.length - 1] || relPath
}

function fileDirName(relPath: string): string {
  const idx = relPath.lastIndexOf('/')
  return idx > 0 ? relPath.slice(0, idx) : ''
}

function splitHighlight(text: string, col: number, endCol: number): { before: string; hit: string; after: string } {
  const startIdx = Math.max(0, col - 1)
  const endIdx = Math.max(startIdx, endCol - 1)
  if (startIdx >= text.length || endIdx <= startIdx) {
    return { before: text, hit: '', after: '' }
  }
  return {
    before: text.slice(0, startIdx),
    hit: text.slice(startIdx, Math.min(text.length, endIdx)),
    after: text.slice(Math.min(text.length, endIdx))
  }
}

function splitSnippetHighlight(snippet: string): { before: string; hit: string; after: string } {
  const q = query.value
  if (!q) return { before: snippet, hit: '', after: '' }
  try {
    const flags = caseSensitive.value ? '' : 'i'
    const re = useRegex.value ? new RegExp(q, flags) : new RegExp(q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), flags)
    const m = re.exec(snippet)
    if (!m || m[0].length === 0) return { before: snippet, hit: '', after: '' }
    return {
      before: snippet.slice(0, m.index),
      hit: m[0],
      after: snippet.slice(m.index + m[0].length)
    }
  } catch {
    return { before: snippet, hit: '', after: '' }
  }
}

async function ensurePreviewLoaded(match: ProjectSearchMatch | null) {
  if (!match || !repoPath.value) return
  if (tab.value && match.relPath in tab.value.dirtyFiles) return
  const key = `${repoPath.value}::${match.relPath}`
  if (key in filePreviewCache) return
  try {
    const res = await api.readTextFile(repoPath.value, match.relPath)
    if (!res.isBinary && !res.tooLarge) {
      filePreviewCache[key] = res.content.split('\n')
    } else {
      filePreviewCache[key] = []
    }
  } catch {
    filePreviewCache[key] = []
  }
}

async function runSearchNow() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  const rp = repoPath.value
  const q = query.value
  if (!rp || !q) {
    searchSeq++
    loading.value = false
    searchError.value = ''
    matches.value = []
    fileCount.value = 0
    scannedFiles.value = 0
    truncated.value = false
    activeIdx.value = 0
    return
  }
  const seq = ++searchSeq
  loading.value = true
  searchError.value = ''
  try {
    const res = await api.searchProjectText(rp, q, caseSensitive.value, useRegex.value, fileGlob.value, 300)
    if (seq !== searchSeq) return
    matches.value = res.matches || []
    fileCount.value = res.fileCount || 0
    scannedFiles.value = res.scannedFiles || 0
    truncated.value = Boolean(res.truncated)
    activeIdx.value = 0
    void ensurePreviewLoaded(matches.value[0] || null)
  } catch (err) {
    if (seq !== searchSeq) return
    searchError.value = err instanceof Error ? err.message : String(err)
    matches.value = []
    fileCount.value = 0
    truncated.value = false
  } finally {
    if (seq === searchSeq) {
      loading.value = false
    }
  }
}

function scheduleSearch() {
  if (searchTimer) {
    clearTimeout(searchTimer)
  }
  searchTimer = setTimeout(() => {
    void runSearchNow()
  }, 150)
}

watch(
  () => props.open,
  async (val) => {
    if (val) {
      for (const k of Object.keys(filePreviewCache)) {
        delete filePreviewCache[k]
      }
      if (props.initialQuery && props.initialQuery.trim()) {
        query.value = props.initialQuery.trim()
      }
      await nextTick()
      queryInputRef.value?.focus()
      queryInputRef.value?.select()
      if (query.value) {
        void runSearchNow()
      }
    } else if (searchTimer) {
      clearTimeout(searchTimer)
      searchTimer = null
    }
  }
)

watch(
  () => [query.value, fileGlob.value, caseSensitive.value, useRegex.value],
  () => {
    if (props.open) {
      scheduleSearch()
    }
  }
)

watch(
  () => selectedMatch.value,
  (m) => {
    void ensurePreviewLoaded(m)
  }
)

function scrollActiveIntoView() {
  void nextTick(() => {
    const container = listContainerRef.value
    if (!container) return
    const activeEl = container.querySelector<HTMLElement>(`[data-search-idx="${activeIdx.value}"]`)
    activeEl?.scrollIntoView({ block: 'nearest' })
  })
}

async function openMatch(m: ProjectSearchMatch | null) {
  if (!m) return
  emit('close')
  await ws.openCodeTabAt(m.relPath, m.line, m.col, m.endCol)
}

async function copySelectedPath() {
  const m = selectedMatch.value
  if (!m) return
  try {
    await navigator.clipboard.writeText(m.relPath)
    ws.showNotice({ type: 'info', message: `已复制相对路径：${m.relPath}` })
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败：${m.relPath}` })
  }
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault()
    emit('close')
  } else if (e.key === 'ArrowDown') {
    e.preventDefault()
    if (matches.value.length > 0) {
      activeIdx.value = (activeIdx.value + 1) % matches.value.length
      scrollActiveIntoView()
    }
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    if (matches.value.length > 0) {
      activeIdx.value = (activeIdx.value - 1 + matches.value.length) % matches.value.length
      scrollActiveIntoView()
    }
  } else if (e.key === 'Enter') {
    e.preventDefault()
    if (loading.value) {
      void runSearchNow()
    } else if (selectedMatch.value) {
      void openMatch(selectedMatch.value)
    } else {
      void runSearchNow()
    }
  }
}

onBeforeUnmount(() => {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
})
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-start justify-center pt-12 px-4"
    style="background: rgba(0, 0, 0, 0.52); backdrop-filter: blur(3px);"
    @click.self="emit('close')"
    @keydown="onKeyDown"
  >
    <div
      class="w-full max-w-5xl h-[74vh] min-h-[460px] rounded-xl border shadow-2xl overflow-hidden flex flex-col"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header & Search Controls -->
      <div class="px-4 py-3 border-b space-y-2 shrink-0" style="border-color: var(--gk-divider); background: var(--gk-toolbar);">
        <div class="flex items-center gap-2.5">
          <span class="text-[13px] font-semibold shrink-0 flex items-center gap-1.5" style="color: var(--gk-teal);">
            <svg class="w-4 h-4" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6">
              <circle cx="7" cy="7" r="4.5" />
              <path d="M10.5 10.5L13.5 13.5" />
            </svg>
            <span>全项目搜索</span>
          </span>
          <input
            ref="queryInputRef"
            v-model="query"
            type="text"
            placeholder="输入关键字或正则在当前项目中搜索..."
            class="flex-1 px-2.5 py-1.5 rounded text-[13.5px] focus:outline-none font-mono-code"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          />
          <button
            type="button"
            class="px-2 py-1 rounded text-xs font-mono-code font-semibold cursor-pointer border transition-colors"
            :style="
              caseSensitive
                ? 'background: rgba(63,182,198,0.2); border-color: var(--gk-teal); color: var(--gk-teal);'
                : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
            "
            title="区分大小写"
            @click="caseSensitive = !caseSensitive"
          >
            Aa
          </button>
          <button
            type="button"
            class="px-2 py-1 rounded text-xs font-mono-code font-semibold cursor-pointer border transition-colors"
            :style="
              useRegex
                ? 'background: rgba(63,182,198,0.2); border-color: var(--gk-teal); color: var(--gk-teal);'
                : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
            "
            title="使用正则表达式"
            @click="useRegex = !useRegex"
          >
            .*
          </button>
          <kbd
            class="font-mono-code text-xs px-1.5 py-0.5 rounded shrink-0"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
          >
            ESC
          </kbd>
        </div>

        <div class="flex items-center justify-between gap-3 text-xs">
          <div class="flex items-center gap-2 flex-1 max-w-md">
            <span class="shrink-0" style="color: var(--gk-muted);">路径过滤</span>
            <input
              v-model="fileGlob"
              type="text"
              placeholder="可选，如 *.vue, *.ts 或 apps/mobile"
              class="flex-1 px-2 py-1 rounded text-xs font-mono-code focus:outline-none"
              style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
            />
          </div>
          <div class="flex items-center gap-2 shrink-0" style="color: var(--gk-muted);">
            <span v-if="loading" style="color: var(--gk-teal);">正在搜索...</span>
            <span v-else-if="query">
              共 <strong style="color: var(--gk-text);">{{ matches.length }}</strong> 处匹配 · {{ fileCount }} 个文件
              <span v-if="truncated" class="ml-1 px-1.5 py-0.5 rounded text-[11px]" style="background: rgba(245,158,11,0.18); color: var(--gk-amber);">
                已截断前 300 条
              </span>
            </span>
            <span v-else>当前工程：{{ tab?.repoName || '未选择仓库' }} · 快捷键 {{ mod }}+H</span>
          </div>
        </div>
      </div>

      <!-- Error Banner -->
      <div v-if="searchError" class="px-4 py-2 text-xs border-b" style="background: rgba(229,83,75,0.12); color: var(--gk-red); border-color: var(--gk-divider);">
        {{ searchError }}
      </div>

      <!-- Split Body: Results List + Live Code Preview -->
      <div class="flex-1 min-h-0 flex overflow-hidden">
        <!-- Left: Match List -->
        <div
          ref="listContainerRef"
          class="w-[48%] border-r overflow-y-auto p-1.5 space-y-0.5"
          style="border-color: var(--gk-divider); background: var(--gk-left);"
        >
          <div v-if="!query" class="px-4 py-12 text-center text-xs space-y-1.5" style="color: var(--gk-dim);">
            <div>输入关键字开始在当前工程中全文搜索</div>
            <div>自动忽略 .git / node_modules / dist 等目录与二进制文件</div>
          </div>
          <div v-else-if="!loading && matches.length === 0 && !searchError" class="px-4 py-12 text-center text-xs" style="color: var(--gk-dim);">
            未找到匹配「{{ query }}」的内容
          </div>

          <button
            v-for="(m, idx) in matches"
            :key="`${m.relPath}:${m.line}:${m.col}:${idx}`"
            :data-search-idx="idx"
            type="button"
            class="w-full text-left px-2.5 py-1.5 rounded-md cursor-pointer transition-colors"
            :style="{
              background: idx === activeIdx ? 'var(--gk-select)' : 'transparent'
            }"
            @mouseenter="activeIdx = idx"
            @click="activeIdx = idx"
            @dblclick="openMatch(m)"
          >
            <div class="flex items-center justify-between gap-2 min-w-0">
              <span class="flex items-center gap-1.5 min-w-0">
                <span
                  class="w-[16px] h-[16px] shrink-0 inline-flex items-center justify-center font-mono-code text-[9px] font-extrabold rounded-[3px]"
                  :style="{
                    background: getFileIconSpec(fileBaseName(m.relPath)).pillBg,
                    color: getFileIconSpec(fileBaseName(m.relPath)).pillFg
                  }"
                >
                  {{ getFileIconSpec(fileBaseName(m.relPath)).badge }}
                </span>
                <span class="text-[12.5px] font-medium truncate" style="color: var(--gk-text);">
                  {{ fileBaseName(m.relPath) }}
                </span>
                <span v-if="fileDirName(m.relPath)" class="text-[11px] truncate" style="color: var(--gk-dim);">
                  {{ fileDirName(m.relPath) }}
                </span>
              </span>
              <span class="font-mono-code text-[11px] shrink-0" style="color: var(--gk-teal);">
                :{{ m.line }}
              </span>
            </div>
            <div class="mt-0.5 font-mono-code text-[12px] truncate" style="color: var(--gk-muted);">
              <span>{{ splitSnippetHighlight(m.preview.trim()).before }}</span>
              <mark
                v-if="splitSnippetHighlight(m.preview.trim()).hit"
                class="rounded px-0.5"
                style="background: rgba(245, 158, 11, 0.34); color: var(--gk-text);"
              >{{ splitSnippetHighlight(m.preview.trim()).hit }}</mark>
              <span>{{ splitSnippetHighlight(m.preview.trim()).after }}</span>
            </div>
          </button>
        </div>

        <!-- Right: Live Context Preview -->
        <div class="flex-1 min-w-0 flex flex-col overflow-hidden" style="background: var(--gk-canvas);">
          <template v-if="selectedMatch">
            <div
              class="px-3 py-2 border-b flex items-center justify-between gap-2 shrink-0 text-xs"
              style="border-color: var(--gk-divider); background: var(--gk-left);"
            >
              <span class="font-mono-code truncate" style="color: var(--gk-text);" :title="selectedMatch.relPath">
                {{ selectedMatch.relPath }}:{{ selectedMatch.line }}
              </span>
              <div class="flex items-center gap-1.5 shrink-0">
                <button
                  type="button"
                  class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
                  style="border-color: var(--gk-border); color: var(--gk-muted);"
                  @click="copySelectedPath"
                >
                  复制相对路径
                </button>
                <button
                  type="button"
                  class="px-2.5 py-0.5 rounded font-medium cursor-pointer"
                  style="background: var(--gk-blue); color: #fff;"
                  @click="openMatch(selectedMatch)"
                >
                  打开并跳转 (Enter)
                </button>
              </div>
            </div>

            <div class="flex-1 overflow-auto py-2 font-mono-code text-[12.5px] leading-6">
              <div
                v-for="ln in previewLines"
                :key="ln.lineNo"
                class="px-3 flex items-start gap-3 whitespace-pre cursor-pointer"
                :style="ln.isTarget ? 'background: rgba(63, 182, 198, 0.16);' : ''"
                @dblclick="openMatch(selectedMatch)"
              >
                <span
                  class="w-10 shrink-0 text-right select-none"
                  :style="{ color: ln.isTarget ? 'var(--gk-teal)' : 'var(--gk-dim)' }"
                >
                  {{ ln.lineNo }}
                </span>
                <span class="min-w-0" style="color: var(--gk-text);">
                  <template v-if="ln.isTarget">
                    <span>{{ splitHighlight(ln.text, selectedMatch.col, selectedMatch.endCol).before }}</span>
                    <mark
                      v-if="splitHighlight(ln.text, selectedMatch.col, selectedMatch.endCol).hit"
                      class="rounded px-0.5"
                      style="background: rgba(245, 158, 11, 0.42); color: var(--gk-text);"
                    >{{ splitHighlight(ln.text, selectedMatch.col, selectedMatch.endCol).hit }}</mark>
                    <span>{{ splitHighlight(ln.text, selectedMatch.col, selectedMatch.endCol).after }}</span>
                  </template>
                  <template v-else>{{ ln.text }}</template>
                </span>
              </div>
            </div>
          </template>
          <div v-else class="flex-1 flex items-center justify-center text-xs" style="color: var(--gk-dim);">
            选择左侧结果可预览上下文，双击或按 Enter 直接跳转到对应行
          </div>
        </div>
      </div>

      <!-- Footer Hint -->
      <div
        class="px-4 py-1.5 border-t flex items-center justify-between text-[11px] shrink-0"
        style="border-color: var(--gk-divider); background: var(--gk-left); color: var(--gk-dim);"
      >
        <span>↑ / ↓ 切换结果 · Enter / 双击 打开文件并定位到行 · ESC 关闭</span>
        <span v-if="scannedFiles > 0">已扫描 {{ scannedFiles }} 个文本文件</span>
      </div>
    </div>
  </div>
</template>
