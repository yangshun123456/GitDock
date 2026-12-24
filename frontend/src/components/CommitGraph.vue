<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useWorkspaceStore } from '../stores/workspace'
import { LANE_COLORS, LANE_RIBBONS, layoutCommitGraph } from '../utils/graphLayout'
import type { CommitNode, RefBadge } from '../api/wails'
import ChevronIcon from './ChevronIcon.vue'
import CloudIcon from './CloudIcon.vue'

const emit = defineEmits<{
  (e: 'requestResetCommit', commit: CommitNode): void
  (e: 'requestRevertCommit', commit: CommitNode): void
  (e: 'requestCreateBranchAt', commit: CommitNode): void
}>()

const ws = useWorkspaceStore()
const tab = computed(() => ws.activeTab)
const snap = computed(() => ws.activeSnapshot)

const contextMenu = ref<{ x: number; y: number; commit: CommitNode } | null>(null)
const activeFilterMenu = ref<'branch' | 'author' | null>(null)
const branchFilterSearch = ref('')
const authorFilterSearch = ref('')

function toggleFilterMenu(menu: 'branch' | 'author') {
  if (activeFilterMenu.value === menu) {
    activeFilterMenu.value = null
  } else {
    activeFilterMenu.value = menu
    branchFilterSearch.value = ''
    authorFilterSearch.value = ''
  }
}

function closeAllMenus() {
  contextMenu.value = null
  activeFilterMenu.value = null
}

function openCommitContextMenu(ev: MouseEvent, commit: CommitNode) {
  activeFilterMenu.value = null
  void ws.selectCommitNode(commit.hash)
  const menuW = 248
  const menuH = 250
  const x = Math.max(8, Math.min(ev.clientX, window.innerWidth - menuW - 8))
  const y = Math.max(8, Math.min(ev.clientY, window.innerHeight - menuH - 8))
  contextMenu.value = { x, y, commit }
}

function closeContextMenu() {
  contextMenu.value = null
}

function onGlobalKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && (contextMenu.value || activeFilterMenu.value)) {
    closeAllMenus()
  }
}

async function copyCommitHash(hash: string) {
  closeContextMenu()
  try {
    await navigator.clipboard.writeText(hash)
    ws.showNotice({ type: 'success', message: `已复制提交 SHA：${hash.slice(0, 7)}` })
  } catch {
    ws.showNotice({ type: 'info', message: `提交 SHA：${hash}` })
  }
}

