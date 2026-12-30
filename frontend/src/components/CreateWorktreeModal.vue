<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { WorktreeCreateMode } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import {
  buildDefaultWorktreePath,
  findWorktreeForBranch,
  isSafeWorktreeBranchDir,
  pathsEqual,
  remoteRefToLocalBranch,
  sanitizeWorktreeBranchDir
} from '../utils/worktreeHelpers'

const props = defineProps<{
  open: boolean
  mainRepoPath: string
  initialMode?: 'new-branch' | 'existing-local' | 'remote-tracking'
  initialBranch?: string
  initialStartPoint?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'created', payload: { path: string; branch: string; copiedEnvCount: number }): void
}>()

const ws = useWorkspaceStore()

const mode = ref<WorktreeCreateMode>('new-branch')
const newBranchName = ref('')
const startPoint = ref('')
const selectedLocalBranch = ref('')
const selectedRemoteRef = ref('')
const remoteLocalBranch = ref('')
const remoteLocalBranchTouched = ref(false)

const targetPath = ref('')
const targetPathTouched = ref(false)
const customParentDir = ref('')

const copyEnvFiles = ref(false)
const inheritNeverCommit = ref(false)

const loadingWorktrees = ref(false)
const creating = ref(false)
const errorMsg = ref('')
const errorRaw = ref('')

const modeTabs: Array<{ id: WorktreeCreateMode; label: string; desc: string }> = [
  { id: 'new-branch', label: '新建分支', desc: '基于选定起点创建并检出新分支' },
  { id: 'existing-local', label: '检出已有分支', desc: '仅显示未被 Worktree 占用的本地分支' },
  { id: 'remote-tracking', label: '追踪远端分支', desc: '基于远端分支创建同名本地追踪分支' }
]

const groupSnapshot = computed(() => {
  const main = props.mainRepoPath
  if (!main) return ws.activeSnapshot
  const direct = ws.repoTabs[main]?.snapshot
  if (direct) return direct
  const byMain = Object.entries(ws.repoTabs).find(
    ([tabPath, tab]) => tab.snapshot && (pathsEqual(tabPath, main) || pathsEqual(ws.mainRepoPathFor(tabPath), main))
  )?.[1]?.snapshot
  if (byMain) return byMain
  if (ws.activeSnapshot && pathsEqual(ws.mainRepoPathFor(ws.activeSnapshot.repoPath), main)) {
    return ws.activeSnapshot
  }
  return null
})

const worktrees = computed(() => ws.worktreesForMainRepo(props.mainRepoPath))

const localBranches = computed(() => groupSnapshot.value?.localBranches || [])

const localBranchNames = computed(() => new Set(localBranches.value.map((b) => b.name)))

const remoteBranches = computed(() =>
  (groupSnapshot.value?.remoteBranches || []).filter((b) => {
    if (!b.name || b.name.endsWith('/HEAD')) return false
    const local = remoteRefToLocalBranch(b.name)
    return Boolean(local && local !== 'HEAD')
  })
)

const tags = computed(() => groupSnapshot.value?.tags || [])

const availableLocalBranches = computed(() =>
  localBranches.value.filter((b) => !findWorktreeForBranch(worktrees.value, b.name))
)

const remoteBranchItems = computed(() =>
  remoteBranches.value.map((b) => {
    const localName = remoteRefToLocalBranch(b.name)
    const occupiedBy = findWorktreeForBranch(worktrees.value, localName)
    const localExists = localBranchNames.value.has(localName)
    return {
      ref: b.name,
      localName,
      localExists,
      occupiedBy,
      statusTag: occupiedBy ? `已占用` : localExists ? '本地已存在' : ''
    }
  })
)

const remoteEffectiveOccupiedBy = computed(() => {
  if (mode.value !== 'remote-tracking') return null
  const local = effectiveBranch.value
  return local ? findWorktreeForBranch(worktrees.value, local) : null
})

const hasCustomStartPoint = computed(() => {
  const sp = startPoint.value.trim()
  if (!sp) return false
  if (localBranches.value.some((b) => b.name === sp)) return false
  if (remoteBranches.value.some((b) => b.name === sp)) return false
  if (tags.value.includes(sp)) return false
  return true
})

