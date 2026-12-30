<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import * as api from './api/wails'
import type { CommitNode, MergePreview, PushPreview, PushProgressEvent, RepoBrief } from './api/wails'
import { useWorkspaceStore } from './stores/workspace'
import { useTerminalStore } from './stores/terminal'
import { useProxyStore } from './stores/proxy'
import { isCopyRelPathShortcut, isModPressed, isProjectSearchShortcut, modKeyLabel } from './utils/platform'
import { pruneNestedPaths } from './utils/fileTreeClipboard'
import { buildCloseGroupSummary, formatWorktreeLabel, pathsEqual } from './utils/worktreeHelpers'

import TopRepoTabs, { type OpenCreateWorktreePayload } from './components/TopRepoTabs.vue'
import MainToolbar from './components/MainToolbar.vue'
import LeftSidebar from './components/LeftSidebar.vue'
import LeftIconRail from './components/LeftIconRail.vue'
import CommitGraph from './components/CommitGraph.vue'
import FileDiffEditor from './components/FileDiffEditor.vue'
import RightCommitPanel from './components/RightCommitPanel.vue'
import TerminalDrawer from './components/TerminalDrawer.vue'
import QuickSwitchModal from './components/QuickSwitchModal.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import ActionPreviewDialog from './components/ActionPreviewDialog.vue'
import ConflictResolver from './components/ConflictResolver.vue'
import SettingsPage, { type SettingsTab } from './components/SettingsPage.vue'
import AiAssistantModal from './components/AiAssistantModal.vue'
import ToolsModal from './components/ToolsModal.vue'
import CloneRepoModal from './components/CloneRepoModal.vue'
import ProjectSearchModal from './components/ProjectSearchModal.vue'
import GitHistoryModal from './components/GitHistoryModal.vue'
import GitLogDrawer from './components/GitLogDrawer.vue'
import CreateWorktreeModal from './components/CreateWorktreeModal.vue'
import ManageWorktreesModal from './components/ManageWorktreesModal.vue'

const ws = useWorkspaceStore()
const term = useTerminalStore()
const proxy = useProxyStore()

const paletteOpen = ref(false)
const projectSearchOpen = ref(false)
const projectSearchInitialQuery = ref('')

const gitHistoryModal = reactive<{
  open: boolean
  mode: 'file' | 'range'
  filePath: string
  startLine: number
  endLine: number
  initialCommitHash: string
}>({
  open: false,
  mode: 'file',
  filePath: '',
  startLine: 1,
  endLine: 1,
  initialCommitHash: ''
})

function openFileGitHistoryModal(filePath: string, initialCommitHash = '') {
  if (!filePath || !ws.activeRepoPath) return
  gitHistoryModal.mode = 'file'
  gitHistoryModal.filePath = filePath
  gitHistoryModal.startLine = 1
  gitHistoryModal.endLine = 1
  gitHistoryModal.initialCommitHash = initialCommitHash || ''
  gitHistoryModal.open = true
}

function openRangeGitHistoryModal(filePath: string, startLine: number, endLine: number) {
  if (!filePath || !ws.activeRepoPath) return
  gitHistoryModal.mode = 'range'
  gitHistoryModal.filePath = filePath
  gitHistoryModal.startLine = Math.max(1, startLine)
  gitHistoryModal.endLine = Math.max(gitHistoryModal.startLine, endLine)
  gitHistoryModal.initialCommitHash = ''
  gitHistoryModal.open = true
}
const createBranchOpen = ref(false)
const createStashOpen = ref(false)
const createWorktreeState = reactive<{
  open: boolean
  mainRepoPath: string
  initialMode: 'new-branch' | 'existing-local' | 'remote-tracking'
  initialBranch: string
  initialStartPoint: string
}>({
  open: false,
  mainRepoPath: '',
  initialMode: 'new-branch',
  initialBranch: '',
  initialStartPoint: ''
})
const manageWorktreesState = reactive<{
  open: boolean
  mainRepoPath: string
}>({
  open: false,
  mainRepoPath: ''
})
const settingsOpen = ref(false)
const settingsInitialSection = ref<SettingsTab>('appearance')
const aiModalOpen = ref(false)
const cloneModalOpen = ref(false)
const aiModalMode = ref<'assistant' | 'review'>('assistant')
const aiModalInitialPrompt = ref('')
const aiModalAutoRunNonce = ref(0)
const newBranchName = ref('')
const newBranchStartPoint = ref('')
const newStashMessage = ref('')
const renameBranchState = reactive({
  open: false,
  oldName: '',
  newName: ''
})
const createTagState = reactive({
  open: false,
  name: '',
  target: '',
  message: ''
})
const fileOpModal = reactive<{
  open: boolean
  kind: 'create-file' | 'create-folder' | 'rename'
  parentDir: string
  oldRelPath: string
  value: string
}>({
  open: false,
  kind: 'create-file',
  parentDir: '',
  oldRelPath: '',
  value: ''
})
const resetModalState = reactive<{
  open: boolean
  commit: CommitNode | null
  mode: 'soft' | 'mixed' | 'hard'
}>({
  open: false,
  commit: null,
  mode: 'mixed'
})

function openSettingsPage(section: SettingsTab = 'appearance') {
  aiModalOpen.value = false
  settingsInitialSection.value = section
  settingsOpen.value = true
}

function openCloneModal() {
  settingsOpen.value = false
  cloneModalOpen.value = true
}

function openCreateWorktreeModal(payload: OpenCreateWorktreePayload) {
  const mainPath = ws.mainRepoPathFor(payload.mainRepoPath || ws.activeMainRepoPath || ws.activeRepoPath)
  if (!mainPath) return
  manageWorktreesState.open = false
  createWorktreeState.mainRepoPath = mainPath
  createWorktreeState.initialMode = payload.initialMode || 'new-branch'
  createWorktreeState.initialBranch = payload.initialBranch || ''
  createWorktreeState.initialStartPoint = payload.initialStartPoint || ''
  createWorktreeState.open = true
}

function openManageWorktreesModal(mainRepoPath: string) {
  const mainPath = ws.mainRepoPathFor(mainRepoPath || ws.activeMainRepoPath || ws.activeRepoPath)
  if (!mainPath) return
  createWorktreeState.open = false
  manageWorktreesState.mainRepoPath = mainPath
  manageWorktreesState.open = true
}

function handleManageOpenCreate() {
  const mainPath = manageWorktreesState.mainRepoPath
  manageWorktreesState.open = false
  if (mainPath) {
    openCreateWorktreeModal({ mainRepoPath: mainPath })
  }
}

function handleWorktreeCreated() {
  settingsOpen.value = false
}

function openAIAssistantModal(mode: 'assistant' | 'review' = 'assistant') {
  aiModalMode.value = mode
  aiModalOpen.value = true
}

function toggleAIAssistantDrawer() {
  if (aiModalOpen.value) {
    aiModalOpen.value = false
  } else {
    openAIAssistantModal('assistant')
  }
}

function toggleRightCommitPanel() {
  if (aiModalOpen.value) {
    aiModalOpen.value = false
    ws.rightVisible = true
  } else {
    ws.rightVisible = !ws.rightVisible
  }
}

function analyzeNoticeWithAI() {
  const n = ws.notice
  if (!n) return
  if (!ws.isAIConfigured) {
    ws.showNotice({ type: 'warning', message: '请先在设置页配置 AI API Key 后再使用 AI 报错分析' })
    openSettingsPage('ai')
    return
  }
  const lines = ['请分析以下 Git 操作失败原因，并给出安全可执行的排查或修复步骤：']
  if (n.suggestedCmd) {
    lines.push(`[操作] ${n.suggestedCmd}`)
  }
  lines.push(`[报错] ${n.message}`)
  if (n.rawDetail && n.rawDetail.trim() && n.rawDetail.trim() !== n.message.trim()) {
    lines.push(`[原始输出] ${n.rawDetail.trim().replace(/\s+/g, ' ').slice(0, 800)}`)
  }
  aiModalInitialPrompt.value = lines.join(' | ')
  aiModalAutoRunNonce.value += 1
  aiModalMode.value = 'assistant'
  aiModalOpen.value = true
}

// Draggable left & right workspace panel splitters
const draggingPanelSide = ref<'left' | 'right' | null>(null)
let panelDragStartX = 0
let panelDragStartWidth = 0

function startPanelResize(side: 'left' | 'right', ev: MouseEvent) {
  draggingPanelSide.value = side
  panelDragStartX = ev.clientX
  panelDragStartWidth = side === 'left' ? ws.leftSidebarWidth : ws.rightPanelWidth
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
  window.addEventListener('mousemove', onPanelResizeMove)
  window.addEventListener('mouseup', stopPanelResize)
}

function onPanelResizeMove(ev: MouseEvent) {
  if (!draggingPanelSide.value) return
  const dx = ev.clientX - panelDragStartX
  if (draggingPanelSide.value === 'left') {
    ws.setLeftSidebarWidth(panelDragStartWidth + dx, false)
  } else {
    ws.setRightPanelWidth(panelDragStartWidth - dx, false)
  }
}

