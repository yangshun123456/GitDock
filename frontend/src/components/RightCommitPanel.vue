<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { AICommitExplanation, ChangedFile, CommitNode } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { getFileIconSpec } from '../utils/fileIcons'
import { resolveGitChangeVisual } from '../utils/gitStatusColor'
import ChevronIcon from './ChevronIcon.vue'
import UiCheckbox from './UiCheckbox.vue'

const emit = defineEmits<{
  (e: 'requestDiscardFiles', paths: string[]): void
  (e: 'requestDropStash', stashRef: string, message: string): void
  (e: 'requestResetCommit', commit: CommitNode): void
  (e: 'requestRevertCommit', commit: CommitNode): void
  (e: 'requestPush'): void
  (e: 'openAiReview'): void
  (e: 'openAiSettings'): void
}>()

const ws = useWorkspaceStore()
const tab = computed(() => ws.activeTab)
const snap = computed(() => ws.activeSnapshot)

const viewMode = ref<'path' | 'tree'>('path')
const sortAsc = ref(true)
const trackedOpen = ref(true)
const untrackedOpen = ref(true)
const neverCommitOpen = ref(false)

// AI Commit Message Generation (A1) & Historical Commit Explanation (A4)
const aiGeneratingCommit = ref(false)
const aiExplainingCommit = ref(false)
const aiExplainError = ref('')
const commitExplanation = ref<AICommitExplanation | null>(null)

const commitBoxHeight = ref(236)
const draggingCommitBox = ref(false)
let dragStartY = 0
let dragStartHeight = 236

function startCommitResize(e: MouseEvent) {
  draggingCommitBox.value = true
  dragStartY = e.clientY
  dragStartHeight = commitBoxHeight.value
  window.addEventListener('mousemove', onCommitDragMove)
  window.addEventListener('mouseup', onCommitDragEnd)
}

function onCommitDragMove(e: MouseEvent) {
  if (!draggingCommitBox.value) return
  const delta = dragStartY - e.clientY
  const maxH = Math.max(220, Math.min(540, window.innerHeight - 260))
  commitBoxHeight.value = Math.min(maxH, Math.max(188, dragStartHeight + delta))
}

function onCommitDragEnd() {
  draggingCommitBox.value = false
  window.removeEventListener('mousemove', onCommitDragMove)
  window.removeEventListener('mouseup', onCommitDragEnd)
}

onBeforeUnmount(() => {
  window.removeEventListener('mousemove', onCommitDragMove)
  window.removeEventListener('mouseup', onCommitDragEnd)
})

const neverCommitSet = computed(() => new Set(ws.activeNeverCommitFiles))

const trackedList = computed(() => {
  const list = (snap.value?.changes || []).filter(
    (c) => (c.status !== '??' || c.conflicted) && (c.conflicted || !neverCommitSet.value.has(c.path))
  )
  return [...list].sort((a, b) => (sortAsc.value ? a.path.localeCompare(b.path) : b.path.localeCompare(a.path)))
})

const untrackedList = computed(() => {
  const list = (snap.value?.changes || []).filter(
    (c) => c.status === '??' && !c.conflicted && !neverCommitSet.value.has(c.path)
  )
  return [...list].sort((a, b) => (sortAsc.value ? a.path.localeCompare(b.path) : b.path.localeCompare(a.path)))
})

const uncheckedTrackedSet = computed(() => new Set(tab.value?.uncheckedTrackedFiles || []))
const checkedUntrackedSet = computed(() => new Set(tab.value?.checkedUntrackedFiles || []))

const trackedCheckablePaths = computed(() => trackedList.value.filter((c) => !c.conflicted).map((c) => c.path))
const trackedCheckedCount = computed(
  () => trackedCheckablePaths.value.filter((p) => !uncheckedTrackedSet.value.has(p)).length
)
const allTrackedChecked = computed(
  () => trackedCheckablePaths.value.length > 0 && trackedCheckedCount.value === trackedCheckablePaths.value.length
)
const someTrackedChecked = computed(
  () => trackedCheckedCount.value > 0 && trackedCheckedCount.value < trackedCheckablePaths.value.length
)

const untrackedPaths = computed(() => untrackedList.value.map((c) => c.path))
const untrackedCheckedCount = computed(
  () => untrackedPaths.value.filter((p) => checkedUntrackedSet.value.has(p)).length
)
const allUntrackedChecked = computed(
  () => untrackedPaths.value.length > 0 && untrackedCheckedCount.value === untrackedPaths.value.length
)
const someUntrackedChecked = computed(
  () => untrackedCheckedCount.value > 0 && untrackedCheckedCount.value < untrackedPaths.value.length
)

const selectedCommitPaths = computed(() => ws.activeCheckedFiles)

function isTrackedChecked(fp: string): boolean {
  return !uncheckedTrackedSet.value.has(fp)
}

function isUntrackedChecked(fp: string): boolean {
  return checkedUntrackedSet.value.has(fp)
}

function openFileChangeDiff(f: ChangedFile) {
  if (f.conflicted) {
    ws.openConflictResolver(f.path)
    return
  }
  const mode = f.staged && !f.unstaged ? 'staged' : 'unstaged'
  void ws.openDiffView(f.path, mode)
}

function locateInFileTree(relPath: string) {
  ws.locateFileInTree(relPath)
}

const neverCommitItems = computed(() => {
  const byPath = new Map((snap.value?.changes || []).map((c) => [c.path, c]))
  const items = ws.activeNeverCommitFiles.map((path) => ({
    path,
    change: byPath.get(path) || null
  }))
  return items.sort((a, b) => (sortAsc.value ? a.path.localeCompare(b.path) : b.path.localeCompare(a.path)))
})

const selectedCommit = computed(() => {
  if (!tab.value || tab.value.selectedNode.kind !== 'commit' || !snap.value) return null
  const hash = tab.value.selectedNode.hash
  return snap.value.graph.commits.find((c) => c.hash === hash) || null
})

const selectedStash = computed(() => {
  if (!tab.value || tab.value.selectedNode.kind !== 'stash' || !snap.value) return null
  const ref = tab.value.selectedNode.ref
  return snap.value.stashes.find((s) => s.ref === ref) || null
})

watch(
  () => selectedCommit.value?.hash,
  () => {
    commitExplanation.value = null
    aiExplainError.value = ''
  }
)

async function handleAIGenerateCommit() {
  const repoPath = ws.activeRepoPath
  if (!repoPath || aiGeneratingCommit.value) return
  if (!ws.isAIConfigured) {
    ws.showNotice({ type: 'warning', message: '请先在设置页配置 AI API Key 后再使用 AI 生成提交内容' })
    emit('openAiSettings')
    return
  }
  aiGeneratingCommit.value = true
  try {
    const res = await api.aiGenerateCommitMessage({ ...ws.aiConfig }, repoPath, [...ws.activeExcludedForAI])
    ws.setCommitDraft(res.summary, res.description)
    ws.showNotice({
      type: 'success',
      message: ws.aiConfig.detailedCommit
        ? `AI 已根据已勾选的 ${selectedCommitPaths.value.length} 个文件生成详细提交信息`
        : `AI 已根据已勾选的 ${selectedCommitPaths.value.length} 个文件生成提交信息`
    })
  } catch (err) {
    ws.showNotice({
      type: 'error',
      message: `AI 生成提交信息失败：${err instanceof Error ? err.message : String(err)}`
    })
  } finally {
    aiGeneratingCommit.value = false
  }
}

