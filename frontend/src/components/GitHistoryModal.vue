<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { FileDiffResult, FileHistoryEntry } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { formatCommitDateTime } from '../utils/gitHistoryHelpers'

const props = defineProps<{
  open: boolean
  mode: 'file' | 'range'
  filePath: string
  startLine?: number
  endLine?: number
  initialCommitHash?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const ws = useWorkspaceStore()
const repoPath = computed(() => ws.activeRepoPath)

const loading = ref(false)
const loadingMore = ref(false)
const errorMessage = ref('')
const entries = ref<FileHistoryEntry[]>([])
const hasMore = ref(false)
const selectedHash = ref('')
const fullContext = ref(false)
const diffLoading = ref(false)
const diffError = ref('')
const diffCache = reactive<Record<string, FileDiffResult>>({})

let loadSeq = 0
let diffSeq = 0

const selectedEntry = computed<FileHistoryEntry | null>(() => {
  if (entries.value.length === 0) return null
  return entries.value.find((e) => e.hash === selectedHash.value) || entries.value[0] || null
})

function diffCacheKey(entry: FileHistoryEntry, useFull: boolean): string {
  return `${entry.hash}::${entry.filePath}::${useFull ? 'full' : 'ctx3'}`
}

const activeDiff = computed<FileDiffResult | null>(() => {
  const entry = selectedEntry.value
  if (!entry) return null
  if (props.mode === 'range') {
    return entry.diff
  }
  return diffCache[diffCacheKey(entry, fullContext.value)] || null
})

const modalTitle = computed(() => {
  if (props.mode === 'range' && props.startLine) {
    const end = props.endLine && props.endLine >= props.startLine ? props.endLine : props.startLine
    return end === props.startLine
      ? `代码选区 Git 历史 · 第 ${props.startLine} 行`
      : `代码选区 Git 历史 · 第 ${props.startLine}–${end} 行`
  }
  return '文件 Git 历史记录'
})

function statusBadge(status: string): { label: string; color: string; bg: string } {
  const s = (status || 'M').toUpperCase()
  if (s === 'A') return { label: '新增', color: 'var(--gk-green)', bg: 'rgba(63, 185, 80, 0.16)' }
  if (s === 'D') return { label: '删除', color: 'var(--gk-red)', bg: 'rgba(248, 81, 73, 0.16)' }
  if (s === 'R') return { label: '重命名', color: 'var(--gk-amber)', bg: 'rgba(226, 164, 59, 0.18)' }
  if (s === 'C') return { label: '复制', color: 'var(--gk-teal)', bg: 'rgba(63, 182, 198, 0.16)' }
  return { label: '修改', color: 'var(--gk-blue)', bg: 'rgba(76, 139, 245, 0.16)' }
}

function clearDiffCache() {
  for (const k of Object.keys(diffCache)) {
    delete diffCache[k]
  }
}

async function fetchHistory(append = false) {
  const repo = repoPath.value
  if (!props.open || !repo || !props.filePath) return

  const seq = ++loadSeq
  if (append) {
    loadingMore.value = true
  } else {
    loading.value = true
    errorMessage.value = ''
    entries.value = []
    hasMore.value = false
    selectedHash.value = ''
    fullContext.value = false
    clearDiffCache()
  }

  try {
    const skip = append ? entries.value.length : 0
    const res =
      props.mode === 'range'
        ? await api.getLineRangeHistory(repo, props.filePath, props.startLine || 1, props.endLine || props.startLine || 1, 30, skip)
        : await api.getFileHistory(repo, props.filePath, 50, skip)
    if (seq !== loadSeq) return
    if (append) {
      const existing = new Set(entries.value.map((e) => e.hash))
      const fresh = (res.entries || []).filter((e) => !existing.has(e.hash))
      entries.value = [...entries.value, ...fresh]
    } else {
      entries.value = res.entries || []
    }
    hasMore.value = Boolean(res.hasMore)

    if (!append) {
      if (props.initialCommitHash && entries.value.some((e) => e.hash === props.initialCommitHash)) {
        selectedHash.value = props.initialCommitHash
      } else if (entries.value.length > 0) {
        selectedHash.value = entries.value[0].hash
      }
    }
  } catch (err) {
    if (seq !== loadSeq) return
    errorMessage.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      loadingMore.value = false
    }
  }
}