function stopPanelResize() {
  if (!draggingPanelSide.value) return
  const side = draggingPanelSide.value
  draggingPanelSide.value = null
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
  window.removeEventListener('mousemove', onPanelResizeMove)
  window.removeEventListener('mouseup', stopPanelResize)
  if (side === 'left') {
    ws.setLeftSidebarWidth(ws.leftSidebarWidth, true)
  } else {
    ws.setRightPanelWidth(ws.rightPanelWidth, true)
  }
}
const showRawNoticeDetail = ref(false)
const welcomeRepos = ref<RepoBrief[]>([])
const lastFailedPushRemote = ref('')

const previewState = reactive<{
  open: boolean
  kind: 'push' | 'merge'
  loading: boolean
  executing: boolean
  error: string
  pushPreview: PushPreview | null
  pushProgress: PushProgressEvent | null
  mergePreview: MergePreview | null
  mergeNoFF: boolean
  selectedRemote: string
  sourceBranch: string
  requestSeq: number
}>({
  open: false,
  kind: 'push',
  loading: false,
  executing: false,
  error: '',
  pushPreview: null,
  pushProgress: null,
  mergePreview: null,
  mergeNoFF: true,
  selectedRemote: '',
  sourceBranch: '',
  requestSeq: 0
})

const confirmState = reactive<{
  open: boolean
  title: string
  message: string
  confirmLabel: string
  danger: boolean
  onConfirm: (() => void | Promise<void>) | null
}>({
  open: false,
  title: '',
  message: '',
  confirmLabel: '确认',
  danger: false,
  onConfirm: null
})

function openConfirm(opts: {
  title: string
  message: string
  confirmLabel?: string
  danger?: boolean
  onConfirm: () => void | Promise<void>
}) {
  confirmState.title = opts.title
  confirmState.message = opts.message
  confirmState.confirmLabel = opts.confirmLabel || '确认'
  confirmState.danger = Boolean(opts.danger)
  confirmState.onConfirm = opts.onConfirm
  confirmState.open = true
}

async function runConfirm() {
  const fn = confirmState.onConfirm
  confirmState.open = false
  confirmState.onConfirm = null
  if (fn) await fn()
}

const tab = computed(() => ws.activeTab)
const snap = computed(() => ws.activeSnapshot)
const mod = computed(() => modKeyLabel(ws.envInfo?.os))

const activeView = computed(() => tab.value?.activeView || 'git')

const shellFontStyle = computed(() => {
  const ui = ws.uiFontSize
  const code = ws.codeFontSize
  const icon = Math.round(ui * 1.35)
  return {
    '--ui-font': `${ui}px`,
    '--ui-font-lg': `${ui + 1}px`,
    '--ui-font-sm': `${Math.max(12, ui - 1)}px`,
    '--ui-font-xs': `${Math.max(11, ui - 2)}px`,
    '--ui-icon': `${icon}px`,
    '--code-font': `${code}px`,
    '--code-line-height': `${Math.round(code * 1.65)}px`,
    fontSize: `${ui}px`
  }
})

const useIconRail = computed(() => ws.leftCollapsed)

async function loadWelcomeScan() {
  if (!ws.defaultScanDir) return
  try {
    welcomeRepos.value = await api.scanWorkspaceRepos(ws.defaultScanDir)
  } catch {
    welcomeRepos.value = []
  }
}

watch(
  () => [ws.openRepos.length, ws.defaultScanDir],
  ([len]) => {
    if (len === 0) {
      void loadWelcomeScan()
    }
  }
)

let lastFocusRefresh = 0
function onWindowFocus() {
  const now = Date.now()
  if (now - lastFocusRefresh < 1500) return
  lastFocusRefresh = now
  if (ws.activeRepoPath) {
    void ws.refreshRepo(ws.activeRepoPath, true, { syncFiles: true })
  }
}

let lastProjectSearchTriggerAt = 0
function openProjectSearch() {
  const now = Date.now()
  if (now - lastProjectSearchTriggerAt < 150) return
  lastProjectSearchTriggerAt = now
  if (!ws.activeRepoPath) {
    ws.showNotice({ type: 'info', message: '请先打开一个项目仓库再使用全项目搜索' })
    return
  }
  const sel = typeof window !== 'undefined' ? window.getSelection()?.toString().trim() || '' : ''
  projectSearchInitialQuery.value = sel && !sel.includes('\n') && sel.length <= 120 ? sel : ''
  paletteOpen.value = false
  projectSearchOpen.value = true
}

let lastCopyRelPathTriggerAt = 0
async function copyActiveRelativePath() {
  const now = Date.now()
  if (now - lastCopyRelPathTriggerAt < 150) return
  lastCopyRelPathTriggerAt = now
  const relPath = ws.resolveCopyRelativePath()
  if (!relPath) {
    ws.showNotice({ type: 'info', message: '当前没有可复制相对路径的文件或目录' })
    return
  }
  try {
    await navigator.clipboard.writeText(relPath)
    ws.showNotice({ type: 'info', message: `已复制相对路径：${relPath}` })
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败，请手动复制：${relPath}` })
  }
}

function onGlobalKeydown(e: KeyboardEvent) {
  const hostOS = ws.envInfo?.os
  if (isCopyRelPathShortcut(e, hostOS)) {
    e.preventDefault()
    void copyActiveRelativePath()
  } else if (isProjectSearchShortcut(e, hostOS)) {
    e.preventDefault()
    openProjectSearch()
  } else if (isModPressed(e, hostOS) && e.key.toLowerCase() === 'p') {
    e.preventDefault()
    paletteOpen.value = !paletteOpen.value
  } else if (isModPressed(e, hostOS) && e.key.toLowerCase() === 's') {
    const activeFp = tab.value?.activeView === 'code' ? tab.value.activeCodeFile : tab.value?.openedFile
    if (activeFp && tab.value && activeFp in tab.value.dirtyFiles) {
      e.preventDefault()
      void ws.saveOpenedFile()
    }
  } else if (isModPressed(e, hostOS) && e.key.toLowerCase() === 'j') {
    e.preventDefault()
    ws.leftCollapsed = !ws.leftCollapsed
  } else if (e.ctrlKey && e.key === '`') {
    e.preventDefault()
    ws.toggleTerminalView()
  }
}

let autoFetchTimer: ReturnType<typeof setInterval> | null = null
let repoSwitchFetchTimer: ReturnType<typeof setTimeout> | null = null
let offPushProgress: (() => void) | null = null
let offNativeFileDrop: (() => void) | null = null
let offProjectSearchShortcut: (() => void) | null = null
let offCopyRelPathShortcut: (() => void) | null = null
let offGitCommandLog: (() => void) | null = null
let offOpenFileLocation: (() => void) | null = null
const AUTO_FETCH_INTERVAL_MS = 15 * 60 * 1000

watch(
  () => ws.activeRepoPath,
  (repoPath) => {
    if (repoSwitchFetchTimer) {
      clearTimeout(repoSwitchFetchTimer)
      repoSwitchFetchTimer = null
    }
    if (!repoPath) return
    // Gently check remote updates 3s after switching if this repo hasn't been checked in 15 min
    repoSwitchFetchTimer = setTimeout(() => {
      void ws.checkRemoteUpdatesSilent(repoPath, false)
    }, 3000)
  }
)

function isFileDragEvent(ev: DragEvent): boolean {
  const dt = ev.dataTransfer
  if (!dt) return false
  if (dt.files && dt.files.length > 0) return true
  if (!dt.types) return false
  return Array.from(dt.types).includes('Files')
}

function onGlobalFileDragPrevent(ev: DragEvent) {
  if (!isFileDragEvent(ev)) return
  ev.preventDefault()
}

onMounted(async () => {
  // Prevent WKWebView from navigating directly to dropped local files (which causes garbled file:// views)
  window.addEventListener('dragover', onGlobalFileDragPrevent)
  window.addEventListener('drop', onGlobalFileDragPrevent)
  term.initListeners()
  void proxy.init()
  await ws.initApp()
  if (ws.openRepos.length === 0) {
    await loadWelcomeScan()
  }
  window.addEventListener('keydown', onGlobalKeydown, true)
  window.addEventListener('focus', onWindowFocus)
  offPushProgress = api.onPushProgress((ev) => {
    if (previewState.executing && previewState.kind === 'push' && ev.repoPath === ws.activeRepoPath) {
      previewState.pushProgress = ev
    }
  })
  offNativeFileDrop = api.onNativeFileDrop((x, y, paths) => {
    if (!paths || paths.length === 0) return
    if (settingsOpen.value || activeView.value === 'tools' || !ws.activeRepoPath) return
    ;(window as unknown as { __gitdockLastNativeDropAt?: number }).__gitdockLastNativeDropAt = Date.now()
    void handleNativeDroppedPaths(x, y, paths)
  })
  offProjectSearchShortcut = api.onShortcutEvent('shortcut:project-search', () => {
    openProjectSearch()
  })
  offCopyRelPathShortcut = api.onShortcutEvent('shortcut:copy-rel-path', () => {
    void copyActiveRelativePath()
  })
  offGitCommandLog = api.onGitCommandLog((entry) => {
    ws.appendGitLog(entry)
  })
  offOpenFileLocation = api.onOpenFileLocation((req) => {
    if (!req?.filePath) return
    settingsOpen.value = false
    paletteOpen.value = false
    projectSearchOpen.value = false
    void ws.openExternalLocation(req.filePath, req.line, req.col)
  })
  void ws.loadGitLogs()
  const initialOpens = await api.consumePendingOpenFiles().catch(() => [])
  for (const req of initialOpens) {
    if (req?.filePath) {
      await ws.openExternalLocation(req.filePath, req.line, req.col)
    }
  }
  autoFetchTimer = setInterval(() => {
    void ws.checkRemoteUpdatesSilent(undefined, true)
  }, AUTO_FETCH_INTERVAL_MS)
})

