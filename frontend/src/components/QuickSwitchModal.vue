<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { RepoBrief } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'openClone'): void
}>()

const ws = useWorkspaceStore()
const query = ref('')
const inputRef = ref<HTMLInputElement | null>(null)
const scannedRepos = ref<RepoBrief[]>([])
const scanning = ref(false)
const scanError = ref('')
const activeIdx = ref(0)

async function scanDir(dir: string) {
  if (!dir) return
  scanning.value = true
  scanError.value = ''
  try {
    scannedRepos.value = await api.scanWorkspaceRepos(dir)
  } catch (err) {
    scanError.value = err instanceof Error ? err.message : String(err)
    scannedRepos.value = []
  } finally {
    scanning.value = false
  }
}

watch(
  () => props.open,
  async (val) => {
    if (val) {
      query.value = ''
      activeIdx.value = 0
      await nextTick()
      inputRef.value?.focus()
      if (ws.defaultScanDir && scannedRepos.value.length === 0) {
        void scanDir(ws.defaultScanDir)
      }
    }
  }
)

onMounted(() => {
  if (props.open && ws.defaultScanDir) {
    void scanDir(ws.defaultScanDir)
  }
})

interface PaletteEntry {
  kind: 'open' | 'branch' | 'scan'
  badge: string
  title: string
  subtitle: string
  run: () => void | Promise<unknown>
}

const items = computed<PaletteEntry[]>(() => {
  const q = query.value.trim().toLowerCase()
  const list: PaletteEntry[] = []

  for (const rp of ws.openRepos) {
    const tab = ws.repoTabs[rp]
    const isNonGit = Boolean(tab?.snapshot?.notGitRepo)
    const br = tab?.snapshot?.currentBranch || ''
    const ch = tab?.snapshot?.changes.length || 0
    list.push({
      kind: 'open',
      badge: isNonGit ? '文件夹' : '已打开',
      title: tab?.repoName || rp.split('/').pop() || rp,
      subtitle: isNonGit ? `普通文件夹 · ${rp}` : `${br ? `${br} · ` : ''}${ch} 改动 · ${rp}`,
      run: () => ws.switchRepo(rp)
    })
  }

  if (ws.activeSnapshot) {
    for (const br of ws.activeSnapshot.localBranches) {
      if (!br.isCurrent) {
        list.push({
          kind: 'branch',
          badge: '切分支',
          title: br.name,
          subtitle: `在 ${ws.activeTab?.repoName} 中切换`,
          run: () => ws.runGitOp((r) => api.checkoutBranch(r, br.name))
        })
      }
    }
  }

  for (const sr of scannedRepos.value) {
    if (!ws.openRepos.includes(sr.path)) {
      list.push({
        kind: 'scan',
        badge: '导入工程',
        title: sr.name,
        subtitle: sr.path,
        run: () => ws.openRepo(sr.path)
      })
    }
  }

  return list.filter((it) => !q || it.title.toLowerCase().includes(q) || it.subtitle.toLowerCase().includes(q))
})

async function runItem(item: PaletteEntry) {
  emit('close')
  await item.run()
}

async function pickNativeRepo() {
  try {
    const dir = await api.pickRepoDirectory()
    if (dir) {
      emit('close')
      await ws.openRepo(dir)
    }
  } catch (err) {
    ws.showNotice({ type: 'error', message: err instanceof Error ? err.message : String(err) })
  }
}

