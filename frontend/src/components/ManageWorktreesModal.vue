<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { WorktreeInfo, WorktreeStatusSummary } from '../api/wails'
import { useTerminalStore } from '../stores/terminal'
import { useWorkspaceStore } from '../stores/workspace'
import { formatWorktreeLabel, pathsEqual } from '../utils/worktreeHelpers'

const props = defineProps<{
  open: boolean
  mainRepoPath: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'openCreate'): void
}>()

const ws = useWorkspaceStore()
const term = useTerminalStore()

const refreshing = ref(false)
const busyAction = ref(false)
const panelError = ref('')

// Inline lock state
const lockingTargetPath = ref('')
const lockReason = ref('')

// Safe removal sub-dialog state
const removeTarget = ref<WorktreeInfo | null>(null)
const inspecting = ref(false)
const inspectError = ref('')
const removeSummary = ref<WorktreeStatusSummary | null>(null)
const forceRemove = ref(false)
const forceOptionRevealed = ref(false)
const deleteBranch = ref(false)
const forceDeleteBranch = ref(false)
const removing = ref(false)
const removeError = ref('')
const removeRawDetail = ref('')

const isMac = computed(() => (ws.envInfo?.os || '').toLowerCase() === 'darwin')
const fileManagerLabel = computed(() => (isMac.value ? '访达' : '文件管理器'))

const worktrees = computed(() => ws.worktreesForMainRepo(props.mainRepoPath))
const prunableCount = computed(() => worktrees.value.filter((wt) => wt.isPrunable).length)

const mainRepoName = computed(() => {
  const raw = (props.mainRepoPath || '').trim().replace(/[\\/]+$/, '')
  if (!raw) return ''
  const idx = Math.max(raw.lastIndexOf('/'), raw.lastIndexOf('\\'))
  return idx >= 0 ? raw.slice(idx + 1) : raw
})

function isActiveWorktree(wt: WorktreeInfo): boolean {
  return Boolean(ws.activeRepoPath && pathsEqual(ws.activeRepoPath, wt.path))
}

function isLockingRow(wt: WorktreeInfo): boolean {
  return Boolean(lockingTargetPath.value && pathsEqual(lockingTargetPath.value, wt.path))
}

function cachedChangeCount(wtPath: string): number | null {
  const tab =
    ws.repoTabs[wtPath] || Object.entries(ws.repoTabs).find(([p]) => pathsEqual(p, wtPath))?.[1]
  if (!tab?.snapshot) return null
  return tab.snapshot.changes.length
}

function isTerminalRunning(wtPath: string): boolean {
  return term.hasRunningInRepo(wtPath) || term.runningRepos.some((p) => pathsEqual(p, wtPath))
}

function terminalSessionPathsFor(wtPath: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  const add = (p: string) => {
    if (!p || seen.has(p)) return
    seen.add(p)
    out.push(p)
  }
  if (term.sessionsForRepo(wtPath).length > 0) add(wtPath)
  for (const s of term.sessions) {
    if (pathsEqual(s.repoPath, wtPath)) add(s.repoPath)
  }
  for (const rp of term.runningRepos) {
    if (pathsEqual(rp, wtPath)) add(rp)
  }
  return out
}

const removeTargetHasEditorDirty = computed(() =>
  removeTarget.value ? ws.hasDirtyInRepo(removeTarget.value.path) : false
)

const removeTargetHasRunningTerminal = computed(() =>
  removeTarget.value ? isTerminalRunning(removeTarget.value.path) : false
)

const removeTargetHasAnyTerminal = computed(() =>
  removeTarget.value ? terminalSessionPathsFor(removeTarget.value.path).length > 0 : false
)

const removeHasWorkingChanges = computed(() => {
  if (!removeSummary.value) return false
  return removeSummary.value.changeCount > 0 || removeSummary.value.untrackedCount > 0
})

const showForceRemoveCheckbox = computed(() =>
  Boolean(
    removeHasWorkingChanges.value ||
      inspectError.value ||
      removeTargetHasEditorDirty.value ||
      forceOptionRevealed.value
  )
)

const canOfferDeleteBranch = computed(() => {
  const wt = removeTarget.value
  const summary = removeSummary.value
  if (!wt || !summary) return false
  return Boolean(!wt.isDetached && wt.branch && !summary.isProtectedBranch)
})

const needsForceDeleteBranchConfirm = computed(() =>
  Boolean(canOfferDeleteBranch.value && deleteBranch.value && removeSummary.value && !removeSummary.value.branchMerged)
)

const canConfirmRemove = computed(() => {
  if (!removeTarget.value || inspecting.value || removing.value) return false
  if ((removeHasWorkingChanges.value || inspectError.value || removeTargetHasEditorDirty.value) && !forceRemove.value) return false
  if (needsForceDeleteBranchConfirm.value && !forceDeleteBranch.value) return false
  return true
})