onBeforeUnmount(() => {
  proxy.dispose()
  window.removeEventListener('dragover', onGlobalFileDragPrevent)
  window.removeEventListener('drop', onGlobalFileDragPrevent)
  window.removeEventListener('keydown', onGlobalKeydown, true)
  window.removeEventListener('focus', onWindowFocus)
  if (autoFetchTimer) {
    clearInterval(autoFetchTimer)
    autoFetchTimer = null
  }
  if (repoSwitchFetchTimer) {
    clearTimeout(repoSwitchFetchTimer)
    repoSwitchFetchTimer = null
  }
  if (offPushProgress) {
    offPushProgress()
    offPushProgress = null
  }
  if (offNativeFileDrop) {
    offNativeFileDrop()
    offNativeFileDrop = null
  }
  if (offProjectSearchShortcut) {
    offProjectSearchShortcut()
    offProjectSearchShortcut = null
  }
  if (offCopyRelPathShortcut) {
    offCopyRelPathShortcut()
    offCopyRelPathShortcut = null
  }
  if (offGitCommandLog) {
    offGitCommandLog()
    offGitCommandLog = null
  }
  if (offOpenFileLocation) {
    offOpenFileLocation()
    offOpenFileLocation = null
  }
  stopPanelResize()
})

async function handleNativeDroppedPaths(x: number, y: number, paths: string[]) {
  const repo = ws.activeRepoPath
  if (!repo || paths.length === 0) return
  const targetEl = document.elementFromPoint(x, y) as HTMLElement | null
  const treeDropEl = targetEl?.closest('[data-file-tree-drop-dir]') as HTMLElement | null
  if (treeDropEl && ws.leftTab === 'files') {
    const destDir = treeDropEl.getAttribute('data-file-tree-drop-dir') || ''
    try {
      const imported = await api.importExternalPaths(repo, destDir, paths)
      ws.bumpFileTree()
      await ws.refreshRepo(repo, true)
      ws.showNotice({
        type: 'success',
        message: `已复制 ${imported.length} 项到 ${destDir || '项目根目录'}`
      })
    } catch (err) {
      ws.showNotice({
        type: 'error',
        message: `拖入复制失败：${err instanceof Error ? err.message : String(err)}`
      })
    }
    return
  }

  // Dropped on right editor or main area -> open as read-only External Preview tabs
  for (const p of paths) {
    await ws.openExternalFile(p)
  }
}

function openCreateFileModal(parentDir: string) {
  fileOpModal.kind = 'create-file'
  fileOpModal.parentDir = parentDir
  fileOpModal.oldRelPath = ''
  fileOpModal.value = ''
  fileOpModal.open = true
}

function openCreateFolderModal(parentDir: string) {
  fileOpModal.kind = 'create-folder'
  fileOpModal.parentDir = parentDir
  fileOpModal.oldRelPath = ''
  fileOpModal.value = ''
  fileOpModal.open = true
}

function openRenameEntryModal(relPath: string, currentName: string) {
  fileOpModal.kind = 'rename'
  fileOpModal.parentDir = ''
  fileOpModal.oldRelPath = relPath
  fileOpModal.value = currentName
  fileOpModal.open = true
}

async function submitFileOpModal() {
  const repo = ws.activeRepoPath
  const val = fileOpModal.value.trim()
  if (!repo || !val) return
  const { kind, parentDir, oldRelPath } = fileOpModal
  fileOpModal.open = false
  try {
    if (kind === 'create-file') {
      const rel = await api.createFile(repo, parentDir, val)
      ws.bumpFileTree()
      await ws.refreshRepo(repo, true)
      await ws.openCodeTab(rel)
      ws.showNotice({ type: 'success', message: `已新建文件 ${rel}` })
    } else if (kind === 'create-folder') {
      const rel = await api.createDirectory(repo, parentDir, val)
      ws.bumpFileTree()
      await ws.refreshRepo(repo, true)
      ws.showNotice({ type: 'success', message: `已新建文件夹 ${rel}` })
    } else {
      const nextRel = await api.renameEntry(repo, oldRelPath, val)
      ws.handleRenamedTreePath(oldRelPath, nextRel)
      ws.bumpFileTree()
      await ws.refreshRepo(repo, true)
      ws.showNotice({ type: 'success', message: `已重命名为 ${nextRel}` })
    }
  } catch (err) {
    ws.showNotice({ type: 'error', message: err instanceof Error ? err.message : String(err) })
  }
}

function requestDeleteEntry(relPath: string, isDir: boolean) {
  requestDeleteEntries([{ relPath, isDir }])
}

function requestDeleteEntries(entries: Array<{ relPath: string; isDir: boolean }>) {
  const repo = ws.activeRepoPath
  if (!repo || entries.length === 0) return

  const byPath = new Map<string, { relPath: string; isDir: boolean }>()
  for (const item of entries) {
    if (item.relPath) {
      byPath.set(item.relPath, item)
    }
  }
  const keptPaths = pruneNestedPaths(Array.from(byPath.keys()))
  const targets = keptPaths.map((p) => byPath.get(p)!).filter(Boolean)
  if (targets.length === 0) return

  if (targets.length === 1) {
    const [{ relPath, isDir }] = targets
    openConfirm({
      title: isDir ? `删除文件夹 ${relPath}` : `删除文件 ${relPath}`,
      message: isDir
        ? `确定永久删除文件夹「${relPath}」及其内部所有文件吗？\n删除后未提交的内容将无法找回。`
        : `确定永久删除文件「${relPath}」吗？\n删除后未提交的内容将无法找回。`,
      confirmLabel: isDir ? '确认删除文件夹' : '确认删除文件',
      danger: true,
      onConfirm: async () => {
        try {
          await api.deleteEntry(repo, relPath)
          ws.handleDeletedTreePath(relPath)
          ws.bumpFileTree()
          await ws.refreshRepo(repo, true)
          ws.showNotice({ type: 'success', message: `已删除 ${relPath}` })
        } catch (err) {
          ws.showNotice({ type: 'error', message: `删除失败：${err instanceof Error ? err.message : String(err)}` })
        }
      }
    })
    return
  }

  const hasDirs = targets.some((t) => t.isDir)
  const previewLines = targets.slice(0, 8).map((t) => `• ${t.relPath}${t.isDir ? '/' : ''}`)
  if (targets.length > 8) {
    previewLines.push(`… 等共 ${targets.length} 项`)
  }
  openConfirm({
    title: `删除已选的 ${targets.length} 个项目`,
    message: `确定永久删除以下 ${targets.length} 个项目${hasDirs ? '（含文件夹及其内部所有文件）' : ''}吗？\n\n${previewLines.join('\n')}\n\n删除后未提交的内容将无法找回。`,
    confirmLabel: `确认删除 (${targets.length} 项)`,
    danger: true,
    onConfirm: async () => {
      let deletedCount = 0
      const errors: string[] = []
      for (const item of targets) {
        try {
          await api.deleteEntry(repo, item.relPath)
          ws.handleDeletedTreePath(item.relPath)
          deletedCount++
        } catch (err) {
          errors.push(`${item.relPath}: ${err instanceof Error ? err.message : String(err)}`)
        }
      }
      if (deletedCount > 0) {
        ws.bumpFileTree()
        await ws.refreshRepo(repo, true)
      }
      if (errors.length === 0) {
        ws.showNotice({ type: 'success', message: `已删除 ${deletedCount} 个项目` })
      } else if (deletedCount > 0) {
        ws.showNotice({
          type: 'warning',
          message: `已删除 ${deletedCount} 项，${errors.length} 项失败：${errors[0]}`
        })
      } else {
        ws.showNotice({ type: 'error', message: `删除失败：${errors[0]}` })
      }
    }
  })
}

async function pickWelcomeRepo() {
  try {
    const dir = await api.pickRepoDirectory()
    if (dir) await ws.openRepo(dir)
  } catch (err) {
    ws.showNotice({ type: 'error', message: err instanceof Error ? err.message : String(err) })
  }
}

function openCreateBranchModal(startPoint = '') {
  newBranchStartPoint.value = startPoint
  newBranchName.value = ''
  createBranchOpen.value = true
}

function openRenameBranchModal(branchName: string) {
  renameBranchState.oldName = branchName
  renameBranchState.newName = branchName
  renameBranchState.open = true
}

async function submitRenameBranch() {
  const oldName = renameBranchState.oldName.trim()
  const newName = renameBranchState.newName.trim()
  if (!oldName || !newName) return
  renameBranchState.open = false
  if (oldName === newName) return
  await ws.runGitOp((r) => api.renameBranch(r, oldName, newName))
}

function requestRebaseBranch(targetBranch: string) {
  const cur = snap.value?.currentBranch || '当前分支'
  openConfirm({
    title: `将 ${cur} 变基到 ${targetBranch}`,
    message: `将执行 git rebase ${targetBranch}，把「${cur}」上的本地提交重新应用到「${targetBranch}」最新提交之上。\n\n注意：变基会改写当前分支的提交哈希，若出现冲突可在冲突解决器中处理后继续或中止。`,
    confirmLabel: '确认变基 (Rebase)',
    danger: false,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.rebaseBranch(r, targetBranch))
    }
  })
}