async function pickScanRoot() {
  const dir = await api.pickScanDirectory()
  if (dir) {
    ws.defaultScanDir = dir
    void ws.persistState()
    await scanDir(dir)
  }
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    if (items.value.length > 0) activeIdx.value = (activeIdx.value + 1) % items.value.length
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    if (items.value.length > 0) activeIdx.value = (activeIdx.value - 1 + items.value.length) % items.value.length
  } else if (e.key === 'Enter' && items.value[activeIdx.value]) {
    e.preventDefault()
    void runItem(items.value[activeIdx.value])
  } else if (e.key === 'Escape') {
    emit('close')
  }
}
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-start justify-center pt-16 px-4"
    style="background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(3px);"
    @click.self="emit('close')"
  >
    <div
      class="w-full max-w-xl rounded-xl border shadow-2xl overflow-hidden"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Search Input -->
      <div class="px-4 py-3 border-b flex items-center gap-2.5" style="border-color: var(--gk-divider);">
        <span class="text-[13px] font-semibold" style="color: var(--gk-teal);">快切</span>
        <input
          ref="inputRef"
          v-model="query"
          type="text"
          placeholder="搜索已打开工程、工作区仓库或当前仓库本地分支..."
          class="flex-1 bg-transparent text-[13.5px] focus:outline-none"
          style="color: var(--gk-text);"
          @keydown="onKeyDown"
        />
        <kbd
          class="font-mono-code text-xs px-1.5 py-0.5 rounded"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
        >
          ESC
        </kbd>
      </div>

      <!-- Native Action Strip -->
      <div
        class="px-3 py-2 border-b flex flex-wrap items-center justify-between gap-2 text-xs"
        style="background: var(--gk-left); border-color: var(--gk-divider);"
      >
        <div class="flex items-center gap-2">
          <button
            type="button"
            class="px-2.5 py-1 rounded font-medium cursor-pointer"
            style="background: var(--gk-blue); color: #fff;"
            @click="pickNativeRepo"
          >
            + 选择本地仓库目录
          </button>
          <button
            type="button"
            class="px-2.5 py-1 rounded font-medium hover:bg-[var(--gk-hover)] cursor-pointer inline-flex items-center gap-1"
            style="border: 1px solid rgba(25, 198, 200, 0.45); background: rgba(25, 198, 200, 0.12); color: var(--gk-teal);"
            @click="emit('close'); emit('openClone')"
          >
            <svg class="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 13v8" />
              <path d="m9 18 3 3 3-3" />
              <path d="M4 14.9A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.5 8.24" />
            </svg>
            <span>克隆 Git 链接</span>
          </button>
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="border: 1px solid var(--gk-border); color: var(--gk-text);"
            @click="pickScanRoot"
          >
            更换扫描目录
          </button>
        </div>
        <span class="font-mono-code text-[11px] truncate max-w-[220px]" style="color: var(--gk-muted);">
          {{ scanning ? '扫描中...' : ws.defaultScanDir || '未设置默认扫描目录' }}
        </span>
      </div>

      <!-- Result List -->
      <div class="max-h-80 overflow-y-auto p-1.5 space-y-0.5">
        <div v-if="scanError" class="px-3 py-2 text-xs" style="color: var(--gk-red);">{{ scanError }}</div>
        <div v-if="items.length === 0" class="px-4 py-8 text-center text-xs" style="color: var(--gk-muted);">
          没有匹配的仓库或分支，可直接点击上方「选择本地仓库目录」导入。
        </div>
        <button
          v-for="(it, idx) in items"
          :key="`${it.kind}-${it.title}-${idx}`"
          type="button"
          class="w-full text-left px-3 py-2 rounded-lg flex items-center justify-between gap-2 cursor-pointer"
          :style="{ background: idx === activeIdx ? 'var(--gk-select)' : 'transparent' }"
          @mouseenter="activeIdx = idx"
          @click="runItem(it)"
        >
          <span class="flex items-center gap-2 min-w-0">
            <span
              class="px-1.5 py-0.5 rounded text-xs shrink-0"
              :style="{
                background: 'var(--gk-inset)',
                border: '1px solid var(--gk-border)',
                color: it.kind === 'open' ? 'var(--gk-teal)' : it.kind === 'scan' ? 'var(--gk-blue)' : 'var(--gk-amber)'
              }"
            >
              {{ it.badge }}
            </span>
            <span class="text-[13.5px] font-medium truncate">{{ it.title }}</span>
          </span>
          <span class="font-mono-code text-xs truncate max-w-[260px]" style="color: var(--gk-muted);">
            {{ it.subtitle }}
          </span>
        </button>
      </div>
    </div>
  </div>
</template>