async function refreshList() {
  if (!props.mainRepoPath || refreshing.value) return
  refreshing.value = true
  panelError.value = ''
  try {
    await Promise.all([ws.refreshWorktrees(props.mainRepoPath), term.pollRunningRepos()])
  } catch (err) {
    panelError.value = `刷新 Worktree 列表失败：${err instanceof Error ? err.message : String(err)}`
  } finally {
    refreshing.value = false
  }
}

async function handlePrune() {
  if (!props.mainRepoPath || busyAction.value || removing.value) return
  busyAction.value = true
  panelError.value = ''
  try {
    const res = await api.pruneWorktrees(props.mainRepoPath)
    await ws.refreshWorktrees(props.mainRepoPath)
    if (!res.success) {
      panelError.value = res.message || '清理失效 Worktree 记录失败'
      ws.showNotice({
        type: 'error',
        message: res.message || '清理失效 Worktree 记录失败',
        rawDetail: res.stderr || res.stdout
      })
      return
    }
    const detail = (res.stdout || res.stderr || '').trim()
    ws.showNotice({
      type: 'success',
      message: detail ? `${res.message || '已清理失效记录'}：${detail}` : res.message || '已清理失效的 Worktree 记录'
    })
  } catch (err) {
    panelError.value = `清理失效记录失败：${err instanceof Error ? err.message : String(err)}`
  } finally {
    busyAction.value = false
  }
}

async function handleSwitch(wt: WorktreeInfo) {
  if (wt.isPrunable || isActiveWorktree(wt) || busyAction.value) return
  busyAction.value = true
  panelError.value = ''
  try {
    await ws.switchWorktree(props.mainRepoPath, wt.path)
    const tabErr = ws.repoTabs[wt.path]?.error
    if (tabErr) {
      panelError.value = `切换后加载失败：${tabErr}`
      return
    }
    ws.showNotice({
      type: 'info',
      message: `已切换至 Worktree：${formatWorktreeLabel(wt)}`
    })
    emit('close')
  } catch (err) {
    panelError.value = `切换 Worktree 失败：${err instanceof Error ? err.message : String(err)}`
  } finally {
    busyAction.value = false
  }
}

async function handleReveal(wt: WorktreeInfo) {
  if (wt.isPrunable) return
  panelError.value = ''
  try {
    await api.revealInFileManager(wt.path, '')
  } catch (err) {
    panelError.value = `在${fileManagerLabel.value}中打开失败：${err instanceof Error ? err.message : String(err)}`
  }
}

async function handleOpenExternalTerminal(wt: WorktreeInfo) {
  if (wt.isPrunable) return
  panelError.value = ''
  try {
    await api.openExternalTerminal(wt.path)
  } catch (err) {
    panelError.value = `打开外部终端失败：${err instanceof Error ? err.message : String(err)}`
  }
}

function openLockEditor(wt: WorktreeInfo) {
  if (wt.isMain || busyAction.value) return
  panelError.value = ''
  lockingTargetPath.value = wt.path
  lockReason.value = ''
}

function cancelLockEditor() {
  lockingTargetPath.value = ''
  lockReason.value = ''
}

function onLockReasonEnter(ev: KeyboardEvent, wt: WorktreeInfo) {
  if (ev.isComposing) return
  ev.preventDefault()
  void confirmLock(wt)
}

async function confirmLock(wt: WorktreeInfo) {
  if (wt.isMain || busyAction.value) return
  busyAction.value = true
  panelError.value = ''
  try {
    const res = await api.lockWorktree(props.mainRepoPath, wt.path, lockReason.value.trim())
    if (!res.success) {
      panelError.value = res.message || '锁定 Worktree 失败'
      ws.showNotice({
        type: 'error',
        message: res.message || '锁定 Worktree 失败',
        rawDetail: res.stderr || res.stdout
      })
      return
    }
    cancelLockEditor()
    await ws.refreshWorktrees(props.mainRepoPath)
    ws.showNotice({
      type: 'success',
      message: res.message || `已锁定 Worktree：${formatWorktreeLabel(wt)}`
    })
  } catch (err) {
    panelError.value = `锁定 Worktree 失败：${err instanceof Error ? err.message : String(err)}`
  } finally {
    busyAction.value = false
  }
}

async function handleUnlock(wt: WorktreeInfo) {
  if (wt.isMain || busyAction.value) return
  busyAction.value = true
  panelError.value = ''
  try {
    const res = await api.unlockWorktree(props.mainRepoPath, wt.path)
    if (!res.success) {
      panelError.value = res.message || '解锁 Worktree 失败'
      ws.showNotice({
        type: 'error',
        message: res.message || '解锁 Worktree 失败',
        rawDetail: res.stderr || res.stdout
      })
      return
    }
    await ws.refreshWorktrees(props.mainRepoPath)
    ws.showNotice({
      type: 'success',
      message: res.message || `已解锁 Worktree：${formatWorktreeLabel(wt)}`
    })
  } catch (err) {
    panelError.value = `解锁 Worktree 失败：${err instanceof Error ? err.message : String(err)}`
  } finally {
    busyAction.value = false
  }
}