function requestDeleteRemoteBranch(remoteRef: string) {
  openConfirm({
    title: `删除远端分支 ${remoteRef}`,
    message: `确定要从远端服务器永久删除分支「${remoteRef}」吗？\n此操作会影响团队中其他拉取该远端分支的成员。`,
    confirmLabel: '确认删除远端分支',
    danger: true,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.deleteRemoteBranch(r, remoteRef))
    }
  })
}

function openCreateTagModal(target = '') {
  createTagState.target = target
  createTagState.name = ''
  createTagState.message = ''
  createTagState.open = true
}

async function submitCreateTag() {
  const name = createTagState.name.trim()
  if (!name) return
  const target = createTagState.target.trim()
  const message = createTagState.message.trim()
  createTagState.open = false
  createTagState.name = ''
  createTagState.target = ''
  createTagState.message = ''
  await ws.runGitOp((r) => api.createTag(r, name, target, message))
}

function requestCheckoutTag(tagName: string) {
  openConfirm({
    title: `检出标签 ${tagName}`,
    message: `检出标签「${tagName}」会使仓库进入游离 HEAD (Detached HEAD) 状态，适合查看历史版本代码。\n如需在此基础上修改并提交，建议改用「基于此标签新建分支」。`,
    confirmLabel: '确认检出标签',
    danger: false,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.checkoutBranch(r, tagName))
    }
  })
}

function requestDeleteTag(tagName: string, deleteRemote: boolean) {
  openConfirm({
    title: deleteRemote ? `删除本地及远端标签 ${tagName}` : `删除本地标签 ${tagName}`,
    message: deleteRemote
      ? `确定删除本地标签「${tagName}」并同步从远端仓库删除该标签吗？\n删除远端标签会影响其他协作者。`
      : `确定删除本地标签「${tagName}」吗？（不会删除远端仓库上的同名标签）`,
    confirmLabel: deleteRemote ? '删除本地及远端' : '确认删除本地标签',
    danger: true,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.deleteTag(r, tagName, deleteRemote, ''))
    }
  })
}

async function submitNewBranch() {
  const name = newBranchName.value.trim()
  if (!name) return
  const startPoint = newBranchStartPoint.value
  createBranchOpen.value = false
  newBranchName.value = ''
  newBranchStartPoint.value = ''
  await ws.runGitOp((r) => api.createBranch(r, name, startPoint))
}

function openResetCommitModal(commit: CommitNode) {
  resetModalState.commit = commit
  resetModalState.mode = 'mixed'
  resetModalState.open = true
}

async function confirmResetCommit() {
  const target = resetModalState.commit
  const mode = resetModalState.mode
  if (!target) return
  resetModalState.open = false
  await ws.runGitOp((r) => api.resetToCommit(r, target.hash, mode))
}

function requestRevertCommit(commit: CommitNode) {
  openConfirm({
    title: `撤销提交 ${commit.shortHash} (Revert)`,
    message: `将执行 git revert --no-edit ${commit.shortHash}，生成一条新的反向提交来抵消「${commit.subject}」的改动（不会改写已有历史）。`,
    confirmLabel: '确认撤销',
    danger: false,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.revertCommit(r, commit.hash))
    }
  })
}

function openCreateStashModal() {
  if (!snap.value) return
  if (snap.value.changes.length === 0) {
    ws.showNotice({ type: 'warning', message: '当前工作区没有可储藏的本地改动' })
    return
  }
  newStashMessage.value = ''
  createStashOpen.value = true
}

async function submitNewStash() {
  const msg = newStashMessage.value.trim()
  createStashOpen.value = false
  newStashMessage.value = ''
  await ws.runGitOp((r) => api.stashPush(r, msg))
}

function requestDropStash(stashRef: string, message: string) {
  openConfirm({
    title: `删除储藏 ${stashRef}`,
    message: `确定永久删除储藏「${message}」吗？\n删除后其中保存的改动将无法直接恢复。`,
    confirmLabel: '确认删除',
    danger: true,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.stashDrop(r, stashRef))
    }
  })
}

function baseDirName(path: string): string {
  const parts = path.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts[parts.length - 1] || path
}

function hasRunningInWorktree(path: string): boolean {
  return term.hasRunningInRepo(path) || term.runningRepos.some((rp) => pathsEqual(rp, path))
}

function closeGroupTerminalSessions(groupPaths: string[]) {
  const seen = new Set<string>()
  const targets: string[] = []
  const add = (p: string) => {
    if (!p || seen.has(p)) return
    seen.add(p)
    targets.push(p)
  }
  for (const p of groupPaths) {
    add(p)
    for (const s of term.sessions) {
      if (pathsEqual(s.repoPath, p)) add(s.repoPath)
    }
    for (const rp of term.runningRepos) {
      if (pathsEqual(rp, p)) add(rp)
    }
  }
  return Promise.all(targets.map((p) => term.closeRepoSessions(p)))
}

function requestCloseRepo(repoPath: string) {
  const mainPath = ws.mainRepoPathFor(repoPath) || repoPath
  if (!mainPath) return
  const groupPaths = ws.groupWorktreePaths(mainPath)
  const mainTab =
    ws.repoTabs[mainPath] || Object.entries(ws.repoTabs).find(([p]) => pathsEqual(p, mainPath))?.[1]
  const mainName = mainTab?.repoName || baseDirName(mainPath)
  const worktrees = ws.worktreesForMainRepo(mainPath)
  const isNonGit = Boolean(mainTab?.snapshot?.notGitRepo)

  const affectedItems = groupPaths.map((p) => {
    const wt = worktrees.find((item) => pathsEqual(item.path, p))
    const pTab =
      ws.repoTabs[p] || Object.entries(ws.repoTabs).find(([k]) => pathsEqual(k, p))?.[1]
    const rawLabel = wt
      ? formatWorktreeLabel(wt)
      : pTab?.snapshot?.currentBranch || baseDirName(p)
    const label = isNonGit
      ? mainName
      : wt?.isMain || pathsEqual(p, mainPath)
        ? `${rawLabel}（主仓）`
        : rawLabel
    return {
      label,
      dirty: ws.hasDirtyInRepo(p),
      running: hasRunningInWorktree(p)
    }
  })

  const message = buildCloseGroupSummary(mainName, affectedItems)
  if (!message) {
    void closeGroupTerminalSessions(groupPaths)
    void ws.closeRepoGroup(mainPath)
    return
  }

  openConfirm({
    title: groupPaths.length >= 2 ? '确认关闭工程及全部 Worktree 标签' : '确认关闭工程标签',
    message,
    confirmLabel: '仍要关闭',
    danger: true,
    onConfirm: async () => {
      await closeGroupTerminalSessions(groupPaths)
      await ws.closeRepoGroup(mainPath)
    }
  })
}

function requestSoftUndo() {
  if (!snap.value) return
  const pushedWarning =
    snap.value.upstream && snap.value.ahead === 0
      ? '\n\n⚠ 注意：当前提交看起来已推送到远端上游分支，软撤销后如需同步远端，将需要使用安全强推 (--force-with-lease)。'
      : ''
  openConfirm({
    title: '软撤销上一次提交',
    message: `将执行 git reset --soft HEAD~1，最近一次提交的改动会保留在已暂存区。${pushedWarning}`,
    confirmLabel: '确认撤销',
    danger: Boolean(pushedWarning),
    onConfirm: async () => {
      await ws.runGitOp((r) => api.undoLastCommitSoft(r))
    }
  })
}

function requestForcePush(remote = lastFailedPushRemote.value) {
  openConfirm({
    title: '确认执行安全强推 (--force-with-lease)',
    message:
      '普通推送被远端拒绝（通常因为执行了修补提交 Amend 或软撤销改写了本地历史，或远端有新提交）。\n\n「安全强推」仅在远端未出现你未知的新提交时覆盖远端分支历史。确定要继续吗？',
    confirmLabel: '执行安全强推',
    danger: true,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.pushRepo(r, remote, true))
    }
  })
}

async function openPushPreview(remote = '') {
  const repoPath = ws.activeRepoPath
  if (!repoPath) return
  const wasOpenPush = previewState.open && previewState.kind === 'push'
  const seq = ++previewState.requestSeq
  previewState.open = true
  previewState.kind = 'push'
  previewState.loading = true
  previewState.executing = false
  previewState.pushProgress = null
  previewState.error = ''
  previewState.mergePreview = null
  previewState.sourceBranch = ''
  previewState.selectedRemote = remote
  if (!wasOpenPush) {
    previewState.pushPreview = null
  }
  try {
    const res = await api.previewPush(repoPath, remote)
    if (seq !== previewState.requestSeq) return
    previewState.pushPreview = res
    if (res.targetRemote) {
      previewState.selectedRemote = res.targetRemote
    }
  } catch (err) {
    if (seq !== previewState.requestSeq) return
    previewState.error = err instanceof Error ? err.message : String(err)
  } finally {
    if (seq === previewState.requestSeq) {
      previewState.loading = false
    }
  }
}

