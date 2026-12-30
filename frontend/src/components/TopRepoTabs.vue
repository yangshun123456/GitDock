<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch, type ComponentPublicInstance } from 'vue'
import { WindowToggleMaximise } from '../../wailsjs/runtime/runtime'
import type { WorktreeInfo } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { useTerminalStore } from '../stores/terminal'
import { isMacPlatform, modKeyLabel } from '../utils/platform'
import { formatWorktreeLabel, normalizeRepoPathKey, pathsEqual } from '../utils/worktreeHelpers'

export interface OpenCreateWorktreePayload {
  mainRepoPath: string
  initialMode?: 'new-branch' | 'existing-local' | 'remote-tracking'
  initialBranch?: string
  initialStartPoint?: string
}

const props = defineProps<{
  settingsOpen?: boolean
}>()

const emit = defineEmits<{
  (e: 'openPalette'): void
  (e: 'openClone'): void
  (e: 'requestCloseRepo', repoPath: string): void
  (e: 'openCreateWorktree', payload: OpenCreateWorktreePayload): void
  (e: 'openManageWorktrees', mainRepoPath: string): void
  (e: 'toggleSettings'): void
  (e: 'closeSettings'): void
}>()

const ws = useWorkspaceStore()
const term = useTerminalStore()

const isMac = computed(() => isMacPlatform(ws.envInfo?.os))
const mod = computed(() => modKeyLabel(ws.envInfo?.os))
const runningTotal = computed(() => term.runningRepos.length)

const tabElementMap = new Map<string, HTMLElement>()
const dropdownRef = ref<HTMLElement | null>(null)
const contextMenuRef = ref<HTMLElement | null>(null)
let dropdownAnchorEl: HTMLElement | null = null

const dropdown = reactive({
  open: false,
  mainRepoPath: '',
  top: 0,
  left: 0,
  width: 320,
  maxHeight: 360
})

const contextMenu = reactive({
  open: false,
  mainRepoPath: '',
  isNonGit: false,
  top: 0,
  left: 0
})

const dropdownWorktrees = computed(() =>
  dropdown.open && dropdown.mainRepoPath ? ws.worktreesForMainRepo(dropdown.mainRepoPath) : []
)

function setTabRef(path: string, el: Element | ComponentPublicInstance | null) {
  if (el instanceof HTMLElement) {
    tabElementMap.set(path, el)
  } else {
    tabElementMap.delete(path)
  }
}

function repoName(path: string): string {
  const tab = ws.repoTabs[path]
  if (tab?.repoName) return tab.repoName
  const parts = path.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts[parts.length - 1] || path
}

function isNonGitGroup(path: string): boolean {
  return Boolean(ws.repoTabs[path]?.snapshot?.notGitRepo)
}

function groupWorktrees(path: string): WorktreeInfo[] {
  if (isNonGitGroup(path)) return []
  return ws.worktreesForMainRepo(path)
}

function hasMultiWorktrees(path: string): boolean {
  return !isNonGitGroup(path) && groupWorktrees(path).length >= 2
}

function isTabActive(path: string): boolean {
  return Boolean(ws.activeMainRepoPath && pathsEqual(path, ws.activeMainRepoPath))
}

function isWorktreeActive(wtPath: string): boolean {
  return Boolean(ws.activeRepoPath && pathsEqual(ws.activeRepoPath, wtPath))
}

function findTabByPath(path: string) {
  return (
    ws.repoTabs[path] ||
    Object.entries(ws.repoTabs).find(([p]) => pathsEqual(p, path))?.[1] ||
    null
  )
}

function hasRunningInPath(path: string): boolean {
  return term.hasRunningInRepo(path) || term.runningRepos.some((rp) => pathsEqual(rp, path))
}

function groupHasRunning(path: string): boolean {
  return ws.groupWorktreePaths(path).some((p) => hasRunningInPath(p))
}