const effectiveBranch = computed(() => {
  if (mode.value === 'new-branch') {
    return newBranchName.value.trim()
  }
  if (mode.value === 'existing-local') {
    return selectedLocalBranch.value.trim()
  }
  return remoteLocalBranch.value.trim() || remoteRefToLocalBranch(selectedRemoteRef.value)
})

const mainRepoName = computed(() => {
  const raw = (props.mainRepoPath || '').trim().replace(/[\\/]+$/, '')
  if (!raw) return ''
  const idx = Math.max(raw.lastIndexOf('/'), raw.lastIndexOf('\\'))
  return idx >= 0 ? raw.slice(idx + 1) : raw
})

function joinParentAndLeaf(parent: string, leaf: string): string {
  const cleanParent = parent.trim().replace(/[\\/]+$/, '')
  if (!cleanParent) return ''
  const sep = cleanParent.includes('\\') && !cleanParent.includes('/') ? '\\' : '/'
  if (!leaf) return cleanParent
  return `${cleanParent}${sep}${leaf}`
}

function getParentDir(absPath: string): string {
  const clean = absPath.trim().replace(/[\\/]+$/, '')
  if (!clean) return ''
  const idx = Math.max(clean.lastIndexOf('/'), clean.lastIndexOf('\\'))
  if (idx <= 0) return idx === 0 ? clean.slice(0, 1) : ''
  return clean.slice(0, idx)
}

function recomputeTargetPath() {
  if (targetPathTouched.value) return
  const branch = effectiveBranch.value
  if (!branch || !isSafeWorktreeBranchDir(branch)) {
    targetPath.value = customParentDir.value ? customParentDir.value : ''
    return
  }
  if (customParentDir.value) {
    targetPath.value = joinParentAndLeaf(customParentDir.value, sanitizeWorktreeBranchDir(branch))
    return
  }
  targetPath.value = buildDefaultWorktreePath(props.mainRepoPath, branch)
}

watch([mode, newBranchName, selectedLocalBranch, selectedRemoteRef, remoteLocalBranch], () => {
  recomputeTargetPath()
  if (errorMsg.value) {
    errorMsg.value = ''
    errorRaw.value = ''
  }
})

watch(selectedRemoteRef, (refName) => {
  if (!remoteLocalBranchTouched.value) {
    remoteLocalBranch.value = remoteRefToLocalBranch(refName)
  }
})

const remoteBranchConflictMsg = computed(() => {
  if (mode.value !== 'remote-tracking') return ''
  const local = effectiveBranch.value
  if (!local) return ''
  const occupied = findWorktreeForBranch(worktrees.value, local)
  if (occupied) {
    return `本地分支「${local}」已被 Worktree 占用（${occupied.path}），无法重复创建`
  }
  if (localBranchNames.value.has(local)) {
    return `本地同名分支「${local}」已存在，请改用「检出已有分支」或更换本地分支名`
  }
  return ''
})

const branchValidationError = computed(() => {
  const branch = effectiveBranch.value
  if (!branch) return ''
  if (!isSafeWorktreeBranchDir(branch)) {
    return '分支名称包含不安全或非法目录字符（禁止以 - 开头、包含 ..、\\、首尾或连续 /，或 : * ? " < > |），无法作为 Worktree 目录名'
  }
  return ''
})

const canSubmit = computed(() => {
  if (creating.value || loadingWorktrees.value || !props.mainRepoPath) return false
  if (mode.value === 'remote-tracking' && !selectedRemoteRef.value.trim()) return false
  if (!effectiveBranch.value) return false
  if (remoteBranchConflictMsg.value) return false
  return true
})

