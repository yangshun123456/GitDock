<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import type { GitCommandLogEntry } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'

const ws = useWorkspaceStore()

const categoryFilter = ref<'action' | 'all' | 'failed'>('action')
const repoScope = ref<'current' | 'all'>('current')
const searchText = ref('')
const collapsedOutputs = reactive<Record<string, boolean>>({})
const drawerHeight = ref(260)

let draggingResize = false
let resizeStartY = 0
let resizeStartH = 260

function startResize(ev: MouseEvent) {
  draggingResize = true
  resizeStartY = ev.clientY
  resizeStartH = drawerHeight.value
  document.body.style.cursor = 'row-resize'
  document.body.style.userSelect = 'none'
  window.addEventListener('mousemove', onResizeMove)
  window.addEventListener('mouseup', stopResize)
}

function onResizeMove(ev: MouseEvent) {
  if (!draggingResize) return
  const dy = resizeStartY - ev.clientY
  drawerHeight.value = Math.min(540, Math.max(150, Math.round(resizeStartH + dy)))
}

function stopResize() {
  if (!draggingResize) return
  draggingResize = false
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
  window.removeEventListener('mousemove', onResizeMove)
  window.removeEventListener('mouseup', stopResize)
}

const repoScopedLogs = computed(() => {
  const activeRepo = ws.activeRepoPath
  if (repoScope.value === 'current' && activeRepo) {
    return ws.gitLogs.filter((item) => item.repoPath === activeRepo)
  }
  return ws.gitLogs
})

const counts = computed(() => {
  let action = 0
  let failed = 0
  for (const item of repoScopedLogs.value) {
    if (item.category === 'action') action++
    if (!item.success) failed++
  }
  return {
    action,
    all: repoScopedLogs.value.length,
    failed
  }
})

const filteredLogs = computed<GitCommandLogEntry[]>(() => {
  const q = searchText.value.trim().toLowerCase()
  const out: GitCommandLogEntry[] = []
  for (let i = repoScopedLogs.value.length - 1; i >= 0; i--) {
    const item = repoScopedLogs.value[i]
    if (categoryFilter.value === 'action' && item.category !== 'action') continue
    if (categoryFilter.value === 'failed' && item.success) continue
    if (q) {
      const hay = `${item.command}\n${item.stdout}\n${item.stderr}\n${item.repoPath}`.toLowerCase()
      if (!hay.includes(q)) continue
    }
    out.push(item)
  }
  return out
})