function changeCountInPath(path: string): number {
  return findTabByPath(path)?.snapshot?.changes.length || 0
}

function activeWorktreePathForGroup(mainPath: string): string {
  if (isTabActive(mainPath) && ws.activeRepoPath) {
    return ws.activeRepoPath
  }
  const mainKey = normalizeRepoPathKey(mainPath)
  const remembered = mainKey ? ws.activeWorktreeByMainRepo[mainKey] : ''
  if (remembered && findTabByPath(remembered)) {
    return remembered
  }
  return mainPath
}

function groupChangeCount(mainPath: string): number {
  return changeCountInPath(activeWorktreePathForGroup(mainPath))
}

function tabTooltip(path: string): string {
  if (isNonGitGroup(path)) {
    return `${path}（普通文件夹 · 未初始化 Git）`
  }
  const list = groupWorktrees(path)
  if (list.length < 2) {
    return path
  }
  const activeWtPath = activeWorktreePathForGroup(path)
  const lines = [`${repoName(path)}（共 ${list.length} 个 Worktree，点击展开切换）`]
  for (const wt of list) {
    const flags: string[] = []
    if (pathsEqual(wt.path, activeWtPath)) flags.push('当前')
    if (hasRunningInPath(wt.path)) flags.push('运行中终端')
    if (ws.hasDirtyInRepo(wt.path)) flags.push('未保存')
    const cnt = changeCountInPath(wt.path)
    if (cnt > 0) flags.push(`${cnt} 处变更`)
    if (wt.isLocked) flags.push('已锁定')
    if (wt.isPrunable) flags.push('目录缺失')
    const statusText = flags.length > 0 ? flags.join('、') : '干净'
    lines.push(`${wt.isMain ? '[主]' : '[WT]'} ${formatWorktreeLabel(wt)} · ${statusText}`)
  }
  return lines.join('\n')
}

function closeDropdown() {
  dropdown.open = false
  dropdown.mainRepoPath = ''
  dropdownAnchorEl = null
}

function closeContextMenu() {
  contextMenu.open = false
  contextMenu.mainRepoPath = ''
  contextMenu.isNonGit = false
}

function closeAllMenus() {
  closeDropdown()
  closeContextMenu()
}

function clampDropdownPosition(anchor: HTMLElement) {
  const margin = 8
  const rect = anchor.getBoundingClientRect()
  const vw = window.innerWidth
  const vh = window.innerHeight
  const width = Math.min(340, Math.max(240, vw - margin * 2))
  let left = rect.left
  if (left + width > vw - margin) {
    left = Math.max(margin, vw - width - margin)
  }
  left = Math.max(margin, left)
  const top = Math.min(rect.bottom + 4, Math.max(margin, vh - 160))
  const maxHeight = Math.max(150, vh - top - margin)
  dropdown.width = width
  dropdown.left = Math.round(left)
  dropdown.top = Math.round(top)
  dropdown.maxHeight = Math.round(maxHeight)
}

async function openDropdown(path: string, anchor: HTMLElement) {
  closeContextMenu()
  dropdownAnchorEl = anchor
  dropdown.mainRepoPath = path
  clampDropdownPosition(anchor)
  dropdown.open = true
  await nextTick()
  if (!dropdown.open || !dropdownRef.value) return
  const margin = 8
  const menuRect = dropdownRef.value.getBoundingClientRect()
  if (dropdown.left + menuRect.width > window.innerWidth - margin) {
    dropdown.left = Math.max(margin, Math.round(window.innerWidth - menuRect.width - margin))
  }
  if (dropdown.top + menuRect.height > window.innerHeight - margin) {
    dropdown.maxHeight = Math.max(150, Math.round(window.innerHeight - dropdown.top - margin))
  }
}