function syncModeSelectionsFromProps() {
  const targetMode: WorktreeCreateMode = props.initialMode || 'new-branch'
  mode.value = targetMode

  const snap = groupSnapshot.value
  if (props.initialStartPoint) {
    startPoint.value = props.initialStartPoint
  } else if (snap && !snap.isDetached && snap.currentBranch) {
    startPoint.value = snap.currentBranch
  } else {
    startPoint.value = ''
  }

  if (targetMode === 'new-branch') {
    newBranchName.value = props.initialBranch || ''
  } else {
    newBranchName.value = ''
  }

  if (targetMode === 'existing-local') {
    const match = props.initialBranch
      ? availableLocalBranches.value.find((b) => b.name === props.initialBranch)
      : undefined
    selectedLocalBranch.value = match?.name || availableLocalBranches.value[0]?.name || ''
  } else {
    selectedLocalBranch.value = availableLocalBranches.value[0]?.name || ''
  }

  if (targetMode === 'remote-tracking') {
    let matchedRef = ''
    if (props.initialStartPoint && remoteBranches.value.some((b) => b.name === props.initialStartPoint)) {
      matchedRef = props.initialStartPoint
    } else if (props.initialBranch) {
      matchedRef =
        remoteBranches.value.find((b) => b.name === props.initialBranch || remoteRefToLocalBranch(b.name) === props.initialBranch)
          ?.name || ''
    }
    if (!matchedRef) {
      matchedRef =
        remoteBranchItems.value.find((item) => !item.localExists && !item.occupiedBy)?.ref ||
        remoteBranchItems.value[0]?.ref ||
        ''
    }
    selectedRemoteRef.value = matchedRef
    if (props.initialBranch && !props.initialBranch.includes('/') && props.initialBranch !== matchedRef) {
      remoteLocalBranch.value = props.initialBranch
      remoteLocalBranchTouched.value = true
    } else {
      remoteLocalBranch.value = remoteRefToLocalBranch(matchedRef)
      remoteLocalBranchTouched.value = false
    }
  } else {
    selectedRemoteRef.value =
      remoteBranchItems.value.find((item) => !item.localExists && !item.occupiedBy)?.ref ||
      remoteBranchItems.value[0]?.ref ||
      ''
    remoteLocalBranch.value = remoteRefToLocalBranch(selectedRemoteRef.value)
    remoteLocalBranchTouched.value = false
  }
}

async function initializeModal() {
  errorMsg.value = ''
  errorRaw.value = ''
  targetPathTouched.value = false
  customParentDir.value = ''
  remoteLocalBranchTouched.value = false
  copyEnvFiles.value = Boolean(ws.worktreePrefs.copyEnvFiles)
  inheritNeverCommit.value = Boolean(ws.worktreePrefs.inheritNeverCommit)
  syncModeSelectionsFromProps()
  recomputeTargetPath()

  if (!props.mainRepoPath) return
  loadingWorktrees.value = true
  try {
    await ws.refreshWorktrees(props.mainRepoPath)
  } finally {
    loadingWorktrees.value = false
  }

  // Re-evaluate default selection once fresh worktree occupancy data arrives
  if (mode.value === 'existing-local') {
    const stillValid = availableLocalBranches.value.some((b) => b.name === selectedLocalBranch.value)
    if (!stillValid) {
      const preferred = props.initialBranch
        ? availableLocalBranches.value.find((b) => b.name === props.initialBranch)?.name
        : ''
      selectedLocalBranch.value = preferred || availableLocalBranches.value[0]?.name || ''
    }
  } else if (mode.value === 'remote-tracking' && !selectedRemoteRef.value) {
    selectedRemoteRef.value =
      remoteBranchItems.value.find((item) => !item.localExists && !item.occupiedBy)?.ref ||
      remoteBranchItems.value[0]?.ref ||
      ''
    if (!remoteLocalBranchTouched.value) {
      remoteLocalBranch.value = remoteRefToLocalBranch(selectedRemoteRef.value)
    }
  }
  recomputeTargetPath()
}

function resetTargetPathToDefault() {
  targetPathTouched.value = false
  customParentDir.value = ''
  recomputeTargetPath()
}

function onTargetPathInput() {
  targetPathTouched.value = true
  if (errorMsg.value) {
    errorMsg.value = ''
    errorRaw.value = ''
  }
}

async function browseParentDir() {
  if (creating.value) return
  try {
    const fallbackParent = getParentDir(targetPath.value) || getParentDir(props.mainRepoPath) || props.mainRepoPath
    const chosen = await api.pickWorktreeParentDirectory(fallbackParent)
    if (!chosen) return
    customParentDir.value = chosen
    targetPathTouched.value = false
    recomputeTargetPath()
  } catch (err) {
    errorMsg.value = `选择目录失败：${err instanceof Error ? err.message : String(err)}`
    errorRaw.value = ''
  }
}