function handleRemoveClick(wt: WorktreeInfo) {
  if (wt.isMain || busyAction.value || removing.value) return
  if (wt.isLocked) {
    const tip = wt.lockReason
      ? `该 Worktree 已被锁定（${wt.lockReason}），请先解锁后再移除`
      : '该 Worktree 已被锁定，请先解锁后再移除'
    panelError.value = tip
    ws.showNotice({ type: 'warning', message: tip })
    return
  }
  cancelLockEditor()
  void openRemoveDialog(wt)
}

async function inspectTarget(wt: WorktreeInfo) {
  inspecting.value = true
  inspectError.value = ''
  removeSummary.value = null
  try {
    const [summary] = await Promise.all([
      api.inspectWorktreeRemoval(props.mainRepoPath, wt.path),
      term.pollRunningRepos()
    ])
    if (!removeTarget.value || !pathsEqual(removeTarget.value.path, wt.path)) return
    removeSummary.value = summary
    if (summary.isProtectedBranch) {
      deleteBranch.value = false
      forceDeleteBranch.value = false
    }
  } catch (err) {
    if (!removeTarget.value || !pathsEqual(removeTarget.value.path, wt.path)) return
    inspectError.value = err instanceof Error ? err.message : String(err)
  } finally {
    if (removeTarget.value && pathsEqual(removeTarget.value.path, wt.path)) {
      inspecting.value = false
    }
  }
}

async function openRemoveDialog(wt: WorktreeInfo) {
  panelError.value = ''
  removeTarget.value = wt
  inspectError.value = ''
  removeSummary.value = null
  forceRemove.value = false
  forceOptionRevealed.value = false
  deleteBranch.value = false
  forceDeleteBranch.value = false
  removeError.value = ''
  removeRawDetail.value = ''
  await inspectTarget(wt)
}

function resetRemoveDialog() {
  removeTarget.value = null
  inspecting.value = false
  inspectError.value = ''
  removeSummary.value = null
  forceRemove.value = false
  forceOptionRevealed.value = false
  deleteBranch.value = false
  forceDeleteBranch.value = false
  removeError.value = ''
  removeRawDetail.value = ''
}

function closeRemoveDialog() {
  if (removing.value) return
  resetRemoveDialog()
}

watch(deleteBranch, (checked) => {
  if (!checked) {
    forceDeleteBranch.value = false
  }
})

async function confirmRemove() {
  const wt = removeTarget.value
  if (!wt || !canConfirmRemove.value) return

  removing.value = true
  removeError.value = ''
  removeRawDetail.value = ''
  try {
    const sessionPaths = terminalSessionPathsFor(wt.path)
    if (sessionPaths.length > 0) {
      for (const sp of sessionPaths) {
        await term.closeRepoSessions(sp)
      }
    }

    const shouldDeleteBranch = canOfferDeleteBranch.value && deleteBranch.value
    const shouldForceDeleteBranch =
      shouldDeleteBranch && Boolean(removeSummary.value && !removeSummary.value.branchMerged && forceDeleteBranch.value)

    const res = await api.removeWorktree({
      mainRepoPath: props.mainRepoPath,
      targetPath: wt.path,
      force: forceRemove.value,
      deleteBranch: shouldDeleteBranch,
      forceDeleteBranch: shouldForceDeleteBranch
    })

    if (res.success) {
      await ws.handleWorktreeRemoved(props.mainRepoPath, wt.path)
      ws.showNotice({
        type: 'success',
        message: res.message || `已移除 Worktree：${formatWorktreeLabel(wt)}`
      })
      resetRemoveDialog()
      return
    }

    // Handle partial success (worktree removed, branch deletion failed)
    const refreshed = await ws.refreshWorktrees(props.mainRepoPath)
    const stillExists = refreshed.some((item) => pathsEqual(item.path, wt.path))
    const partialRemoved =
      Boolean(res.message && res.message.startsWith('已移除 Worktree，但')) || (refreshed.length > 0 && !stillExists)
    if (partialRemoved) {
      await ws.handleWorktreeRemoved(props.mainRepoPath, wt.path)
      ws.showNotice({
        type: 'error',
        message: res.message || '已移除 Worktree，但删除关联分支失败',
        rawDetail: res.stderr || res.stdout
      })
      panelError.value = res.message || '已移除 Worktree，但删除关联分支失败'
      resetRemoveDialog()
      return
    }

    removeError.value = res.message || '移除 Worktree 失败'
    removeRawDetail.value = (res.stderr || res.stdout || '').trim()
    forceOptionRevealed.value = true
  } catch (err) {
    removeError.value = err instanceof Error ? err.message : String(err)
    removeRawDetail.value = ''
    forceOptionRevealed.value = true
  } finally {
    removing.value = false
  }
}