async function handleAIExplainCommit() {
  const repoPath = ws.activeRepoPath
  const hash = selectedCommit.value?.hash
  if (!repoPath || !hash || aiExplainingCommit.value) return
  if (!ws.isAIConfigured) {
    ws.showNotice({ type: 'warning', message: '请先在设置页配置 AI API Key 后再使用 AI 提交解读' })
    emit('openAiSettings')
    return
  }
  aiExplainingCommit.value = true
  aiExplainError.value = ''
  try {
    commitExplanation.value = await api.aiExplainCommit({ ...ws.aiConfig }, repoPath, hash)
  } catch (err) {
    aiExplainError.value = err instanceof Error ? err.message : String(err)
  } finally {
    aiExplainingCommit.value = false
  }
}

const summaryRemaining = computed(() => 50 - (tab.value?.commitSummary.length || 0))

const isConflictMode = computed(() => Boolean(snap.value && snap.value.state.mode !== 'normal'))
const conflictModeLabel = computed(() => {
  const m = snap.value?.state.mode
  if (m === 'merging') return '正在合并分支（存在冲突）'
  if (m === 'cherry-picking') return '正在拣选提交（存在冲突）'
  if (m === 'rebasing') return '正在变基（存在冲突）'
  return ''
})

function splitPath(fp: string): { dir: string; name: string } {
  const idx = fp.lastIndexOf('/')
  if (idx < 0) return { dir: '', name: fp }
  return { dir: fp.slice(0, idx + 1), name: fp.slice(idx + 1) }
}

function fileParentHint(fp: string): string {
  const idx = fp.lastIndexOf('/')
  if (idx < 0) return tab.value?.repoName || ''
  return fp.slice(0, idx)
}

function fileNameColor(f: ChangedFile): string {
  return resolveGitChangeVisual(f)?.color || 'var(--gk-blue)'
}

function groupByDir(items: ChangedFile[]): Array<{ dir: string; files: ChangedFile[] }> {
  const map = new Map<string, ChangedFile[]>()
  for (const item of items) {
    const { dir } = splitPath(item.path)
    const key = dir || '根目录'
    if (!map.has(key)) map.set(key, [])
    map.get(key)!.push(item)
  }
  return Array.from(map.entries()).map(([dir, files]) => ({ dir, files }))
}

function statusMark(f: ChangedFile): { char: string; color: string } {
  if (f.conflicted) return { char: '!', color: 'var(--gk-red)' }
  if (f.status === 'A' || f.status === '??') return { char: '+', color: 'var(--gk-green)' }
  if (f.status === 'D') return { char: '−', color: 'var(--gk-red)' }
  if (f.status === 'R') return { char: 'R', color: 'var(--gk-blue)' }
  return { char: '✎', color: 'var(--gk-amber)' }
}

function initials(name: string): string {
  const p = (name || '?').trim().split(/\s+/)
  return p.length >= 2 ? (p[0][0] + p[1][0]).toUpperCase() : name.slice(0, 2).toUpperCase()
}

function addToGit(paths: string[]) {
  if (paths.length === 0) return
  void ws.runGitOp((r) => api.stageFiles(r, paths), {
    onAfterSuccess: () => {
      // Ensure newly tracked files are checked under "已更改"
      ws.setGroupCommitCheck(paths, false, true)
      ws.setGroupCommitCheck(paths, true, false)
    }
  })
}

function addAllUntrackedToGit() {
  addToGit(untrackedPaths.value)
}

function discardAllSelected() {
  const targets =
    selectedCommitPaths.value.length > 0
      ? selectedCommitPaths.value
      : [...trackedCheckablePaths.value, ...untrackedPaths.value]
  if (targets.length > 0) emit('requestDiscardFiles', targets)
}

const canCommit = computed(() => {
  const t = tab.value
  if (!t || ws.busyOp) return false
  if (selectedCommitPaths.value.length === 0 && !t.amend) return false
  if (!t.commitSummary.trim() && !t.amend) return false
  return true
})

const pushBlockedReason = computed(() => {
  if (!snap.value) return '尚未加载仓库状态'
  if (snap.value.isDetached) return '游离 HEAD 状态无法推送，请先检出或新建分支'
  if (!snap.value.remotes || snap.value.remotes.length === 0) return '当前仓库尚未配置远端地址 (remote)'
  return ''
})

const canCommitAndPush = computed(() => canCommit.value && !pushBlockedReason.value)

async function submitCommit(openPushAfter = false) {
  const t = tab.value
  if (!t) return
  const selected = [...selectedCommitPaths.value]
  if (selected.length === 0 && !t.amend) return

  const selectedSet = new Set(selected)
  // Unstage any file in the index that is NOT checked (including never-commit & unchecked files)
  const mustUnstage = (snap.value?.changes || [])
    .filter((c) => c.staged && !selectedSet.has(c.path))
    .map((c) => c.path)

  await ws.runGitOp(
    async (r) => {
      if (mustUnstage.length > 0) {
        const unstageRes = await api.unstageFiles(r, mustUnstage)
        if (!unstageRes.success) return unstageRes
      }
      if (selected.length > 0) {
        const stageRes = await api.stageFiles(r, selected)
        if (!stageRes.success) return stageRes
      }
      return api.commitChanges(r, t.commitSummary, t.commitDesc, t.amend)
    },
    {
      onAfterSuccess: () => {
        ws.setCommitDraft('', '', false)
        ws.resetCommitChecks()
        if (t.openedFile && selectedSet.has(t.openedFile)) {
          ws.closeOpenedFile()
        }
        if (openPushAfter) {
          emit('requestPush')
        }
      }
    }
  )
}

function continueConflict() {
  const msg = tab.value?.commitSummary || snap.value?.state.pendingMessage || ''
  void ws.runGitOp((r) => api.continueOperation(r, msg), {
    onAfterSuccess: () => ws.setCommitDraft('', '', false)
  })
}

function abortConflict() {
  void ws.runGitOp((r) => api.abortOperation(r), {
    onAfterSuccess: () => ws.closeOpenedFile()
  })
}
</script>