async function openMergePreview(sourceBranch: string) {
  const repoPath = ws.activeRepoPath
  if (!repoPath) return
  const seq = ++previewState.requestSeq
  previewState.open = true
  previewState.kind = 'merge'
  previewState.loading = true
  previewState.executing = false
  previewState.pushProgress = null
  previewState.error = ''
  previewState.pushPreview = null
  previewState.mergePreview = null
  previewState.mergeNoFF = true
  previewState.selectedRemote = ''
  previewState.sourceBranch = sourceBranch
  try {
    const res = await api.previewMerge(repoPath, sourceBranch)
    if (seq !== previewState.requestSeq) return
    previewState.mergePreview = res
  } catch (err) {
    if (seq !== previewState.requestSeq) return
    previewState.error = err instanceof Error ? err.message : String(err)
  } finally {
    if (seq === previewState.requestSeq) {
      previewState.loading = false
    }
  }
}

function closePreview() {
  if (previewState.executing) return
  previewState.requestSeq++
  previewState.pushProgress = null
  previewState.open = false
}

async function confirmPreviewAction() {
  if (previewState.loading || previewState.executing) return
  previewState.executing = true
  try {
    if (previewState.kind === 'push') {
      const prev = previewState.pushPreview
      const remoteToPush = prev?.isNewUpstream ? previewState.selectedRemote || prev.targetRemote : ''
      const cmd = prev?.command || 'git push'
      previewState.pushProgress = {
        repoPath: ws.activeRepoPath,
        stage: '正在连接远端仓库...',
        percent: -1,
        detail: '准备上传对象与校验远端引用',
        rawLine: ''
      }
      const res = await ws.runGitOp((repo) => api.pushRepo(repo, remoteToPush, false), {
        suggestedCmd: cmd
      })
      previewState.open = false
      if (res && !res.success && res.code === 'non_fast_forward') {
        lastFailedPushRemote.value = remoteToPush
        requestForcePush(remoteToPush)
      }
      return
    }
    const sourceBranch = previewState.sourceBranch
    const noFF = previewState.mergeNoFF
    const baseCmd = previewState.mergePreview?.command || `git merge ${sourceBranch}`
    const cmd = noFF && baseCmd.startsWith('git merge ') ? baseCmd.replace('git merge ', 'git merge --no-ff ') : baseCmd
    await ws.runGitOp((repo) => api.mergeBranch(repo, sourceBranch, noFF), {
      suggestedCmd: cmd
    })
    previewState.open = false
  } finally {
    previewState.executing = false
    previewState.pushProgress = null
  }
}

function requestDiscardFiles(paths: string[]) {
  openConfirm({
    title: '确认丢弃工作区改动',
    message: `即将永久丢弃以下 ${paths.length} 个文件的未暂存修改（包含未跟踪文件的删除），此操作不可恢复：\n\n${paths.slice(0, 6).join('\n')}${paths.length > 6 ? '\n...' : ''}`,
    confirmLabel: '确认丢弃',
    danger: true,
    onConfirm: async () => {
      await ws.runGitOp((r) => api.discardFiles(r, paths), {
        onAfterSuccess: () => {
          if (tab.value?.openedFile && paths.includes(tab.value.openedFile)) {
            ws.closeOpenedFile()
          }
        }
      })
    }
  })
}

function requestDeleteBranch(branchName: string) {
  openConfirm({
    title: '确认删除本地分支',
    message: `确定要删除本地分支「${branchName}」吗？`,
    confirmLabel: '删除分支',
    danger: true,
    onConfirm: async () => {
      const res = await ws.runGitOp((r) => api.deleteBranch(r, branchName, false))
      if (res && !res.success && (res.stderr.includes('not fully merged') || res.message.includes('not fully merged'))) {
        openConfirm({
          title: '分支尚未完全合并，是否强制删除？',
          message: `分支「${branchName}」仍有未合并到当前分支的提交。强制删除 (-D) 后需通过 reflog 才可找回。`,
          confirmLabel: '强制删除 (-D)',
          danger: true,
          onConfirm: async () => {
            await ws.runGitOp((r) => api.deleteBranch(r, branchName, true))
          }
        })
      }
    }
  })
}

async function runSuggestedAuthCommand() {
  if (!ws.activeRepoPath || !ws.notice?.suggestedCmd) return
  const cmd = ws.notice.suggestedCmd
  ws.clearNotice()
  await term.runCommandInRepo(ws.activeRepoPath, cmd)
}
</script>