async function ensureFileDiffLoaded() {
  const entry = selectedEntry.value
  const repo = repoPath.value
  if (!props.open || props.mode !== 'file' || !entry || !repo) return
  const key = diffCacheKey(entry, fullContext.value)
  if (diffCache[key]) {
    diffError.value = ''
    diffLoading.value = false
    return
  }

  const seq = ++diffSeq
  diffLoading.value = true
  diffError.value = ''
  try {
    const diff = await api.getDiff(
      repo,
      entry.filePath || props.filePath,
      'commit',
      entry.hash,
      fullContext.value ? 999999 : 3
    )
    if (seq !== diffSeq) return
    diffCache[key] = diff
  } catch (err) {
    if (seq !== diffSeq) return
    diffError.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (seq === diffSeq) {
      diffLoading.value = false
    }
  }
}

function selectCommit(entry: FileHistoryEntry) {
  selectedHash.value = entry.hash
}

async function copyHash(hash: string) {
  try {
    await navigator.clipboard.writeText(hash)
    ws.showNotice({ type: 'info', message: `已复制提交 Hash：${hash.slice(0, 7)}` })
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败：${hash}` })
  }
}

async function openCommitInGraph(entry: FileHistoryEntry) {
  ws.setActiveView('git')
  ws.rightVisible = true
  await ws.selectCommitNode(entry.hash)
  if (entry.filePath) {
    await ws.openDiffView(entry.filePath, 'commit', entry.hash)
  }
  emit('close')
}

function onWindowKeydown(e: KeyboardEvent) {
  if (!props.open) return
  if (e.key === 'Escape') {
    e.preventDefault()
    emit('close')
    return
  }
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    if (entries.value.length === 0) return
    const idx = entries.value.findIndex((item) => item.hash === selectedHash.value)
    const nextIdx =
      e.key === 'ArrowDown'
        ? Math.min(entries.value.length - 1, idx < 0 ? 0 : idx + 1)
        : Math.max(0, idx < 0 ? 0 : idx - 1)
    if (nextIdx !== idx && entries.value[nextIdx]) {
      e.preventDefault()
      selectedHash.value = entries.value[nextIdx].hash
    }
  }
}

watch(
  () => [props.open, props.mode, props.filePath, props.startLine, props.endLine, props.initialCommitHash, repoPath.value],
  () => {
    if (props.open) {
      void fetchHistory(false)
    }
  },
  { immediate: true }
)

watch(
  () => [props.open, props.mode, selectedEntry.value?.hash, selectedEntry.value?.filePath, fullContext.value],
  () => {
    void ensureFileDiffLoaded()
  }
)

onMounted(() => {
  window.addEventListener('keydown', onWindowKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown)
})
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-center justify-center p-5"
    style="background: rgba(0, 0, 0, 0.56);"
    role="dialog"
    aria-modal="true"
    @click.self="emit('close')"
  >
    <div
      class="w-full max-w-[1160px] h-[82vh] max-h-[820px] rounded-xl border shadow-2xl flex flex-col overflow-hidden"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Modal Header -->
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-3 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2.5 min-w-0">
          <span
            class="px-2 py-0.5 rounded text-xs font-semibold shrink-0"
            :style="
              mode === 'range'
                ? 'background: rgba(63, 182, 198, 0.18); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.35);'
                : 'background: rgba(76, 139, 245, 0.18); color: var(--gk-blue); border: 1px solid rgba(76, 139, 245, 0.35);'
            "
          >
            {{ modalTitle }}
          </span>
          <span class="font-mono-code text-[13px] truncate" style="color: var(--gk-text);" :title="filePath">
            {{ filePath }}
          </span>
          <span v-if="!loading && entries.length > 0" class="text-xs shrink-0" style="color: var(--gk-dim);">
            已加载 {{ entries.length }} 条提交{{ hasMore ? '+' : '' }}
          </span>
        </div>

        <div class="flex items-center gap-2 shrink-0">
          <button
            type="button"
            class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            :disabled="loading"
            @click="fetchHistory(false)"
          >
            刷新
          </button>
          <button
            type="button"
            class="w-7 h-7 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer text-base"
            style="color: var(--gk-muted);"
            title="关闭 (Esc)"
            @click="emit('close')"
          >
            ×
          </button>
        </div>
      </div>

      <!-- Loading / Error / Empty States -->
      <div v-if="loading" class="flex-1 flex items-center justify-center text-sm" style="color: var(--gk-muted);">
        正在读取 Git 历史记录...
      </div>

      <div v-else-if="errorMessage" class="flex-1 flex flex-col items-center justify-center p-8 text-center gap-2">
        <div class="text-sm font-medium" style="color: var(--gk-amber);">无法加载历史记录</div>
        <div class="text-xs max-w-lg" style="color: var(--gk-muted);">{{ errorMessage }}</div>
      </div>

      <div v-else-if="entries.length === 0" class="flex-1 flex flex-col items-center justify-center p-8 text-center gap-2">
        <div class="text-sm font-medium" style="color: var(--gk-text);">暂无匹配的 Git 提交记录</div>
        <div class="text-xs" style="color: var(--gk-muted);">该文件或所选代码区域尚未产生已提交的历史记录。</div>
      </div>

      <!-- Main Split View: Commit Timeline + Diff Inspector -->
      <div v-else class="flex-1 min-h-0 flex overflow-hidden">
        <!-- Left: Commit List -->
        <div
          class="w-[340px] shrink-0 border-r flex flex-col min-h-0"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div class="flex-1 overflow-y-auto p-2 space-y-1">
            <button
              v-for="entry in entries"
              :key="entry.hash"
              type="button"
              class="w-full text-left px-2.5 py-2 rounded-lg border transition-colors cursor-pointer"
              :style="
                selectedEntry?.hash === entry.hash
                  ? 'background: var(--gk-select); border-color: var(--gk-blue);'
                  : 'background: transparent; border-color: transparent;'
              "
              @click="selectCommit(entry)"
            >
              <div class="flex items-center justify-between gap-2 mb-1">
                <div class="flex items-center gap-1.5 min-w-0">
                  <span
                    class="px-1.5 py-0.2 rounded text-[10px] font-semibold shrink-0"
                    :style="{ color: statusBadge(entry.status).color, background: statusBadge(entry.status).bg }"
                  >
                    {{ statusBadge(entry.status).label }}
                  </span>
                  <span class="font-mono-code text-[11px] shrink-0" style="color: var(--gk-teal);">
                    {{ entry.shortHash }}
                  </span>
                </div>
                <span class="text-[11px] shrink-0" style="color: var(--gk-dim);" :title="formatCommitDateTime(entry.timestamp)">
                  {{ entry.relativeTime || formatCommitDateTime(entry.timestamp) }}
                </span>
              </div>

              <div class="text-[13px] font-medium leading-snug line-clamp-2" style="color: var(--gk-text);">
                {{ entry.subject || '(无提交说明)' }}
              </div>

              <div class="mt-1 flex items-center justify-between gap-2 text-[11px]" style="color: var(--gk-muted);">
                <span class="truncate">{{ entry.author }}</span>
                <span class="font-mono-code shrink-0" style="color: var(--gk-dim);">
                  {{ formatCommitDateTime(entry.timestamp) }}
                </span>
              </div>

              <div
                v-if="entry.status === 'R' && entry.oldPath"
                class="mt-1 font-mono-code text-[10.5px] truncate"
                style="color: var(--gk-amber);"
                :title="`${entry.oldPath} → ${entry.filePath}`"
              >
                ↳ 重命名自 {{ entry.oldPath }}
              </div>
            </button>

            <button
              v-if="hasMore"
              type="button"
              class="w-full py-2 mt-1 rounded-lg border text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              style="border-color: var(--gk-border); color: var(--gk-teal);"
              :disabled="loadingMore"
              @click="fetchHistory(true)"
            >
              {{ loadingMore ? '正在加载更多...' : '加载更多提交' }}
            </button>
          </div>
        </div>

        <!-- Right: Commit Detail + Unified Diff -->
        <div class="flex-1 min-w-0 flex flex-col min-h-0" style="background: var(--gk-canvas);">
          <template v-if="selectedEntry">
            <!-- Selected Commit Metadata -->
            <div
              class="px-4 py-3 border-b shrink-0 space-y-1.5"
              style="background: var(--gk-toolbar); border-color: var(--gk-border);"
            >
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0">
                  <div class="text-sm font-semibold leading-snug break-words" style="color: var(--gk-text);">
                    {{ selectedEntry.subject || '(无提交说明)' }}
                  </div>
                  <div
                    v-if="selectedEntry.body"
                    class="mt-1 text-xs whitespace-pre-wrap break-words max-h-24 overflow-y-auto"
                    style="color: var(--gk-muted);"
                  >
                    {{ selectedEntry.body }}
                  </div>
                </div>

                <div class="flex items-center gap-1.5 shrink-0">
                  <button
                    type="button"
                    class="px-2 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer font-mono-code"
                    style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
                    title="复制完整提交 Hash"
                    @click="copyHash(selectedEntry.hash)"
                  >
                    {{ selectedEntry.shortHash }} · 复制
                  </button>
                  <button
                    type="button"
                    class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                    style="border: 1px solid var(--gk-blue); color: var(--gk-blue); background: rgba(76, 139, 245, 0.1);"
                    @click="openCommitInGraph(selectedEntry)"
                  >
                    在提交图谱中查看
                  </button>
                </div>
              </div>

              <div class="flex flex-wrap items-center justify-between gap-2 text-xs" style="color: var(--gk-muted);">
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span>作者：{{ selectedEntry.author }}<template v-if="selectedEntry.email"> &lt;{{ selectedEntry.email }}&gt;</template></span>
                  <span>时间：{{ formatCommitDateTime(selectedEntry.timestamp) }}</span>
                  <span v-if="selectedEntry.filePath && selectedEntry.filePath !== filePath" class="font-mono-code" style="color: var(--gk-amber);">
                    当时路径：{{ selectedEntry.filePath }}
                  </span>
                </div>

                <button
                  v-if="mode === 'file'"
                  type="button"
                  class="px-2 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer"
                  style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                  @click="fullContext = !fullContext"
                >
                  {{ fullContext ? '仅看改动上下文' : '展开完整上下文' }}
                </button>
              </div>
            </div>

            <!-- Diff Viewer -->
            <div v-if="diffLoading" class="flex-1 flex items-center justify-center text-xs" style="color: var(--gk-muted);">
              正在加载此次提交的代码变更...
            </div>

            <div v-else-if="diffError" class="flex-1 flex items-center justify-center p-6 text-xs" style="color: var(--gk-red);">
              加载 Diff 失败：{{ diffError }}
            </div>

            <div v-else-if="!activeDiff" class="flex-1 flex items-center justify-center text-xs" style="color: var(--gk-muted);">
              请选择左侧一条提交记录查看变更
            </div>

            <div v-else-if="activeDiff.isBinary" class="flex-1 flex items-center justify-center text-xs" style="color: var(--gk-muted);">
              二进制文件，无法以文本形式展示差异
            </div>

            <div v-else-if="activeDiff.tooLarge" class="flex-1 flex items-center justify-center text-xs" style="color: var(--gk-muted);">
              该次提交差异过大（超过 2MB），已跳过渲染
            </div>

            <div v-else-if="activeDiff.hunks.length === 0" class="flex-1 flex items-center justify-center text-xs" style="color: var(--gk-muted);">
              此次提交无文本行差异（例如仅重命名或文件权限变更）
            </div>

            <div
              v-else
              class="flex-1 min-w-0 min-h-0 overflow-auto font-mono-code"
              style="font-size: var(--code-font); line-height: var(--code-line-height);"
            >
              <div class="w-max min-w-full pb-6">
                <div v-for="(hunk, hi) in activeDiff.hunks" :key="hi">
                  <div
                    class="px-3 py-1 border-y text-xs whitespace-pre"
                    style="background: rgba(76, 139, 245, 0.1); color: var(--gk-blue); border-color: var(--gk-divider);"
                  >
                    {{ hunk.header }}
                  </div>
                  <div
                    v-for="(line, li) in hunk.lines"
                    :key="li"
                    class="flex min-w-full"
                    :style="{
                      minHeight: 'var(--code-line-height)',
                      background:
                        line.type === 'add'
                          ? 'var(--gk-diff-add)'
                          : line.type === 'del'
                            ? 'var(--gk-diff-del)'
                            : 'transparent'
                    }"
                  >
                    <span
                      class="w-11 shrink-0 text-right pr-2 select-none border-r"
                      style="color: var(--gk-dim); border-color: var(--gk-divider);"
                    >
                      {{ line.oldLine || '' }}
                    </span>
                    <span
                      class="w-11 shrink-0 text-right pr-2 select-none border-r"
                      style="color: var(--gk-dim); border-color: var(--gk-divider);"
                    >
                      {{ line.newLine || '' }}
                    </span>
                    <span
                      class="w-6 shrink-0 text-center font-bold select-none"
                      :style="{
                        color:
                          line.type === 'add'
                            ? 'var(--gk-green)'
                            : line.type === 'del'
                              ? 'var(--gk-red)'
                              : 'var(--gk-dim)'
                      }"
                    >
                      {{ line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' ' }}
                    </span>
                    <span class="flex-1 pr-6 whitespace-pre" style="color: var(--gk-text);">{{ line.content }}</span>
                  </div>
                </div>
              </div>
            </div>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>