<template>
  <aside
    class="shrink-0 flex flex-col border-l min-h-0 overflow-hidden"
    :style="{ width: `${ws.rightPanelWidth}px`, background: 'var(--gk-right)', borderColor: 'var(--gk-border)' }"
  >
    <!-- CONFLICT STATE BANNER (always surfaced when mode !== 'normal') -->
    <div
      v-if="isConflictMode && snap"
      class="p-2.5 border-b space-y-2 shrink-0"
      style="background: rgba(224,93,93,0.14); border-color: var(--gk-red);"
    >
      <div class="flex items-center justify-between gap-2">
        <span class="text-xs font-semibold" style="color: var(--gk-red);">⚠ {{ conflictModeLabel }}</span>
        <span class="font-mono-code text-[11px]" style="color: var(--gk-text);">
          {{ snap.state.conflictFiles.length }} 个未解决
        </span>
      </div>

      <button
        type="button"
        class="w-full py-1.5 rounded text-xs font-semibold cursor-pointer"
        style="background: var(--gk-blue); color: #fff;"
        @click="ws.openConflictResolver()"
      >
        打开可视化冲突解决器
      </button>

      <div v-if="snap.state.conflictFiles.length > 0" class="space-y-1 max-h-28 overflow-y-auto">
        <div
          v-for="cf in snap.state.conflictFiles"
          :key="cf"
          class="flex items-center justify-between gap-1.5 px-2 py-1 rounded text-xs"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border);"
        >
          <button
            type="button"
            class="font-mono-code truncate text-left hover:underline cursor-pointer"
            style="color: var(--gk-text);"
            title="在可视化冲突解决器中打开此文件"
            @click="ws.openConflictResolver(cf)"
          >
            {{ cf }}
          </button>
          <button
            type="button"
            class="shrink-0 px-1.5 py-0.5 rounded text-[11px] cursor-pointer"
            style="border: 1px solid var(--gk-blue); color: #8ab4ff;"
            @click="ws.openConflictResolver(cf)"
          >
            去解决
          </button>
        </div>
      </div>

      <div class="flex items-center gap-2">
        <button
          type="button"
          class="flex-1 py-1.5 rounded text-xs font-semibold cursor-pointer disabled:opacity-40"
          style="background: var(--gk-green-btn-active); color: #fff;"
          :disabled="snap.state.conflictFiles.length > 0 || ws.busyOp"
          @click="continueConflict"
        >
          {{ snap.state.conflictFiles.length > 0 ? '请先解决全部冲突' : '继续完成操作' }}
        </button>
        <button
          type="button"
          class="px-3 py-1.5 rounded text-xs cursor-pointer"
          style="border: 1px solid var(--gk-red); color: var(--gk-red);"
          :disabled="ws.busyOp"
          @click="abortConflict"
        >
          中止
        </button>
      </div>
    </div>

    <!-- MODE 1: // WIP STAGING & COMMIT PANEL -->
    <template v-if="tab && tab.selectedNode.kind === 'wip'">
      <!-- Header -->
      <div
        class="h-10 px-2.5 flex items-center justify-between border-b shrink-0"
        style="border-color: var(--gk-divider);"
      >
        <button
          type="button"
          class="px-1.5 py-1 rounded text-xs cursor-pointer disabled:opacity-35 hover:bg-[var(--gk-hover)]"
          style="border: 1px solid rgba(224,93,93,0.45); color: var(--gk-red);"
          :disabled="trackedCheckablePaths.length === 0 && untrackedPaths.length === 0"
          :title="selectedCommitPaths.length > 0 ? `丢弃已勾选的 ${selectedCommitPaths.length} 个文件改动` : '丢弃全部变更'"
          @click="discardAllSelected"
        >
          🗑
        </button>
        <div class="flex items-center gap-1.5 text-xs min-w-0">
          <span class="shrink-0" style="color: var(--gk-text);">{{ snap?.changes.length || 0 }} 项变更于</span>
          <span
            class="font-mono-code px-1.5 py-0.5 rounded truncate max-w-[120px]"
            style="background: var(--gk-toolbar); color: var(--gk-text);"
          >
            {{ snap?.currentBranch || 'HEAD' }}
          </span>
        </div>
        <span class="w-5" />
      </div>

      <!-- Sort + Path | Tree Toggle -->
      <div
        class="px-2.5 py-1.5 flex items-center justify-between border-b shrink-0"
        style="border-color: var(--gk-divider);"
      >
        <button
          type="button"
          class="font-mono-code text-xs px-1.5 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="color: var(--gk-muted);"
          title="切换排序方向"
          @click="sortAsc = !sortAsc"
        >
          {{ sortAsc ? '↑↓ A-Z' : '↓↑ Z-A' }}
        </button>
        <div
          class="flex items-center p-0.5 rounded border"
          style="background: var(--gk-inset); border-color: var(--gk-border);"
        >
          <button
            type="button"
            class="px-2 py-0.5 rounded text-xs cursor-pointer"
            :style="viewMode === 'path' ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
            @click="viewMode = 'path'"
          >
            ≡ 路径
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded text-xs cursor-pointer"
            :style="viewMode === 'tree' ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
            @click="viewMode = 'tree'"
          >
            ⊟ 目录
          </button>
        </div>
        <span class="w-4" />
      </div>

      <!-- Changes / Unversioned / Never-Commit File Lists (WebStorm New UI style) -->
      <div class="flex-1 overflow-y-auto py-1.5 space-y-1">
        <!-- SECTION 1: 更改 (Tracked Changes, checked by default) -->
        <div>
          <div
            class="mx-1.5 px-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer select-none"
            :style="{ background: trackedOpen && trackedList.length > 0 ? 'rgba(255,255,255,0.035)' : 'transparent' }"
            @click="trackedOpen = !trackedOpen"
          >
            <div class="flex items-center gap-2 min-w-0">
              <ChevronIcon :expanded="trackedOpen" style="color: var(--gk-muted);" />
              <UiCheckbox
                :checked="allTrackedChecked"
                :indeterminate="someTrackedChecked"
                :disabled="trackedCheckablePaths.length === 0"
                title="全选 / 取消全选更改文件"
                @toggle="ws.setGroupCommitCheck(trackedCheckablePaths, false, !allTrackedChecked)"
              />
              <span class="font-semibold truncate" style="color: var(--gk-text); font-size: var(--ui-font);">
                更改
              </span>
              <span class="shrink-0" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
                {{ trackedList.length }} 个文件
              </span>
            </div>
            <span
              v-if="trackedList.length > 0 && trackedCheckedCount !== trackedList.length"
              class="text-xs shrink-0"
              style="color: var(--gk-dim);"
            >
              已选 {{ trackedCheckedCount }}
            </span>
          </div>

          <div v-if="trackedOpen" class="mt-0.5 space-y-0.5">
            <div v-if="trackedList.length === 0" class="pl-12 pr-3 py-1.5 text-xs" style="color: var(--gk-dim);">
              暂无已跟踪文件改动
            </div>

            <template v-else-if="viewMode === 'path'">
              <div
                v-for="f in trackedList"
                :key="`tr-${f.path}`"
                class="group mx-1.5 pl-12 pr-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer"
                :style="tab.openedFile === f.path ? 'background: var(--gk-select);' : ''"
                @click="openFileChangeDiff(f)"
              >
                <div class="flex items-center gap-2 min-w-0">
                  <UiCheckbox
                    v-if="!f.conflicted"
                    :checked="isTrackedChecked(f.path)"
                    @toggle="ws.toggleFileCommitCheck(f.path, false)"
                  />
                  <span
                    v-else
                    class="w-[17px] h-[17px] rounded-[4px] inline-flex items-center justify-center font-bold text-xs shrink-0"
                    style="background: rgba(229,83,75,0.22); color: var(--gk-red);"
                  >
                    !
                  </span>
                  <span
                    class="w-[18px] h-[18px] rounded-[4px] shrink-0 inline-flex items-center justify-center font-mono-code text-[10px] font-extrabold leading-none"
                    :style="{
                      background: getFileIconSpec(splitPath(f.path).name).pillBg,
                      color: getFileIconSpec(splitPath(f.path).name).pillFg
                    }"
                  >
                    {{ getFileIconSpec(splitPath(f.path).name).badge }}
                  </span>
                  <div class="flex items-baseline gap-1.5 min-w-0" :style="{ opacity: f.conflicted || isTrackedChecked(f.path) ? 1 : 0.55 }">
                    <span
                      class="font-medium truncate"
                      :class="f.status === 'D' ? 'line-through' : ''"
                      :style="{ color: fileNameColor(f), fontSize: 'var(--ui-font)' }"
                    >
                      {{ splitPath(f.path).name }}
                    </span>
                    <span class="truncate" style="color: var(--gk-dim); font-size: var(--ui-font-sm);">
                      {{ fileParentHint(f.path) }}
                    </span>
                  </div>
                </div>
                <div class="flex items-center gap-1 shrink-0">
                  <button
                    type="button"
                    class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
                    :class="tab.openedFile === f.path ? 'opacity-85 hover:opacity-100' : 'opacity-0 group-hover:opacity-100'"
                    style="color: var(--gk-teal);"
                    title="在左侧工程目录中定位此文件"
                    @click.stop="locateInFileTree(f.path)"
                  >
                    <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                      <circle cx="8" cy="8" r="4.5" />
                      <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                      <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
                    </svg>
                  </button>
                  <button
                    v-if="f.conflicted"
                    type="button"
                    class="px-2 py-0.5 rounded text-xs font-medium cursor-pointer"
                    style="background: rgba(229,83,75,0.2); border: 1px solid rgba(229,83,75,0.65); color: #ff9b95;"
                    @click.stop="ws.openConflictResolver(f.path)"
                  >
                    解决冲突
                  </button>
                  <template v-else>
                    <button
                      type="button"
                      class="px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 hover:bg-[var(--gk-hover)] cursor-pointer"
                      style="color: var(--gk-amber);"
                      title="移入「永不提交文件」，提交时自动跳过"
                      @click.stop="ws.addNeverCommitFile(f.path)"
                    >
                      永不提交
                    </button>
                    <button
                      type="button"
                      class="px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 cursor-pointer"
                      style="color: var(--gk-red);"
                      title="丢弃此文件改动"
                      @click.stop="emit('requestDiscardFiles', [f.path])"
                    >
                      丢弃
                    </button>
                  </template>
                </div>
              </div>
            </template>

            <template v-else>
              <div v-for="grp in groupByDir(trackedList)" :key="`tg-${grp.dir}`" class="mb-1">
                <div class="pl-11 pr-3 py-0.5 font-mono-code text-xs" style="color: var(--gk-dim);">📁 {{ grp.dir }}</div>
                <div
                  v-for="f in grp.files"
                  :key="`tt-${f.path}`"
                  class="group mx-1.5 pl-14 pr-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer"
                  :style="tab.openedFile === f.path ? 'background: var(--gk-select);' : ''"
                  @click="openFileChangeDiff(f)"
                >
                  <span class="flex items-center gap-2 min-w-0">
                    <UiCheckbox
                      v-if="!f.conflicted"
                      :checked="isTrackedChecked(f.path)"
                      @toggle="ws.toggleFileCommitCheck(f.path, false)"
                    />
                    <span
                      class="w-[18px] h-[18px] rounded-[4px] shrink-0 inline-flex items-center justify-center font-mono-code text-[10px] font-extrabold leading-none"
                      :style="{
                        background: getFileIconSpec(splitPath(f.path).name).pillBg,
                        color: getFileIconSpec(splitPath(f.path).name).pillFg
                      }"
                    >
                      {{ getFileIconSpec(splitPath(f.path).name).badge }}
                    </span>
                    <span
                      class="font-medium truncate"
                      :class="f.status === 'D' ? 'line-through' : ''"
                      :style="{
                        color: fileNameColor(f),
                        fontSize: 'var(--ui-font)',
                        opacity: f.conflicted || isTrackedChecked(f.path) ? 1 : 0.55
                      }"
                    >
                      {{ splitPath(f.path).name }}
                    </span>
                  </span>
                  <div class="flex items-center gap-1 shrink-0">
                    <button
                      type="button"
                      class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
                      :class="tab.openedFile === f.path ? 'opacity-85 hover:opacity-100' : 'opacity-0 group-hover:opacity-100'"
                      style="color: var(--gk-teal);"
                      title="在左侧工程目录中定位此文件"
                      @click.stop="locateInFileTree(f.path)"
                    >
                      <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                        <circle cx="8" cy="8" r="4.5" />
                        <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                        <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
                      </svg>
                    </button>
                    <button
                      v-if="f.conflicted"
                      type="button"
                      class="px-2 py-0.5 rounded text-xs font-medium cursor-pointer"
                      style="background: rgba(229,83,75,0.2); border: 1px solid rgba(229,83,75,0.65); color: #ff9b95;"
                      @click.stop="ws.openConflictResolver(f.path)"
                    >
                      解决
                    </button>
                    <template v-else>
                      <button
                        type="button"
                        class="px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 cursor-pointer"
                        style="color: var(--gk-amber);"
                        title="移入「永不提交文件」"
                        @click.stop="ws.addNeverCommitFile(f.path)"
                      >
                        永不提交
                      </button>
                      <button
                        type="button"
                        class="px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 cursor-pointer"
                        style="color: var(--gk-red);"
                        title="丢弃此文件改动"
                        @click.stop="emit('requestDiscardFiles', [f.path])"
                      >
                        丢弃
                      </button>
                    </template>
                  </div>
                </div>
              </div>
            </template>
          </div>
        </div>

        <!-- SECTION 2: 未放入 Git (Unversioned / Untracked Files) -->
        <div class="pt-1">
          <div
            class="mx-1.5 px-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer select-none"
            :style="{ background: untrackedOpen && untrackedList.length > 0 ? 'rgba(255,255,255,0.035)' : 'transparent' }"
            @click="untrackedOpen = !untrackedOpen"
          >
            <div class="flex items-center gap-2 min-w-0">
              <ChevronIcon :expanded="untrackedOpen" style="color: var(--gk-muted);" />
              <UiCheckbox
                :checked="allUntrackedChecked"
                :indeterminate="someUntrackedChecked"
                :disabled="untrackedList.length === 0"
                title="勾选后可直接随本次一起提交"
                @toggle="ws.setGroupCommitCheck(untrackedPaths, true, !allUntrackedChecked)"
              />
              <span class="font-semibold truncate" style="color: var(--gk-text); font-size: var(--ui-font);">
                未放入 Git
              </span>
              <span class="shrink-0" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
                {{ untrackedList.length }} 个文件
              </span>
            </div>
            <button
              v-if="untrackedList.length > 0"
              type="button"
              class="px-2 py-0.5 rounded text-xs font-medium cursor-pointer shrink-0"
              style="border: 1px solid var(--gk-green); color: var(--gk-green); background: rgba(56,161,105,0.12);"
              title="将全部未跟踪文件执行 git add 纳入版本控制"
              @click.stop="addAllUntrackedToGit"
            >
              全部加入 Git
            </button>
          </div>

          <div v-if="untrackedOpen" class="mt-0.5 space-y-0.5">
            <div v-if="untrackedList.length === 0" class="pl-12 pr-3 py-1.5 text-xs" style="color: var(--gk-dim);">
              暂无未放入 Git 的新文件
            </div>

            <template v-else-if="viewMode === 'path'">
              <div
                v-for="f in untrackedList"
                :key="`unv-${f.path}`"
                class="group mx-1.5 pl-12 pr-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer"
                :style="tab.openedFile === f.path ? 'background: var(--gk-select);' : ''"
                @click="ws.openDiffView(f.path, 'unstaged')"
              >
                <div class="flex items-center gap-2 min-w-0">
                  <UiCheckbox
                    :checked="isUntrackedChecked(f.path)"
                    @toggle="ws.toggleFileCommitCheck(f.path, true)"
                  />
                  <span
                    class="w-[18px] h-[18px] rounded-[4px] shrink-0 inline-flex items-center justify-center font-mono-code text-[10px] font-extrabold leading-none"
                    :style="{
                      background: getFileIconSpec(splitPath(f.path).name).pillBg,
                      color: getFileIconSpec(splitPath(f.path).name).pillFg
                    }"
                  >
                    {{ getFileIconSpec(splitPath(f.path).name).badge }}
                  </span>
                  <div class="flex items-baseline gap-1.5 min-w-0">
                    <span class="font-medium truncate" :style="{ color: fileNameColor(f), fontSize: 'var(--ui-font)' }">
                      {{ splitPath(f.path).name }}
                    </span>
                    <span class="truncate" style="color: var(--gk-dim); font-size: var(--ui-font-sm);">
                      {{ fileParentHint(f.path) }}
                    </span>
                  </div>
                </div>
                <div class="flex items-center gap-1 shrink-0">
                  <button
                    type="button"
                    class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
                    :class="tab.openedFile === f.path ? 'opacity-85 hover:opacity-100' : 'opacity-0 group-hover:opacity-100'"
                    style="color: var(--gk-teal);"
                    title="在左侧工程目录中定位此文件"
                    @click.stop="locateInFileTree(f.path)"
                  >
                    <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                      <circle cx="8" cy="8" r="4.5" />
                      <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                      <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
                    </svg>
                  </button>
                  <button
                    type="button"
                    class="px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 hover:bg-[var(--gk-hover)] cursor-pointer"
                    style="color: var(--gk-amber);"
                    title="移入「永不提交文件」"
                    @click.stop="ws.addNeverCommitFile(f.path)"
                  >
                    永不提交
                  </button>
                  <button
                    type="button"
                    class="px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 cursor-pointer"
                    style="color: var(--gk-red);"
                    title="删除此未跟踪文件"
                    @click.stop="emit('requestDiscardFiles', [f.path])"
                  >
                    删除
                  </button>
                  <button
                    type="button"
                    class="px-2 py-0.5 rounded text-xs cursor-pointer"
                    style="border: 1px solid var(--gk-green); color: var(--gk-green); background: var(--gk-inset);"
                    title="执行 git add 加入 Git 跟踪并移至「更改」"
                    @click.stop="addToGit([f.path])"
                  >
                    加入 Git
                  </button>
                </div>
              </div>
            </template>

            <template v-else>
              <div v-for="grp in groupByDir(untrackedList)" :key="`ug-${grp.dir}`" class="mb-1">
                <div class="pl-11 pr-3 py-0.5 font-mono-code text-xs" style="color: var(--gk-dim);">📁 {{ grp.dir }}</div>
                <div
                  v-for="f in grp.files"
                  :key="`utree-${f.path}`"
                  class="group mx-1.5 pl-14 pr-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer"
                  :style="tab.openedFile === f.path ? 'background: var(--gk-select);' : ''"
                  @click="ws.openDiffView(f.path, 'unstaged')"
                >
                  <span class="flex items-center gap-2 min-w-0">
                    <UiCheckbox
                      :checked="isUntrackedChecked(f.path)"
                      @toggle="ws.toggleFileCommitCheck(f.path, true)"
                    />
                    <span
                      class="w-[18px] h-[18px] rounded-[4px] shrink-0 inline-flex items-center justify-center font-mono-code text-[10px] font-extrabold leading-none"
                      :style="{
                        background: getFileIconSpec(splitPath(f.path).name).pillBg,
                        color: getFileIconSpec(splitPath(f.path).name).pillFg
                      }"
                    >
                      {{ getFileIconSpec(splitPath(f.path).name).badge }}
                    </span>
                    <span class="font-medium truncate" :style="{ color: fileNameColor(f), fontSize: 'var(--ui-font)' }">
                      {{ splitPath(f.path).name }}
                    </span>
                  </span>
                  <div class="flex items-center gap-1 shrink-0">
                    <button
                      type="button"
                      class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
                      :class="tab.openedFile === f.path ? 'opacity-85 hover:opacity-100' : 'opacity-0 group-hover:opacity-100'"
                      style="color: var(--gk-teal);"
                      title="在左侧工程目录中定位此文件"
                      @click.stop="locateInFileTree(f.path)"
                    >
                      <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                        <circle cx="8" cy="8" r="4.5" />
                        <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                        <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
                      </svg>
                    </button>
                    <button
                      type="button"
                      class="px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 cursor-pointer"
                      style="color: var(--gk-amber);"
                      title="移入「永不提交文件」"
                      @click.stop="ws.addNeverCommitFile(f.path)"
                    >
                      永不提交
                    </button>
                    <button
                      type="button"
                      class="px-2 py-0.5 rounded text-xs cursor-pointer"
                      style="border: 1px solid var(--gk-green); color: var(--gk-green); background: var(--gk-inset);"
                      @click.stop="addToGit([f.path])"
                    >
                      加入 Git
                    </button>
                  </div>
                </div>
              </div>
            </template>
          </div>
        </div>

        <!-- SECTION 3: 永不提交文件 -->
        <div class="pt-1">
          <div
            class="mx-1.5 px-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer select-none"
            :style="{ background: neverCommitOpen && neverCommitItems.length > 0 ? 'rgba(255,255,255,0.035)' : 'transparent' }"
            @click="neverCommitOpen = !neverCommitOpen"
          >
            <div class="flex items-center gap-2 min-w-0">
              <ChevronIcon :expanded="neverCommitOpen" style="color: var(--gk-muted);" />
              <span class="font-semibold truncate" style="color: var(--gk-amber); font-size: var(--ui-font);">
                永不提交文件
              </span>
              <span class="shrink-0" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
                {{ neverCommitItems.length }} 个文件
              </span>
            </div>
            <button
              v-if="neverCommitItems.length > 0"
              type="button"
              class="text-xs hover:underline cursor-pointer shrink-0"
              style="color: var(--gk-muted);"
              @click.stop="ws.clearNeverCommitFiles()"
            >
              全部移出
            </button>
          </div>

          <div v-if="neverCommitOpen" class="mt-0.5 space-y-0.5">
            <div v-if="neverCommitItems.length === 0" class="pl-10 pr-3 py-1.5 text-xs leading-relaxed" style="color: var(--gk-dim);">
              悬停上方文件点击「永不提交」加入；提交与 AI 分析时将自动跳过
            </div>

            <div
              v-for="item in neverCommitItems"
              :key="`nc-${item.path}`"
              class="group mx-1.5 pl-10 pr-2 py-1.5 rounded-md flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)]"
              :class="item.change ? 'cursor-pointer' : ''"
              @click="item.change && openFileChangeDiff(item.change)"
            >
              <div class="flex items-center gap-2 min-w-0">
                <span
                  class="w-[18px] h-[18px] rounded-[4px] shrink-0 inline-flex items-center justify-center font-mono-code text-[10px] font-extrabold leading-none"
                  :style="{
                    background: getFileIconSpec(splitPath(item.path).name).pillBg,
                    color: getFileIconSpec(splitPath(item.path).name).pillFg,
                    opacity: item.change ? 1 : 0.65
                  }"
                >
                  {{ getFileIconSpec(splitPath(item.path).name).badge }}
                </span>
                <div class="flex items-baseline gap-1.5 min-w-0" :style="{ opacity: item.change ? 1 : 0.65 }">
                  <span
                    class="font-medium truncate"
                    :style="{ color: item.change ? fileNameColor(item.change) : 'var(--gk-muted)', fontSize: 'var(--ui-font)' }"
                  >
                    {{ splitPath(item.path).name }}
                  </span>
                  <span class="truncate" style="color: var(--gk-dim); font-size: var(--ui-font-sm);">
                    {{ fileParentHint(item.path) }}
                  </span>
                </div>
              </div>
              <div class="flex items-center gap-1 shrink-0">
                <button
                  type="button"
                  class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
                  :class="tab.openedFile === item.path ? 'opacity-85 hover:opacity-100' : 'opacity-0 group-hover:opacity-100'"
                  style="color: var(--gk-teal);"
                  title="在左侧工程目录中定位此文件"
                  @click.stop="locateInFileTree(item.path)"
                >
                  <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                    <circle cx="8" cy="8" r="4.5" />
                    <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                    <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
                  </svg>
                </button>
                <span v-if="!item.change" class="text-xs px-1" style="color: var(--gk-dim);">
                  无改动
                </span>
                <button
                  type="button"
                  class="px-2 py-0.5 rounded text-xs cursor-pointer"
                  style="border: 1px solid var(--gk-border); color: var(--gk-muted); background: var(--gk-inset);"
                  title="移出永不提交列表，恢复正常提交"
                  @click.stop="ws.removeNeverCommitFile(item.path)"
                >
                  移出
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Bottom GitKraken Commit Message Box (Vertically Resizable via Top Handle) -->
      <div
        class="border-t shrink-0 flex flex-col"
        :style="{
          height: `${commitBoxHeight}px`,
          borderColor: 'var(--gk-border)',
          background: 'var(--gk-left)'
        }"
      >
        <!-- Drag Handle -->
        <div
          class="h-2.5 flex items-center justify-center cursor-ns-resize group shrink-0 select-none"
          title="上下拖动调整提交区域高度"
          @mousedown.prevent="startCommitResize"
        >
          <span
            class="w-10 h-1 rounded-full transition-colors"
            :style="{ background: draggingCommitBox ? 'var(--gk-teal)' : 'var(--gk-border)' }"
          />
        </div>

        <div class="px-3 pb-1.5 flex flex-wrap items-center justify-between gap-1.5 text-xs border-b shrink-0" style="border-color: var(--gk-divider);">
          <span class="font-semibold shrink-0" style="color: var(--gk-text); border-bottom: 2px solid var(--gk-teal);">-o- 提交变更</span>
          <div class="flex items-center gap-1.5 shrink-0">
            <button
              type="button"
              class="px-1.5 py-0.5 rounded flex items-center gap-1 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-45"
              style="border: 1px solid rgba(177,92,230,0.45); color: #d6a8ff; background: rgba(177,92,230,0.12);"
              :disabled="aiGeneratingCommit || ws.busyOp"
              :title="
                ws.aiConfig.detailedCommit
                  ? '使用 AI 根据当前变更生成详细提交标题与多条变更说明'
                  : '使用 AI 根据当前变更生成提交标题和描述'
              "
              @click="handleAIGenerateCommit"
            >
              <svg
                class="w-3.5 h-3.5"
                :class="aiGeneratingCommit ? 'animate-spin' : ''"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
              >
                <path d="M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9L12 3z" />
              </svg>
              <span>{{ aiGeneratingCommit ? '生成中' : 'AI 生成' }}</span>
            </button>
            <label
              class="flex items-center gap-1 text-xs cursor-pointer shrink-0 select-none"
              style="color: var(--gk-muted);"
              title="勾选后 AI 生成将按模块详细展开多条提交说明（自动记住选择）"
            >
              <input
                type="checkbox"
                :checked="Boolean(ws.aiConfig.detailedCommit)"
                @change="ws.updateAIConfig({ detailedCommit: ($event.target as HTMLInputElement).checked })"
              />
              <span>详细</span>
            </label>
            <button
              type="button"
              class="px-1.5 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
              style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
              title="提交前用 AI 审查代码变更风险"
              @click="emit('openAiReview')"
            >
              审查
            </button>
            <label class="flex items-center gap-1 text-xs cursor-pointer" style="color: var(--gk-muted);" title="修补上次提交 (git commit --amend)">
              <input
                type="checkbox"
                :checked="tab.amend"
                @change="ws.setCommitDraft(tab.commitSummary, tab.commitDesc, ($event.target as HTMLInputElement).checked)"
              />
              <span>Amend</span>
            </label>
          </div>
        </div>

        <div class="flex-1 min-h-0 p-3 flex flex-col gap-2.5">
          <div
            class="flex-1 min-h-0 rounded border overflow-hidden flex flex-col"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <div class="flex items-center border-b px-2.5 shrink-0" style="border-color: var(--gk-divider);">
              <input
                type="text"
                :value="tab.commitSummary"
                placeholder="提交标题：<type>(<scope>): <subject>（建议 ≤ 50 字）"
                class="flex-1 py-2 bg-transparent text-[13px] focus:outline-none"
                style="color: var(--gk-text);"
                @input="ws.setCommitDraft(($event.target as HTMLInputElement).value, tab.commitDesc)"
              />
              <span
                class="font-mono-code text-xs pl-1 shrink-0"
                :style="{ color: summaryRemaining < 0 ? 'var(--gk-amber)' : 'var(--gk-dim)' }"
              >
                {{ summaryRemaining }}
              </span>
            </div>
            <textarea
              :value="tab.commitDesc"
              placeholder="可选：补充说明本次修改原因或影响范围..."
              class="flex-1 min-h-[48px] w-full px-2.5 py-2 bg-transparent text-[13px] resize-none focus:outline-none"
              style="color: var(--gk-text);"
              @input="ws.setCommitDraft(tab.commitSummary, ($event.target as HTMLTextAreaElement).value)"
            />
          </div>

          <div class="grid grid-cols-2 gap-2 shrink-0">
            <button
              type="button"
              class="py-2 px-2.5 rounded text-[13px] font-semibold cursor-pointer transition-opacity disabled:opacity-45 disabled:cursor-not-allowed truncate"
              :style="{
                background: canCommit ? 'var(--gk-green-btn-active)' : 'var(--gk-green-btn)',
                color: '#e9f5ee'
              }"
              :disabled="!canCommit"
              :title="
                selectedCommitPaths.length === 0 && !tab.amend
                  ? '请先勾选需要提交的文件'
                  : !tab.commitSummary.trim() && !tab.amend
                    ? '请填写提交标题'
                    : '仅提交到本地分支'
              "
              @click="submitCommit(false)"
            >
              <template v-if="tab.amend">
                修补提交{{ selectedCommitPaths.length > 0 ? ` (${selectedCommitPaths.length})` : '' }}
              </template>
              <template v-else-if="selectedCommitPaths.length > 0">
                提交 ({{ selectedCommitPaths.length }})
              </template>
              <template v-else>
                提交
              </template>
            </button>

            <button
              type="button"
              class="py-2 px-2.5 rounded text-[13px] font-semibold cursor-pointer transition-colors hover:bg-[rgba(76,139,245,0.2)] disabled:opacity-45 disabled:cursor-not-allowed truncate"
              style="border: 1px solid rgba(76,139,245,0.55); background: rgba(76,139,245,0.12); color: #9dc1ff;"
              :disabled="!canCommitAndPush"
              :title="
                pushBlockedReason
                  ? pushBlockedReason
                  : selectedCommitPaths.length === 0 && !tab.amend
                    ? '请先勾选需要提交的文件'
                    : !tab.commitSummary.trim() && !tab.amend
                      ? '请填写提交标题'
                      : '本地提交成功后自动打开推送确认弹窗（可预览文件与推送进度）'
              "
              @click="submitCommit(true)"
            >
              {{ tab.amend ? '修补并推送...' : '提交并推送...' }}
            </button>
          </div>
        </div>
      </div>
    </template>

    <!-- MODE 2: HISTORICAL COMMIT INSPECTOR -->
    <template v-else-if="tab && selectedCommit">
      <div
        v-if="snap && snap.changes.length > 0"
        class="px-2.5 py-1.5 flex items-center justify-between text-xs shrink-0"
        style="background: var(--gk-banner-blue); color: #fff;"
      >
        <span>工作区有 {{ snap.changes.length }} 处待处理变更</span>
        <button
          type="button"
          class="px-2 py-0.5 rounded text-xs cursor-pointer"
          style="border: 1px solid rgba(255,255,255,0.45);"
          @click="ws.selectWipNode()"
        >
          查看变更
        </button>
      </div>

      <div
        class="px-3 py-2 flex flex-wrap items-center justify-between gap-1.5 border-b text-xs shrink-0"
        style="border-color: var(--gk-divider);"
      >
        <span class="font-mono-code" style="color: var(--gk-muted);">
          提交: <strong style="color: var(--gk-text);">{{ selectedCommit.shortHash }}</strong>
        </span>
        <div class="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            class="px-2 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-45"
            style="border: 1px solid rgba(177,92,230,0.5); color: #d6a8ff; background: rgba(177,92,230,0.12);"
            :disabled="aiExplainingCommit"
            title="使用 AI 解读本次提交的改动内容与影响"
            @click="handleAIExplainCommit"
          >
            {{ aiExplainingCommit ? '解读中...' : '✨ AI 解读' }}
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-45"
            style="border: 1px solid rgba(226,164,59,0.5); color: var(--gk-amber);"
            :disabled="ws.busyOp"
            title="将当前分支回退到此提交（支持 Soft / Mixed / Hard）"
            @click="emit('requestResetCommit', selectedCommit!)"
          >
            回退到此
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-45"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            :disabled="ws.busyOp"
            title="新建一个反向提交来撤销本次提交的改动 (git revert)"
            @click="emit('requestRevertCommit', selectedCommit!)"
          >
            撤销提交
          </button>
        </div>
      </div>

      <div class="p-3 space-y-3 overflow-y-auto flex-1">
        <div class="p-3 rounded border space-y-1.5" style="background: var(--gk-inset); border-color: var(--gk-border);">
          <div class="text-[13.5px] font-semibold leading-5" style="color: var(--gk-text);">{{ selectedCommit.subject }}</div>
          <div v-if="selectedCommit.body" class="text-[13px] whitespace-pre-wrap leading-5" style="color: var(--gk-muted);">
            {{ selectedCommit.body }}
          </div>
        </div>

        <!-- AI Commit Explanation Card (A4) -->
        <div
          v-if="aiExplainError"
          class="p-2.5 rounded border text-xs"
          style="background: rgba(229,83,75,0.12); border-color: rgba(229,83,75,0.45); color: #ffb4ae;"
        >
          AI 解读失败：{{ aiExplainError }}
        </div>
        <div
          v-else-if="commitExplanation"
          class="p-3 rounded-lg border space-y-2 text-xs leading-relaxed"
          style="background: rgba(177,92,230,0.1); border-color: rgba(177,92,230,0.4);"
        >
          <div class="flex items-center justify-between">
            <span class="font-semibold" style="color: #d6a8ff;">✨ AI 提交解读</span>
            <button
              type="button"
              class="cursor-pointer hover:underline"
              style="color: var(--gk-muted);"
              @click="commitExplanation = null"
            >
              收起
            </button>
          </div>
          <div style="color: var(--gk-text);">{{ commitExplanation.summary }}</div>
          <ul v-if="commitExplanation.highlights.length" class="list-disc pl-4 space-y-0.5" style="color: var(--gk-muted);">
            <li v-for="(h, hi) in commitExplanation.highlights" :key="hi">{{ h }}</li>
          </ul>
          <div v-if="commitExplanation.impactModules.length" class="flex flex-wrap gap-1 pt-0.5">
            <span
              v-for="(m, mi) in commitExplanation.impactModules"
              :key="mi"
              class="px-1.5 py-0.5 rounded font-mono-code text-[11px]"
              style="background: var(--gk-inset); color: var(--gk-teal);"
            >
              {{ m }}
            </span>
          </div>
          <div v-if="commitExplanation.risks.length" class="space-y-0.5 pt-1" style="color: #f6d38b;">
            <div v-for="(rk, ri) in commitExplanation.risks" :key="ri">⚠ {{ rk }}</div>
          </div>
        </div>

        <div class="flex items-center justify-between text-[13px]">
          <div class="flex items-center gap-2 min-w-0">
            <span
              class="w-7 h-7 rounded-full flex items-center justify-center font-semibold text-xs shrink-0"
              style="background: var(--gk-blue); color: #fff;"
            >
              {{ initials(selectedCommit.author) }}
            </span>
            <div class="min-w-0">
              <div class="font-medium truncate" style="color: var(--gk-text);">{{ selectedCommit.author }}</div>
              <div class="text-xs truncate" style="color: var(--gk-dim);">{{ selectedCommit.relativeTime }}</div>
            </div>
          </div>
          <span
            v-if="selectedCommit.parents.length"
            class="font-mono-code text-xs shrink-0"
            style="color: var(--gk-dim);"
          >
            父: {{ selectedCommit.parents[0].slice(0, 7) }}
          </span>
        </div>

        <div v-if="selectedCommit.refs.length" class="flex flex-wrap gap-1.5">
          <span
            v-for="rf in selectedCommit.refs"
            :key="rf.fullName"
            class="font-mono-code px-2 py-0.5 rounded text-xs"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-teal);"
          >
            {{ rf.name }}
          </span>
        </div>

        <div class="pt-2 border-t space-y-1" style="border-color: var(--gk-divider);">
          <div class="text-xs font-medium mb-1.5" style="color: var(--gk-muted);">
            改动文件 ({{ tab.selectedCommitFiles.length }})
          </div>
          <div
            v-for="cf in tab.selectedCommitFiles"
            :key="cf.path"
            role="button"
            tabindex="0"
            class="group w-full text-left px-2.5 py-1.5 rounded font-mono-code text-[13px] flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer"
            :style="tab.openedFile === cf.path && tab.openedDiffMode === 'commit' ? 'background: var(--gk-select);' : ''"
            @click="ws.openDiffView(cf.path, 'commit', selectedCommit!.hash)"
            @keydown.enter.prevent="ws.openDiffView(cf.path, 'commit', selectedCommit!.hash)"
          >
            <span class="flex items-center gap-1.5 min-w-0">
              <span :style="{ color: statusMark(cf).color }">{{ statusMark(cf).char }}</span>
              <span class="truncate" style="color: var(--gk-text);">{{ cf.path }}</span>
            </span>
            <button
              type="button"
              class="w-6 h-6 rounded flex items-center justify-center shrink-0 hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
              :class="tab.openedFile === cf.path && tab.openedDiffMode === 'commit' ? 'opacity-85 hover:opacity-100' : 'opacity-0 group-hover:opacity-100'"
              style="color: var(--gk-teal);"
              title="在左侧工程目录中定位此文件"
              @click.stop="locateInFileTree(cf.path)"
            >
              <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                <circle cx="8" cy="8" r="4.5" />
                <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
              </svg>
            </button>
          </div>
        </div>
      </div>
    </template>

    <!-- MODE 3: STASH INSPECTOR -->
    <template v-else-if="tab && selectedStash">
      <div
        class="px-3 py-2 flex items-center justify-between border-b text-xs shrink-0"
        style="border-color: var(--gk-divider);"
      >
        <span class="font-mono-code" style="color: var(--gk-muted);">
          储藏: <strong style="color: var(--gk-teal);">{{ selectedStash.ref }}</strong>
        </span>
        <button
          type="button"
          class="px-2 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          @click="ws.selectWipNode()"
        >
          返回工作区
        </button>
      </div>

      <div class="p-3 space-y-3 overflow-y-auto flex-1">
        <div class="p-3 rounded border space-y-2" style="background: var(--gk-inset); border-color: var(--gk-border);">
          <div class="text-[13.5px] font-semibold leading-5 break-words" style="color: var(--gk-text);">
            {{ selectedStash.message }}
          </div>
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs font-mono-code" style="color: var(--gk-muted);">
            <span v-if="selectedStash.date">日期：{{ selectedStash.date }}</span>
            <span v-if="selectedStash.time" style="color: var(--gk-dim);">{{ selectedStash.time }}</span>
            <span v-if="selectedStash.hash" style="color: var(--gk-dim);">{{ selectedStash.hash.slice(0, 7) }}</span>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <button
            type="button"
            class="flex-1 py-1.5 rounded text-xs font-medium hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-45"
            style="border: 1px solid var(--gk-border); color: var(--gk-text);"
            :disabled="ws.busyOp"
            title="将储藏改动应用到当前工作区，但保留此储藏记录"
            @click="ws.runGitOp((r) => api.stashApply(r, selectedStash!.ref))"
          >
            应用 (保留)
          </button>
          <button
            type="button"
            class="flex-1 py-1.5 rounded text-xs font-semibold cursor-pointer disabled:opacity-45"
            style="background: var(--gk-green-btn-active); color: #fff;"
            :disabled="ws.busyOp"
            title="将储藏改动弹出到当前工作区并移除此储藏记录"
            @click="ws.runGitOp((r) => api.stashPop(r, selectedStash!.ref))"
          >
            弹出并恢复
          </button>
          <button
            type="button"
            class="px-2.5 py-1.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-45"
            style="border: 1px solid rgba(224,93,93,0.45); color: var(--gk-red);"
            :disabled="ws.busyOp"
            title="永久删除此储藏记录"
            @click="emit('requestDropStash', selectedStash!.ref, selectedStash!.message)"
          >
            删除
          </button>
        </div>

        <div class="pt-2 border-t space-y-1" style="border-color: var(--gk-divider);">
          <div class="text-xs font-medium mb-1.5" style="color: var(--gk-muted);">
            储藏文件 ({{ tab.selectedStashFiles.length }})
          </div>
          <div
            v-if="tab.selectedStashFiles.length === 0"
            class="px-2 py-3 text-xs text-center"
            style="color: var(--gk-dim);"
          >
            未检测到此储藏包含的文件差异
          </div>
          <div
            v-for="cf in tab.selectedStashFiles"
            :key="cf.path"
            role="button"
            tabindex="0"
            class="group w-full text-left px-2 py-1.5 rounded flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer transition-colors"
            :style="
              tab.openedFile === cf.path && tab.openedDiffMode === 'stash' && tab.openedDiffCommitHash === selectedStash.ref
                ? 'background: var(--gk-select);'
                : ''
            "
            :title="cf.path"
            @click="ws.openDiffView(cf.path, 'stash', selectedStash!.ref)"
            @keydown.enter.prevent="ws.openDiffView(cf.path, 'stash', selectedStash!.ref)"
          >
            <span class="flex items-center gap-2 min-w-0">
              <span
                class="w-[18px] h-[18px] rounded-[4px] font-mono-code text-[10px] font-bold flex items-center justify-center shrink-0 leading-none select-none"
                :style="{
                  background: getFileIconSpec(splitPath(cf.path).name).pillBg,
                  color: getFileIconSpec(splitPath(cf.path).name).pillFg
                }"
              >
                {{ getFileIconSpec(splitPath(cf.path).name).badge }}
              </span>
              <span class="text-[13px] truncate" :style="{ color: fileNameColor(cf) }">
                {{ splitPath(cf.path).name }}
              </span>
              <span class="text-xs truncate" style="color: var(--gk-dim);">
                {{ fileParentHint(cf.path) }}
              </span>
            </span>
            <span class="flex items-center gap-1 shrink-0">
              <button
                type="button"
                class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer transition-opacity"
                :class="tab.openedFile === cf.path && tab.openedDiffMode === 'stash' ? 'opacity-85 hover:opacity-100' : 'opacity-0 group-hover:opacity-100'"
                style="color: var(--gk-teal);"
                title="在左侧工程目录中定位此文件"
                @click.stop="locateInFileTree(cf.path)"
              >
                <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                  <circle cx="8" cy="8" r="4.5" />
                  <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                  <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
                </svg>
              </button>
              <span
                class="font-mono-code text-[11px] shrink-0"
                :style="{ color: statusMark(cf).color }"
              >
                {{ cf.status === '??' ? '未跟踪' : statusMark(cf).char }}
              </span>
            </span>
          </div>
        </div>
      </div>
    </template>
  </aside>
</template>