function formatTime(ts: number): string {
  const d = new Date(ts)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function repoShortName(repoPath: string): string {
  if (!repoPath) return '全局'
  const parts = repoPath.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts[parts.length - 1] || repoPath
}

function hasOutput(item: GitCommandLogEntry): boolean {
  return Boolean(item.stdout.trim() || item.stderr.trim())
}

function isOutputExpanded(item: GitCommandLogEntry): boolean {
  if (item.id in collapsedOutputs) {
    return !collapsedOutputs[item.id]
  }
  // Auto-expand action commands & failed commands that have output
  return hasOutput(item) && (item.category === 'action' || !item.success)
}

function toggleOutput(item: GitCommandLogEntry) {
  if (!hasOutput(item)) return
  collapsedOutputs[item.id] = isOutputExpanded(item)
}

async function copyCommand(item: GitCommandLogEntry) {
  try {
    await navigator.clipboard.writeText(item.command)
    ws.showNotice({ type: 'info', message: `已复制命令：${item.command}` }, 2500)
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败：${item.command}` })
  }
}

async function clearVisibleLogs() {
  const targetRepo = repoScope.value === 'current' ? ws.activeRepoPath : ''
  await ws.clearGitLogs(targetRepo)
}
</script>

<template>
  <section
    v-if="ws.gitLogOpen"
    class="shrink-0 flex flex-col border-t select-none overflow-hidden"
    :style="{
      height: `${drawerHeight}px`,
      background: 'var(--gk-canvas)',
      borderColor: 'var(--gk-border)'
    }"
  >
    <!-- Top Drag Resize Handle -->
    <div
      class="h-1 shrink-0 cursor-row-resize hover:bg-[var(--gk-blue)]/45 transition-colors"
      title="上下拖动调整 Git 日志面板高度"
      @mousedown.prevent="startResize"
    />

    <!-- Header Controls -->
    <div
      class="px-3 py-1.5 border-b flex flex-wrap items-center justify-between gap-2 shrink-0 text-xs"
      style="background: var(--gk-left); border-color: var(--gk-divider);"
    >
      <div class="flex items-center gap-2 min-w-0">
        <span class="font-semibold flex items-center gap-1.5 shrink-0" style="color: var(--gk-text);">
          <span class="font-mono-code" style="color: var(--gk-teal);">&gt;_</span>
          <span>Git 命令日志</span>
        </span>

        <!-- Category Filter Pills -->
        <div
          class="inline-flex items-center p-0.5 rounded border"
          style="background: var(--gk-inset); border-color: var(--gk-border);"
        >
          <button
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors"
            :style="
              categoryFilter === 'action'
                ? 'background: var(--gk-toolbar); color: var(--gk-teal); font-weight: 600;'
                : 'color: var(--gk-muted);'
            "
            @click="categoryFilter = 'action'"
          >
            操作命令 ({{ counts.action }})
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors"
            :style="
              categoryFilter === 'all'
                ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;'
                : 'color: var(--gk-muted);'
            "
            @click="categoryFilter = 'all'"
          >
            全部含查询 ({{ counts.all }})
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors"
            :style="
              categoryFilter === 'failed'
                ? 'background: rgba(229,83,75,0.2); color: var(--gk-red); font-weight: 600;'
                : counts.failed > 0
                  ? 'color: var(--gk-red);'
                  : 'color: var(--gk-muted);'
            "
            @click="categoryFilter = 'failed'"
          >
            仅失败 ({{ counts.failed }})
          </button>
        </div>

        <!-- Repo Scope Toggle -->
        <button
          v-if="ws.openRepos.length > 1"
          type="button"
          class="px-2 py-0.5 rounded border hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          title="切换只看当前仓库或全部仓库的 Git 命令"
          @click="repoScope = repoScope === 'current' ? 'all' : 'current'"
        >
          {{ repoScope === 'current' ? '当前仓库' : '全部仓库' }}
        </button>
      </div>

      <div class="flex items-center gap-2 shrink-0">
        <input
          v-model="searchText"
          type="text"
          placeholder="筛选命令或输出..."
          class="w-44 px-2 py-0.5 rounded text-xs font-mono-code focus:outline-none"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
        />
        <button
          type="button"
          class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          title="清空当前视图的 Git 日志"
          @click="clearVisibleLogs"
        >
          清空
        </button>
        <button
          type="button"
          class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer text-sm"
          style="color: var(--gk-muted);"
          title="收起 Git 日志面板"
          @click="ws.toggleGitLog(false)"
        >
          ×
        </button>
      </div>
    </div>

    <!-- Log Entries List (Newest First) -->
    <div class="flex-1 overflow-y-auto p-2 space-y-1.5 select-text font-mono-code text-xs">
      <div
        v-if="filteredLogs.length === 0"
        class="h-full flex items-center justify-center text-xs select-none"
        style="color: var(--gk-dim);"
      >
        {{
          categoryFilter === 'action' && counts.all > 0
            ? '暂无操作类 Git 命令（可切换「全部含查询」查看后台状态查询命令）'
            : '暂无 Git 命令记录，执行拉取、提交、推送、切分支等操作后会实时显示在这里'
        }}
      </div>

      <div
        v-for="item in filteredLogs"
        :key="item.id"
        class="rounded-md border overflow-hidden"
        :style="{
          background: 'var(--gk-left)',
          borderColor: item.success ? 'var(--gk-divider)' : 'rgba(229, 83, 75, 0.45)'
        }"
      >
        <div
          class="group px-2.5 py-1.5 flex items-center justify-between gap-2"
          :class="hasOutput(item) ? 'cursor-pointer hover:bg-[var(--gk-hover)]' : ''"
          @click="toggleOutput(item)"
        >
          <div class="flex items-center gap-2 min-w-0 flex-1">
            <span
              class="px-1.5 py-0.5 rounded text-[11px] font-semibold shrink-0"
              :style="
                item.success
                  ? 'background: rgba(63, 185, 80, 0.16); color: #3fb950;'
                  : 'background: rgba(229, 83, 75, 0.2); color: var(--gk-red);'
              "
            >
              {{ item.success ? '✓' : `✗ ${item.exitCode}` }}
            </span>

            <span class="shrink-0 text-[11px]" style="color: var(--gk-dim);">
              {{ formatTime(item.timestamp) }}
            </span>

            <span
              v-if="repoScope === 'all'"
              class="px-1.5 py-0.5 rounded text-[10px] shrink-0"
              style="background: var(--gk-inset); color: var(--gk-muted);"
            >
              {{ repoShortName(item.repoPath) }}
            </span>

            <span class="truncate font-medium" style="color: var(--gk-text);" :title="item.command">
              $ {{ item.command }}
            </span>
          </div>

          <div class="flex items-center gap-2 shrink-0 text-[11px]">
            <span
              class="px-1.5 py-0.5 rounded"
              :style="
                item.category === 'action'
                  ? 'background: rgba(63, 182, 198, 0.14); color: var(--gk-teal);'
                  : 'background: var(--gk-inset); color: var(--gk-dim);'
              "
            >
              {{ item.category === 'action' ? '操作' : '查询' }}
            </span>
            <span style="color: var(--gk-dim);">{{ item.durationMs }}ms</span>
            <button
              type="button"
              class="px-1.5 py-0.5 rounded opacity-0 group-hover:opacity-100 hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
              style="color: var(--gk-muted);"
              title="复制此 Git 命令"
              @click.stop="copyCommand(item)"
            >
              复制
            </button>
            <span v-if="hasOutput(item)" style="color: var(--gk-dim);">
              {{ isOutputExpanded(item) ? '▾' : '▸' }}
            </span>
          </div>
        </div>

        <!-- Output Block -->
        <div
          v-if="hasOutput(item) && isOutputExpanded(item)"
          class="px-3 py-2 border-t space-y-1.5 max-h-48 overflow-auto whitespace-pre-wrap break-words text-[11.5px] leading-5"
          style="background: var(--gk-inset); border-color: var(--gk-divider);"
        >
          <pre v-if="item.stdout.trim()" class="m-0 font-mono-code" style="color: var(--gk-text);">{{ item.stdout }}</pre>
          <pre
            v-if="item.stderr.trim()"
            class="m-0 font-mono-code"
            :style="{ color: item.success ? 'var(--gk-amber)' : 'var(--gk-red)' }"
          >{{ item.stderr }}</pre>
        </div>
      </div>
    </div>
  </section>
</template>