onMounted(() => {
  window.addEventListener('click', closeAllMenus)
  window.addEventListener('keydown', onGlobalKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('click', closeAllMenus)
  window.removeEventListener('keydown', onGlobalKeydown)
})

const searchInput = ref('')
let searchTimer: ReturnType<typeof setTimeout> | null = null

watch(
  () => tab.value?.searchQuery,
  (val) => {
    searchInput.value = val || ''
  },
  { immediate: true }
)

function onSearchInput() {
  if (searchTimer) clearTimeout(searchTimer)
  const val = searchInput.value
  searchTimer = setTimeout(() => {
    void ws.setSearchQuery(val)
  }, 260)
}

function clearAllFilters() {
  searchInput.value = ''
  activeFilterMenu.value = null
  void ws.clearAllGraphFilters()
}

const allBranchOptions = computed(() => {
  const local = snap.value?.localBranches || []
  const remote = snap.value?.remoteBranches || []
  const q = branchFilterSearch.value.trim().toLowerCase()
  return {
    local: local.filter((b) => !q || b.name.toLowerCase().includes(q)),
    remote: remote.filter((b) => !q || b.name.toLowerCase().includes(q))
  }
})

const allAuthorOptions = computed(() => {
  const set = new Set<string>(snap.value?.authors || [])
  for (const c of snap.value?.graph.commits || []) {
    if (c.author) set.add(c.author)
  }
  const q = authorFilterSearch.value.trim().toLowerCase()
  return Array.from(set).filter((a) => !q || a.toLowerCase().includes(q))
})

const branchFilterLabel = computed(() => {
  const refs = tab.value?.filteredRefs || []
  if (refs.length === 0) return '分支'
  if (refs.length === 1) {
    const short = refs[0].replace(/^refs\/(heads|remotes)\//, '')
    return `分支: ${short}`
  }
  return `分支 (${refs.length})`
})

const authorFilterLabel = computed(() => {
  const authors = tab.value?.filteredAuthors || []
  if (authors.length === 0) return '作者'
  if (authors.length === 1) return `作者: ${authors[0]}`
  return `作者 (${authors.length})`
})

const hasAnyFilter = computed(() =>
  Boolean(
    tab.value &&
      (tab.value.filteredRefs.length > 0 || tab.value.filteredAuthors.length > 0 || tab.value.searchQuery.trim())
  )
)

const rows = computed(() => layoutCommitGraph(snap.value?.graph.commits || []))

const maxLanes = computed(() => {
  let max = 1
  for (const r of rows.value) {
    if (r.lane + 1 > max) max = r.lane + 1
    for (const l of r.activeLanes) {
      if (l + 1 > max) max = l + 1
    }
    for (const p of r.passingLanes) {
      if (p.lane + 1 > max) max = p.lane + 1
    }
  }
  return Math.min(Math.max(max, 2), 8)
})

const ROW_H = 38
const LANE_STEP = 19
const PAD_X = 16
const LEFT_REF_W = 224
const svgWidth = computed(() => Math.max(114, maxLanes.value * LANE_STEP + PAD_X * 2))
const tableMinWidth = computed(() => LEFT_REF_W + svgWidth.value + 340 + 112 + 128 + 80 + 24)

function laneX(lane: number): number {
  return PAD_X + lane * LANE_STEP
}

function laneColor(idx: number): string {
  return LANE_COLORS[idx % LANE_COLORS.length]
}

function laneRibbon(idx: number): string {
  return LANE_RIBBONS[idx % LANE_RIBBONS.length]
}

function initials(name: string): string {
  const clean = (name || '?').trim()
  if (!clean) return '?'
  const parts = clean.split(/\s+/)
  if (parts.length >= 2) {
    return (parts[0][0] + parts[1][0]).toUpperCase()
  }
  return clean.slice(0, 2).toUpperCase()
}

interface DisplayRefPill {
  key: string
  label: string
  kind: 'synced-head' | 'head' | 'synced-local' | 'remote' | 'local' | 'tag'
  tooltip: string
}

function buildDisplayPills(commit: CommitNode): DisplayRefPill[] {
  if (!commit.refs || commit.refs.length === 0) return []
  const remotes = commit.refs.filter((r) => r.kind === 'remote')
  const consumedRemote = new Set<string>()
  const pills: DisplayRefPill[] = []

  const findMatchingRemote = (localName: string): RefBadge | undefined =>
    remotes.find((rm) => {
      if (consumedRemote.has(rm.fullName)) return false
      const slashIdx = rm.name.indexOf('/')
      return slashIdx > 0 && rm.name.slice(slashIdx + 1) === localName
    })

  // 1. Current HEAD branch (merged into dual-icon pill if synced with matching remote on same commit)
  for (const rf of commit.refs) {
    if (rf.kind !== 'head') continue
    const match = findMatchingRemote(rf.name)
    if (match) {
      consumedRemote.add(match.fullName)
      pills.push({
        key: `${rf.fullName}::${match.fullName}`,
        label: rf.name,
        kind: 'synced-head',
        tooltip: `当前本地分支 ${rf.name} 已与远端 ${match.name} 同步`
      })
    } else {
      pills.push({
        key: rf.fullName,
        label: rf.name,
        kind: 'head',
        tooltip: `当前本地分支：${rf.name}`
      })
    }
  }

  // 2. Other local branches (merged if synced with matching remote on same commit)
  for (const rf of commit.refs) {
    if (rf.kind !== 'local') continue
    const match = findMatchingRemote(rf.name)
    if (match) {
      consumedRemote.add(match.fullName)
      pills.push({
        key: `${rf.fullName}::${match.fullName}`,
        label: rf.name,
        kind: 'synced-local',
        tooltip: `本地分支 ${rf.name} 已与远端 ${match.name} 同步`
      })
    } else {
      pills.push({
        key: rf.fullName,
        label: rf.name,
        kind: 'local',
        tooltip: `本地分支：${rf.name}`
      })
    }
  }

  // 3. Remaining un-matched remote refs (e.g. origin/master at a different commit from local)
  for (const rm of remotes) {
    if (consumedRemote.has(rm.fullName)) continue
    pills.push({
      key: rm.fullName,
      label: rm.name,
      kind: 'remote',
      tooltip: `远端分支最新位置：${rm.name}`
    })
  }

  // 4. Tags
  for (const rf of commit.refs) {
    if (rf.kind !== 'tag') continue
    pills.push({
      key: rf.fullName,
      label: rf.name,
      kind: 'tag',
      tooltip: `标签：${rf.name}`
    })
  }

  return pills
}

function pillStyle(pill: DisplayRefPill, fallbackIdx: number): { bg: string; border: string; color: string; connector: string } {
  if (pill.kind === 'synced-head' || pill.kind === 'head') {
    return {
      bg: 'var(--gk-toolbar)',
      border: 'var(--gk-teal)',
      color: 'var(--gk-text)',
      connector: 'var(--gk-teal)'
    }
  }
  if (pill.kind === 'remote') {
    return {
      bg: 'var(--gk-toolbar)',
      border: 'var(--gk-blue)',
      color: 'var(--gk-text)',
      connector: 'var(--gk-blue)'
    }
  }
  if (pill.kind === 'tag') {
    return {
      bg: 'var(--gk-toolbar)',
      border: 'var(--gk-amber)',
      color: 'var(--gk-text)',
      connector: 'var(--gk-amber)'
    }
  }
  const c = laneColor(fallbackIdx)
  return {
    bg: 'var(--gk-toolbar)',
    border: c,
    color: 'var(--gk-text)',
    connector: c
  }
}

const headLane = computed(() => rows.value[0]?.lane ?? 0)
const wipSelected = computed(() => tab.value?.selectedNode.kind === 'wip')

const changeSummary = computed(() => {
  const list = snap.value?.changes || []
  let mod = 0
  let add = 0
  let del = 0
  let conflict = 0
  for (const c of list) {
    if (c.conflicted) conflict++
    else if (c.status === 'A' || c.status === '??') add++
    else if (c.status === 'D') del++
    else mod++
  }
  return { total: list.length, mod, add, del, conflict }
})

function onScroll(e: Event) {
  const el = e.target as HTMLElement
  if (!el) return
  if (el.scrollHeight - el.scrollTop - el.clientHeight < 140) {
    void ws.loadMoreCommits()
  }
}
</script>

<template>
  <div
    v-if="snap?.notGitRepo"
    class="flex-1 flex flex-col items-center justify-center p-8 text-center gap-4"
    style="background: var(--gk-canvas); color: var(--gk-text);"
  >
    <div
      class="w-12 h-12 rounded-2xl border flex items-center justify-center"
      style="background: var(--gk-left); border-color: var(--gk-border); color: var(--gk-amber);"
    >
      <svg class="w-6 h-6" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
        <path d="M2 4.5A1.5 1.5 0 0 1 3.5 3h3l1.2 1.3h4.8A1.5 1.5 0 0 1 14 5.8v5.7A1.5 1.5 0 0 1 12.5 13h-9A1.5 1.5 0 0 1 2 11.5v-7z" />
      </svg>
    </div>
    <div class="space-y-1.5 max-w-md">
      <div class="text-base font-semibold">当前打开的是普通文件夹（未启用 Git）</div>
      <div class="font-mono-code text-xs break-all" style="color: var(--gk-dim);">{{ tab?.repoPath }}</div>
      <div class="text-[13px] pt-1" style="color: var(--gk-muted);">
        你可以继续正常浏览、编辑、搜索文件和使用终端；如需提交图谱、分支管理与 Git 历史记录，可一键初始化 Git 仓库。
      </div>
    </div>
    <div class="flex items-center gap-2.5 pt-1">
      <button
        type="button"
        class="px-4 py-1.5 rounded-lg text-[13px] font-medium cursor-pointer disabled:opacity-50"
        style="background: var(--gk-blue); color: #fff;"
        :disabled="ws.busyOp"
        @click="ws.initCurrentRepo()"
      >
        初始化 Git 仓库 (git init)
      </button>
      <button
        type="button"
        class="px-4 py-1.5 rounded-lg border text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer"
        style="border-color: var(--gk-border); color: var(--gk-text);"
        @click="ws.setActiveView('code')"
      >
        返回工程文件
      </button>
    </div>
  </div>

  <div v-else class="flex-1 flex flex-col min-h-0 overflow-hidden" style="background: var(--gk-canvas);">
    <!-- Graph Search & Filter Bar -->
    <div
      class="px-2.5 py-1.5 flex flex-wrap items-center gap-2 border-b shrink-0 relative z-20"
      style="background: var(--gk-left); border-color: var(--gk-divider);"
    >
      <div class="relative flex-1 min-w-[180px] max-w-sm">
        <input
          v-model="searchInput"
          type="text"
          placeholder="搜索提交说明 / SHA..."
          class="w-full pl-7 pr-6 py-1.5 rounded text-[13px] focus:outline-none"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          @input="onSearchInput"
        />
        <span class="absolute left-2 top-1/2 -translate-y-1/2 text-xs pointer-events-none" style="color: var(--gk-dim);">🔍</span>
        <button
          v-if="searchInput"
          type="button"
          class="absolute right-1.5 top-1/2 -translate-y-1/2 text-sm px-1 cursor-pointer"
          style="color: var(--gk-muted);"
          @click="searchInput = ''; ws.setSearchQuery('')"
        >
          ×
        </button>
      </div>

      <!-- Branch Multi-Select Filter -->
      <div class="relative shrink-0" @click.stop>
        <button
          type="button"
          class="px-2.5 py-1.5 rounded text-xs font-medium flex items-center gap-1.5 cursor-pointer hover:bg-[var(--gk-hover)] max-w-[180px]"
          :style="
            tab && tab.filteredRefs.length > 0
              ? 'background: rgba(63,182,198,0.16); border: 1px solid var(--gk-teal); color: var(--gk-teal);'
              : 'background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);'
          "
          title="按本地或远端分支筛选提交记录（支持多选）"
          @click="toggleFilterMenu('branch')"
        >
          <span class="truncate">{{ branchFilterLabel }}</span>
          <ChevronIcon :expanded="activeFilterMenu === 'branch'" size="sm" />
        </button>

        <div
          v-if="activeFilterMenu === 'branch'"
          class="absolute left-0 top-full mt-1.5 w-68 rounded-lg border shadow-2xl z-40 flex flex-col max-h-80 overflow-hidden"
          style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
        >
          <div class="p-2 border-b flex items-center gap-1.5" style="border-color: var(--gk-divider);">
            <input
              v-model="branchFilterSearch"
              type="text"
              placeholder="筛选分支..."
              class="flex-1 min-w-0 px-2 py-1 rounded text-xs focus:outline-none"
              style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
            />
            <button
              v-if="tab && tab.filteredRefs.length > 0"
              type="button"
              class="px-2 py-1 rounded text-xs hover:underline cursor-pointer shrink-0"
              style="color: var(--gk-blue);"
              @click="ws.clearBranchFilter()"
            >
              全部
            </button>
          </div>

          <div class="overflow-y-auto py-1 flex-1 text-[12.5px]">
            <template v-if="allBranchOptions.local.length > 0">
              <div class="px-3 py-1 text-[11px] font-semibold" style="color: var(--gk-dim);">本地分支</div>
              <label
                v-for="b in allBranchOptions.local"
                :key="b.fullName"
                class="px-3 py-1.5 flex items-center gap-2 hover:bg-[var(--gk-hover)] cursor-pointer select-none"
              >
                <input
                  type="checkbox"
                  class="accent-[#3fb6c6] cursor-pointer"
                  :checked="Boolean(tab?.filteredRefs.includes(b.fullName))"
                  @change="ws.toggleBranchFilter(b.fullName)"
                />
                <span class="font-mono-code truncate flex-1" :style="{ color: b.isCurrent ? 'var(--gk-teal)' : 'var(--gk-text)' }">
                  {{ b.isCurrent ? '✓ ' : '' }}{{ b.name }}
                </span>
              </label>
            </template>

            <template v-if="allBranchOptions.remote.length > 0">
              <div class="px-3 py-1 text-[11px] font-semibold mt-1" style="color: var(--gk-dim);">远端分支</div>
              <label
                v-for="rb in allBranchOptions.remote"
                :key="rb.fullName"
                class="px-3 py-1.5 flex items-center gap-2 hover:bg-[var(--gk-hover)] cursor-pointer select-none"
              >
                <input
                  type="checkbox"
                  class="accent-[#3fb6c6] cursor-pointer"
                  :checked="Boolean(tab?.filteredRefs.includes(rb.fullName))"
                  @change="ws.toggleBranchFilter(rb.fullName)"
                />
                <span class="font-mono-code truncate flex-1 inline-flex items-center gap-1.5" style="color: var(--gk-muted);">
                  <CloudIcon style="color: var(--gk-blue);" />
                  <span class="truncate">{{ rb.name }}</span>
                </span>
              </label>
            </template>

            <div
              v-if="allBranchOptions.local.length === 0 && allBranchOptions.remote.length === 0"
              class="px-3 py-4 text-center text-xs"
              style="color: var(--gk-dim);"
            >
              无匹配分支
            </div>
          </div>
        </div>
      </div>

      <!-- Author Multi-Select Filter -->
      <div class="relative shrink-0" @click.stop>
        <button
          type="button"
          class="px-2.5 py-1.5 rounded text-xs font-medium flex items-center gap-1.5 cursor-pointer hover:bg-[var(--gk-hover)] max-w-[180px]"
          :style="
            tab && tab.filteredAuthors.length > 0
              ? 'background: rgba(76,139,245,0.16); border: 1px solid var(--gk-blue); color: var(--gk-blue);'
              : 'background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);'
          "
          title="按提交作者筛选提交记录（支持多选）"
          @click="toggleFilterMenu('author')"
        >
          <span class="truncate">{{ authorFilterLabel }}</span>
          <ChevronIcon :expanded="activeFilterMenu === 'author'" size="sm" />
        </button>

        <div
          v-if="activeFilterMenu === 'author'"
          class="absolute left-0 top-full mt-1.5 w-60 rounded-lg border shadow-2xl z-40 flex flex-col max-h-80 overflow-hidden"
          style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
        >
          <div class="p-2 border-b flex items-center gap-1.5" style="border-color: var(--gk-divider);">
            <input
              v-model="authorFilterSearch"
              type="text"
              placeholder="筛选作者..."
              class="flex-1 min-w-0 px-2 py-1 rounded text-xs focus:outline-none"
              style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
            />
            <button
              v-if="tab && tab.filteredAuthors.length > 0"
              type="button"
              class="px-2 py-1 rounded text-xs hover:underline cursor-pointer shrink-0"
              style="color: var(--gk-blue);"
              @click="ws.clearAuthorFilter()"
            >
              全部
            </button>
          </div>

          <div class="overflow-y-auto py-1 flex-1 text-[12.5px]">
            <label
              v-for="author in allAuthorOptions"
              :key="author"
              class="px-3 py-1.5 flex items-center gap-2 hover:bg-[var(--gk-hover)] cursor-pointer select-none"
            >
              <input
                type="checkbox"
                class="accent-[#4c8bf5] cursor-pointer"
                :checked="Boolean(tab?.filteredAuthors.includes(author))"
                @change="ws.toggleAuthorFilter(author)"
              />
              <span
                class="w-5 h-5 rounded-full text-[10px] font-semibold flex items-center justify-center shrink-0"
                style="background: var(--gk-toolbar); border: 1px solid var(--gk-border); color: var(--gk-muted);"
              >
                {{ initials(author) }}
              </span>
              <span class="truncate flex-1" style="color: var(--gk-text);">{{ author }}</span>
            </label>

            <div
              v-if="allAuthorOptions.length === 0"
              class="px-3 py-4 text-center text-xs"
              style="color: var(--gk-dim);"
            >
              暂无作者记录
            </div>
          </div>
        </div>
      </div>

      <button
        v-if="hasAnyFilter"
        type="button"
        class="text-xs hover:underline cursor-pointer shrink-0 ml-auto"
        style="color: var(--gk-blue);"
        @click="clearAllFilters"
      >
        清空筛选
      </button>
    </div>

    <!-- Scrollable Graph Table (vertical + horizontal when narrow) -->
    <div class="flex-1 overflow-auto" @scroll="onScroll">
      <div class="w-full" :style="{ minWidth: `${tableMinWidth}px` }">
        <!-- Sticky Column Headers -->
        <div
          class="sticky top-0 z-10 h-8 px-3 flex items-center text-xs shrink-0 select-none border-b"
          style="background: var(--gk-left); border-color: var(--gk-border); color: var(--gk-dim);"
        >
          <span class="w-56 shrink-0 font-medium">分支 / 标签</span>
          <span class="shrink-0 font-medium pl-1" :style="{ width: `${svgWidth}px` }">提交图谱</span>
          <span class="flex-1 min-w-[340px] font-medium pl-2 pr-3">提交说明</span>
          <span class="w-28 pl-3 shrink-0 text-right font-medium">作者</span>
          <span class="w-32 pl-3 shrink-0 text-right font-medium">时间</span>
          <span class="w-20 pl-3 shrink-0 text-right font-medium">SHA</span>
        </div>

        <!-- Top // WIP Row -->
      <div
        class="flex items-center px-3 cursor-pointer border-b transition-colors"
        :style="{
          height: `${ROW_H}px`,
          background: wipSelected ? 'var(--gk-wip-bg)' : 'transparent',
          borderColor: 'var(--gk-divider)'
        }"
        @click="ws.selectWipNode()"
      >
        <div class="w-56 shrink-0 pr-1 flex items-center gap-1.5">
          <span
            v-if="snap?.state.mode && snap.state.mode !== 'normal'"
            class="px-1.5 py-0.5 rounded text-xs font-semibold"
            style="background: rgba(224,93,93,0.22); color: var(--gk-red); border: 1px solid var(--gk-red);"
          >
            冲突进行中
          </span>
          <span v-else class="font-mono-code text-[13px]" style="color: var(--gk-dim);">工作区</span>
        </div>

        <div class="shrink-0 h-full" :style="{ width: `${svgWidth}px` }">
          <svg :width="svgWidth" :height="ROW_H" class="block">
            <rect
              :x="laneX(headLane)"
              y="6"
              :width="svgWidth - laneX(headLane)"
              :height="ROW_H - 12"
              :fill="snap?.state.mode && snap.state.mode !== 'normal' ? 'rgba(224,93,93,0.2)' : 'rgba(63,182,198,0.18)'"
            />
            <line
              v-if="rows.length > 0"
              :x1="laneX(headLane)"
              :y1="ROW_H / 2"
              :x2="laneX(headLane)"
              :y2="ROW_H"
              stroke="var(--gk-teal)"
              stroke-width="2"
              stroke-dasharray="3 2"
            />
            <circle
              :cx="laneX(headLane)"
              :cy="ROW_H / 2"
              r="7.5"
              fill="var(--gk-canvas)"
              :stroke="snap?.state.mode && snap.state.mode !== 'normal' ? 'var(--gk-red)' : 'var(--gk-teal)'"
              stroke-width="1.8"
              stroke-dasharray="3 2"
            />
          </svg>
        </div>

        <div class="flex-1 min-w-[340px] pl-2 pr-3 flex items-center gap-2.5 overflow-hidden">
          <span class="font-mono-code text-[13px] shrink-0" style="color: var(--gk-muted);">// WIP</span>
          <span v-if="changeSummary.total > 0" class="flex items-center gap-2 font-mono-code text-[13px] shrink-0">
            <span v-if="changeSummary.conflict" style="color: var(--gk-red);">⚠ {{ changeSummary.conflict }}</span>
            <span v-if="changeSummary.mod" style="color: var(--gk-amber);">✎ {{ changeSummary.mod }}</span>
            <span v-if="changeSummary.add" style="color: var(--gk-green);">+ {{ changeSummary.add }}</span>
            <span v-if="changeSummary.del" style="color: var(--gk-red);">- {{ changeSummary.del }}</span>
          </span>
          <span v-else class="text-[13px] truncate" style="color: var(--gk-dim);">
            {{ snap?.isEmpty ? '空仓库（尚无提交）' : '工作区干净' }}
          </span>
        </div>

        <span class="w-28 pl-3 shrink-0 text-right text-xs truncate" style="color: var(--gk-dim);">本地</span>
        <span class="w-32 pl-3 shrink-0 text-right text-xs truncate" style="color: var(--gk-dim);">现在</span>
        <span class="w-20 pl-3 shrink-0 text-right font-mono-code text-xs" style="color: var(--gk-dim);">WIP</span>
      </div>

      <!-- Empty Search Result -->
      <div
        v-if="rows.length === 0 && !snap?.isEmpty"
        class="px-4 py-10 text-center text-[13px]"
        style="color: var(--gk-muted);"
      >
        未找到匹配的提交记录
      </div>

      <!-- Historical Commit Rows -->
      <div
        v-for="(row, idx) in rows"
        :key="row.commit.hash"
        class="flex items-center px-3 cursor-pointer hover:bg-[var(--gk-hover)]"
        :style="{
          height: `${ROW_H}px`,
          background:
            tab?.selectedNode.kind === 'commit' && tab.selectedNode.hash === row.commit.hash
              ? 'var(--gk-select)'
              : ''
        }"
        @click="ws.selectCommitNode(row.commit.hash)"
        @contextmenu.prevent="openCommitContextMenu($event, row.commit)"
      >
        <!-- Left Branch/Remote/Tag Column + Horizontal Connector -->
        <div class="w-56 shrink-0 flex items-center overflow-hidden">
          <template v-if="buildDisplayPills(row.commit).length > 0">
            <div class="flex items-center gap-1 min-w-0 max-w-[208px]">
              <span
                v-for="pill in buildDisplayPills(row.commit).slice(0, 2)"
                :key="pill.key"
                class="inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] font-mono-code font-medium truncate min-w-0"
                :style="{
                  background: pillStyle(pill, row.colorIndex).bg,
                  border: `1px solid ${pillStyle(pill, row.colorIndex).border}`,
                  color: pillStyle(pill, row.colorIndex).color
                }"
                :title="pill.tooltip"
              >
                <span v-if="pill.kind === 'synced-head'" class="inline-flex items-center gap-0.5 shrink-0">
                  <span style="color: var(--gk-teal);">✓</span>
                  <CloudIcon style="color: var(--gk-blue);" />
                </span>
                <span v-else-if="pill.kind === 'head'" class="shrink-0" style="color: var(--gk-teal);">✓</span>
                <CloudIcon v-else-if="pill.kind === 'synced-local' || pill.kind === 'remote'" style="color: var(--gk-blue);" />
                <span v-else-if="pill.kind === 'tag'" class="shrink-0" style="color: var(--gk-amber);">🏷</span>
                <span class="truncate">{{ pill.label }}</span>
              </span>
              <span
                v-if="buildDisplayPills(row.commit).length > 2"
                class="px-1 py-0.5 rounded text-[10.5px] font-mono-code shrink-0"
                style="background: var(--gk-toolbar); border: 1px solid var(--gk-border); color: var(--gk-muted);"
                :title="buildDisplayPills(row.commit).map((p) => p.tooltip).join('\n')"
              >
                +{{ buildDisplayPills(row.commit).length - 2 }}
              </span>
            </div>
            <span
              class="flex-1 min-w-[8px] h-px ml-1"
              :style="{
                background: pillStyle(buildDisplayPills(row.commit)[0], row.colorIndex).connector,
                opacity: 0.75
              }"
            />
          </template>
        </div>

        <!-- SVG Graph Lanes & Ribbon (Classic GitKraken Style) -->
        <div class="shrink-0 h-full" :style="{ width: `${svgWidth}px` }">
          <svg :width="svgWidth" :height="ROW_H" class="block">
            <!-- Signature GitKraken horizontal translucent lane ribbon -->
            <rect
              :x="laneX(row.lane)"
              y="6"
              :width="svgWidth - laneX(row.lane)"
              :height="ROW_H - 12"
              :fill="laneRibbon(row.colorIndex)"
            />

            <!-- Branch badge connector line into node -->
            <line
              v-if="buildDisplayPills(row.commit).length > 0"
              x1="0"
              :y1="ROW_H / 2"
              :x2="Math.max(0, laneX(row.lane) - 10)"
              :y2="ROW_H / 2"
              :stroke="pillStyle(buildDisplayPills(row.commit)[0], row.colorIndex).connector"
              stroke-width="1.5"
              opacity="0.8"
            />

            <!-- Passing vertical tracks -->
            <line
              v-for="p in row.passingLanes"
              :key="`pass-${p.lane}`"
              :x1="laneX(p.lane)"
              y1="0"
              :x2="laneX(p.lane)"
              :y2="ROW_H"
              :stroke="laneColor(p.colorIndex)"
              stroke-width="2"
            />

            <!-- Incoming segment from top to node -->
            <line
              v-if="idx === 0"
              :x1="laneX(row.lane)"
              y1="0"
              :x2="laneX(row.lane)"
              :y2="ROW_H / 2"
              stroke="var(--gk-teal)"
              stroke-width="2"
              stroke-dasharray="3 2"
            />
            <template v-for="inc in row.incomingLanes" :key="`inc-${inc.lane}`">
              <line
                v-if="inc.lane === row.lane"
                :x1="laneX(inc.lane)"
                y1="0"
                :x2="laneX(row.lane)"
                :y2="ROW_H / 2"
                :stroke="laneColor(inc.colorIndex)"
                stroke-width="2"
              />
            </template>

            <!-- Outgoing edges to parent commits -->
            <template v-for="(edge, eIdx) in row.edges" :key="`edge-${eIdx}`">
              <line
                v-if="edge.fromLane === edge.toLane"
                :x1="laneX(edge.fromLane)"
                :y1="ROW_H / 2"
                :x2="laneX(edge.toLane)"
                :y2="ROW_H"
                :stroke="laneColor(edge.colorIndex)"
                stroke-width="2"
              />
              <path
                v-else
                :d="`M ${laneX(edge.fromLane)} ${ROW_H / 2} C ${laneX(edge.fromLane)} ${ROW_H - 3}, ${laneX(edge.toLane)} ${ROW_H - 11}, ${laneX(edge.toLane)} ${ROW_H}`"
                fill="none"
                :stroke="laneColor(edge.colorIndex)"
                stroke-width="2"
              />
            </template>

            <!-- Ringed Avatar Commit Node -->
            <circle
              :cx="laneX(row.lane)"
              :cy="ROW_H / 2"
              r="10"
              fill="var(--gk-toolbar)"
              :stroke="laneColor(row.colorIndex)"
              stroke-width="2"
            />
            <text
              :x="laneX(row.lane)"
              :y="ROW_H / 2 + 3.5"
              text-anchor="middle"
              font-size="9.5"
              font-weight="600"
              fill="var(--gk-text)"
            >
              {{ initials(row.commit.author) }}
            </text>
          </svg>
        </div>

        <!-- Commit Subject + Body Preview -->
        <div class="flex-1 min-w-[340px] pl-2 pr-3 flex items-center gap-2 overflow-hidden">
          <span
            class="text-[13.5px] truncate"
            style="color: var(--gk-text); flex: 0 1 auto; min-width: 0;"
            :title="row.commit.subject"
          >
            {{ row.commit.subject }}
          </span>
          <span
            v-if="row.commit.body"
            class="text-xs truncate"
            style="color: var(--gk-dim); flex: 1 10 0%; min-width: 0;"
            :title="row.commit.body"
          >
            {{ row.commit.body }}
          </span>
        </div>

        <span class="w-28 pl-3 shrink-0 text-right text-[13px] truncate" style="color: var(--gk-dim);" :title="row.commit.author">
          {{ row.commit.author }}
        </span>
        <span class="w-32 pl-3 shrink-0 text-right text-xs truncate" style="color: var(--gk-dim);" :title="row.commit.relativeTime">
          {{ row.commit.relativeTime }}
        </span>
        <span class="w-20 pl-3 shrink-0 text-right font-mono-code text-xs" style="color: var(--gk-teal);">
          {{ row.commit.shortHash }}
        </span>
      </div>

      <!-- Pagination Footer -->
      <div v-if="snap?.graph.hasMore" class="py-3 text-center">
        <button
          type="button"
          class="px-3 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          :disabled="tab?.loadingMore"
          @click="ws.loadMoreCommits()"
        >
          {{ tab?.loadingMore ? '正在加载更多提交...' : '加载更多历史提交' }}
        </button>
      </div>
      </div>
    </div>

    <!-- Commit Right-Click Context Menu -->
    <div
      v-if="contextMenu"
      class="fixed z-50 w-60 rounded-lg border shadow-2xl py-1.5 text-[13px] select-none"
      :style="{
        left: `${contextMenu.x}px`,
        top: `${contextMenu.y}px`,
        background: 'var(--gk-right)',
        borderColor: 'var(--gk-border)',
        color: 'var(--gk-text)'
      }"
      @click.stop
    >
      <div class="px-3 py-1.5 border-b mb-1" style="border-color: var(--gk-divider);">
        <div class="font-mono-code text-xs" style="color: var(--gk-teal);">
          {{ contextMenu.commit.shortHash }}
        </div>
        <div class="text-xs truncate" style="color: var(--gk-muted);">
          {{ contextMenu.commit.subject }}
        </div>
      </div>

      <button
        type="button"
        class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
        :disabled="ws.busyOp"
        @click="emit('requestResetCommit', contextMenu.commit); closeContextMenu()"
      >
        <span>↩ 将当前分支回退到此提交...</span>
      </button>

      <button
        type="button"
        class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
        :disabled="ws.busyOp"
        @click="emit('requestRevertCommit', contextMenu.commit); closeContextMenu()"
      >
        <span>↶ 撤销此提交 (Revert)</span>
      </button>

      <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

      <button
        type="button"
        class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
        @click="emit('requestCreateBranchAt', contextMenu.commit); closeContextMenu()"
      >
        <span>🌿 从此提交新建分支...</span>
      </button>

      <button
        type="button"
        class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
        @click="copyCommitHash(contextMenu.commit.hash)"
      >
        <span>📋 复制完整 SHA</span>
      </button>
    </div>
  </div>
</template>