async function openContextMenu(path: string, ev: MouseEvent) {
  closeDropdown()
  const margin = 8
  const estWidth = 200
  const estHeight = isNonGitGroup(path) ? 44 : 124
  let left = ev.clientX
  let top = ev.clientY
  if (left + estWidth > window.innerWidth - margin) {
    left = Math.max(margin, window.innerWidth - estWidth - margin)
  }
  if (top + estHeight > window.innerHeight - margin) {
    top = Math.max(margin, window.innerHeight - estHeight - margin)
  }
  contextMenu.mainRepoPath = path
  contextMenu.isNonGit = isNonGitGroup(path)
  contextMenu.left = Math.round(Math.max(margin, left))
  contextMenu.top = Math.round(Math.max(margin, top))
  contextMenu.open = true
  await nextTick()
  if (!contextMenu.open || !contextMenuRef.value) return
  const menuRect = contextMenuRef.value.getBoundingClientRect()
  if (contextMenu.left + menuRect.width > window.innerWidth - margin) {
    contextMenu.left = Math.max(margin, Math.round(window.innerWidth - menuRect.width - margin))
  }
  if (contextMenu.top + menuRect.height > window.innerHeight - margin) {
    contextMenu.top = Math.max(margin, Math.round(window.innerHeight - menuRect.height - margin))
  }
}

function handleTabClick(path: string, ev: MouseEvent) {
  closeContextMenu()
  if (!isTabActive(path)) {
    closeDropdown()
    void ws.switchRepo(path)
    emit('closeSettings')
    return
  }
  if (hasMultiWorktrees(path)) {
    if (dropdown.open && pathsEqual(dropdown.mainRepoPath, path)) {
      closeDropdown()
    } else {
      const anchor = (ev.currentTarget as HTMLElement | null) || tabElementMap.get(path)
      if (anchor) {
        void openDropdown(path, anchor)
      }
    }
    return
  }
  closeDropdown()
  emit('closeSettings')
}

function handleSelectWorktree(wt: WorktreeInfo) {
  const mainPath = dropdown.mainRepoPath
  closeDropdown()
  if (!mainPath) return
  if (wt.isPrunable) {
    ws.showNotice({
      type: 'warning',
      message: `Worktree「${formatWorktreeLabel(wt)}」目录已缺失，请在管理弹窗中清理失效记录 (Prune)`
    })
    emit('openManageWorktrees', mainPath)
    return
  }
  void ws.switchWorktree(mainPath, wt.path)
  emit('closeSettings')
}

function handleDropdownCreate() {
  const mainPath = dropdown.mainRepoPath
  closeDropdown()
  if (mainPath) {
    emit('openCreateWorktree', { mainRepoPath: mainPath })
  }
}

function handleDropdownManage() {
  const mainPath = dropdown.mainRepoPath
  closeDropdown()
  if (mainPath) {
    emit('openManageWorktrees', mainPath)
  }
}

function handleContextCreate() {
  const mainPath = contextMenu.mainRepoPath
  closeContextMenu()
  if (mainPath) {
    emit('openCreateWorktree', { mainRepoPath: mainPath })
  }
}

function handleContextManage() {
  const mainPath = contextMenu.mainRepoPath
  closeContextMenu()
  if (mainPath) {
    emit('openManageWorktrees', mainPath)
  }
}

function handleContextClose() {
  const mainPath = contextMenu.mainRepoPath
  closeContextMenu()
  if (mainPath) {
    emit('requestCloseRepo', mainPath)
  }
}

function onGlobalMousedown(ev: MouseEvent) {
  const target = ev.target as Node | null
  if (dropdown.open) {
    const insideMenu = Boolean(target && dropdownRef.value?.contains(target))
    const insideAnchor = Boolean(target && dropdownAnchorEl?.contains(target))
    if (!insideMenu && !insideAnchor) {
      closeDropdown()
    }
  }
  if (contextMenu.open) {
    const insideContext = Boolean(target && contextMenuRef.value?.contains(target))
    if (!insideContext) {
      closeContextMenu()
    }
  }
}

function onGlobalKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && (dropdown.open || contextMenu.open)) {
    ev.stopPropagation()
    closeAllMenus()
  }
}