function validateBeforeSubmit(): string {
  const branch = effectiveBranch.value
  if (mode.value === 'new-branch' && !branch) {
    return '请输入新分支名称'
  }
  if (mode.value === 'existing-local' && !branch) {
    return '请选择要检出的本地分支'
  }
  if (mode.value === 'remote-tracking') {
    if (!selectedRemoteRef.value.trim()) {
      return '请选择要追踪的远端分支'
    }
    if (!branch) {
      return '请输入或推导有效的本地分支名称'
    }
    if (remoteBranchConflictMsg.value) {
      return remoteBranchConflictMsg.value
    }
  }
  if (!isSafeWorktreeBranchDir(branch)) {
    return '分支名称不安全，不能用于生成 Worktree 目录（禁止以 - 开头、包含 ..、\\、首尾或连续 /，或非法字符 : * ? " < > |）'
  }
  const dest = targetPath.value.trim()
  if (!dest) {
    return '请填写或选择 Worktree 目标路径'
  }
  if (dest.startsWith('-')) {
    return 'Worktree 目标路径不能以 - 开头'
  }
  if (dest.replace(/\\/g, '/').split('/').includes('..')) {
    return 'Worktree 目标路径不能包含上级目录跳转段（..）'
  }
  if (pathsEqual(dest, props.mainRepoPath)) {
    return 'Worktree 目标路径不能与主仓库路径相同'
  }
  return ''
}

async function submitCreate() {
  if (creating.value) return
  errorMsg.value = ''
  errorRaw.value = ''

  const validationError = validateBeforeSubmit()
  if (validationError) {
    errorMsg.value = validationError
    return
  }

  creating.value = true
  try {
    const req: api.WorktreeCreateRequest = {
      repoPath: props.mainRepoPath,
      targetPath: targetPath.value.trim(),
      mode: mode.value,
      branchName: effectiveBranch.value,
      startPoint:
        mode.value === 'new-branch'
          ? startPoint.value.trim()
          : mode.value === 'remote-tracking'
            ? selectedRemoteRef.value.trim()
            : '',
      copyEnvFiles: copyEnvFiles.value
    }
    const res = await api.createWorktree(req)
    if (!res.result?.success) {
      errorMsg.value = res.result?.message || '创建 Worktree 失败'
      errorRaw.value = (res.result?.stderr || res.result?.stdout || '').trim()
      return
    }

    const copiedEnvCount = Array.isArray(res.copiedEnvFiles) ? res.copiedEnvFiles.length : 0
    await ws.setWorktreePrefs({
      copyEnvFiles: copyEnvFiles.value,
      inheritNeverCommit: inheritNeverCommit.value
    })
    if (inheritNeverCommit.value && res.path) {
      await ws.inheritNeverCommitFiles(props.mainRepoPath, res.path)
    }

    await ws.refreshWorktrees(props.mainRepoPath)
    await ws.switchWorktree(props.mainRepoPath, res.path)

    const partialEnvWarning = Boolean(res.result.message && res.result.message.includes('部分 .env 文件复制失败'))
    const noticeMsg = partialEnvWarning
      ? `${res.result.message}（已复制 ${copiedEnvCount} 个 .env* 文件）`
      : copiedEnvCount > 0
        ? `已创建并切换至 Worktree「${res.branch}」，已复制 ${copiedEnvCount} 个 .env* 文件`
        : `已创建并切换至 Worktree「${res.branch}」`
    ws.showNotice({
      type: partialEnvWarning ? 'warning' : 'success',
      message: noticeMsg
    })

    emit('created', {
      path: res.path,
      branch: res.branch,
      copiedEnvCount
    })
    emit('close')
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
    errorRaw.value = ''
  } finally {
    creating.value = false
  }
}

function onKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && props.open && !creating.value) {
    ev.stopPropagation()
    emit('close')
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      void initializeModal()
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
    @click.self="!creating && emit('close')"
  >
    <form
      role="dialog"
      aria-modal="true"
      aria-labelledby="create-worktree-modal-title"
      class="w-full max-w-xl rounded-xl border shadow-2xl overflow-hidden flex flex-col max-h-[88vh]"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
      @submit.prevent="submitCreate"
    >
      <!-- Header -->
      <div
        class="px-5 py-3.5 border-b flex items-center justify-between gap-3 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2.5 min-w-0">
          <span
            class="w-7 h-7 rounded-lg flex items-center justify-center shrink-0"
            style="background: rgba(63, 182, 198, 0.16); color: var(--gk-teal);"
          >
            <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="6" cy="6" r="2.5" />
              <circle cx="6" cy="18" r="2.5" />
              <circle cx="18" cy="12" r="2.5" />
              <path d="M6 8.5v7M8.5 6H12a4 4 0 0 1 4 4v2" />
            </svg>
          </span>
          <div class="min-w-0">
            <h2 id="create-worktree-modal-title" class="text-sm font-semibold leading-tight">新建 Worktree</h2>
            <p v-if="mainRepoName" class="text-[11.5px] font-mono-code truncate" style="color: var(--gk-muted);" :title="mainRepoPath">
              主仓库：{{ mainRepoName }}
            </p>
          </div>
        </div>

        <button
          type="button"
          class="w-7 h-7 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="color: var(--gk-muted);"
          :disabled="creating"
          aria-label="关闭新建 Worktree 弹窗"
          title="关闭"
          @click="emit('close')"
        >
          ✕
        </button>
      </div>

      <!-- Body -->
      <div class="p-5 space-y-4 overflow-y-auto flex-1">
        <!-- Mode Tabs -->
        <div class="grid grid-cols-3 gap-1.5 p-1 rounded-lg border" style="background: var(--gk-inset); border-color: var(--gk-border);" role="tablist" aria-label="Worktree 创建模式">
          <button
            v-for="tab in modeTabs"
            :key="tab.id"
            type="button"
            role="tab"
            :aria-selected="mode === tab.id"
            :disabled="creating"
            class="px-2.5 py-1.5 rounded-md text-xs font-medium transition-colors cursor-pointer disabled:opacity-50"
            :style="
              mode === tab.id
                ? 'background: var(--gk-select); color: var(--gk-blue); border: 1px solid rgba(76, 139, 245, 0.45);'
                : 'color: var(--gk-muted); border: 1px solid transparent;'
            "
            :title="tab.desc"
            @click="mode = tab.id"
          >
            {{ tab.label }}
          </button>
        </div>

        <!-- Mode: new-branch -->
        <template v-if="mode === 'new-branch'">
          <div class="space-y-1.5">
            <label for="wt-new-branch-name" class="block text-xs font-medium" style="color: var(--gk-muted);">
              新分支名称 <span style="color: var(--gk-red);">*</span>
            </label>
            <input
              id="wt-new-branch-name"
              v-model="newBranchName"
              type="text"
              autofocus
              :disabled="creating"
              placeholder="例如：feat/login-refactor 或 fix/header-align"
              class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
            />
          </div>

          <div class="space-y-1.5">
            <label for="wt-start-point" class="block text-xs font-medium" style="color: var(--gk-muted);">
              基准起点（分支 / 标签 / HEAD）
            </label>
            <select
              id="wt-start-point"
              v-model="startPoint"
              :disabled="creating"
              class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none cursor-pointer disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
            >
              <option value="">当前 HEAD</option>
              <option v-if="hasCustomStartPoint" :value="startPoint">{{ startPoint }}（指定引用）</option>
              <optgroup v-if="localBranches.length > 0" label="本地分支">
                <option v-for="b in localBranches" :key="`local:${b.name}`" :value="b.name">
                  {{ b.name }}{{ b.isCurrent ? '（当前）' : '' }}
                </option>
              </optgroup>
              <optgroup v-if="remoteBranches.length > 0" label="远端分支">
                <option v-for="b in remoteBranches" :key="`remote:${b.name}`" :value="b.name">
                  {{ b.name }}
                </option>
              </optgroup>
              <optgroup v-if="tags.length > 0" label="标签">
                <option v-for="tag in tags" :key="`tag:${tag}`" :value="tag">
                  {{ tag }}
                </option>
              </optgroup>
            </select>
          </div>
        </template>

        <!-- Mode: existing-local -->
        <template v-else-if="mode === 'existing-local'">
          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <label for="wt-existing-local" class="font-medium" style="color: var(--gk-muted);">
                选择空闲本地分支 <span style="color: var(--gk-red);">*</span>
              </label>
              <span v-if="loadingWorktrees" style="color: var(--gk-dim);">正在刷新占用状态...</span>
              <span v-else style="color: var(--gk-dim);">可用 {{ availableLocalBranches.length }} 个</span>
            </div>
            <select
              v-if="availableLocalBranches.length > 0"
              id="wt-existing-local"
              v-model="selectedLocalBranch"
              :disabled="creating || loadingWorktrees"
              class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none cursor-pointer disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
            >
              <option v-for="b in availableLocalBranches" :key="b.name" :value="b.name">
                {{ b.name }}{{ b.upstream ? ` → ${b.upstream}` : '' }}
              </option>
            </select>
            <div
              v-else
              class="px-3 py-3 rounded-lg border text-xs"
              style="background: var(--gk-inset); border-color: var(--gk-divider); color: var(--gk-muted);"
            >
              {{ loadingWorktrees ? '正在检查本地分支占用状态...' : '所有本地分支均已被现有 Worktree 占用，可切换至「新建分支」或「追踪远端分支」。' }}
            </div>
          </div>
        </template>

        <!-- Mode: remote-tracking -->
        <template v-else>
          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <label for="wt-remote-ref" class="font-medium" style="color: var(--gk-muted);">
                选择远端分支 <span style="color: var(--gk-red);">*</span>
              </label>
              <span v-if="loadingWorktrees" style="color: var(--gk-dim);">正在刷新占用状态...</span>
              <span v-else style="color: var(--gk-dim);">共 {{ remoteBranchItems.length }} 个</span>
            </div>
            <select
              v-if="remoteBranchItems.length > 0"
              id="wt-remote-ref"
              v-model="selectedRemoteRef"
              :disabled="creating || loadingWorktrees"
              class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none cursor-pointer disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
            >
              <option v-for="item in remoteBranchItems" :key="item.ref" :value="item.ref">
                {{ item.ref }}{{ item.statusTag ? `（${item.statusTag}）` : '' }}
              </option>
            </select>
            <div
              v-else
              class="px-3 py-3 rounded-lg border text-xs"
              style="background: var(--gk-inset); border-color: var(--gk-divider); color: var(--gk-muted);"
            >
              当前仓库暂无可用的远端追踪分支。
            </div>
          </div>

          <div v-if="remoteBranchItems.length > 0" class="space-y-1.5">
            <label for="wt-remote-local-branch" class="block text-xs font-medium" style="color: var(--gk-muted);">
              对应本地分支名
            </label>
            <input
              id="wt-remote-local-branch"
              v-model="remoteLocalBranch"
              type="text"
              :disabled="creating"
              placeholder="默认与远端同名"
              class="w-full px-3 py-2 rounded-lg border font-mono-code text-[13px] focus:outline-none disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
              @input="remoteLocalBranchTouched = true"
            />
            <div
              v-if="remoteEffectiveOccupiedBy"
              class="text-xs px-2.5 py-1.5 rounded border"
              style="background: rgba(226, 164, 59, 0.12); border-color: rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
            >
              本地分支「{{ effectiveBranch }}」已被 Worktree 占用：
              <span class="font-mono-code break-all">{{ remoteEffectiveOccupiedBy.path }}</span>
            </div>
            <div
              v-else-if="remoteBranchConflictMsg"
              class="text-xs px-2.5 py-1.5 rounded border"
              style="background: rgba(226, 164, 59, 0.12); border-color: rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
            >
              {{ remoteBranchConflictMsg }}
            </div>
          </div>
        </template>

        <!-- Target Path -->
        <div class="space-y-1.5">
          <div class="flex items-center justify-between gap-2">
            <label for="wt-target-path" class="block text-xs font-medium" style="color: var(--gk-muted);">
              Worktree 目标路径 <span style="color: var(--gk-red);">*</span>
            </label>
            <button
              v-if="targetPathTouched || customParentDir"
              type="button"
              class="text-[11.5px] cursor-pointer hover:underline"
              style="color: var(--gk-teal);"
              :disabled="creating"
              @click="resetTargetPathToDefault"
            >
              恢复默认路径
            </button>
          </div>
          <div class="flex gap-2">
            <input
              id="wt-target-path"
              v-model="targetPath"
              type="text"
              :disabled="creating"
              placeholder="输入分支名后将自动生成默认目录..."
              class="flex-1 min-w-0 px-3 py-2 rounded-lg border font-mono-code text-[12.5px] focus:outline-none disabled:opacity-55"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
              @input="onTargetPathInput"
            />
            <button
              type="button"
              class="px-3.5 py-2 rounded-lg border text-xs font-medium hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-45"
              style="border-color: var(--gk-border); color: var(--gk-text);"
              :disabled="creating"
              @click="browseParentDir"
            >
              浏览...
            </button>
          </div>
          <div v-if="branchValidationError" class="text-xs" style="color: var(--gk-red);">
            {{ branchValidationError }}
          </div>
          <div v-else class="text-[11.5px]" style="color: var(--gk-dim);">
            默认存放于主仓库同级 <span class="font-mono-code">{{ mainRepoName || 'repo' }}.worktrees/</span> 目录下，分支中的 <span class="font-mono-code">/</span> 会替换为 <span class="font-mono-code">-</span>。
          </div>
        </div>

        <!-- Preferences Checkboxes -->
        <div
          class="rounded-lg border p-3 space-y-2.5"
          style="background: var(--gk-inset); border-color: var(--gk-divider);"
        >
          <label class="flex items-start gap-2.5 cursor-pointer select-none">
            <input
              v-model="copyEnvFiles"
              type="checkbox"
              :disabled="creating"
              class="mt-0.5 cursor-pointer"
              style="accent-color: var(--gk-teal);"
            />
            <div class="min-w-0">
              <div class="text-xs font-medium" style="color: var(--gk-text);">复制主仓 .env* 文件</div>
              <div class="text-[11.5px]" style="color: var(--gk-dim);">创建后将主仓库根目录下的 .env* 常规文件复制到新 Worktree（不覆盖已有文件）。</div>
            </div>
          </label>

          <label class="flex items-start gap-2.5 cursor-pointer select-none">
            <input
              v-model="inheritNeverCommit"
              type="checkbox"
              :disabled="creating"
              class="mt-0.5 cursor-pointer"
              style="accent-color: var(--gk-teal);"
            />
            <div class="min-w-0">
              <div class="text-xs font-medium" style="color: var(--gk-text);">继承主仓永不提交清单</div>
              <div class="text-[11.5px]" style="color: var(--gk-dim);">将主仓库的「永不提交文件」列表同步添加到新 Worktree 中，避免误提交本地配置。</div>
            </div>
          </label>
        </div>

        <!-- Error Box -->
        <div
          v-if="errorMsg"
          role="alert"
          class="p-3 rounded-lg border text-xs space-y-1.5"
          style="background: rgba(229, 83, 75, 0.12); border-color: rgba(229, 83, 75, 0.45); color: var(--gk-red);"
        >
          <div class="font-medium">{{ errorMsg }}</div>
          <pre
            v-if="errorRaw && errorRaw !== errorMsg"
            class="font-mono-code text-[11.5px] whitespace-pre-wrap overflow-x-auto max-h-28 pt-1 opacity-90"
          >{{ errorRaw }}</pre>
        </div>
      </div>

      <!-- Footer -->
      <div
        class="px-5 py-3.5 border-t flex items-center justify-end gap-2.5 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <button
          type="button"
          class="px-4 py-1.5 rounded text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          :disabled="creating"
          @click="emit('close')"
        >
          取消
        </button>
        <button
          type="submit"
          class="px-4 py-1.5 rounded text-[13px] font-semibold cursor-pointer disabled:opacity-55 disabled:cursor-not-allowed inline-flex items-center gap-1.5"
          style="background: var(--gk-blue); color: #ffffff;"
          :disabled="!canSubmit"
        >
          <svg v-if="creating" class="w-3.5 h-3.5 animate-spin shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
            <path d="M12 3a9 9 0 1 0 9 9" stroke-linecap="round" />
          </svg>
          <span>{{ creating ? '创建中...' : '创建并切换' }}</span>
        </button>
      </div>
    </form>
  </div>
</template>