function handleOpenCreate() {
  if (busyAction.value || removing.value) return
  emit('openCreate')
}

function onKeydown(ev: KeyboardEvent) {
  if (!props.open || ev.key !== 'Escape') return
  if (removeTarget.value) {
    if (!removing.value) {
      ev.stopPropagation()
      closeRemoveDialog()
    }
    return
  }
  if (lockingTargetPath.value) {
    if (!busyAction.value) {
      ev.stopPropagation()
      cancelLockEditor()
    }
    return
  }
  if (!busyAction.value) {
    ev.stopPropagation()
    emit('close')
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      panelError.value = ''
      cancelLockEditor()
      resetRemoveDialog()
      void refreshList()
      window.addEventListener('keydown', onKeydown)
    } else {
      window.removeEventListener('keydown', onKeydown)
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-center justify-center p-4"
    style="background: rgba(0, 0, 0, 0.58); backdrop-filter: blur(3px);"
    @click.self="!busyAction && !removing && !removeTarget && emit('close')"
  >
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="manage-worktrees-modal-title"
      class="relative w-full max-w-3xl rounded-xl border shadow-2xl overflow-hidden flex flex-col max-h-[86vh]"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-5 py-3.5 border-b flex items-center justify-between gap-3 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2.5 min-w-0">
          <span
            class="w-7 h-7 rounded-lg flex items-center justify-center shrink-0"
            style="background: rgba(76, 139, 245, 0.16); color: var(--gk-blue);"
          >
            <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="6" cy="6" r="2.5" />
              <circle cx="6" cy="18" r="2.5" />
              <circle cx="18" cy="12" r="2.5" />
              <path d="M6 8.5v7M8.5 18C12.5 18 13.5 12 15.5 12" />
            </svg>
          </span>
          <div class="min-w-0">
            <h2 id="manage-worktrees-modal-title" class="text-sm font-semibold leading-tight">管理 Worktrees</h2>
            <p v-if="mainRepoName" class="text-[11.5px] font-mono-code truncate" style="color: var(--gk-muted);" :title="mainRepoPath">
              {{ mainRepoName }} · 共 {{ worktrees.length }} 个工作树
            </p>
          </div>
        </div>

        <button
          type="button"
          class="w-7 h-7 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="color: var(--gk-muted);"
          :disabled="busyAction || removing"
          aria-label="关闭管理 Worktrees 弹窗"
          title="关闭"
          @click="emit('close')"
        >
          ✕
        </button>
      </div>

      <!-- Top Action Bar -->
      <div
        class="px-5 py-2.5 border-b flex flex-wrap items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-inset); border-color: var(--gk-divider);"
      >
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="px-3 py-1.5 rounded-lg text-xs font-semibold cursor-pointer inline-flex items-center gap-1.5 disabled:opacity-50"
            style="background: var(--gk-blue); color: #ffffff;"
            :disabled="busyAction || removing"
            @click="handleOpenCreate"
          >
            <span>+ 新建 Worktree...</span>
          </button>

          <button
            type="button"
            class="px-3 py-1.5 rounded-lg border text-xs font-medium cursor-pointer inline-flex items-center gap-1.5 hover:bg-[var(--gk-hover)] disabled:opacity-50"
            :style="
              prunableCount > 0
                ? 'background: rgba(226, 164, 59, 0.14); border-color: rgba(226, 164, 59, 0.5); color: var(--gk-amber);'
                : 'border-color: var(--gk-border); color: var(--gk-text);'
            "
            :disabled="busyAction || removing"
            title="清理磁盘目录已删除的失效 Worktree 元数据"
            @click="handlePrune"
          >
            <span>清理失效记录 (Prune)</span>
            <span
              v-if="prunableCount > 0"
              class="px-1.5 py-0.5 leading-none rounded-full text-[11px] font-bold font-mono-code"
              style="background: rgba(226, 164, 59, 0.22); color: var(--gk-amber);"
            >
              {{ prunableCount }}
            </span>
          </button>
        </div>

        <button
          type="button"
          class="px-2.5 py-1.5 rounded-lg border text-xs font-medium cursor-pointer inline-flex items-center gap-1.5 hover:bg-[var(--gk-hover)] disabled:opacity-50"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          :disabled="refreshing || busyAction"
          @click="refreshList"
        >
          <svg
            class="w-3.5 h-3.5 shrink-0"
            :class="{ 'animate-spin': refreshing }"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path d="M21 12a9 9 0 1 1-2.64-6.36" />
            <path d="M21 3v6h-6" />
          </svg>
          <span>{{ refreshing ? '刷新中...' : '刷新' }}</span>
        </button>
      </div>

      <!-- Error Banner -->
      <div
        v-if="panelError"
        role="alert"
        class="mx-5 mt-3 px-3 py-2 rounded-lg border text-xs flex items-start justify-between gap-2 shrink-0"
        style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.45); color: var(--gk-red);"
      >
        <span class="break-words">{{ panelError }}</span>
        <button type="button" class="shrink-0 opacity-75 hover:opacity-100 cursor-pointer" aria-label="关闭错误提示" @click="panelError = ''">✕</button>
      </div>

      <!-- Worktree List -->
      <div class="p-5 space-y-2.5 overflow-y-auto flex-1">
        <div
          v-if="worktrees.length === 0"
          class="py-10 text-center text-xs"
          style="color: var(--gk-dim);"
        >
          {{ refreshing ? '正在读取 Worktree 列表...' : '暂未检测到 Worktree 条目，可点击「刷新」重试。' }}
        </div>

        <div
          v-for="wt in worktrees"
          :key="wt.path"
          class="rounded-lg border p-3.5 space-y-2.5 transition-colors"
          :style="
            isActiveWorktree(wt)
              ? 'background: var(--gk-select); border-color: rgba(76, 139, 245, 0.45);'
              : wt.isPrunable
                ? 'background: rgba(226, 164, 59, 0.06); border-color: rgba(226, 164, 59, 0.35);'
                : 'background: var(--gk-inset); border-color: var(--gk-border);'
          "
        >
          <div class="flex flex-wrap items-start justify-between gap-3">
            <!-- Left Info -->
            <div class="min-w-0 flex-1 space-y-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <span
                  v-if="wt.isMain"
                  class="px-1.5 py-0.5 rounded text-[11px] font-bold shrink-0"
                  style="background: rgba(76, 139, 245, 0.18); color: var(--gk-blue);"
                >
                  主
                </span>
                <span
                  v-if="isActiveWorktree(wt)"
                  class="px-1.5 py-0.5 rounded text-[11px] font-medium shrink-0"
                  style="background: rgba(56, 161, 105, 0.18); color: var(--gk-green);"
                >
                  当前
                </span>
                <span
                  v-if="isTerminalRunning(wt.path)"
                  class="w-2 h-2 rounded-full shrink-0"
                  style="background: var(--gk-green);"
                  title="该 Worktree 有运行中的内置终端"
                  aria-label="运行中的内置终端"
                />
                <span class="font-mono-code text-[13px] font-semibold truncate" :title="formatWorktreeLabel(wt)">
                  {{ formatWorktreeLabel(wt) }}
                </span>

                <span
                  v-if="wt.isLocked"
                  class="px-1.5 py-0.5 rounded text-[11px] font-medium inline-flex items-center gap-1 shrink-0"
                  style="background: rgba(177, 92, 230, 0.16); color: var(--gk-purple);"
                  :title="wt.lockReason ? `已锁定：${wt.lockReason}` : '已锁定'"
                >
                  <svg class="w-3 h-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                    <rect x="5" y="11" width="14" height="10" rx="2" />
                    <path d="M8 11V7a4 4 0 0 1 8 0v4" />
                  </svg>
                  <span>已锁定</span>
                </span>

                <span
                  v-if="wt.isPrunable"
                  class="px-1.5 py-0.5 rounded text-[11px] font-medium shrink-0"
                  style="background: rgba(226, 164, 59, 0.18); color: var(--gk-amber);"
                  :title="wt.pruneReason || '目录已缺失，可执行「清理失效记录 (Prune)」'"
                >
                  目录缺失
                </span>

                <span
                  v-if="cachedChangeCount(wt.path) !== null && (cachedChangeCount(wt.path) || 0) > 0"
                  class="px-1.5 py-0.5 rounded text-[11px] font-mono-code shrink-0"
                  style="background: rgba(63, 182, 198, 0.14); color: var(--gk-teal);"
                >
                  {{ cachedChangeCount(wt.path) }} 处改动
                </span>

                <span
                  v-if="ws.hasDirtyInRepo(wt.path)"
                  class="px-1.5 py-0.5 rounded text-[11px] font-medium shrink-0"
                  style="background: rgba(229, 83, 75, 0.14); color: var(--gk-red);"
                >
                  未保存
                </span>
              </div>

              <div class="font-mono-code text-[11.5px] truncate" style="color: var(--gk-muted);" :title="wt.path">
                {{ wt.path }}
              </div>

              <div v-if="wt.isLocked && wt.lockReason" class="text-[11.5px]" style="color: var(--gk-purple);">
                锁定原因：{{ wt.lockReason }}
              </div>
              <div v-if="wt.isPrunable && wt.pruneReason" class="text-[11.5px]" style="color: var(--gk-amber);">
                失效说明：{{ wt.pruneReason }}
              </div>
            </div>

            <!-- Right Row Actions -->
            <div class="flex flex-wrap items-center gap-1.5 shrink-0">
              <button
                type="button"
                class="px-2.5 py-1 rounded border text-xs font-medium cursor-pointer hover:bg-[var(--gk-hover)] disabled:opacity-40 disabled:cursor-not-allowed"
                style="border-color: var(--gk-border); color: var(--gk-text);"
                :disabled="wt.isPrunable || isActiveWorktree(wt) || busyAction"
                :title="wt.isPrunable ? '目录缺失，无法切换' : isActiveWorktree(wt) ? '当前已在此 Worktree' : '切换到此 Worktree'"
                @click="handleSwitch(wt)"
              >
                切换
              </button>

              <button
                type="button"
                class="px-2 py-1 rounded border text-xs cursor-pointer hover:bg-[var(--gk-hover)] disabled:opacity-40 disabled:cursor-not-allowed"
                style="border-color: var(--gk-border); color: var(--gk-text);"
                :disabled="wt.isPrunable"
                :title="wt.isPrunable ? '目录缺失，无法打开' : `在${fileManagerLabel}中打开`"
                @click="handleReveal(wt)"
              >
                {{ fileManagerLabel }}
              </button>

              <button
                type="button"
                class="px-2 py-1 rounded border text-xs cursor-pointer hover:bg-[var(--gk-hover)] disabled:opacity-40 disabled:cursor-not-allowed"
                style="border-color: var(--gk-border); color: var(--gk-text);"
                :disabled="wt.isPrunable"
                :title="wt.isPrunable ? '目录缺失，无法打开外部终端' : '在外部终端中打开'"
                @click="handleOpenExternalTerminal(wt)"
              >
                外部终端
              </button>

              <button
                v-if="wt.isLocked"
                type="button"
                class="px-2 py-1 rounded border text-xs cursor-pointer hover:bg-[var(--gk-hover)] disabled:opacity-40 disabled:cursor-not-allowed"
                style="border-color: rgba(177, 92, 230, 0.45); color: var(--gk-purple);"
                :disabled="wt.isMain || busyAction"
                :title="wt.isMain ? '主仓库不支持锁定/解锁' : '解除锁定'"
                @click="handleUnlock(wt)"
              >
                解锁
              </button>
              <button
                v-else
                type="button"
                class="px-2 py-1 rounded border text-xs cursor-pointer hover:bg-[var(--gk-hover)] disabled:opacity-40 disabled:cursor-not-allowed"
                style="border-color: var(--gk-border); color: var(--gk-text);"
                :disabled="wt.isMain || busyAction"
                :title="wt.isMain ? '主仓库不支持锁定' : '锁定 Worktree（防止误删或被 Prune 清理）'"
                @click="openLockEditor(wt)"
              >
                锁定
              </button>

              <button
                type="button"
                class="px-2 py-1 rounded border text-xs cursor-pointer hover:bg-[var(--gk-hover)] disabled:opacity-40 disabled:cursor-not-allowed"
                :class="{ 'opacity-55': wt.isLocked && !wt.isMain }"
                :style="
                  wt.isMain
                    ? 'border-color: var(--gk-divider); color: var(--gk-dim);'
                    : wt.isLocked
                      ? 'border-color: rgba(177, 92, 230, 0.35); color: var(--gk-muted);'
                      : 'border-color: rgba(229, 83, 75, 0.45); color: var(--gk-red);'
                "
                :disabled="wt.isMain || busyAction"
                :aria-disabled="wt.isLocked && !wt.isMain ? 'true' : undefined"
                :title="
                  wt.isMain
                    ? '主仓库不可移除'
                    : wt.isLocked
                      ? '该 Worktree 已锁定，请先解锁后再移除'
                      : '安全移除 Worktree'
                "
                @click="handleRemoveClick(wt)"
              >
                移除
              </button>
            </div>
          </div>

          <!-- Inline Lock Reason Input -->
          <div
            v-if="isLockingRow(wt)"
            class="pt-2.5 border-t flex flex-wrap items-center gap-2"
            style="border-color: var(--gk-divider);"
          >
            <input
              v-model="lockReason"
              type="text"
              autofocus
              :disabled="busyAction"
              placeholder="输入锁定原因（可选，例如：临时调试中 / 移动硬盘离线）"
              class="flex-1 min-w-[200px] px-2.5 py-1.5 rounded border text-xs focus:outline-none disabled:opacity-55"
              style="background: var(--gk-canvas); border-color: var(--gk-border); color: var(--gk-text);"
              @keydown.enter="onLockReasonEnter($event, wt)"
            />
            <button
              type="button"
              class="px-3 py-1.5 rounded text-xs font-medium cursor-pointer disabled:opacity-50"
              style="background: var(--gk-purple); color: #ffffff;"
              :disabled="busyAction"
              @click="confirmLock(wt)"
            >
              确认锁定
            </button>
            <button
              type="button"
              class="px-2.5 py-1.5 rounded border text-xs cursor-pointer hover:bg-[var(--gk-hover)] disabled:opacity-50"
              style="border-color: var(--gk-border); color: var(--gk-muted);"
              :disabled="busyAction"
              @click="cancelLockEditor"
            >
              取消
            </button>
          </div>
        </div>
      </div>

      <!-- Footer -->
      <div
        class="px-5 py-3 border-t flex items-center justify-end shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <button
          type="button"
          class="px-4 py-1.5 rounded text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          :disabled="busyAction || removing"
          @click="emit('close')"
        >
          关闭
        </button>
      </div>
    </div>

    <!-- Nested Safe Removal Confirmation Dialog (viewport-centered so short lists never clip it) -->
    <div
      v-if="removeTarget"
      class="fixed inset-0 z-[60] flex items-center justify-center p-4"
      style="background: rgba(0, 0, 0, 0.56); backdrop-filter: blur(2px);"
      @click.self="closeRemoveDialog"
    >
      <div
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="remove-worktree-dialog-title"
        class="w-full max-w-lg rounded-xl border shadow-2xl overflow-hidden flex flex-col max-h-[84vh]"
        style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
      >
        <div
          class="px-4 py-3 border-b flex items-center justify-between gap-2 shrink-0"
          style="background: var(--gk-toolbar); border-color: var(--gk-border);"
        >
          <h3 id="remove-worktree-dialog-title" class="text-sm font-semibold" style="color: var(--gk-red);">
            安全移除 Worktree
          </h3>
          <button
            type="button"
            class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="color: var(--gk-muted);"
            :disabled="removing"
            aria-label="取消移除"
            @click="closeRemoveDialog"
          >
            ✕
          </button>
        </div>

        <div class="p-4 space-y-3 overflow-y-auto flex-1 text-xs">
          <div
            class="p-3 rounded-lg border space-y-1"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <div class="font-semibold font-mono-code text-[13px]">{{ formatWorktreeLabel(removeTarget) }}</div>
            <div class="font-mono-code text-[11.5px] break-all" style="color: var(--gk-muted);">{{ removeTarget.path }}</div>
          </div>

          <!-- Inspecting -->
          <div v-if="inspecting" class="py-5 text-center" style="color: var(--gk-muted);">
            正在检查工作区改动、未跟踪文件及分支合并状态...
          </div>

          <!-- Inspect Error (loudly displayed, never pretend clean) -->
          <div
            v-else-if="inspectError"
            role="alert"
            class="p-3 rounded-lg border space-y-2"
            style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.45); color: var(--gk-red);"
          >
            <div class="font-semibold">状态检查失败，无法确认该 Worktree 是否干净</div>
            <div class="break-words opacity-95">{{ inspectError }}</div>
            <button
              type="button"
              class="px-2.5 py-1 rounded border text-xs cursor-pointer hover:bg-[var(--gk-hover)]"
              style="border-color: rgba(229, 83, 75, 0.5); color: var(--gk-text);"
              :disabled="removing"
              @click="removeTarget && inspectTarget(removeTarget)"
            >
              重新检查
            </button>
          </div>

          <!-- Inspection Summary -->
          <div v-else-if="removeSummary" class="space-y-2">
            <div
              v-if="!removeSummary.exists"
              class="p-2.5 rounded-lg border"
              style="background: rgba(226, 164, 59, 0.12); border-color: rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
            >
              目录已不存在，本次移除将清理失效的 Worktree 元数据记录。
            </div>
            <div
              v-else-if="removeHasWorkingChanges"
              class="p-2.5 rounded-lg border"
              style="background: rgba(226, 164, 59, 0.12); border-color: rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
            >
              检测到工作区不干净：
              <span class="font-semibold">{{ removeSummary.changeCount }}</span> 处未提交改动、
              <span class="font-semibold">{{ removeSummary.untrackedCount }}</span> 个未跟踪文件。
            </div>
            <div
              v-else
              class="p-2.5 rounded-lg border"
              style="background: rgba(56, 161, 105, 0.12); border-color: rgba(56, 161, 105, 0.4); color: var(--gk-green);"
            >
              工作区干净：无未提交改动与未跟踪文件。
            </div>

            <div
              v-if="!removeTarget.isDetached && removeTarget.branch"
              class="p-2.5 rounded-lg border"
              :style="
                removeSummary.isProtectedBranch
                  ? 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
                  : removeSummary.branchMerged
                    ? 'background: rgba(56, 161, 105, 0.1); border-color: rgba(56, 161, 105, 0.35); color: var(--gk-green);'
                    : 'background: rgba(226, 164, 59, 0.1); border-color: rgba(226, 164, 59, 0.35); color: var(--gk-amber);'
              "
            >
              <span v-if="removeSummary.isProtectedBranch">
                关联分支「<span class="font-mono-code">{{ removeTarget.branch }}</span>」为受保护分支，将予以保留。
              </span>
              <span v-else-if="removeSummary.branchMerged">
                关联分支「<span class="font-mono-code">{{ removeTarget.branch }}</span>」已合并到主仓库当前 HEAD。
              </span>
              <span v-else>
                关联分支「<span class="font-mono-code">{{ removeTarget.branch }}</span>」尚未合并到主仓库当前 HEAD。
              </span>
            </div>
          </div>

          <!-- Editor / Terminal Warnings -->
          <div
            v-if="removeTargetHasEditorDirty"
            class="p-2.5 rounded-lg border"
            style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.4); color: var(--gk-red);"
          >
            该 Worktree 中存在未保存的编辑器修改，移除后将丢失！
          </div>

          <div
            v-if="removeTargetHasRunningTerminal || removeTargetHasAnyTerminal"
            class="p-2.5 rounded-lg border"
            style="background: rgba(226, 164, 59, 0.12); border-color: rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
          >
            {{
              removeTargetHasRunningTerminal
                ? '检测到该 Worktree 有运行中的内置终端会话，确认移除时将自动关闭。'
                : '检测到该 Worktree 有打开的内置终端会话，确认移除时将自动关闭。'
            }}
          </div>

          <!-- Force Remove Checkbox -->
          <label
            v-if="showForceRemoveCheckbox"
            class="flex items-start gap-2.5 p-2.5 rounded-lg border cursor-pointer select-none"
            style="background: rgba(229, 83, 75, 0.08); border-color: rgba(229, 83, 75, 0.4);"
          >
            <input
              v-model="forceRemove"
              type="checkbox"
              :disabled="removing"
              class="mt-0.5 cursor-pointer"
              style="accent-color: var(--gk-red);"
            />
            <span class="leading-relaxed" style="color: var(--gk-red);">
              强制移除（<code class="font-mono-code">--force</code>，将丢弃未提交/未跟踪文件及未保存的编辑器修改）
            </span>
          </label>

          <!-- Optional Branch Deletion -->
          <template v-if="canOfferDeleteBranch">
            <label
              class="flex items-start gap-2.5 p-2.5 rounded-lg border cursor-pointer select-none"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <input
                v-model="deleteBranch"
                type="checkbox"
                :disabled="removing"
                class="mt-0.5 cursor-pointer"
                style="accent-color: var(--gk-teal);"
              />
              <span style="color: var(--gk-text);">
                同时删除对应本地分支（<code class="font-mono-code">{{ removeTarget.branch }}</code>）
              </span>
            </label>

            <div
              v-if="needsForceDeleteBranchConfirm"
              class="p-3 rounded-lg border space-y-2"
              style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.45);"
            >
              <div class="font-semibold" style="color: var(--gk-red);">
                二次确认：分支「{{ removeTarget.branch }}」尚未合并，强行删除可能导致提交丢失！
              </div>
              <label class="flex items-start gap-2 cursor-pointer select-none">
                <input
                  v-model="forceDeleteBranch"
                  type="checkbox"
                  :disabled="removing"
                  class="mt-0.5 cursor-pointer"
                  style="accent-color: var(--gk-red);"
                />
                <span style="color: var(--gk-text);">
                  我了解风险，仍要强制删除未合并分支（<code class="font-mono-code">git branch -D</code>）
                </span>
              </label>
            </div>
          </template>

          <!-- Remove Failure Error -->
          <div
            v-if="removeError"
            role="alert"
            class="p-3 rounded-lg border space-y-1"
            style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.45); color: var(--gk-red);"
          >
            <div class="font-medium">{{ removeError }}</div>
            <pre
              v-if="removeRawDetail && removeRawDetail !== removeError"
              class="font-mono-code text-[11px] whitespace-pre-wrap overflow-x-auto max-h-24 pt-1 opacity-90"
            >{{ removeRawDetail }}</pre>
          </div>
        </div>

        <div
          class="px-4 py-3 border-t flex items-center justify-end gap-2 shrink-0"
          style="background: var(--gk-toolbar); border-color: var(--gk-border);"
        >
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="border: 1px solid var(--gk-border); color: var(--gk-text);"
            :disabled="removing"
            @click="closeRemoveDialog"
          >
            取消
          </button>
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-xs font-semibold cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed inline-flex items-center gap-1.5"
            style="background: var(--gk-red); color: #ffffff;"
            :disabled="!canConfirmRemove"
            @click="confirmRemove"
          >
            <svg v-if="removing" class="w-3.5 h-3.5 animate-spin shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
              <path d="M12 3a9 9 0 1 0 9 9" stroke-linecap="round" />
            </svg>
            <span>{{ removing ? '移除中...' : forceRemove ? '强制移除' : '确认移除' }}</span>
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