function onGlobalScroll(ev: Event) {
  if (dropdown.open && ev.target instanceof Node && dropdownRef.value?.contains(ev.target)) {
    return
  }
  closeAllMenus()
}

function onGlobalResize() {
  closeAllMenus()
}

let listenersAttached = false
function attachGlobalListeners() {
  if (listenersAttached) return
  listenersAttached = true
  window.addEventListener('mousedown', onGlobalMousedown, true)
  window.addEventListener('keydown', onGlobalKeydown, true)
  window.addEventListener('scroll', onGlobalScroll, true)
  window.addEventListener('resize', onGlobalResize)
}

function detachGlobalListeners() {
  if (!listenersAttached) return
  listenersAttached = false
  window.removeEventListener('mousedown', onGlobalMousedown, true)
  window.removeEventListener('keydown', onGlobalKeydown, true)
  window.removeEventListener('scroll', onGlobalScroll, true)
  window.removeEventListener('resize', onGlobalResize)
}

watch(
  () => dropdown.open || contextMenu.open,
  (anyOpen) => {
    if (anyOpen) {
      attachGlobalListeners()
    } else {
      detachGlobalListeners()
    }
  }
)

watch(
  () => ws.openRepos.slice(),
  (repos) => {
    if (dropdown.open && !repos.some((p) => pathsEqual(p, dropdown.mainRepoPath))) {
      closeDropdown()
    }
    if (contextMenu.open && !repos.some((p) => pathsEqual(p, contextMenu.mainRepoPath))) {
      closeContextMenu()
    }
  }
)

onBeforeUnmount(() => {
  detachGlobalListeners()
  tabElementMap.clear()
})

function handleTitlebarDblClick(ev: MouseEvent) {
  const el = ev.target as HTMLElement | null
  if (el?.closest('.wails-no-drag, button, input, select, a')) return
  try {
    WindowToggleMaximise()
  } catch {
    // Ignore outside Wails desktop runtime
  }
}
</script>