<template>
  <div
    class="gk-shell w-full h-full flex flex-col overflow-hidden"
    :class="ws.theme === 'light' ? 'gk-light' : ''"
    :style="shellFontStyle"
  >
    <!-- 1. Top Multi-Repo Tab Strip -->
    <TopRepoTabs
      :settings-open="settingsOpen"
      @open-palette="paletteOpen = true"
      @open-clone="openCloneModal"
      @request-close-repo="requestCloseRepo"
      @open-create-worktree="openCreateWorktreeModal"
      @open-manage-worktrees="openManageWorktreesModal"
      @toggle-settings="settingsOpen ? (settingsOpen = false) : openSettingsPage('appearance')"
      @close-settings="settingsOpen = false"
    />

    <!-- Settings Page (keeps workbench & live terminals alive underneath via v-show) -->
    <SettingsPage v-if="settingsOpen" :initial-section="settingsInitialSection" @close="settingsOpen = false" />

    <!-- Git CLI Missing Fatal Alert -->
    <div
      v-if="ws.envInfo?.gitError && !settingsOpen"
      class="px-3.5 py-2 text-[13px] border-b flex items-center justify-between"
      style="background: rgba(224,93,93,0.18); border-color: var(--gk-red); color: var(--gk-text);"
    >
      <span>⚠ {{ ws.envInfo.gitError }}</span>
    </div>

    <!-- Proxy System Proxy Auto-Recovery Notice -->
    <div
      v-if="proxy.recoveredNotice"
      class="px-3.5 py-2 text-[13px] border-b flex items-center justify-between gap-2 shrink-0"
      style="background: rgba(226, 164, 59, 0.16); border-color: rgba(226, 164, 59, 0.5); color: var(--gk-text);"
    >
      <span class="truncate">⚠ {{ proxy.recoveredNotice }}</span>
      <button
        type="button"
        class="px-2 py-0.5 rounded text-xs cursor-pointer shrink-0 hover:bg-[var(--gk-hover)]"
        style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
        @click="proxy.dismissRecoveredNotice()"
      >
        知道了
      </button>
    </div>

    <!-- 2. Welcome Empty State -->
    <main v-if="ws.openRepos.length === 0" v-show="!settingsOpen" class="flex-1 flex flex-col items-center justify-center p-6 overflow-y-auto">
      <div
        class="w-full max-w-2xl rounded-xl border p-6 space-y-5 shadow-lg"
        style="background: var(--gk-right); border-color: var(--gk-border);"
      >
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="space-y-1">
            <h1 class="text-lg font-semibold" style="color: var(--gk-text);">欢迎使用 GitDock 中文多工程工作台</h1>
            <p class="text-[13px]" style="color: var(--gk-muted);">
              在同一个窗口内秒切多个本地项目、可视化操作 Git、轻量微调代码，并按项目保活真实本机终端。
            </p>
          </div>
          <div class="flex items-center gap-2.5">
            <button
              type="button"
              class="px-4 py-2 rounded-lg text-[13px] font-semibold cursor-pointer inline-flex items-center gap-1.5"
              style="border: 1px solid rgba(25, 198, 200, 0.48); background: rgba(25, 198, 200, 0.12); color: var(--gk-teal);"
              @click="openCloneModal"
            >
              <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M12 13v8" />
                <path d="m9 18 3 3 3-3" />
                <path d="M4 14.9A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.5 8.24" />
              </svg>
              <span>克隆 Git 链接</span>
            </button>
            <button
              type="button"
              class="px-4 py-2 rounded-lg text-[13px] font-semibold cursor-pointer"
              style="background: var(--gk-blue); color: #fff;"
              @click="pickWelcomeRepo"
            >
              + 打开本地仓库
            </button>
          </div>
        </div>

        <div v-if="welcomeRepos.length > 0" class="space-y-2.5 pt-3 border-t" style="border-color: var(--gk-divider);">
          <div class="flex items-center justify-between text-[13px]" style="color: var(--gk-muted);">
            <span>从工作区目录快捷打开（{{ ws.defaultScanDir }}）</span>
            <span class="font-mono-code">{{ welcomeRepos.length }} 个仓库</span>
          </div>
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5 max-h-64 overflow-y-auto pr-1">
            <button
              v-for="r in welcomeRepos"
              :key="r.path"
              type="button"
              class="text-left px-3.5 py-2.5 rounded-lg border hover:bg-[var(--gk-hover)] cursor-pointer transition-colors"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
              @click="ws.openRepo(r.path)"
            >
              <div class="text-[13.5px] font-semibold truncate" style="color: var(--gk-text);">{{ r.name }}</div>
              <div class="font-mono-code text-xs truncate" style="color: var(--gk-dim);">{{ r.path }}</div>
            </button>
          </div>
        </div>
      </div>
    </main>

    <!-- 3. Active Multi-Repo Workbench -->
    <div v-else v-show="!settingsOpen" class="flex-1 flex flex-col min-h-0 overflow-hidden">
      <MainToolbar
        :ai-open="aiModalOpen"
        @open-palette="paletteOpen = true"
        @open-create-branch="openCreateBranchModal('')"
        @open-create-worktree="openCreateWorktreeModal"
        @open-create-stash="openCreateStashModal"
        @request-soft-undo="requestSoftUndo"
        @request-push="openPushPreview('')"
        @open-ai-assistant="toggleAIAssistantDrawer"
        @toggle-right-panel="toggleRightCommitPanel"
      />

      <!-- Persistent Global Conflict Bar (visible whenever repository is in merge/rebase/cherry-pick conflict) -->
      <div
        v-if="snap && snap.state.mode !== 'normal' && activeView !== 'conflict'"
        class="px-4 py-2 border-b text-[13px] flex flex-wrap items-center justify-between gap-2 shrink-0"
        style="background: rgba(229, 83, 75, 0.16); border-color: rgba(229, 83, 75, 0.6); color: var(--gk-text);"
      >
        <div class="flex items-center gap-2 min-w-0">
          <span class="font-semibold" style="color: #ff9b95;">
            ⚠ {{
              snap.state.mode === 'merging'
                ? '正在合并分支（存在冲突）'
                : snap.state.mode === 'rebasing'
                  ? '正在变基（存在冲突）'
                  : '正在拣选提交（存在冲突）'
            }}
          </span>
          <span class="font-mono-code text-xs px-2 py-0.5 rounded" style="background: rgba(0,0,0,0.22); color: var(--gk-text);">
            {{
              snap.state.conflictFiles.length > 0
                ? `剩余 ${snap.state.conflictFiles.length} 个未解决冲突文件`
                : '全部冲突已解决，可继续完成'
            }}
          </span>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <button
            type="button"
            class="px-3 py-1 rounded text-xs font-semibold cursor-pointer"
            style="background: var(--gk-blue); color: #fff;"
            @click="ws.openConflictResolver()"
          >
            打开可视化冲突解决器
          </button>
          <button
            type="button"
            class="px-2.5 py-1 rounded text-xs cursor-pointer"
            style="border: 1px solid rgba(229,83,75,0.7); color: #ff9b95;"
            :disabled="ws.busyOp"
            @click="ws.runGitOp((r) => api.abortOperation(r))"
          >
            中止操作
          </button>
        </div>
      </div>

      <!-- Action Feedback Banner -->
      <div
        v-if="ws.notice"
        class="px-3.5 py-2 border-b text-[13px] flex flex-wrap items-center justify-between gap-2 shrink-0"
        :style="{
          background:
            ws.notice.type === 'error'
              ? 'rgba(224,93,93,0.16)'
              : ws.notice.type === 'warning'
                ? 'rgba(226,164,59,0.16)'
                : ws.notice.type === 'success'
                  ? 'rgba(56,161,105,0.16)'
                  : 'rgba(76,139,245,0.14)',
          borderColor: 'var(--gk-border)',
          color: 'var(--gk-text)'
        }"
      >
        <div class="flex items-center gap-2 min-w-0">
          <span class="font-medium truncate">{{ ws.notice.message }}</span>
          <button
            v-if="ws.notice.rawDetail"
            type="button"
            class="underline text-xs shrink-0 cursor-pointer"
            style="color: var(--gk-muted);"
            @click="showRawNoticeDetail = !showRawNoticeDetail"
          >
            {{ showRawNoticeDetail ? '收起 Git 输出' : '查看 Git 详情' }}
          </button>
        </div>

        <div class="flex items-center gap-2 shrink-0">
          <button
            v-if="ws.notice.type === 'error'"
            type="button"
            class="px-2.5 py-1 rounded text-xs font-medium cursor-pointer flex items-center gap-1 hover:opacity-90"
            style="border: 1px solid rgba(177,92,230,0.55); background: rgba(177,92,230,0.2); color: #e2c2ff;"
            title="将此报错上下文交给 AI 助手分析原因并给出修复方案"
            @click="analyzeNoticeWithAI"
          >
            <span>✨ AI 分析原因</span>
          </button>
          <button
            v-if="ws.notice.code === 'auth_required' && ws.notice.suggestedCmd"
            type="button"
            class="px-2.5 py-1 rounded text-xs font-medium cursor-pointer"
            style="background: var(--gk-blue); color: #fff;"
            @click="runSuggestedAuthCommand"
          >
            在内置终端中执行 ({{ ws.notice.suggestedCmd }})
          </button>
          <button
            v-if="ws.notice.code === 'non_fast_forward'"
            type="button"
            class="px-2.5 py-1 rounded text-xs font-medium cursor-pointer"
            style="background: var(--gk-amber); color: #111;"
            @click="ws.clearNotice(); requestForcePush()"
          >
            使用安全强推 (--force-with-lease)
          </button>
          <button
            type="button"
            class="px-1.5 cursor-pointer text-base"
            style="color: var(--gk-muted);"
            @click="ws.clearNotice(); showRawNoticeDetail = false"
          >
            ×
          </button>
        </div>

        <pre
          v-if="showRawNoticeDetail && ws.notice.rawDetail"
          class="w-full mt-1 p-2 rounded font-mono-code text-xs overflow-x-auto max-h-28"
          style="background: var(--gk-inset); color: var(--gk-muted);"
        >{{ ws.notice.rawDetail }}</pre>
      </div>

      <!-- Main Body: Workspace + Optional Docked Right AI Drawer -->
      <div class="flex-1 flex min-h-0 overflow-hidden relative">
        <div class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden relative">
          <!-- Full-Screen Keep-Alive Terminal View -->
          <TerminalDrawer />

        <!-- Full-Screen Keep-Alive Developer Tools View -->
        <ToolsModal :open="activeView === 'tools'" :obscured="settingsOpen" @close="ws.toggleToolsView()" />

        <!-- Full-Screen Visual Conflict Resolver -->
        <ConflictResolver v-if="activeView === 'conflict'" @open-ai-settings="openSettingsPage('ai')" />

        <!-- Git / Code Workspace View -->
        <div v-show="activeView === 'git' || activeView === 'code'" class="flex-1 flex min-h-0 overflow-hidden">
          <LeftIconRail v-if="useIconRail" />
          <template v-else>
            <LeftSidebar
              @request-delete-branch="requestDeleteBranch"
              @request-delete-remote-branch="requestDeleteRemoteBranch"
              @request-merge-branch="openMergePreview"
              @request-rebase-branch="requestRebaseBranch"
              @request-create-branch="openCreateBranchModal"
              @request-rename-branch="openRenameBranchModal"
              @open-create-worktree="openCreateWorktreeModal"
              @request-push="openPushPreview('')"
              @open-create-stash="openCreateStashModal"
              @request-drop-stash="requestDropStash"
              @open-create-tag="openCreateTagModal"
              @request-checkout-tag="requestCheckoutTag"
              @request-delete-tag="requestDeleteTag"
              @request-create-file="openCreateFileModal"
              @request-create-folder="openCreateFolderModal"
              @request-rename-entry="openRenameEntryModal"
              @request-delete-entry="requestDeleteEntry"
              @request-delete-entries="requestDeleteEntries"
              @request-file-history="openFileGitHistoryModal"
            />
            <div
              class="w-1.5 -mx-0.5 z-10 shrink-0 cursor-col-resize transition-colors select-none hover:bg-[var(--gk-blue)]/40"
              :style="draggingPanelSide === 'left' ? { background: 'rgba(76, 139, 245, 0.55)' } : undefined"
              title="左右拖动调整左侧栏宽度（双击恢复默认）"
              @mousedown.prevent="startPanelResize('left', $event)"
              @dblclick="ws.setLeftSidebarWidth(256, true)"
            />
          </template>

          <!-- Center Canvas: Multi-tab Code Editor OR Diff OR Commit Graph -->
          <main class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden">
            <div v-if="tab?.error" class="p-6 text-[13px]" style="color: var(--gk-red);">
              加载仓库失败：{{ tab.error }}
            </div>
            <FileDiffEditor
              v-else-if="activeView === 'code' || tab?.openedFile"
              @request-file-history="openFileGitHistoryModal"
              @request-range-history="openRangeGitHistoryModal"
            />
            <CommitGraph
              v-else
              @request-reset-commit="openResetCommitModal"
              @request-revert-commit="requestRevertCommit"
              @request-create-branch-at="(c) => openCreateBranchModal(c.hash)"
            />
          </main>

          <!-- Right Git Panel: ONLY shown in Git view for Git repos when AI drawer is closed -->
          <template v-if="ws.rightVisible && activeView === 'git' && !aiModalOpen && !snap?.notGitRepo">
            <div
              class="w-1.5 -mx-0.5 z-10 shrink-0 cursor-col-resize transition-colors select-none hover:bg-[var(--gk-blue)]/40"
              :style="draggingPanelSide === 'right' ? { background: 'rgba(76, 139, 245, 0.55)' } : undefined"
              title="左右拖动调整右侧面板宽度（双击恢复默认）"
              @mousedown.prevent="startPanelResize('right', $event)"
              @dblclick="ws.setRightPanelWidth(352, true)"
            />
            <RightCommitPanel
              @request-discard-files="requestDiscardFiles"
              @request-drop-stash="requestDropStash"
              @request-reset-commit="openResetCommitModal"
              @request-revert-commit="requestRevertCommit"
              @request-push="openPushPreview('')"
              @open-ai-review="openAIAssistantModal('review')"
              @open-ai-settings="openSettingsPage('ai')"
            />
          </template>
        </div>
        </div>

        <!-- Docked Right-Side AI Assistant Drawer -->
        <AiAssistantModal
          :open="aiModalOpen"
          :initial-mode="aiModalMode"
          :initial-prompt="aiModalInitialPrompt"
          :auto-run-nonce="aiModalAutoRunNonce"
          @close="aiModalOpen = false"
          @open-ai-settings="openSettingsPage('ai')"
        />
      </div>
    </div>

    <!-- Collapsible Bottom Git Command Log Drawer -->
    <GitLogDrawer />

    <!-- Bottom Status Footer -->
    <footer
      class="h-7 px-3.5 border-t flex items-center justify-between text-xs shrink-0 select-none gap-3"
      style="background: var(--gk-tabbar); border-color: var(--gk-border); color: var(--gk-muted);"
    >
      <div class="flex items-center gap-2.5 min-w-0">
        <button
          type="button"
          class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 transition-colors"
          :style="
            ws.gitLogOpen
              ? 'background: rgba(63,182,198,0.18); color: var(--gk-teal); font-weight: 600;'
              : 'color: var(--gk-text);'
          "
          title="展开/收起 Git 命令执行日志"
          @click="ws.toggleGitLog()"
        >
          <span
            class="w-1.5 h-1.5 rounded-full shrink-0"
            :style="{
              background: !ws.latestActionGitLog
                ? 'var(--gk-dim)'
                : ws.latestActionGitLog.success
                  ? '#3fb950'
                  : 'var(--gk-red)'
            }"
          />
          <span>Git 日志</span>
          <span
            v-if="ws.activeActionGitLogCount > 0"
            class="font-mono-code text-[10px] px-1 rounded"
            style="background: var(--gk-inset); color: var(--gk-teal);"
          >
            {{ ws.activeActionGitLogCount }}
          </span>
        </button>
        <span
          v-if="ws.latestActionGitLog"
          class="font-mono-code text-[11px] truncate max-w-[300px] cursor-pointer hover:underline"
          :style="{ color: ws.latestActionGitLog.success ? 'var(--gk-muted)' : 'var(--gk-red)' }"
          :title="`${ws.latestActionGitLog.command} (${ws.latestActionGitLog.durationMs}ms)`"
          @click="ws.toggleGitLog(true)"
        >
          {{ ws.latestActionGitLog.command }}
        </span>
        <span v-else-if="snap?.notGitRepo" class="font-mono-code truncate" style="color: var(--gk-amber);">
          普通文件夹模式（未初始化 Git）· {{ ws.activeRepoPath }}
        </span>
        <span v-else class="font-mono-code truncate">{{ ws.activeRepoPath || '未选择仓库' }}</span>
        <template v-if="tab?.lastSwitchMs && !ws.latestActionGitLog">
          <span>·</span>
          <span class="font-mono-code" style="color: var(--gk-teal);">切仓耗时 {{ tab.lastSwitchMs }}ms</span>
        </template>
      </div>
      <div class="flex items-center gap-3 shrink-0 font-mono-code">
        <span>快切 {{ mod }}+P · 全项目搜索 {{ mod }}+H · 保存 {{ mod }}+S · 左栏 {{ mod }}+J · 终端 Ctrl+`</span>
        <span v-if="ws.envInfo?.gitVersion">Git {{ ws.envInfo.gitVersion }}</span>
      </div>
    </footer>

    <!-- Modals -->
    <QuickSwitchModal :open="paletteOpen" @close="paletteOpen = false" @open-clone="openCloneModal" />
    <ProjectSearchModal
      :open="projectSearchOpen"
      :initial-query="projectSearchInitialQuery"
      @close="projectSearchOpen = false"
    />
    <GitHistoryModal
      :open="gitHistoryModal.open"
      :mode="gitHistoryModal.mode"
      :file-path="gitHistoryModal.filePath"
      :start-line="gitHistoryModal.startLine"
      :end-line="gitHistoryModal.endLine"
      :initial-commit-hash="gitHistoryModal.initialCommitHash"
      @close="gitHistoryModal.open = false"
    />

    <div
      v-if="createBranchOpen"
      class="fixed inset-0 z-50 flex items-center justify-center p-4"
      style="background: rgba(0, 0, 0, 0.55); backdrop-filter: blur(3px);"
      @click.self="createBranchOpen = false"
    >
      <form
        class="w-full max-w-sm rounded-xl border p-4 space-y-3 shadow-2xl"
        style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
        @submit.prevent="submitNewBranch"
      >
        <div class="text-base font-semibold">新建本地分支</div>
        <div class="text-[13px]" style="color: var(--gk-muted);">
          {{
            newBranchStartPoint
              ? `基于 ${/^[0-9a-f]{40}$/i.test(newBranchStartPoint) ? `提交 ${newBranchStartPoint.slice(0, 7)}` : newBranchStartPoint} 创建新分支并立即检出。`
              : '基于当前 HEAD 创建新分支并立即检出。'
          }}
        </div>
        <input
          v-model="newBranchName"
          type="text"
          autofocus
          placeholder="例如：feat/gis-heatmap"
          class="w-full px-3 py-2 rounded text-[13px] font-mono-code focus:outline-none"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
        />
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-[13px] cursor-pointer"
            style="border: 1px solid var(--gk-border);"
            @click="createBranchOpen = false"
          >
            取消
          </button>
          <button
            type="submit"
            class="px-3.5 py-1.5 rounded text-[13px] font-semibold cursor-pointer"
            style="background: var(--gk-blue); color: #fff;"
          >
            创建并切换
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="renameBranchState.open"
      class="fixed inset-0 z-50 flex items-center justify-center p-4"
      style="background: rgba(0, 0, 0, 0.55); backdrop-filter: blur(3px);"
      @click.self="renameBranchState.open = false"
    >
      <form
        class="w-full max-w-sm rounded-xl border p-4 space-y-3 shadow-2xl"
        style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
        @submit.prevent="submitRenameBranch"
      >
        <div class="text-base font-semibold">重命名本地分支</div>
        <div class="text-[13px]" style="color: var(--gk-muted);">
          将本地分支 <span class="font-mono-code" style="color: var(--gk-teal);">{{ renameBranchState.oldName }}</span> 重命名为：
        </div>
        <input
          v-model="renameBranchState.newName"
          type="text"
          autofocus
          placeholder="输入新的分支名称"
          class="w-full px-3 py-2 rounded text-[13px] font-mono-code focus:outline-none"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
        />
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-[13px] cursor-pointer"
            style="border: 1px solid var(--gk-border);"
            @click="renameBranchState.open = false"
          >
            取消
          </button>
          <button
            type="submit"
            class="px-3.5 py-1.5 rounded text-[13px] font-semibold cursor-pointer disabled:opacity-45"
            style="background: var(--gk-blue); color: #fff;"
            :disabled="!renameBranchState.newName.trim()"
          >
            确认重命名
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="createTagState.open"
      class="fixed inset-0 z-50 flex items-center justify-center p-4"
      style="background: rgba(0, 0, 0, 0.55); backdrop-filter: blur(3px);"
      @click.self="createTagState.open = false"
    >
      <form
        class="w-full max-w-md rounded-xl border p-4 space-y-3 shadow-2xl"
        style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
        @submit.prevent="submitCreateTag"
      >
        <div class="text-base font-semibold">新建标签 (Tag)</div>
        <div class="text-[13px]" style="color: var(--gk-muted);">
          {{
            createTagState.target
              ? `基于 ${createTagState.target} 创建新标签。`
              : '在当前 HEAD 创建新标签。'
          }}
        </div>
        <div class="space-y-2">
          <input
            v-model="createTagState.name"
            type="text"
            autofocus
            placeholder="标签名称，例如：release-20261210 或 v1.2.0"
            class="w-full px-3 py-2 rounded text-[13px] font-mono-code focus:outline-none"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          />
          <input
            v-model="createTagState.message"
            type="text"
            placeholder="附注说明（可选，填写后将创建带注释标签 -a）"
            class="w-full px-3 py-2 rounded text-[13px] focus:outline-none"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          />
        </div>
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-[13px] cursor-pointer"
            style="border: 1px solid var(--gk-border);"
            @click="createTagState.open = false"
          >
            取消
          </button>
          <button
            type="submit"
            class="px-3.5 py-1.5 rounded text-[13px] font-semibold cursor-pointer disabled:opacity-45"
            style="background: var(--gk-blue); color: #fff;"
            :disabled="!createTagState.name.trim()"
          >
            创建标签
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="fileOpModal.open"
      class="fixed inset-0 z-50 flex items-center justify-center p-4"
      style="background: rgba(0, 0, 0, 0.55); backdrop-filter: blur(3px);"
      @click.self="fileOpModal.open = false"
    >
      <form
        class="w-full max-w-md rounded-xl border p-4 space-y-3 shadow-2xl"
        style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
        @submit.prevent="submitFileOpModal"
      >
        <div class="text-base font-semibold">
          {{
            fileOpModal.kind === 'create-file'
              ? '新建文件'
              : fileOpModal.kind === 'create-folder'
                ? '新建文件夹'
                : '重命名'
          }}
        </div>
        <div class="text-[13px] font-mono-code truncate" style="color: var(--gk-muted);">
          {{
            fileOpModal.kind === 'rename'
              ? `原路径：${fileOpModal.oldRelPath}`
              : `所在目录：${fileOpModal.parentDir || '项目根目录'}`
          }}
        </div>
        <input
          v-model="fileOpModal.value"
          type="text"
          autofocus
          :placeholder="
            fileOpModal.kind === 'create-file'
              ? '例如：index.ts 或 sub/notes.md'
              : fileOpModal.kind === 'create-folder'
                ? '例如：components 或 utils/helpers'
                : '输入新名称'
          "
          class="w-full px-3 py-2 rounded text-[13px] font-mono-code focus:outline-none"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
        />
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-[13px] cursor-pointer"
            style="border: 1px solid var(--gk-border);"
            @click="fileOpModal.open = false"
          >
            取消
          </button>
          <button
            type="submit"
            class="px-3.5 py-1.5 rounded text-[13px] font-semibold cursor-pointer disabled:opacity-45"
            style="background: var(--gk-blue); color: #fff;"
            :disabled="!fileOpModal.value.trim()"
          >
            {{
              fileOpModal.kind === 'create-file'
                ? '创建并打开'
                : fileOpModal.kind === 'create-folder'
                  ? '创建文件夹'
                  : '确认重命名'
            }}
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="createStashOpen"
      class="fixed inset-0 z-50 flex items-center justify-center p-4"
      style="background: rgba(0, 0, 0, 0.55); backdrop-filter: blur(3px);"
      @click.self="createStashOpen = false"
    >
      <form
        class="w-full max-w-md rounded-xl border p-4 space-y-3 shadow-2xl"
        style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
        @submit.prevent="submitNewStash"
      >
        <div class="text-base font-semibold">储藏当前改动 (Stash)</div>
        <div class="text-[13px]" style="color: var(--gk-muted);">
          将当前工作区 {{ snap?.changes.length || 0 }} 项变更（含未跟踪文件）暂存到储藏列表，并保持工作区干净。
        </div>
        <div class="space-y-1.5">
          <label class="block text-xs font-medium" style="color: var(--gk-muted);">储藏名称 / 说明</label>
          <input
            v-model="newStashMessage"
            type="text"
            autofocus
            placeholder="例如：临时保存表单校验改造（留空则使用默认说明）"
            class="w-full px-3 py-2 rounded text-[13px] focus:outline-none"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          />
        </div>
        <div class="flex justify-end gap-2 pt-1">
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-[13px] cursor-pointer"
            style="border: 1px solid var(--gk-border);"
            @click="createStashOpen = false"
          >
            取消
          </button>
          <button
            type="submit"
            class="px-3.5 py-1.5 rounded text-[13px] font-semibold cursor-pointer"
            style="background: var(--gk-blue); color: #fff;"
          >
            确认储藏
          </button>
        </div>
      </form>
    </div>

    <!-- Reset Current Branch To Commit Modal -->
    <div
      v-if="resetModalState.open && resetModalState.commit"
      class="fixed inset-0 z-50 flex items-center justify-center p-4"
      style="background: rgba(0, 0, 0, 0.58); backdrop-filter: blur(3px);"
      @click.self="resetModalState.open = false"
    >
      <div
        class="w-full max-w-lg rounded-xl border p-5 space-y-4 shadow-2xl"
        style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
      >
        <div class="space-y-1">
          <div class="text-base font-semibold">将当前分支回退到此提交 (Git Reset)</div>
          <div class="text-[13px] flex flex-wrap items-center gap-1.5" style="color: var(--gk-muted);">
            <span>当前分支</span>
            <code class="px-1.5 py-0.5 rounded font-mono-code text-xs" style="background: var(--gk-inset); color: var(--gk-teal);">
              {{ snap?.currentBranch || 'HEAD' }}
            </code>
            <span>→ 目标提交</span>
            <code class="px-1.5 py-0.5 rounded font-mono-code text-xs" style="background: var(--gk-inset); color: #9dc1ff;">
              {{ resetModalState.commit.shortHash }}
            </code>
          </div>
          <div class="text-xs truncate pt-0.5" style="color: var(--gk-dim);">
            「{{ resetModalState.commit.subject }}」
          </div>
        </div>

        <div class="space-y-2">
          <label
            class="flex items-start gap-2.5 p-3 rounded-lg border cursor-pointer transition-colors"
            :style="
              resetModalState.mode === 'soft'
                ? 'background: rgba(56,161,105,0.12); border-color: rgba(56,161,105,0.6);'
                : 'background: var(--gk-inset); border-color: var(--gk-border);'
            "
          >
            <input v-model="resetModalState.mode" type="radio" value="soft" class="mt-0.5 accent-[#38a169]" />
            <div class="space-y-0.5">
              <div class="text-[13px] font-semibold">
                软回退 (--soft)
                <span class="ml-1 text-xs font-normal" style="color: #86efac;">最安全</span>
              </div>
              <div class="text-xs" style="color: var(--gk-muted);">
                仅移动分支指针，原提交的改动全部保留在暂存区与工作区，不会丢失代码。
              </div>
            </div>
          </label>

          <label
            class="flex items-start gap-2.5 p-3 rounded-lg border cursor-pointer transition-colors"
            :style="
              resetModalState.mode === 'mixed'
                ? 'background: rgba(76,139,245,0.12); border-color: rgba(76,139,245,0.6);'
                : 'background: var(--gk-inset); border-color: var(--gk-border);'
            "
          >
            <input v-model="resetModalState.mode" type="radio" value="mixed" class="mt-0.5 accent-[#4c8bf5]" />
            <div class="space-y-0.5">
              <div class="text-[13px] font-semibold">
                混合回退 (--mixed)
                <span class="ml-1 text-xs font-normal" style="color: #9dc1ff;">推荐默认</span>
              </div>
              <div class="text-xs" style="color: var(--gk-muted);">
                移动分支指针并重置暂存区，原改动保留在工作区未暂存状态，可重新勾选提交。
              </div>
            </div>
          </label>

          <label
            class="flex items-start gap-2.5 p-3 rounded-lg border cursor-pointer transition-colors"
            :style="
              resetModalState.mode === 'hard'
                ? 'background: rgba(229,83,75,0.16); border-color: rgba(229,83,75,0.75);'
                : 'background: var(--gk-inset); border-color: var(--gk-border);'
            "
          >
            <input v-model="resetModalState.mode" type="radio" value="hard" class="mt-0.5 accent-[#e5534b]" />
            <div class="space-y-0.5">
              <div class="text-[13px] font-semibold" style="color: #ff9b95;">
                硬回退 (--hard)
                <span class="ml-1 text-xs font-normal">⚠ 危险 / 不可逆</span>
              </div>
              <div class="text-xs" style="color: var(--gk-muted);">
                彻底丢弃当前工作区与暂存区的所有未提交改动，并将文件完全恢复为目标提交的状态。
              </div>
            </div>
          </label>
        </div>

        <div
          v-if="snap?.upstream"
          class="px-3 py-2 rounded-lg text-xs"
          style="background: rgba(226,164,59,0.12); border: 1px solid rgba(226,164,59,0.35); color: #f6d38b;"
        >
          提示：当前分支已关联远端上游 {{ snap.upstream }}，若回退了已推送的提交，后续同步远端需使用安全强推 (--force-with-lease)。
        </div>

        <div class="flex justify-end gap-2 pt-1">
          <button
            type="button"
            class="px-3.5 py-1.5 rounded text-[13px] cursor-pointer"
            style="border: 1px solid var(--gk-border);"
            @click="resetModalState.open = false"
          >
            取消
          </button>
          <button
            type="button"
            class="px-4 py-1.5 rounded text-[13px] font-semibold cursor-pointer"
            :style="{
              background: resetModalState.mode === 'hard' ? 'var(--gk-red)' : 'var(--gk-blue)',
              color: '#fff'
            }"
            @click="confirmResetCommit"
          >
            {{
              resetModalState.mode === 'hard'
                ? '确认硬回退 (--hard)'
                : resetModalState.mode === 'soft'
                  ? '确认软回退 (--soft)'
                  : '确认混合回退 (--mixed)'
            }}
          </button>
        </div>
      </div>
    </div>

    <ConfirmDialog
      :open="confirmState.open"
      :title="confirmState.title"
      :message="confirmState.message"
      :confirm-label="confirmState.confirmLabel"
      :danger="confirmState.danger"
      @confirm="runConfirm"
      @cancel="confirmState.open = false"
    />

    <ActionPreviewDialog
      :open="previewState.open"
      :kind="previewState.kind"
      :loading="previewState.loading"
      :executing="previewState.executing"
      :error="previewState.error"
      :push-preview="previewState.pushPreview"
      :push-progress="previewState.pushProgress"
      :merge-preview="previewState.mergePreview"
      :merge-no-ff="previewState.mergeNoFF"
      :selected-remote="previewState.selectedRemote"
      @close="closePreview"
      @confirm="confirmPreviewAction"
      @change-remote="openPushPreview"
      @update-merge-no-ff="previewState.mergeNoFF = $event"
    />

    <CloneRepoModal :open="cloneModalOpen" @close="cloneModalOpen = false" />

    <CreateWorktreeModal
      :open="createWorktreeState.open"
      :main-repo-path="createWorktreeState.mainRepoPath"
      :initial-mode="createWorktreeState.initialMode"
      :initial-branch="createWorktreeState.initialBranch"
      :initial-start-point="createWorktreeState.initialStartPoint"
      @close="createWorktreeState.open = false"
      @created="handleWorktreeCreated"
    />

    <ManageWorktreesModal
      :open="manageWorktreesState.open"
      :main-repo-path="manageWorktreesState.mainRepoPath"
      @close="manageWorktreesState.open = false"
      @open-create="handleManageOpenCreate"
    />
  </div>
</template>