<template>
  <div
    class="h-11 shrink-0 flex items-end pr-3 gap-1 select-none border-b wails-drag overflow-x-auto"
    :class="isMac ? 'pl-[78px]' : 'pl-3'"
    style="background: var(--gk-tabbar); border-color: var(--gk-border);"
    @dblclick="handleTitlebarDblClick"
  >
    <!-- Open / Import Button -->
    <button
      type="button"
      class="wails-no-drag self-center p-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
      style="color: var(--gk-muted);"
      :title="`打开或切换工程 (${mod}+P)`"
      @click="closeAllMenus(); emit('openPalette')"
    >
      <svg class="w-4 h-4" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6">
        <path d="M2 4.5A1.5 1.5 0 0 1 3.5 3h3l1.3 1.5h4.7A1.5 1.5 0 0 1 14 6v6a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 2 12V4.5z" />
      </svg>
    </button>

    <!-- Repo Tabs -->
    <div class="flex items-end gap-1 h-full pt-1.5 min-w-0">
      <div
        v-for="path in ws.openRepos"
        :key="path"
        :ref="(el) => setTabRef(path, el)"
        class="wails-no-drag group h-full px-3.5 rounded-t-md flex items-center gap-2 text-[13px] cursor-pointer shrink-0 transition-colors"
        :style="
          isTabActive(path)
            ? 'background: var(--gk-toolbar); color: var(--gk-text); border: 1px solid var(--gk-border); border-bottom-color: var(--gk-toolbar); font-weight: 600;'
            : 'background: transparent; color: var(--gk-muted); border: 1px solid transparent;'
        "
        :aria-haspopup="hasMultiWorktrees(path) ? 'menu' : undefined"
        :aria-expanded="hasMultiWorktrees(path) ? dropdown.open && pathsEqual(dropdown.mainRepoPath, path) : undefined"
        :title="tabTooltip(path)"
        @click="handleTabClick(path, $event)"
        @contextmenu.prevent.stop="openContextMenu(path, $event)"
      >
        <span
          class="w-2 h-2 rounded-full shrink-0"
          :class="groupHasRunning(path) ? 'animate-pulse' : ''"
          :style="{ background: groupHasRunning(path) ? 'var(--gk-green)' : 'var(--gk-dim)' }"
          :title="groupHasRunning(path) ? '该工程（含 Worktree）终端有后台运行进程' : '终端空闲'"
        />
        <span class="truncate max-w-[160px]">{{ repoName(path) }}</span>
        <span
          v-if="hasMultiWorktrees(path)"
          class="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded text-[11px] leading-none font-mono-code shrink-0 transition-colors"
          :style="
            dropdown.open && pathsEqual(dropdown.mainRepoPath, path)
              ? 'background: var(--gk-select); color: var(--gk-blue); border: 1px solid rgba(76, 139, 245, 0.45);'
              : 'background: var(--gk-inset); color: var(--gk-teal); border: 1px solid var(--gk-border);'
          "
          :title="`共 ${groupWorktrees(path).length} 个 Worktree${isTabActive(path) ? '（点击切换）' : ''}`"
        >
          <span>{{ groupWorktrees(path).length }}</span>
          <svg
            class="w-2.5 h-2.5 transition-transform"
            :class="dropdown.open && pathsEqual(dropdown.mainRepoPath, path) ? 'rotate-180' : ''"
            viewBox="0 0 12 12"
            fill="none"
            stroke="currentColor"
            stroke-width="1.8"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path d="m3 4.5 3 3 3-3" />
          </svg>
        </span>
        <span
          v-if="ws.hasDirtyInGroup(path)"
          class="w-2 h-2 rounded-full shrink-0"
          style="background: var(--gk-amber);"
          title="存在未保存的代码修改"
        />
        <span
          v-else-if="groupChangeCount(path) > 0"
          class="font-mono-code text-xs shrink-0"
          style="color: var(--gk-amber);"
          :title="`${groupChangeCount(path)} 处工作区变更`"
        >
          •{{ groupChangeCount(path) }}
        </span>
        <button
          type="button"
          class="wails-no-drag ml-0.5 px-1 rounded opacity-60 hover:opacity-100 hover:bg-[var(--gk-hover)] cursor-pointer text-sm leading-none"
          :title="isNonGitGroup(path) ? '关闭该文件夹标签' : '关闭该工程标签'"
          @click.stop="closeAllMenus(); emit('requestCloseRepo', path)"
        >
          ×
        </button>
      </div>
    </div>

    <!-- Add New Tab -->
    <button
      type="button"
      class="wails-no-drag self-center ml-0.5 p-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
      style="color: var(--gk-muted);"
      :title="`添加或导入本地仓库/文件夹 (${mod}+P)`"
      @click="closeAllMenus(); emit('openPalette')"
    >
      <svg class="w-4 h-4" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6">
        <path d="M8 3.5v9M3.5 8h9" />
      </svg>
    </button>

    <!-- Clone Git URL -->
    <button
      type="button"
      class="wails-no-drag self-center p-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 transition-colors"
      style="color: var(--gk-teal);"
      title="导入 Git 链接并自动克隆仓库"
      aria-label="导入 Git 链接"
      @click="closeAllMenus(); emit('openClone')"
    >
      <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
        <path d="M12 13v8" />
        <path d="m9 18 3 3 3-3" />
        <path d="M4 14.9A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.5 8.24" />
      </svg>
    </button>

    <div class="flex-1 min-w-[24px] h-full" />

    <!-- Right Utilities -->
    <div class="wails-no-drag flex items-center gap-2 self-center shrink-0">
      <span
        v-if="runningTotal > 0"
        class="hidden md:inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded text-xs"
        style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
      >
        <span class="w-2 h-2 rounded-full animate-pulse" style="background: var(--gk-green);" />
        <span>{{ runningTotal }} 终端保活中</span>
      </span>

      <button
        type="button"
        class="w-7 h-7 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-center transition-colors"
        :style="{
          border: `1px solid ${props.settingsOpen ? 'var(--gk-blue)' : 'transparent'}`,
          color: props.settingsOpen ? '#8ab4ff' : 'var(--gk-muted)',
          background: props.settingsOpen ? 'rgba(76, 139, 245, 0.18)' : 'transparent'
        }"
        title="应用设置（主题、字体与 AI 模型配置）"
        aria-label="应用设置"
        @click="closeAllMenus(); emit('toggleSettings')"
      >
        <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
          <circle cx="12" cy="12" r="3" />
          <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
        </svg>
      </button>
    </div>

    <!-- Worktree Group Dropdown (Teleported to avoid overflow clipping) -->
    <Teleport to="body">
      <div
        v-if="dropdown.open"
        ref="dropdownRef"
        role="menu"
        aria-label="切换 Worktree"
        class="gk-shell wails-no-drag fixed z-[45] rounded-lg border shadow-2xl flex flex-col overflow-hidden select-none"
        :class="ws.theme === 'light' ? 'gk-light' : ''"
        :style="{
          top: `${dropdown.top}px`,
          left: `${dropdown.left}px`,
          width: `${dropdown.width}px`,
          maxHeight: `${dropdown.maxHeight}px`,
          background: 'var(--gk-right)',
          borderColor: 'var(--gk-border)',
          color: 'var(--gk-text)'
        }"
        @contextmenu.prevent
      >
        <div
          class="px-3 py-2 border-b flex items-center justify-between gap-2 shrink-0 text-[11.5px]"
          style="background: var(--gk-toolbar); border-color: var(--gk-divider); color: var(--gk-muted);"
        >
          <span class="font-medium truncate">{{ repoName(dropdown.mainRepoPath) }} · Worktrees</span>
          <span class="font-mono-code shrink-0">{{ dropdownWorktrees.length }} 个</span>
        </div>

        <div class="flex-1 overflow-y-auto py-1">
          <button
            v-for="wt in dropdownWorktrees"
            :key="wt.path"
            type="button"
            role="menuitem"
            class="w-full text-left px-3 py-2 flex flex-col gap-0.5 cursor-pointer transition-colors hover:bg-[var(--gk-hover)]"
            :style="
              isWorktreeActive(wt.path)
                ? 'background: var(--gk-select);'
                : wt.isPrunable
                  ? 'background: rgba(226, 164, 59, 0.06);'
                  : undefined
            "
            @click="handleSelectWorktree(wt)"
          >
            <div class="flex items-center gap-1.5 min-w-0">
              <span
                v-if="hasRunningInPath(wt.path)"
                class="w-2 h-2 rounded-full shrink-0 animate-pulse"
                style="background: var(--gk-green);"
                title="该 Worktree 终端有运行中进程"
              />
              <span
                v-if="wt.isMain"
                class="px-1 py-0.5 leading-none rounded text-[10.5px] font-bold shrink-0"
                style="background: rgba(76, 139, 245, 0.18); color: var(--gk-blue);"
              >
                主
              </span>
              <span
                class="font-mono-code text-[12.5px] font-medium truncate flex-1"
                :style="wt.isPrunable ? 'color: var(--gk-amber);' : 'color: var(--gk-text);'"
                :title="formatWorktreeLabel(wt)"
              >
                {{ formatWorktreeLabel(wt) }}
              </span>
              <span
                v-if="isWorktreeActive(wt.path)"
                class="px-1 py-0.5 leading-none rounded text-[10.5px] font-medium shrink-0"
                style="background: rgba(56, 161, 105, 0.18); color: var(--gk-green);"
              >
                当前
              </span>
              <span
                v-if="ws.hasDirtyInRepo(wt.path)"
                class="w-2 h-2 rounded-full shrink-0"
                style="background: var(--gk-amber);"
                title="存在未保存的代码修改"
              />
              <span
                v-else-if="changeCountInPath(wt.path) > 0"
                class="font-mono-code text-[11px] shrink-0"
                style="color: var(--gk-amber);"
                :title="`${changeCountInPath(wt.path)} 处工作区变更`"
              >
                •{{ changeCountInPath(wt.path) }}
              </span>
              <span
                v-if="wt.isLocked"
                class="px-1 py-0.5 leading-none rounded text-[10.5px] font-medium shrink-0"
                style="background: rgba(177, 92, 230, 0.16); color: var(--gk-purple);"
                :title="wt.lockReason ? `已锁定：${wt.lockReason}` : '已锁定'"
              >
                已锁定
              </span>
              <span
                v-if="wt.isPrunable"
                class="px-1 py-0.5 leading-none rounded text-[10.5px] font-medium shrink-0"
                style="background: rgba(226, 164, 59, 0.2); color: var(--gk-amber);"
                :title="wt.pruneReason || '目录缺失，点击前往管理弹窗清理'"
              >
                目录缺失
              </span>
            </div>
            <div class="font-mono-code text-[11px] truncate" style="color: var(--gk-dim);" :title="wt.path">
              {{ wt.path }}
            </div>
          </button>
        </div>

        <div
          class="border-t py-1 shrink-0"
          style="background: var(--gk-toolbar); border-color: var(--gk-divider);"
        >
          <button
            type="button"
            role="menuitem"
            class="w-full text-left px-3 py-1.5 text-xs font-medium flex items-center gap-2 cursor-pointer hover:bg-[var(--gk-hover)]"
            style="color: var(--gk-teal);"
            @click="handleDropdownCreate"
          >
            <span>+ 新建 Worktree...</span>
          </button>
          <button
            type="button"
            role="menuitem"
            class="w-full text-left px-3 py-1.5 text-xs flex items-center gap-2 cursor-pointer hover:bg-[var(--gk-hover)]"
            style="color: var(--gk-text);"
            @click="handleDropdownManage"
          >
            <span>管理 / 清理...</span>
          </button>
        </div>
      </div>

      <!-- Tab Right-Click Context Menu -->
      <div
        v-if="contextMenu.open"
        ref="contextMenuRef"
        role="menu"
        aria-label="工程标签操作菜单"
        class="gk-shell wails-no-drag fixed z-[45] min-w-[184px] py-1 rounded-lg border shadow-2xl select-none text-[12.5px]"
        :class="ws.theme === 'light' ? 'gk-light' : ''"
        :style="{
          top: `${contextMenu.top}px`,
          left: `${contextMenu.left}px`,
          background: 'var(--gk-right)',
          borderColor: 'var(--gk-border)',
          color: 'var(--gk-text)'
        }"
        @contextmenu.prevent
      >
        <template v-if="!contextMenu.isNonGit">
          <button
            type="button"
            role="menuitem"
            class="w-full text-left px-3 py-1.5 cursor-pointer hover:bg-[var(--gk-hover)]"
            style="color: var(--gk-text);"
            @click="handleContextCreate"
          >
            新建 Worktree...
          </button>
          <button
            type="button"
            role="menuitem"
            class="w-full text-left px-3 py-1.5 cursor-pointer hover:bg-[var(--gk-hover)]"
            style="color: var(--gk-text);"
            @click="handleContextManage"
          >
            管理 / 清理 Worktrees...
          </button>
          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />
        </template>
        <button
          type="button"
          role="menuitem"
          class="w-full text-left px-3 py-1.5 cursor-pointer hover:bg-[var(--gk-hover)]"
          style="color: var(--gk-red);"
          @click="handleContextClose"
        >
          {{ contextMenu.isNonGit ? '关闭该文件夹标签' : '关闭该工程标签' }}
        </button>
      </div>
    </Teleport>
  </div>
</template>
