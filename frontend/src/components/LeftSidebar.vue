<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { BranchInfo, FileEntry, StashEntry, WorktreeInfo } from '../api/wails'
import { useWorkspaceStore, type FileClipboardEntry } from '../stores/workspace'
import { isExternalFileKey } from '../utils/externalFile'
import {
  decidePasteSource,
  isEditableOrTerminalElement,
  isFileTreeDeleteShortcut,
  pruneNestedPaths,
  resolveTreePasteTargetDir,
  resolveTreeSelectionRange,
  shouldHandleFileTreeClipboard,
  toggleTreeSelectionPath,
  type FileTreeClipboardAction
} from '../utils/fileTreeClipboard'
import { getFileIconSpec } from '../utils/fileIcons'
import { resolveGitChangeVisual, type GitStatusVisual } from '../utils/gitStatusColor'
import { isMacPlatform, modKeyLabel } from '../utils/platform'
import ChevronIcon from './ChevronIcon.vue'
import CloudIcon from './CloudIcon.vue'
import MenuIcon from './MenuIcon.vue'
import type { OpenCreateWorktreePayload } from './TopRepoTabs.vue'

const emit = defineEmits<{
  (e: 'requestDeleteBranch', branchName: string): void
  (e: 'requestDeleteRemoteBranch', remoteRef: string): void
  (e: 'requestMergeBranch', branchName: string): void
  (e: 'requestRebaseBranch', targetBranch: string): void
  (e: 'requestCreateBranch', startPoint: string): void
  (e: 'requestRenameBranch', branchName: string): void
  (e: 'openCreateWorktree', payload: OpenCreateWorktreePayload): void
  (e: 'requestPush'): void
  (e: 'openCreateStash'): void
  (e: 'requestDropStash', stashRef: string, message: string): void
  (e: 'openCreateTag', target: string): void
  (e: 'requestCheckoutTag', tagName: string): void
  (e: 'requestDeleteTag', tagName: string, deleteRemote: boolean): void
  (e: 'requestCreateFile', parentDir: string): void
  (e: 'requestCreateFolder', parentDir: string): void
  (e: 'requestRenameEntry', relPath: string, currentName: string): void
  (e: 'requestDeleteEntry', relPath: string, isDir: boolean): void
  (e: 'requestDeleteEntries', entries: Array<{ relPath: string; isDir: boolean }>): void
  (e: 'requestFileHistory', relPath: string): void
}>()

const ws = useWorkspaceStore()
const snap = computed(() => ws.activeSnapshot)
const tab = computed(() => ws.activeTab)

const filterText = ref('')
const rootExpanded = ref(true)
const treeScrollRef = ref<HTMLElement | null>(null)
const locatedFlashPath = ref<string | null>(null)
let locateFlashTimer: ReturnType<typeof setTimeout> | null = null

const canLocateActiveFile = computed(() => {
  const t = tab.value
  if (!t) return false
  const fp =
    t.activeView === 'code'
      ? t.activeCodeFile
      : t.activeView === 'git'
        ? t.openedFile
        : t.activeView === 'conflict'
          ? t.activeConflictFile
          : t.activeCodeFile || t.openedFile
  return Boolean(fp && !isExternalFileKey(fp))
})
const openSections = reactive({
  local: true,
  remote: true,
  stashes: true,
  tags: false
})

// Lazy file tree cache keyed by `${repoPath}::${showHidden}::${relDir}`
const dirCache = reactive<Record<string, FileEntry[]>>({})
const expandedDirs = reactive<Record<string, boolean>>({})
let fileTreeRefreshSeq = 0

async function loadDir(relDir: string, repoPathOverride?: string, showHiddenOverride?: boolean, expectedSeq?: number) {
  const t = tab.value
  const repoPath = repoPathOverride ?? t?.repoPath
  const showHidden = showHiddenOverride ?? t?.showHiddenFiles
  if (!repoPath || showHidden === undefined) return
  const key = `${repoPath}::${showHidden ? '1' : '0'}::${relDir}`
  try {
    const entries = await api.listDirectory(repoPath, relDir, showHidden)
    if (expectedSeq !== undefined && expectedSeq !== fileTreeRefreshSeq) return
    dirCache[key] = entries
  } catch {
    if (expectedSeq !== undefined && expectedSeq !== fileTreeRefreshSeq) return
    if (relDir === '') {
      dirCache[key] = []
    } else {
      delete dirCache[key]
      delete expandedDirs[`${repoPath}::${relDir}`]
    }
  }
}

async function refreshFileTree() {
  const t = tab.value
  if (!t) return
  const seq = ++fileTreeRefreshSeq
  const repoPath = t.repoPath
  const showHidden = t.showHiddenFiles
  const expandPrefix = `${repoPath}::`
  const expandedRelDirs: string[] = []
  const expandedSet = new Set<string>([''])
  for (const key of Object.keys(expandedDirs)) {
    if (key.startsWith(expandPrefix) && expandedDirs[key]) {
      const rel = key.slice(expandPrefix.length)
      expandedRelDirs.push(rel)
      expandedSet.add(rel)
    }
  }
  const activeCachePrefix = `${repoPath}::${showHidden ? '1' : '0'}::`
  for (const key of Object.keys(dirCache)) {
    if (!key.startsWith(expandPrefix)) continue
    if (!key.startsWith(activeCachePrefix)) {
      delete dirCache[key]
      continue
    }
    const rel = key.slice(activeCachePrefix.length)
    if (!expandedSet.has(rel)) {
      delete dirCache[key]
    }
  }
  await Promise.all([
    loadDir('', repoPath, showHidden, seq),
    ...expandedRelDirs.map((rel) => loadDir(rel, repoPath, showHidden, seq))
  ])
}

function collapseAllDirs() {
  const t = tab.value
  if (!t) return
  for (const key of Object.keys(expandedDirs)) {
    if (key.startsWith(`${t.repoPath}::`)) {
      expandedDirs[key] = false
    }
  }
}

watch(
  () => [ws.activeRepoPath, ws.leftTab, tab.value?.showHiddenFiles, ws.fileTreeRevision],
  () => {
    if (ws.leftTab === 'files' && tab.value) {
      void refreshFileTree()
    }
  },
  { immediate: true }
)

function getAncestorDirs(relPath: string): string[] {
  const parts = relPath.replace(/\\/g, '/').split('/').filter(Boolean)
  const dirs: string[] = []
  for (let i = 0; i < parts.length - 1; i++) {
    dirs.push(parts.slice(0, i + 1).join('/'))
  }
  return dirs
}

async function applyPendingTreeLocate() {
  const req = ws.pendingTreeLocate
  const t = tab.value
  if (!req || !t || req.repoPath !== t.repoPath || ws.leftTab !== 'files') return

  rootExpanded.value = true
  const topSeg = req.relPath.split('/')[0] || ''
  if (filterText.value.trim() && !topSeg.toLowerCase().includes(filterText.value.trim().toLowerCase())) {
    filterText.value = ''
  }

  const ancestors = getAncestorDirs(req.relPath)
  for (const dir of ancestors) {
    expandedDirs[`${t.repoPath}::${dir}`] = true
  }

  const repoPath = t.repoPath
  const showHidden = t.showHiddenFiles
  await Promise.all([
    loadDir('', repoPath, showHidden),
    ...ancestors.map((dir) => loadDir(dir, repoPath, showHidden))
  ])

  ws.clearPendingTreeLocate(req.token)
  await nextTick()

  const container = treeScrollRef.value
  let matchedPath: string | null = null
  if (container) {
    const candidates = [req.relPath, ...[...ancestors].reverse()]
    const rows = Array.from(container.querySelectorAll<HTMLElement>('[data-tree-rel-path]'))
    for (const candidate of candidates) {
      const hit = rows.find((row) => row.dataset.treeRelPath === candidate)
      if (hit) {
        hit.scrollIntoView({ block: 'center', behavior: 'smooth' })
        matchedPath = candidate
        break
      }
    }
  }

  const flashTarget = matchedPath || req.relPath
  if (matchedPath && matchedPath !== req.relPath) {
    ws.selectTreePath(matchedPath)
  }
  locatedFlashPath.value = flashTarget
  if (locateFlashTimer) clearTimeout(locateFlashTimer)
  locateFlashTimer = setTimeout(() => {
    if (locatedFlashPath.value === flashTarget) {
      locatedFlashPath.value = null
    }
  }, 1500)
}

watch(
  () => [ws.pendingTreeLocate?.token, ws.leftTab, ws.activeRepoPath],
  () => {
    if (ws.pendingTreeLocate) {
      void applyPendingTreeLocate()
    }
  },
  { immediate: true }
)

function getDirEntries(relDir: string): FileEntry[] {
  const t = tab.value
  if (!t) return []
  const key = `${t.repoPath}::${t.showHiddenFiles ? '1' : '0'}::${relDir}`
  const list = dirCache[key] || []
  const q = filterText.value.trim().toLowerCase()
  if (!q || relDir !== '') return list
  return list.filter((item) => item.name.toLowerCase().includes(q))
}

function focusFileTree() {
  treeScrollRef.value?.focus({ preventScroll: true })
}

function clearStrayWindowSelection() {
  if (typeof window === 'undefined') return
  if (isEditableOrTerminalElement(document.activeElement)) return
  const sel = window.getSelection()
  if (sel && !sel.isCollapsed) {
    sel.removeAllRanges()
  }
}

function scrollTreeRowIntoView(relPath: string) {
  const container = treeScrollRef.value
  if (!container || !relPath) return
  const rows = container.querySelectorAll<HTMLElement>('[data-tree-rel-path]')
  for (const row of rows) {
    if (row.dataset.treeRelPath === relPath) {
      row.scrollIntoView({ block: 'nearest' })
      break
    }
  }
}

async function toggleDir(relDir: string, selectRow = true) {
  const t = tab.value
  if (!t) return
  if (selectRow) {
    ws.selectTreePath(relDir)
  }
  const expandKey = `${t.repoPath}::${relDir}`
  expandedDirs[expandKey] = !expandedDirs[expandKey]
  if (expandedDirs[expandKey]) {
    await loadDir(relDir)
  }
}

function handleTreeRowMouseDown(e: MouseEvent) {
  if (e.button !== 0) return
  if (e.shiftKey || e.metaKey || e.ctrlKey) {
    e.preventDefault()
  }
  focusFileTree()
  clearStrayWindowSelection()
}

function handleTreeItemClick(entry: FileEntry, e: MouseEvent) {
  focusFileTree()
  clearStrayWindowSelection()
  const mac = isMacPlatform(ws.envInfo?.os)
  const modPressed = mac ? e.metaKey : e.ctrlKey

  if (e.shiftKey) {
    const anchor = tab.value?.treeSelectionAnchor || tab.value?.selectedTreePath || entry.relPath
    const res = resolveTreeSelectionRange(
      visibleTreePaths.value,
      anchor,
      entry.relPath,
      tab.value?.selectedTreePaths || [],
      modPressed
    )
    ws.setTreeSelection(res.selectedPaths, res.focusedPath, res.anchorPath)
    return
  }

  if (modPressed) {
    const res = toggleTreeSelectionPath(tab.value?.selectedTreePaths || [], entry.relPath, visibleTreePaths.value)
    ws.setTreeSelection(res.selectedPaths, res.focusedPath, res.anchorPath)
    return
  }

  ws.selectTreePath(entry.relPath)
  if (entry.isDir) {
    void toggleDir(entry.relPath, false)
  } else {
    void ws.openCodeTab(entry.relPath, { preserveTreeFocus: true })
  }
}

function handleTreeItemContextMenu(entry: FileEntry, e: MouseEvent) {
  focusFileTree()
  if (!selectedPathSet.value.has(entry.relPath)) {
    ws.selectTreePath(entry.relPath)
  } else if (tab.value) {
    tab.value.lastPathSource = 'tree'
  }
  openContextMenu(e, {
    kind: 'file-entry',
    entry,
    targetDir: entry.isDir ? entry.relPath : parentDirOf(entry.relPath)
  })
}

function isDirExpanded(relDir: string): boolean {
  const t = tab.value
  if (!t) return false
  return Boolean(expandedDirs[`${t.repoPath}::${relDir}`])
}

interface FlatTreeItem {
  entry: FileEntry
  depth: number
}

const flattenedTree = computed<FlatTreeItem[]>(() => {
  if (!rootExpanded.value) return []
  const out: FlatTreeItem[] = []
  const walk = (relDir: string, depth: number) => {
    const list = getDirEntries(relDir)
    for (const entry of list) {
      out.push({ entry, depth })
      if (entry.isDir && isDirExpanded(entry.relPath)) {
        walk(entry.relPath, depth + 1)
      }
    }
  }
  walk('', 0)
  return out
})

const visibleTreePaths = computed(() => flattenedTree.value.map((item) => item.entry.relPath))

const selectedPathSet = computed(() => new Set(tab.value?.selectedTreePaths || []))

const selectedEntryCount = computed(() => selectedPathSet.value.size)

const isRootSelected = computed(
  () => tab.value?.lastPathSource === 'tree' && tab.value?.selectedTreePath === '' && selectedPathSet.value.size === 0
)

function isEntrySelected(relPath: string): boolean {
  const t = tab.value
  if (!t) return false
  if (selectedPathSet.value.size > 0) {
    return selectedPathSet.value.has(relPath)
  }
  return t.lastPathSource === 'tree' && t.selectedTreePath === relPath
}

function isEntryCut(relPath: string): boolean {
  const cb = ws.fileClipboard
  const repo = tab.value?.repoPath
  if (!cb || !repo || cb.mode !== 'cut' || cb.repoPath !== repo) return false
  return cb.entries.some((e) => e.relPath === relPath)
}

function clearMultiSelection() {
  const t = tab.value
  if (!t) return
  if (t.selectedTreePath) {
    ws.selectTreePath(t.selectedTreePath)
  } else {
    ws.selectTreePath('')
  }
  focusFileTree()
}

const filteredLocal = computed(() => {
  const q = filterText.value.trim().toLowerCase()
  return (snap.value?.localBranches || []).filter((b) => !q || b.name.toLowerCase().includes(q))
})

const filteredLocalItems = computed(() =>
  filteredLocal.value.map((branch) => ({
    branch,
    occupiedWt: branch.isCurrent ? null : ws.worktreeForBranch(branch.name, true)
  }))
)

const filteredRemote = computed(() => {
  const q = filterText.value.trim().toLowerCase()
  return (snap.value?.remoteBranches || []).filter((b) => !q || b.name.toLowerCase().includes(q))
})

const filteredRemoteItems = computed(() =>
  filteredRemote.value.map((branch) => ({
    branch,
    occupiedWt: ws.worktreeForRemoteBranch(branch.name)
  }))
)

const filteredStashes = computed(() => {
  const q = filterText.value.trim().toLowerCase()
  return (snap.value?.stashes || []).filter((s) => !q || s.message.toLowerCase().includes(q))
})

const filteredTags = computed(() => {
  const q = filterText.value.trim().toLowerCase()
  return (snap.value?.tags || []).filter((t) => !q || t.toLowerCase().includes(q))
})

function isRefFiltered(fullName: string): boolean {
  return Boolean(tab.value?.filteredRefs.includes(fullName))
}

const fileChangeMap = computed(() => {
  const map = new Map<string, GitStatusVisual>()
  for (const c of snap.value?.changes || []) {
    const visual = resolveGitChangeVisual(c)
    if (visual) {
      map.set(c.path, visual)
    }
  }
  return map
})

function fileChangeVisual(relPath: string): GitStatusVisual | null {
  return fileChangeMap.value.get(relPath) || null
}

function switchLeftMode(mode: 'git' | 'files') {
  if (mode === 'git') {
    ws.setActiveView('git')
  } else {
    ws.setActiveView('code')
  }
}

type SidebarMenuTarget =
  | { kind: 'local-branch'; branch: BranchInfo }
  | { kind: 'remote-branch'; branch: BranchInfo }
  | { kind: 'stash'; stash: StashEntry }
  | { kind: 'tag'; tag: string }
  | { kind: 'section'; section: 'local' | 'remote' | 'stashes' | 'tags' }
  | { kind: 'file-entry'; entry: FileEntry | null; targetDir: string }

const contextMenu = ref<{ x: number; y: number; target: SidebarMenuTarget } | null>(null)
const dragOverDir = ref<string | null>(null)

function closeContextMenu() {
  contextMenu.value = null
}

function parentDirOf(relPath: string): string {
  const norm = relPath.replace(/\\/g, '/')
  const idx = norm.lastIndexOf('/')
  return idx > 0 ? norm.slice(0, idx) : ''
}

function fileBaseName(relPath: string): string {
  const parts = relPath.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts[parts.length - 1] || relPath
}

function openContextMenu(e: MouseEvent, target: SidebarMenuTarget) {
  e.preventDefault()
  e.stopPropagation()
  const menuW = 256
  const estH =
    target.kind === 'section'
      ? 90
      : target.kind === 'file-entry'
        ? target.entry
          ? 390
          : 250
        : target.kind === 'stash'
          ? 260
          : target.kind === 'tag'
            ? 300
            : 380
  const x = Math.max(8, Math.min(e.clientX, window.innerWidth - menuW - 8))
  const y = Math.max(8, Math.min(e.clientY, window.innerHeight - estH - 8))
  contextMenu.value = { x, y, target }
}

function isMenuTarget(kind: SidebarMenuTarget['kind'], key: string): boolean {
  const t = contextMenu.value?.target
  if (!t || t.kind !== kind) return false
  if (t.kind === 'local-branch' || t.kind === 'remote-branch') return t.branch.fullName === key
  if (t.kind === 'stash') return t.stash.ref === key
  if (t.kind === 'tag') return t.tag === key
  if (t.kind === 'section') return t.section === key
  if (t.kind === 'file-entry') return (t.entry?.relPath ?? '__root__') === key
  return false
}

const activeRepoClipboard = computed(() => {
  const cb = ws.fileClipboard
  const repo = tab.value?.repoPath
  if (!cb || !repo || cb.entries.length === 0) return null
  return cb
})

const modLabel = computed(() => modKeyLabel(ws.envInfo?.os))
const deleteKeyLabel = computed(() => (isMacPlatform(ws.envInfo?.os) ? '⌫' : 'Del'))

function joinAbsPath(baseRepo: string, relPath: string): string {
  if (!relPath) return baseRepo
  const sep = baseRepo.includes('\\') && !baseRepo.includes('/') ? '\\' : '/'
  return `${baseRepo.replace(/[/\\]+$/, '')}${sep}${relPath.replace(/\//g, sep)}`
}

function ensureDirExpanded(relDir: string) {
  const t = tab.value
  if (!t) return
  rootExpanded.value = true
  if (!relDir) return
  for (const anc of getAncestorDirs(relDir)) {
    expandedDirs[`${t.repoPath}::${anc}`] = true
  }
  expandedDirs[`${t.repoPath}::${relDir}`] = true
}

function dedupeEntries(entries: FileEntry[]): FileEntry[] {
  const map = new Map<string, FileEntry>()
  for (const entry of entries) {
    if (entry.relPath) {
      map.set(entry.relPath, entry)
    }
  }
  const kept = pruneNestedPaths(Array.from(map.keys()))
  const out: FileEntry[] = []
  for (const rel of kept) {
    const found = map.get(rel)
    if (found) out.push(found)
  }
  return out
}

const contextMenuTargetEntries = computed<FileEntry[]>(() => {
  const t = contextMenu.value?.target
  if (!t || t.kind !== 'file-entry' || !t.entry) return []
  if (selectedPathSet.value.has(t.entry.relPath) && selectedPathSet.value.size > 1) {
    const resolved = resolveSelectedEntriesFromPaths(tab.value?.selectedTreePaths || [])
    if (resolved.length > 0) return resolved
  }
  return [t.entry]
})

function copyEntriesToAppClipboard(entries: FileEntry[], mode: 'copy' | 'cut') {
  const repo = tab.value?.repoPath
  closeContextMenu()
  if (!repo) return
  const deduped = dedupeEntries(entries)
  if (deduped.length === 0) return
  const clipEntries: FileClipboardEntry[] = deduped.map((e) => ({ relPath: e.relPath, isDir: e.isDir }))
  const payload = { repoPath: repo, entries: clipEntries, mode, sysChangeCount: null as string | null }
  ws.setFileClipboard(payload)
  void api
    .getSystemClipboardChangeCount()
    .then((sig) => {
      if (ws.fileClipboard === payload) {
        payload.sysChangeCount = sig ? sig : null
      }
    })
    .catch(() => {})
  const actionLabel = mode === 'cut' ? '剪切' : '复制'
  const subject = clipEntries.length === 1 ? `「${fileBaseName(clipEntries[0].relPath)}」` : ` ${clipEntries.length} 项`
  ws.showNotice({
    type: 'info',
    message: `已${actionLabel}${subject}，在目标文件夹按 ${modLabel.value}V 或右键即可粘贴`
  })
}

async function pasteAppClipboardToDir(targetDir: string) {
  const repo = tab.value?.repoPath
  const cb = activeRepoClipboard.value
  closeContextMenu()
  if (!repo || !cb || cb.entries.length === 0) return
  const targetLabel = targetDir || '项目根目录'
  try {
    if (cb.repoPath === repo) {
      const pastedRels: string[] = []
      const failedEntries: FileClipboardEntry[] = []
      const errors: string[] = []
      for (const item of cb.entries) {
        try {
          if (cb.mode === 'cut') {
            const nextRel = await api.moveEntry(repo, item.relPath, targetDir)
            ws.handleRenamedTreePath(item.relPath, nextRel)
            pastedRels.push(nextRel)
          } else {
            const nextRel = await api.copyEntry(repo, item.relPath, targetDir)
            pastedRels.push(nextRel)
          }
        } catch (itemErr) {
          failedEntries.push(item)
          errors.push(`${fileBaseName(item.relPath)}: ${itemErr instanceof Error ? itemErr.message : String(itemErr)}`)
        }
      }
      if (cb.mode === 'cut') {
        ws.setFileClipboard(
          failedEntries.length > 0 ? { ...cb, entries: failedEntries } : null
        )
      }
      if (pastedRels.length > 0) {
        ensureDirExpanded(targetDir)
        ws.setTreeSelection(pastedRels, pastedRels[pastedRels.length - 1], pastedRels[0])
        ws.bumpFileTree()
        await ws.refreshRepo(repo, true)
      }
      if (errors.length === 0) {
        if (pastedRels.length === 1) {
          ws.showNotice({
            type: 'success',
            message: cb.mode === 'cut' ? `已移动到 ${pastedRels[0]}` : `已粘贴副本 ${pastedRels[0]}`
          })
        } else {
          ws.showNotice({
            type: 'success',
            message: cb.mode === 'cut' ? `已移动 ${pastedRels.length} 项到 ${targetLabel}` : `已粘贴 ${pastedRels.length} 项到 ${targetLabel}`
          })
        }
      } else if (pastedRels.length > 0) {
        ws.showNotice({
          type: 'warning',
          message: `已${cb.mode === 'cut' ? '移动' : '粘贴'} ${pastedRels.length} 项到 ${targetLabel}，${errors.length} 项失败：${errors[0]}`
        })
      } else {
        ws.showNotice({ type: 'error', message: `粘贴失败：${errors[0]}` })
      }
      return
    }

    // Cross-repo paste: import from source repo's absolute paths
    const srcAbsList = cb.entries.map((item) => joinAbsPath(cb.repoPath, item.relPath))
    const imported = await api.importExternalPaths(repo, targetDir, srcAbsList)
    if (cb.mode === 'cut') {
      for (const item of cb.entries) {
        await api.deleteEntry(cb.repoPath, item.relPath)
      }
      ws.setFileClipboard(null)
      void ws.refreshRepo(cb.repoPath, true)
    }
    ensureDirExpanded(targetDir)
    if (imported.length > 0) {
      ws.setTreeSelection(imported, imported[imported.length - 1], imported[0])
    }
    ws.bumpFileTree()
    await ws.refreshRepo(repo, true)
    ws.showNotice({
      type: 'success',
      message:
        imported.length === 1
          ? `已${cb.mode === 'cut' ? '跨仓移动' : '跨仓粘贴'}到 ${imported[0] || targetLabel}`
          : `已${cb.mode === 'cut' ? '跨仓移动' : '跨仓粘贴'} ${imported.length} 项到 ${targetLabel}`
    })
  } catch (err) {
    ws.showNotice({ type: 'error', message: `粘贴失败：${err instanceof Error ? err.message : String(err)}` })
  }
}

async function pasteSystemClipboardToDir(targetDir: string) {
  const repo = tab.value?.repoPath
  closeContextMenu()
  if (!repo) return
  try {
    const imported = await api.pasteSystemFilesToDir(repo, targetDir)
    ensureDirExpanded(targetDir)
    if (imported.length > 0) {
      ws.setTreeSelection(imported, imported[imported.length - 1], imported[0])
    }
    ws.bumpFileTree()
    await ws.refreshRepo(repo, true)
    ws.showNotice({
      type: 'success',
      message: `已从系统剪贴板粘贴 ${imported.length} 项到 ${targetDir || '项目根目录'}`
    })
  } catch (err) {
    ws.showNotice({ type: 'warning', message: err instanceof Error ? err.message : String(err) })
  }
}

function requestDeleteTreeEntries(entries: FileEntry[]) {
  closeContextMenu()
  const deduped = dedupeEntries(entries)
  if (deduped.length === 0) return
  emit(
    'requestDeleteEntries',
    deduped.map((e) => ({ relPath: e.relPath, isDir: e.isDir }))
  )
}

let treePasteBusy = false
let lastTreeClipboardActionAt = 0
let lastTreeClipboardActionKind: FileTreeClipboardAction | null = null

function markTreeClipboardAction(action: FileTreeClipboardAction): boolean {
  const now = Date.now()
  if (lastTreeClipboardActionKind === action && now - lastTreeClipboardActionAt < 180) {
    return false
  }
  lastTreeClipboardActionKind = action
  lastTreeClipboardActionAt = now
  return true
}

function hasBlockingModalOverlay(): boolean {
  if (typeof document === 'undefined') return false
  return Boolean(document.querySelector('.fixed.inset-0, [role="dialog"]'))
}

function canTriggerTreeClipboard(action: FileTreeClipboardAction): boolean {
  const t = tab.value
  const treeEl = treeScrollRef.value
  if (!t || !treeEl || treeEl.offsetParent === null) return false
  const activeEl = document.activeElement
  const isFocusInFileTree = Boolean(activeEl && treeEl.contains(activeEl))
  const isBodyOrNullFocus = !activeEl || activeEl === document.body || activeEl === document.documentElement
  const selectionText = typeof window !== 'undefined' ? window.getSelection()?.toString().trim() || '' : ''
  return shouldHandleFileTreeClipboard({
    action,
    leftTab: ws.leftTab,
    leftCollapsed: ws.leftCollapsed,
    activeView: t.activeView,
    hasActiveRepo: Boolean(t.repoPath),
    hasBlockingModal: hasBlockingModalOverlay(),
    isActiveElementEditable: isEditableOrTerminalElement(activeEl),
    isFocusInFileTree,
    isBodyOrNullFocus,
    lastPathSource: t.lastPathSource,
    hasTextSelection: selectionText.length > 0
  })
}

function findEntryByRelPath(relPath: string | null): FileEntry | null {
  if (!relPath) return null
  const inFlat = flattenedTree.value.find((item) => item.entry.relPath === relPath)
  if (inFlat) return inFlat.entry
  const t = tab.value
  if (!t) return null
  const parent = parentDirOf(relPath)
  const key = `${t.repoPath}::${t.showHiddenFiles ? '1' : '0'}::${parent}`
  return (dirCache[key] || []).find((entry) => entry.relPath === relPath) || null
}

function resolveSelectedEntriesFromPaths(rawPaths: string[]): FileEntry[] {
  const pruned = pruneNestedPaths(rawPaths)
  const out: FileEntry[] = []
  for (const rel of pruned) {
    const entry = findEntryByRelPath(rel)
    if (entry) out.push(entry)
  }
  return out
}

function resolveKeyboardSelectedEntries(): FileEntry[] {
  const t = tab.value
  if (!t) return []
  if (t.selectedTreePaths.length > 0) {
    return resolveSelectedEntriesFromPaths(t.selectedTreePaths)
  }
  if (t.selectedTreePath) {
    const entry = findEntryByRelPath(t.selectedTreePath)
    return entry ? [entry] : []
  }
  return []
}

function isKnownDirPath(relPath: string): boolean {
  const t = tab.value
  if (!t || !relPath) return false
  if (`${t.repoPath}::${relPath}` in expandedDirs) return true
  const cacheKey = `${t.repoPath}::${t.showHiddenFiles ? '1' : '0'}::${relPath}`
  return cacheKey in dirCache
}

function resolveKeyboardPasteTargetDir(): string {
  const selected = tab.value?.selectedTreePath ?? null
  if (!selected) return ''
  const entry = findEntryByRelPath(selected)
  if (entry) {
    return resolveTreePasteTargetDir(entry.relPath, entry.isDir)
  }
  if (isKnownDirPath(selected)) {
    return resolveTreePasteTargetDir(selected, true)
  }
  return resolveTreePasteTargetDir(selected, null)
}

async function pasteSmartToDir(targetDir: string) {
  const repo = tab.value?.repoPath
  if (!repo || treePasteBusy) return
  treePasteBusy = true
  try {
    const cb = activeRepoClipboard.value
    let source: 'app-first' | 'system-first' = 'system-first'
    if (cb) {
      const currentRawSig = await api.getSystemClipboardChangeCount().catch(() => '')
      const currentSysSig = currentRawSig ? currentRawSig : null
      source = decidePasteSource({
        hasAppClipboard: true,
        appClipboardSysSig: cb.sysChangeCount ?? null,
        currentSysSig
      })
    }

    if (source === 'app-first' && cb) {
      await pasteAppClipboardToDir(targetDir)
      return
    }

    try {
      const imported = await api.pasteSystemFilesToDir(repo, targetDir)
      ensureDirExpanded(targetDir)
      if (imported.length > 0) {
        ws.setTreeSelection(imported, imported[imported.length - 1], imported[0])
      }
      ws.bumpFileTree()
      await ws.refreshRepo(repo, true)
      ws.showNotice({
        type: 'success',
        message: `已从系统剪贴板粘贴 ${imported.length} 项到 ${targetDir || '项目根目录'}`
      })
    } catch (sysErr) {
      if (cb) {
        await pasteAppClipboardToDir(targetDir)
        return
      }
      ws.showNotice({
        type: 'warning',
        message: sysErr instanceof Error ? sysErr.message : String(sysErr)
      })
    }
  } finally {
    treePasteBusy = false
  }
}

async function pickSystemFilesToDir(targetDir: string) {
  const repo = tab.value?.repoPath
  closeContextMenu()
  if (!repo) return
  try {
    const imported = await api.pickFilesToImport(repo, targetDir)
    if (imported.length === 0) return
    ensureDirExpanded(targetDir)
    ws.bumpFileTree()
    await ws.refreshRepo(repo, true)
    ws.showNotice({
      type: 'success',
      message: `已复制 ${imported.length} 个文件到 ${targetDir || '项目根目录'}`
    })
  } catch (err) {
    ws.showNotice({ type: 'error', message: `导入文件失败：${err instanceof Error ? err.message : String(err)}` })
  }
}

async function revealEntryInOS(relPath: string) {
  const repo = tab.value?.repoPath
  closeContextMenu()
  if (!repo) return
  try {
    await api.revealInFileManager(repo, relPath)
  } catch (err) {
    ws.showNotice({ type: 'error', message: `打开系统目录失败：${err instanceof Error ? err.message : String(err)}` })
  }
}

function buildAbsPath(relPath: string): string {
  const repo = tab.value?.repoPath || ''
  if (!relPath) return repo
  const sep = repo.includes('\\') && !repo.includes('/') ? '\\' : '/'
  return `${repo.replace(/[/\\]+$/, '')}${sep}${relPath.replace(/\//g, sep)}`
}

function remoteLocalShortName(remoteRef: string): string {
  const idx = remoteRef.indexOf('/')
  return idx > 0 && idx < remoteRef.length - 1 ? remoteRef.slice(idx + 1) : remoteRef
}

const contextLocalOccupiedWt = computed<WorktreeInfo | null>(() => {
  const t = contextMenu.value?.target
  if (!t || t.kind !== 'local-branch' || t.branch.isCurrent) return null
  return ws.worktreeForBranch(t.branch.name, true)
})

const contextRemoteOccupiedWt = computed<WorktreeInfo | null>(() => {
  const t = contextMenu.value?.target
  if (!t || t.kind !== 'remote-branch') return null
  return ws.worktreeForRemoteBranch(t.branch.name)
})

function jumpToWorktree(branchLabel: string, wt: WorktreeInfo) {
  closeContextMenu()
  if (!ws.activeMainRepoPath) return
  ws.showNotice({ type: 'info', message: `已切换到分支 ${branchLabel} 所在的 Worktree` })
  void ws.switchWorktree(ws.activeMainRepoPath, wt.path)
}

function handleLocalBranchDblClick(branch: BranchInfo, occupiedWt: WorktreeInfo | null) {
  if (branch.isCurrent) return
  if (occupiedWt) {
    jumpToWorktree(branch.name, occupiedWt)
    return
  }
  void ws.runGitOp((r) => api.checkoutBranch(r, branch.name))
}

function handleRemoteBranchDblClick(branch: BranchInfo, occupiedWt: WorktreeInfo | null) {
  if (occupiedWt) {
    jumpToWorktree(branch.name, occupiedWt)
    return
  }
  void ws.runGitOp((r) => api.checkoutRemoteBranch(r, branch.name))
}

function openCreateWorktreeFromLocal(branchName: string) {
  closeContextMenu()
  if (!ws.activeMainRepoPath || snap.value?.notGitRepo) return
  emit('openCreateWorktree', {
    mainRepoPath: ws.activeMainRepoPath,
    initialMode: 'new-branch',
    initialStartPoint: branchName
  })
}

function openCreateWorktreeFromRemote(remoteRef: string) {
  closeContextMenu()
  if (!ws.activeMainRepoPath || snap.value?.notGitRepo) return
  emit('openCreateWorktree', {
    mainRepoPath: ws.activeMainRepoPath,
    initialMode: 'remote-tracking',
    initialStartPoint: remoteRef
  })
}

function runCheckoutLocal(branchName: string) {
  closeContextMenu()
  void ws.runGitOp((r) => api.checkoutBranch(r, branchName))
}

function runPullCurrent() {
  closeContextMenu()
  void ws.runGitOp((r) => api.pullRepo(r, ws.defaultPullStrategy))
}

function runCheckoutRemote(remoteRef: string) {
  closeContextMenu()
  void ws.runGitOp((r) => api.checkoutRemoteBranch(r, remoteRef))
}

function runFetchAll() {
  closeContextMenu()
  void ws.runGitOp((r) => api.fetchRepo(r))
}

function runStashApply(stashRef: string) {
  closeContextMenu()
  void ws.runGitOp((r) => api.stashApply(r, stashRef))
}

function runStashPop(stashRef: string) {
  closeContextMenu()
  void ws.runGitOp((r) => api.stashPop(r, stashRef))
}

function runPushTag(tagName: string) {
  closeContextMenu()
  void ws.runGitOp((r) => api.pushTag(r, tagName))
}

async function copyText(text: string, label: string) {
  closeContextMenu()
  try {
    await navigator.clipboard.writeText(text)
    ws.showNotice({ type: 'info', message: `已复制${label}：${text}` })
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败，请手动复制：${text}` })
  }
}

function isTreeKeyboardNavActive(): boolean {
  const t = tab.value
  const treeEl = treeScrollRef.value
  if (!t || !treeEl || treeEl.offsetParent === null) return false
  if (ws.leftTab !== 'files' || ws.leftCollapsed) return false
  if (t.activeView !== 'git' && t.activeView !== 'code') return false
  if (hasBlockingModalOverlay()) return false
  const activeEl = document.activeElement
  if (isEditableOrTerminalElement(activeEl)) return false
  return Boolean(activeEl && treeEl.contains(activeEl))
}

function handleTreeArrowNavigation(e: KeyboardEvent): boolean {
  if (!isTreeKeyboardNavActive()) return false
  const paths = visibleTreePaths.value
  if (paths.length === 0) return false
  const t = tab.value
  if (!t) return false

  if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && !e.metaKey && !e.ctrlKey && !e.altKey) {
    e.preventDefault()
    const delta = e.key === 'ArrowDown' ? 1 : -1
    const curPath = t.selectedTreePath || ''
    const curIdx = paths.indexOf(curPath)
    const nextIdx =
      curIdx < 0
        ? delta > 0
          ? 0
          : paths.length - 1
        : Math.max(0, Math.min(paths.length - 1, curIdx + delta))
    const nextPath = paths[nextIdx]
    if (e.shiftKey) {
      const anchor = t.treeSelectionAnchor || (curIdx >= 0 ? curPath : nextPath)
      const res = resolveTreeSelectionRange(paths, anchor, nextPath)
      ws.setTreeSelection(res.selectedPaths, res.focusedPath, res.anchorPath)
    } else {
      ws.selectTreePath(nextPath)
    }
    scrollTreeRowIntoView(nextPath)
    return true
  }

  if (!e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) {
    const curPath = t.selectedTreePath
    if (!curPath) return false
    const entry = findEntryByRelPath(curPath)
    if (!entry) return false
    e.preventDefault()
    if (e.key === 'ArrowRight') {
      if (entry.isDir) {
        if (!isDirExpanded(entry.relPath)) {
          void toggleDir(entry.relPath, false)
        } else {
          const idx = paths.indexOf(entry.relPath)
          const next = idx >= 0 ? paths[idx + 1] : ''
          if (next && next.startsWith(`${entry.relPath}/`)) {
            ws.selectTreePath(next)
            scrollTreeRowIntoView(next)
          }
        }
      }
      return true
    }
    if (entry.isDir && isDirExpanded(entry.relPath)) {
      void toggleDir(entry.relPath, false)
      return true
    }
    const parent = parentDirOf(entry.relPath)
    if (parent) {
      ws.selectTreePath(parent)
      scrollTreeRowIntoView(parent)
    }
    return true
  }

  if (e.key === 'Enter' && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) {
    const curPath = t.selectedTreePath
    if (!curPath) return false
    const entry = findEntryByRelPath(curPath)
    if (!entry) return false
    e.preventDefault()
    if (entry.isDir) {
      void toggleDir(entry.relPath, false)
    } else {
      void ws.openCodeTab(entry.relPath, { preserveTreeFocus: true })
    }
    return true
  }

  return false
}

function onMenuKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    if (contextMenu.value) {
      closeContextMenu()
      return
    }
    if (isTreeKeyboardNavActive() && selectedEntryCount.value > 1) {
      e.preventDefault()
      clearMultiSelection()
      return
    }
    return
  }

  if (isFileTreeDeleteShortcut(e, ws.envInfo?.os)) {
    if (!canTriggerTreeClipboard('delete')) return
    const entries = resolveKeyboardSelectedEntries()
    if (entries.length === 0) return
    e.preventDefault()
    requestDeleteTreeEntries(entries)
    return
  }

  if (handleTreeArrowNavigation(e)) {
    return
  }

  const mac = isMacPlatform(ws.envInfo?.os)
  const modOnly = mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey
  if (!modOnly || e.altKey || e.shiftKey) return
  const key = e.key.toLowerCase()
  if ((e.code === 'KeyA' || key === 'a') && isTreeKeyboardNavActive()) {
    const paths = visibleTreePaths.value
    if (paths.length === 0) return
    e.preventDefault()
    ws.setTreeSelection(paths, paths[paths.length - 1], paths[0])
    return
  }
  if (e.code === 'KeyV' || key === 'v') {
    if (!canTriggerTreeClipboard('paste')) return
    e.preventDefault()
    if (!markTreeClipboardAction('paste')) return
    void pasteSmartToDir(resolveKeyboardPasteTargetDir())
  } else if (e.code === 'KeyC' || key === 'c' || e.code === 'KeyX' || key === 'x') {
    const action: 'copy' | 'cut' = e.code === 'KeyX' || key === 'x' ? 'cut' : 'copy'
    if (!canTriggerTreeClipboard(action)) return
    const entries = resolveKeyboardSelectedEntries()
    if (entries.length === 0) return
    e.preventDefault()
    if (!markTreeClipboardAction(action)) return
    copyEntriesToAppClipboard(entries, action)
  }
}

function onFileTreePaste(e: ClipboardEvent) {
  if (!canTriggerTreeClipboard('paste')) return
  e.preventDefault()
  if (!markTreeClipboardAction('paste')) return
  void pasteSmartToDir(resolveKeyboardPasteTargetDir())
}

function onFileTreeCopy(e: ClipboardEvent) {
  if (!canTriggerTreeClipboard('copy')) return
  const entries = resolveKeyboardSelectedEntries()
  if (entries.length === 0) return
  e.preventDefault()
  if (!markTreeClipboardAction('copy')) return
  copyEntriesToAppClipboard(entries, 'copy')
}

function onFileTreeCut(e: ClipboardEvent) {
  if (!canTriggerTreeClipboard('cut')) return
  const entries = resolveKeyboardSelectedEntries()
  if (entries.length === 0) return
  e.preventDefault()
  if (!markTreeClipboardAction('cut')) return
  copyEntriesToAppClipboard(entries, 'cut')
}

onMounted(() => {
  window.addEventListener('click', closeContextMenu)
  window.addEventListener('keydown', onMenuKeydown, true)
  window.addEventListener('paste', onFileTreePaste, true)
  window.addEventListener('copy', onFileTreeCopy, true)
  window.addEventListener('cut', onFileTreeCut, true)
  window.addEventListener('resize', closeContextMenu)
})

onBeforeUnmount(() => {
  if (locateFlashTimer) {
    clearTimeout(locateFlashTimer)
    locateFlashTimer = null
  }
  window.removeEventListener('click', closeContextMenu)
  window.removeEventListener('keydown', onMenuKeydown, true)
  window.removeEventListener('paste', onFileTreePaste, true)
  window.removeEventListener('copy', onFileTreeCopy, true)
  window.removeEventListener('cut', onFileTreeCut, true)
  window.removeEventListener('resize', closeContextMenu)
})
</script>

<template>
  <aside
    class="shrink-0 flex flex-col border-r select-none overflow-hidden"
    :style="{ width: `${ws.leftSidebarWidth}px`, background: 'var(--gk-left)', borderColor: 'var(--gk-border)' }"
  >
    <!-- Top Collapse + Mode Switcher -->
    <div class="p-2.5 flex items-center gap-2 border-b" style="border-color: var(--gk-divider);">
      <button
        type="button"
        class="w-6 h-6 rounded-full flex items-center justify-center shrink-0 hover:bg-[var(--gk-hover)] cursor-pointer text-sm"
        style="border: 1px solid var(--gk-border); color: var(--gk-text);"
        title="折叠为图标轨"
        @click="ws.leftCollapsed = true"
      >
        ‹
      </button>
      <div
        class="flex-1 grid grid-cols-2 p-0.5 rounded-md border"
        style="background: var(--gk-inset); border-color: var(--gk-border);"
      >
        <button
          type="button"
          class="py-1 rounded text-[13px] font-medium cursor-pointer transition-colors"
          :style="
            ws.leftTab === 'git'
              ? 'background: var(--gk-toolbar); color: var(--gk-text);'
              : 'color: var(--gk-muted);'
          "
          @click="switchLeftMode('git')"
        >
          Git 分支
        </button>
        <button
          type="button"
          class="py-1 rounded text-[13px] font-medium cursor-pointer transition-colors"
          :style="
            ws.leftTab === 'files'
              ? 'background: var(--gk-toolbar); color: var(--gk-text);'
              : 'color: var(--gk-muted);'
          "
          @click="switchLeftMode('files')"
        >
          工程文件
        </button>
      </div>
    </div>

    <!-- GIT REFERENCES TREE -->
    <template v-if="ws.leftTab === 'git'">
      <div
        v-if="snap?.notGitRepo"
        class="flex-1 flex flex-col items-center justify-center p-4 text-center gap-3"
      >
        <div class="text-[13px] font-semibold" style="color: var(--gk-text);">未初始化 Git 仓库</div>
        <div class="text-xs leading-relaxed" style="color: var(--gk-muted);">
          当前处于普通文件夹模式，文件浏览、编辑、预览、搜索和终端均可正常使用。
        </div>
        <button
          type="button"
          class="w-full px-3 py-1.5 rounded-md text-xs font-medium cursor-pointer disabled:opacity-50"
          style="background: var(--gk-blue); color: #fff;"
          :disabled="ws.busyOp"
          @click="ws.initCurrentRepo()"
        >
          初始化 Git 仓库 (git init)
        </button>
        <button
          type="button"
          class="w-full px-3 py-1.5 rounded-md border text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border-color: var(--gk-border); color: var(--gk-text);"
          @click="switchLeftMode('files')"
        >
          切换到工程文件
        </button>
      </div>

      <template v-else>
      <div class="px-2.5 py-2 space-y-1.5 border-b" style="border-color: var(--gk-divider);">
        <div class="flex items-center justify-between text-xs px-0.5" style="color: var(--gk-muted);">
          <span>共 {{ (snap?.localBranches.length || 0) + (snap?.remoteBranches.length || 0) }} 个分支</span>
          <button
            v-if="tab && tab.filteredRefs.length > 0"
            type="button"
            class="hover:underline cursor-pointer"
            style="color: var(--gk-teal);"
            @click="ws.clearBranchFilter()"
          >
            清除图谱过滤
          </button>
        </div>

        <input
          v-model="filterText"
          type="text"
          placeholder="筛选分支 / 储藏 / 标签..."
          class="w-full px-2.5 py-1.5 rounded text-[13px] focus:outline-none"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
        />
      </div>

      <div class="flex-1 overflow-y-auto py-1" @scroll="closeContextMenu">
        <!-- Local Branches -->
        <div class="border-b py-1" style="border-color: var(--gk-divider);">
          <button
            type="button"
            class="w-full px-3 py-1.5 flex items-center justify-between text-xs font-semibold hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-muted);"
            @click="openSections.local = !openSections.local"
            @contextmenu="openContextMenu($event, { kind: 'section', section: 'local' })"
          >
            <span class="flex items-center gap-1.5">
              <ChevronIcon :expanded="openSections.local" />
              <span>本地分支 LOCAL</span>
            </span>
            <span class="font-mono-code" style="color: var(--gk-blue);">{{ filteredLocal.length }}</span>
          </button>
          <div v-if="openSections.local">
            <div
              v-for="item in filteredLocalItems"
              :key="item.branch.fullName"
              class="group pl-4 pr-2 py-1.5 flex items-center justify-between gap-1 hover:bg-[var(--gk-hover)] cursor-pointer"
              :style="
                item.branch.isCurrent
                  ? 'background: var(--gk-select);'
                  : isMenuTarget('local-branch', item.branch.fullName)
                    ? 'background: var(--gk-hover);'
                    : ''
              "
              @dblclick="handleLocalBranchDblClick(item.branch, item.occupiedWt)"
              @contextmenu="openContextMenu($event, { kind: 'local-branch', branch: item.branch })"
            >
              <div
                class="flex items-center gap-1.5 min-w-0 font-mono-code text-[13px]"
                :style="{ color: item.branch.isCurrent ? 'var(--gk-teal)' : 'var(--gk-text)' }"
                :title="
                  item.branch.isCurrent
                    ? '当前分支'
                    : item.occupiedWt
                      ? `分支 ${item.branch.name} 已在 Worktree 打开：${item.occupiedWt.path}（双击跳转）`
                      : `双击检出 ${item.branch.name}`
                "
              >
                <span class="shrink-0">{{ item.branch.isCurrent ? '✓' : '◦' }}</span>
                <span class="truncate">{{ item.branch.name }}</span>
                <span
                  v-if="item.occupiedWt"
                  class="shrink-0 px-1 py-0.5 rounded text-[10px] leading-none font-sans font-medium"
                  style="background: rgba(63, 182, 198, 0.16); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.35);"
                  :title="`已在 Worktree 打开：${item.occupiedWt.path}`"
                >
                  ⎇ 已开
                </span>
              </div>

              <div class="flex items-center gap-1 shrink-0">
                <button
                  type="button"
                  class="px-1 rounded text-xs cursor-pointer"
                  :class="isRefFiltered(item.branch.fullName) ? 'opacity-100' : 'opacity-0 group-hover:opacity-80'"
                  :style="{ color: isRefFiltered(item.branch.fullName) ? 'var(--gk-teal)' : 'var(--gk-muted)' }"
                  title="在图谱中过滤/只看该分支"
                  @click.stop="ws.toggleBranchFilter(item.branch.fullName)"
                >
                  👁
                </button>
                <button
                  v-if="!item.branch.isCurrent"
                  type="button"
                  class="px-1 rounded text-xs opacity-0 group-hover:opacity-100 hover:underline cursor-pointer"
                  style="color: var(--gk-blue);"
                  title="预览差异并合并到当前分支"
                  @click.stop="emit('requestMergeBranch', item.branch.name)"
                >
                  合并
                </button>
                <button
                  v-if="!item.branch.isCurrent"
                  type="button"
                  class="px-1 rounded text-xs opacity-0 group-hover:opacity-100 cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed"
                  style="color: var(--gk-red);"
                  :disabled="Boolean(item.occupiedWt)"
                  :title="item.occupiedWt ? `已在 Worktree 打开，无法直接删除：${item.occupiedWt.path}` : '删除本地分支'"
                  @click.stop="!item.occupiedWt && emit('requestDeleteBranch', item.branch.name)"
                >
                  删
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- Remote Branches -->
        <div class="border-b py-1" style="border-color: var(--gk-divider);">
          <button
            type="button"
            class="w-full px-3 py-1.5 flex items-center justify-between text-xs font-semibold hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-muted);"
            @click="openSections.remote = !openSections.remote"
            @contextmenu="openContextMenu($event, { kind: 'section', section: 'remote' })"
          >
            <span class="flex items-center gap-1.5">
              <ChevronIcon :expanded="openSections.remote" />
              <span>远端分支 REMOTE</span>
            </span>
            <span class="font-mono-code" style="color: var(--gk-blue);">{{ filteredRemote.length }}</span>
          </button>
          <div v-if="openSections.remote">
            <div
              v-for="item in filteredRemoteItems"
              :key="item.branch.fullName"
              class="group pl-4 pr-2 py-1.5 flex items-center justify-between gap-1 hover:bg-[var(--gk-hover)] cursor-pointer"
              :style="isMenuTarget('remote-branch', item.branch.fullName) ? 'background: var(--gk-hover);' : ''"
              :title="
                item.occupiedWt
                  ? `${item.branch.name} 已在 Worktree 打开：${item.occupiedWt.path}（双击跳转）`
                  : `${item.branch.name}（双击检出为本地分支，右键查看更多操作）`
              "
              @dblclick="handleRemoteBranchDblClick(item.branch, item.occupiedWt)"
              @contextmenu="openContextMenu($event, { kind: 'remote-branch', branch: item.branch })"
            >
              <div class="flex items-center gap-1.5 min-w-0">
                <span class="font-mono-code text-[13px] truncate inline-flex items-center gap-1.5 min-w-0" style="color: var(--gk-muted);" :title="item.branch.name">
                  <CloudIcon style="color: var(--gk-blue);" />
                  <span class="truncate">{{ item.branch.name }}</span>
                </span>
                <span
                  v-if="item.occupiedWt"
                  class="shrink-0 px-1 py-0.5 rounded text-[10px] leading-none font-sans font-medium"
                  style="background: rgba(63, 182, 198, 0.16); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.35);"
                  :title="`已在 Worktree 打开：${item.occupiedWt.path}`"
                >
                  ⎇ 已开
                </span>
              </div>
              <div class="flex items-center gap-1 shrink-0">
                <button
                  type="button"
                  class="px-1 rounded text-xs cursor-pointer"
                  :class="isRefFiltered(item.branch.fullName) ? 'opacity-100' : 'opacity-0 group-hover:opacity-80'"
                  :style="{ color: isRefFiltered(item.branch.fullName) ? 'var(--gk-teal)' : 'var(--gk-muted)' }"
                  title="在图谱中过滤该远端分支"
                  @click.stop="ws.toggleBranchFilter(item.branch.fullName)"
                >
                  👁
                </button>
                <button
                  type="button"
                  class="px-1 rounded text-xs opacity-0 group-hover:opacity-100 hover:underline cursor-pointer"
                  style="color: var(--gk-blue);"
                  title="预览差异并合并到当前分支"
                  @click.stop="emit('requestMergeBranch', item.branch.name)"
                >
                  合并
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- Stashes -->
        <div class="border-b py-1" style="border-color: var(--gk-divider);">
          <div
            class="w-full px-3 py-1.5 flex items-center justify-between text-xs font-semibold hover:bg-[var(--gk-hover)]"
            @contextmenu="openContextMenu($event, { kind: 'section', section: 'stashes' })"
          >
            <button
              type="button"
              class="flex-1 flex items-center gap-1.5 text-left cursor-pointer"
              style="color: var(--gk-muted);"
              @click="openSections.stashes = !openSections.stashes"
            >
              <ChevronIcon :expanded="openSections.stashes" />
              <span>储藏 STASHES</span>
            </button>
            <div class="flex items-center gap-1.5 shrink-0">
              <button
                type="button"
                class="w-4 h-4 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer text-xs leading-none"
                style="color: var(--gk-teal);"
                title="新建命名储藏"
                @click.stop="emit('openCreateStash')"
              >
                +
              </button>
              <span class="font-mono-code" style="color: var(--gk-blue);">{{ filteredStashes.length }}</span>
            </div>
          </div>
          <div v-if="openSections.stashes">
            <div
              v-if="filteredStashes.length === 0"
              class="pl-5 pr-2 py-1.5 text-xs"
              style="color: var(--gk-dim);"
              @contextmenu="openContextMenu($event, { kind: 'section', section: 'stashes' })"
            >
              暂无储藏记录
            </div>
            <div
              v-for="s in filteredStashes"
              :key="s.ref"
              class="group pl-4 pr-2 py-1.5 flex items-center justify-between gap-1.5 hover:bg-[var(--gk-hover)] cursor-pointer rounded-sm transition-colors"
              :style="
                tab?.selectedNode.kind === 'stash' && tab.selectedNode.ref === s.ref
                  ? 'background: var(--gk-select);'
                  : isMenuTarget('stash', s.ref)
                    ? 'background: var(--gk-hover);'
                    : ''
              "
              :title="`${s.message}\n${s.ref} · ${s.date || s.time}${s.date && s.time ? ` (${s.time})` : ''}`"
              @click="ws.selectStashNode(s.ref)"
              @contextmenu="openContextMenu($event, { kind: 'stash', stash: s })"
            >
              <div class="min-w-0 flex-1">
                <div class="text-[13px] truncate" style="color: var(--gk-text);">{{ s.message }}</div>
                <div class="text-[11px] font-mono-code truncate" style="color: var(--gk-dim);">
                  {{ s.ref }} · {{ s.date ? s.date.slice(0, 16) : s.time }}
                </div>
              </div>
              <button
                type="button"
                class="shrink-0 px-1.5 py-0.5 rounded text-xs opacity-0 group-hover:opacity-100 hover:underline cursor-pointer"
                style="color: var(--gk-teal);"
                title="弹出此储藏并恢复到工作区"
                @click.stop="ws.runGitOp((r) => api.stashPop(r, s.ref))"
              >
                弹出
              </button>
            </div>
          </div>
        </div>

        <!-- Tags -->
        <div class="py-1">
          <div
            class="w-full px-3 py-1.5 flex items-center justify-between text-xs font-semibold hover:bg-[var(--gk-hover)]"
            @contextmenu="openContextMenu($event, { kind: 'section', section: 'tags' })"
          >
            <button
              type="button"
              class="flex-1 flex items-center gap-1.5 text-left cursor-pointer"
              style="color: var(--gk-muted);"
              @click="openSections.tags = !openSections.tags"
            >
              <ChevronIcon :expanded="openSections.tags" />
              <span>标签 TAGS</span>
            </button>
            <div class="flex items-center gap-1.5 shrink-0">
              <button
                type="button"
                class="w-4 h-4 rounded flex items-center justify-center hover:bg-[var(--gk-inset)] cursor-pointer text-xs leading-none"
                style="color: var(--gk-teal);"
                title="在当前 HEAD 新建标签"
                @click.stop="emit('openCreateTag', '')"
              >
                +
              </button>
              <span class="font-mono-code" style="color: var(--gk-blue);">{{ filteredTags.length }}</span>
            </div>
          </div>
          <div v-if="openSections.tags" class="py-0.5">
            <div
              v-if="filteredTags.length === 0"
              class="pl-5 pr-2 py-1.5 text-xs"
              style="color: var(--gk-dim);"
              @contextmenu="openContextMenu($event, { kind: 'section', section: 'tags' })"
            >
              暂无标签
            </div>
            <div
              v-for="tg in filteredTags"
              :key="tg"
              class="group pl-4 pr-2 py-1.5 flex items-center justify-between gap-1 hover:bg-[var(--gk-hover)] cursor-pointer"
              :style="isMenuTarget('tag', tg) ? 'background: var(--gk-hover);' : ''"
              :title="`标签 ${tg}（右键查看更多操作）`"
              @contextmenu="openContextMenu($event, { kind: 'tag', tag: tg })"
            >
              <span class="font-mono-code text-[13px] truncate min-w-0" style="color: var(--gk-muted);">
                🏷 {{ tg }}
              </span>
              <button
                type="button"
                class="px-1 rounded text-xs cursor-pointer shrink-0"
                :class="isRefFiltered(`refs/tags/${tg}`) ? 'opacity-100' : 'opacity-0 group-hover:opacity-80'"
                :style="{ color: isRefFiltered(`refs/tags/${tg}`) ? 'var(--gk-teal)' : 'var(--gk-muted)' }"
                title="在图谱中过滤/只看该标签历史"
                @click.stop="ws.toggleBranchFilter(`refs/tags/${tg}`)"
              >
                👁
              </button>
            </div>
          </div>
        </div>
      </div>
      </template>
    </template>

    <!-- JETBRAINS-STYLE PROJECT FILE TREE (matches Image 2) -->
    <template v-else>
      <div class="px-3 py-2 flex items-center justify-between border-b" style="border-color: var(--gk-divider);">
        <span class="text-[13px] font-semibold" style="color: var(--gk-text);">项目</span>
        <div class="flex items-center gap-0.5" style="color: var(--gk-muted);">
          <button
            type="button"
            class="p-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            title="在项目根目录新建文件"
            @click="emit('requestCreateFile', '')"
          >
            <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
              <path d="M4 2.5h5l3 3V13.5H4z" />
              <path d="M8 7v4M6 9h4" />
            </svg>
          </button>
          <button
            type="button"
            class="p-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            title="在项目根目录新建文件夹"
            @click="emit('requestCreateFolder', '')"
          >
            <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
              <path d="M2 4.5A1.5 1.5 0 0 1 3.5 3h3l1.2 1.3h4.8A1.5 1.5 0 0 1 14 5.8v5.7A1.5 1.5 0 0 1 12.5 13h-9A1.5 1.5 0 0 1 2 11.5v-7z" />
              <path d="M8 7v3.5M6.25 8.75h3.5" />
            </svg>
          </button>
          <button
            v-if="tab"
            type="button"
            class="px-1.5 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
            :style="{ color: tab.showHiddenFiles ? 'var(--gk-teal)' : 'var(--gk-muted)' }"
            title="显示 / 隐藏以 . 开头的文件"
            @click="tab.showHiddenFiles = !tab.showHiddenFiles"
          >
            {{ tab.showHiddenFiles ? '显隐:开' : '显隐:关' }}
          </button>
          <button
            type="button"
            class="p-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35 disabled:cursor-default"
            :disabled="!canLocateActiveFile"
            title="定位当前打开的文件到工程目录"
            @click="ws.locateFileInTree()"
          >
            <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
              <circle cx="8" cy="8" r="4.5" />
              <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
              <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
            </svg>
          </button>
          <button
            type="button"
            class="p-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            title="全部折叠目录"
            @click="collapseAllDirs"
          >
            <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
              <path d="M4 5l4 3 4-3M4 11l4-3 4 3" />
            </svg>
          </button>
          <button
            type="button"
            class="p-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            title="刷新文件树"
            @click="refreshFileTree"
          >
            <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
              <path d="M13 8a5 5 0 1 1-1.3-3.4M13 2.8v2.7h-2.7" />
            </svg>
          </button>
        </div>
      </div>

      <div class="px-2 py-1.5 border-b" style="border-color: var(--gk-divider);">
        <input
          v-model="filterText"
          type="text"
          placeholder="筛选顶层文件或文件夹..."
          class="w-full px-2.5 py-1 rounded text-[13px] focus:outline-none"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
        />
      </div>

      <div
        v-if="selectedEntryCount > 1"
        class="px-2.5 py-1.5 border-b flex items-center justify-between gap-2 text-xs"
        style="background: rgba(63, 182, 198, 0.12); border-color: var(--gk-divider); color: var(--gk-teal);"
      >
        <span class="truncate font-medium">已选 {{ selectedEntryCount }} 项</span>
        <div class="flex items-center gap-1.5 shrink-0">
          <button
            type="button"
            class="px-1.5 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-text);"
            :title="`复制已选 (${modLabel}C)`"
            @click="copyEntriesToAppClipboard(resolveKeyboardSelectedEntries(), 'copy')"
          >
            复制
          </button>
          <button
            type="button"
            class="px-1.5 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-red);"
            :title="`删除已选 (${deleteKeyLabel})`"
            @click="requestDeleteTreeEntries(resolveKeyboardSelectedEntries())"
          >
            删除
          </button>
          <button
            type="button"
            class="px-1 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-muted);"
            title="取消多选 (Esc)"
            @click="clearMultiSelection"
          >
            ×
          </button>
        </div>
      </div>

      <div
        ref="treeScrollRef"
        tabindex="-1"
        class="flex-1 overflow-y-auto p-1.5 space-y-0.5 focus:outline-none"
        data-file-tree-drop-dir=""
        @mousedown.self="ws.selectTreePath(''); focusFileTree(); clearStrayWindowSelection()"
        @scroll="closeContextMenu"
        @contextmenu="ws.selectTreePath(''); focusFileTree(); openContextMenu($event, { kind: 'file-entry', entry: null, targetDir: '' })"
        @dragover.prevent="dragOverDir = ''"
        @dragleave.self="dragOverDir = null"
        @drop.prevent="dragOverDir = null"
      >
        <!-- Highlighted Root Project Bar -->
        <button
          v-if="tab"
          type="button"
          class="w-full text-left px-2 py-1.5 rounded-md flex items-center gap-1.5 cursor-pointer"
          data-file-tree-drop-dir=""
          :style="{
            background: 'var(--gk-tree-root)',
            outline:
              dragOverDir === ''
                ? '1px dashed var(--gk-teal)'
                : isRootSelected
                  ? '1px solid rgba(63, 182, 198, 0.55)'
                  : 'none'
          }"
          :title="`点击选中根目录（支持 ${modLabel}V 粘贴或右键管理）`"
          @mousedown="focusFileTree(); clearStrayWindowSelection()"
          @click="ws.selectTreePath(''); focusFileTree(); rootExpanded = !rootExpanded"
          @contextmenu="ws.selectTreePath(''); focusFileTree(); openContextMenu($event, { kind: 'file-entry', entry: null, targetDir: '' })"
          @dragover.prevent.stop="dragOverDir = ''"
          @drop.prevent="dragOverDir = null"
        >
          <ChevronIcon :expanded="rootExpanded" style="color: var(--gk-text);" />
          <svg class="w-4 h-4 shrink-0" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" style="color: var(--gk-text);">
            <path d="M2 4.5A1.5 1.5 0 0 1 3.5 3h3l1.2 1.3h4.8A1.5 1.5 0 0 1 14 5.8v5.7A1.5 1.5 0 0 1 12.5 13h-9A1.5 1.5 0 0 1 2 11.5v-7z" />
          </svg>
          <span class="text-[13.5px] font-semibold truncate" style="color: var(--gk-text);">{{ tab.repoName }}</span>
          <span class="text-xs truncate opacity-70" style="color: var(--gk-muted);" :title="tab.repoPath">{{ tab.repoPath }}</span>
        </button>

        <div v-if="flattenedTree.length === 0 && rootExpanded" class="px-3 py-6 text-center text-xs" style="color: var(--gk-dim);">
          目录为空或未匹配到文件（可右键新建或粘贴文件）
        </div>

        <button
          v-for="item in flattenedTree"
          :key="item.entry.relPath"
          type="button"
          class="w-full text-left pr-2.5 py-1 rounded flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer transition-colors"
          :data-tree-rel-path="item.entry.relPath"
          :data-file-tree-drop-dir="item.entry.isDir ? item.entry.relPath : parentDirOf(item.entry.relPath)"
          :style="{
            paddingLeft: `${12 + item.depth * 16}px`,
            opacity: isEntryCut(item.entry.relPath) ? 0.55 : 1,
            background:
              locatedFlashPath === item.entry.relPath
                ? 'rgba(63, 182, 198, 0.28)'
                : isEntrySelected(item.entry.relPath)
                  ? 'var(--gk-select)'
                  : tab?.activeCodeFile === item.entry.relPath || isMenuTarget('file-entry', item.entry.relPath)
                    ? 'var(--gk-hover)'
                    : '',
            outline:
              locatedFlashPath === item.entry.relPath
                ? '1px solid var(--gk-teal)'
                : item.entry.isDir && dragOverDir === item.entry.relPath
                  ? '1px dashed var(--gk-teal)'
                  : selectedEntryCount > 1 && tab?.selectedTreePath === item.entry.relPath
                    ? '1px solid rgba(63, 182, 198, 0.5)'
                    : 'none'
          }"
          :title="`${item.entry.relPath}${item.entry.isIgnored ? ' · 已被 .gitignore 忽略' : ''}（Shift 连选 / ${modLabel} 点选 / ${modLabel}C 复制 / ${modLabel}V 粘贴 / ${deleteKeyLabel} 删除）`"
          @mousedown="handleTreeRowMouseDown($event)"
          @click="handleTreeItemClick(item.entry, $event)"
          @contextmenu="handleTreeItemContextMenu(item.entry, $event)"
          @dragover.prevent.stop="dragOverDir = item.entry.isDir ? item.entry.relPath : parentDirOf(item.entry.relPath)"
          @drop.prevent="dragOverDir = null"
        >
          <span class="flex items-center gap-1.5 min-w-0">
            <!-- Folder Chevron + Folder Icon -->
            <template v-if="item.entry.isDir">
              <ChevronIcon
                :expanded="isDirExpanded(item.entry.relPath)"
                :style="{ color: item.entry.isIgnored ? 'var(--gk-ignored)' : 'var(--gk-muted)' }"
              />
              <svg
                class="w-4 h-4 shrink-0"
                viewBox="0 0 16 16"
                fill="none"
                stroke="currentColor"
                stroke-width="1.4"
                :style="{ color: item.entry.isIgnored ? 'var(--gk-ignored)' : 'var(--gk-muted)' }"
              >
                <path d="M2 4.5A1.5 1.5 0 0 1 3.5 3h3l1.2 1.3h4.8A1.5 1.5 0 0 1 14 5.8v5.7A1.5 1.5 0 0 1 12.5 13h-9A1.5 1.5 0 0 1 2 11.5v-7z" />
              </svg>
            </template>

            <!-- Colored File Type Badge -->
            <template v-else>
              <span class="w-4 shrink-0" />
              <span
                class="w-[18px] h-[18px] shrink-0 inline-flex items-center justify-center font-mono-code text-[10px] font-extrabold rounded-[4px] leading-none"
                :style="{
                  background: getFileIconSpec(item.entry.name).pillBg,
                  color: getFileIconSpec(item.entry.name).pillFg,
                  opacity: item.entry.isIgnored ? 0.65 : 1
                }"
              >
                {{ getFileIconSpec(item.entry.name).badge }}
              </span>
            </template>

            <span
              class="text-[13.5px] truncate"
              :class="fileChangeVisual(item.entry.relPath)?.strikethrough ? 'line-through' : ''"
              :style="{
                color: fileChangeVisual(item.entry.relPath)?.color || (item.entry.isIgnored ? 'var(--gk-ignored)' : 'var(--gk-text)')
              }"
            >
              {{ item.entry.name }}
            </span>
          </span>

          <span v-if="!item.entry.isDir" class="flex items-center gap-1 shrink-0">
            <span
              v-if="tab && item.entry.relPath in tab.dirtyFiles"
              class="w-2 h-2 rounded-full"
              style="background: var(--gk-amber);"
              title="未保存"
            />
            <span
              v-if="fileChangeVisual(item.entry.relPath)"
              class="font-mono-code text-xs font-semibold"
              :style="{ color: fileChangeVisual(item.entry.relPath)!.color }"
            >
              {{ fileChangeVisual(item.entry.relPath)!.label }}
            </span>
          </span>
        </button>
      </div>
    </template>

    <!-- Sidebar Git References Context Menu -->
    <div
      v-if="contextMenu"
      class="fixed z-50 w-[248px] rounded-lg border shadow-2xl py-1.5 text-[13px] select-none"
        :style="{
          left: `${contextMenu.x}px`,
          top: `${contextMenu.y}px`,
          background: 'var(--gk-right)',
          borderColor: 'var(--gk-border)',
          color: 'var(--gk-text)'
        }"
        @click.stop
        @contextmenu.prevent
      >
        <!-- Local Branch Menu -->
        <template v-if="contextMenu.target.kind === 'local-branch'">
          <div class="px-3 py-1.5 border-b mb-1 flex items-center justify-between gap-2" style="border-color: var(--gk-divider);">
            <span class="font-mono-code text-xs truncate" style="color: var(--gk-teal);">
              {{ contextMenu.target.branch.name }}
            </span>
            <span
              v-if="contextMenu.target.branch.isCurrent"
              class="shrink-0 px-1.5 py-0.5 rounded text-[10px] font-medium"
              style="background: rgba(25,198,200,0.16); color: var(--gk-teal);"
            >
              当前分支
            </span>
            <span
              v-else-if="contextLocalOccupiedWt"
              class="shrink-0 px-1.5 py-0.5 rounded text-[10px] font-medium"
              style="background: rgba(63,182,198,0.16); color: var(--gk-teal);"
            >
              已开 WT
            </span>
          </div>

          <button
            v-if="!contextMenu.target.branch.isCurrent && contextLocalOccupiedWt"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer truncate"
            style="color: var(--gk-teal);"
            :title="`跳转到 Worktree：${contextLocalOccupiedWt.path}`"
            @click="jumpToWorktree(contextMenu.target.branch.name, contextLocalOccupiedWt)"
          >
            ⎇ 跳转到所在 Worktree
          </button>
          <button
            v-else-if="!contextMenu.target.branch.isCurrent"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="runCheckoutLocal(contextMenu.target.branch.name)"
          >
            ⇄ 切换到此分支 (Checkout)
          </button>

          <template v-if="contextMenu.target.branch.isCurrent">
            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              :disabled="ws.busyOp"
              @click="runPullCurrent()"
            >
              ↓ 拉取最新更新 (Pull)
            </button>
            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              :disabled="ws.busyOp"
              @click="emit('requestPush'); closeContextMenu()"
            >
              ↑ 推送当前分支到远端...
            </button>
          </template>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('requestCreateBranch', contextMenu.target.branch.name); closeContextMenu()"
          >
            🌿 基于此分支新建分支...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
            :disabled="!ws.activeMainRepoPath || Boolean(snap?.notGitRepo)"
            @click="openCreateWorktreeFromLocal(contextMenu.target.branch.name)"
          >
            ⎇ 基于此分支新建 Worktree...
          </button>

          <template v-if="!contextMenu.target.branch.isCurrent">
            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              :disabled="ws.busyOp"
              @click="emit('requestMergeBranch', contextMenu.target.branch.name); closeContextMenu()"
            >
              ⑂ 合并到当前分支...
            </button>
            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
              :disabled="ws.busyOp"
              @click="emit('requestRebaseBranch', contextMenu.target.branch.name); closeContextMenu()"
            >
              ⤴ 将当前分支变基到此分支...
            </button>
          </template>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="ws.toggleBranchFilter(contextMenu.target.branch.fullName); closeContextMenu()"
          >
            {{ isRefFiltered(contextMenu.target.branch.fullName) ? '👁 取消图谱分支过滤' : '👁 在图谱中只看此分支' }}
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="emit('requestRenameBranch', contextMenu.target.branch.name); closeContextMenu()"
          >
            ✎ 重命名分支...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('openCreateTag', contextMenu.target.branch.name); closeContextMenu()"
          >
            🏷 在此分支新建标签...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="copyText(contextMenu.target.branch.name, '分支名称')"
          >
            📋 复制分支名称
          </button>

          <template v-if="!contextMenu.target.branch.isCurrent">
            <div class="my-1 border-t" style="border-color: var(--gk-divider);" />
            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
              style="color: var(--gk-red);"
              :disabled="ws.busyOp || Boolean(contextLocalOccupiedWt)"
              :title="contextLocalOccupiedWt ? `该分支已在 Worktree 打开：${contextLocalOccupiedWt.path}` : undefined"
              @click="!contextLocalOccupiedWt && (emit('requestDeleteBranch', contextMenu.target.branch.name), closeContextMenu())"
            >
              {{ contextLocalOccupiedWt ? '✕ 删除本地分支（已在 Worktree 打开）' : '✕ 删除本地分支...' }}
            </button>
          </template>
        </template>

        <!-- Remote Branch Menu -->
        <template v-else-if="contextMenu.target.kind === 'remote-branch'">
          <div class="px-3 py-1.5 border-b mb-1 flex items-center justify-between gap-2" style="border-color: var(--gk-divider);">
            <span class="font-mono-code text-xs truncate" style="color: var(--gk-blue);">
              {{ contextMenu.target.branch.name }}
            </span>
            <span
              v-if="contextRemoteOccupiedWt"
              class="shrink-0 px-1.5 py-0.5 rounded text-[10px] font-medium"
              style="background: rgba(63,182,198,0.16); color: var(--gk-teal);"
            >
              已开 WT
            </span>
            <span v-else class="shrink-0 text-[10px]" style="color: var(--gk-dim);">远端</span>
          </div>

          <button
            v-if="contextRemoteOccupiedWt"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer truncate"
            style="color: var(--gk-teal);"
            :title="`跳转到 Worktree：${contextRemoteOccupiedWt.path}`"
            @click="jumpToWorktree(contextMenu.target.branch.name, contextRemoteOccupiedWt)"
          >
            ⎇ 跳转到所在 Worktree
          </button>
          <button
            v-else
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 truncate"
            :disabled="ws.busyOp"
            @click="runCheckoutRemote(contextMenu.target.branch.name)"
          >
            ⬇ 检出为本地分支 ({{ remoteLocalShortName(contextMenu.target.branch.name) }})
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('requestCreateBranch', contextMenu.target.branch.name); closeContextMenu()"
          >
            🌿 基于此远端分支新建分支...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
            :disabled="!ws.activeMainRepoPath || Boolean(snap?.notGitRepo)"
            @click="openCreateWorktreeFromRemote(contextMenu.target.branch.name)"
          >
            ⎇ 基于此分支新建 Worktree...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="emit('requestMergeBranch', contextMenu.target.branch.name); closeContextMenu()"
          >
            ⑂ 合并到当前分支...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="emit('requestRebaseBranch', contextMenu.target.branch.name); closeContextMenu()"
          >
            ⤴ 将当前分支变基到此分支...
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="runFetchAll()"
          >
            ↻ 抓取远端最新状态 (Fetch)
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="ws.toggleBranchFilter(contextMenu.target.branch.fullName); closeContextMenu()"
          >
            {{ isRefFiltered(contextMenu.target.branch.fullName) ? '👁 取消图谱分支过滤' : '👁 在图谱中只看此分支' }}
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="copyText(contextMenu.target.branch.name, '远端分支名称')"
          >
            📋 复制分支名称
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="color: var(--gk-red);"
            :disabled="ws.busyOp"
            @click="emit('requestDeleteRemoteBranch', contextMenu.target.branch.name); closeContextMenu()"
          >
            ✕ 删除远端分支...
          </button>
        </template>

        <!-- Stash Item Menu -->
        <template v-else-if="contextMenu.target.kind === 'stash'">
          <div class="px-3 py-1.5 border-b mb-1" style="border-color: var(--gk-divider);">
            <div class="font-mono-code text-xs" style="color: var(--gk-teal);">
              {{ contextMenu.target.stash.ref }}
            </div>
            <div class="text-xs truncate" style="color: var(--gk-muted);">
              {{ contextMenu.target.stash.message }}
            </div>
          </div>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="ws.selectStashNode(contextMenu.target.stash.ref); closeContextMenu()"
          >
            🔍 查看储藏文件与差异
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="runStashApply(contextMenu.target.stash.ref)"
          >
            📥 应用储藏 (Apply，保留记录)
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="runStashPop(contextMenu.target.stash.ref)"
          >
            📤 弹出储藏 (Pop，恢复并移除)
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('openCreateStash'); closeContextMenu()"
          >
            ＋ 新建命名储藏...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="copyText(contextMenu.target.stash.message, '储藏说明')"
          >
            📋 复制储藏说明
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="color: var(--gk-red);"
            :disabled="ws.busyOp"
            @click="emit('requestDropStash', contextMenu.target.stash.ref, contextMenu.target.stash.message); closeContextMenu()"
          >
            ✕ 删除此储藏 (Drop)...
          </button>
        </template>

        <!-- Tag Item Menu -->
        <template v-else-if="contextMenu.target.kind === 'tag'">
          <div class="px-3 py-1.5 border-b mb-1 flex items-center justify-between gap-2" style="border-color: var(--gk-divider);">
            <span class="font-mono-code text-xs truncate" style="color: var(--gk-amber);">
              🏷 {{ contextMenu.target.tag }}
            </span>
            <span class="shrink-0 text-[10px]" style="color: var(--gk-dim);">标签</span>
          </div>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('requestCreateBranch', contextMenu.target.tag); closeContextMenu()"
          >
            🌿 基于此标签新建分支...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="emit('requestCheckoutTag', contextMenu.target.tag); closeContextMenu()"
          >
            ⇄ 检出此标签 (游离 HEAD)...
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="ws.toggleBranchFilter(`refs/tags/${contextMenu.target.tag}`); closeContextMenu()"
          >
            {{ isRefFiltered(`refs/tags/${contextMenu.target.tag}`) ? '👁 取消图谱标签过滤' : '👁 在图谱中只看此标签历史' }}
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp || (snap?.remotes.length || 0) === 0"
            @click="runPushTag(contextMenu.target.tag)"
          >
            ↑ 推送此标签到远端
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="copyText(contextMenu.target.tag, '标签名称')"
          >
            📋 复制标签名称
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="color: var(--gk-red);"
            :disabled="ws.busyOp"
            @click="emit('requestDeleteTag', contextMenu.target.tag, false); closeContextMenu()"
          >
            ✕ 删除本地标签...
          </button>

          <button
            v-if="(snap?.remotes.length || 0) > 0"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="color: var(--gk-red);"
            :disabled="ws.busyOp"
            @click="emit('requestDeleteTag', contextMenu.target.tag, true); closeContextMenu()"
          >
            ✕ 删除本地及远端标签...
          </button>
        </template>

        <!-- Section Header Menu -->
        <template v-else-if="contextMenu.target.kind === 'section'">
          <button
            v-if="contextMenu.target.section === 'local'"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('requestCreateBranch', ''); closeContextMenu()"
          >
            🌿 新建本地分支...
          </button>
          <button
            v-else-if="contextMenu.target.section === 'remote'"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            :disabled="ws.busyOp"
            @click="ws.runGitOp((r) => api.fetchRepo(r)); closeContextMenu()"
          >
            ↻ 抓取远端最新状态 (Fetch)
          </button>
          <button
            v-else-if="contextMenu.target.section === 'stashes'"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('openCreateStash'); closeContextMenu()"
          >
            ＋ 新建命名储藏...
          </button>
          <button
            v-else-if="contextMenu.target.section === 'tags'"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            @click="emit('openCreateTag', ''); closeContextMenu()"
          >
            🏷 在当前 HEAD 新建标签...
          </button>
        </template>

        <!-- Project File Tree Context Menu -->
        <template v-else-if="contextMenu.target.kind === 'file-entry'">
          <div class="px-3 py-1.5 border-b mb-1" style="border-color: var(--gk-divider);">
            <div class="text-xs font-medium truncate" style="color: var(--gk-teal);">
              {{
                contextMenuTargetEntries.length > 1
                  ? `已选 ${contextMenuTargetEntries.length} 个项目`
                  : contextMenu.target.entry
                    ? contextMenu.target.entry.name
                    : tab?.repoName || '项目根目录'
              }}
            </div>
            <div class="font-mono-code text-[11px] truncate" style="color: var(--gk-dim);">
              {{ contextMenu.target.targetDir ? `目标目录：${contextMenu.target.targetDir}` : '目标目录：项目根目录' }}
            </div>
          </div>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="emit('requestCreateFile', contextMenu.target.targetDir); closeContextMenu()"
          >
            <MenuIcon name="new-file" style="color: var(--gk-muted);" />
            <span>新建文件...</span>
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="emit('requestCreateFolder', contextMenu.target.targetDir); closeContextMenu()"
          >
            <MenuIcon name="new-folder" style="color: var(--gk-muted);" />
            <span>新建文件夹...</span>
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            v-if="activeRepoClipboard"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
            style="color: var(--gk-teal);"
            @click="pasteAppClipboardToDir(contextMenu.target.targetDir)"
          >
            <span class="flex items-center gap-2 min-w-0">
              <MenuIcon name="paste" />
              <span class="truncate">
                {{
                  activeRepoClipboard.entries.length === 1
                    ? `粘贴「${fileBaseName(activeRepoClipboard.entries[0].relPath)}」到这里`
                    : `粘贴已选的 ${activeRepoClipboard.entries.length} 项到这里`
                }}
                ({{ activeRepoClipboard.mode === 'cut' ? '移动' : '复制' }})
              </span>
            </span>
            <span class="text-[11px] opacity-70 shrink-0">{{ modLabel }}V</span>
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
            @click="pasteSystemClipboardToDir(contextMenu.target.targetDir)"
          >
            <span class="flex items-center gap-2 min-w-0">
              <MenuIcon name="paste" style="color: var(--gk-muted);" />
              <span class="truncate">粘贴系统剪贴板文件到这里</span>
            </span>
            <span class="text-[11px] opacity-60 shrink-0">{{ modLabel }}V</span>
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="pickSystemFilesToDir(contextMenu.target.targetDir)"
          >
            <MenuIcon name="import-file" style="color: var(--gk-muted);" />
            <span class="truncate">选择本机文件复制到这里...</span>
          </button>

          <template v-if="contextMenuTargetEntries.length > 0">
            <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
              @click="copyEntriesToAppClipboard(contextMenuTargetEntries, 'copy')"
            >
              <span class="flex items-center gap-2 min-w-0">
                <MenuIcon name="copy" style="color: var(--gk-muted);" />
                <span class="truncate">{{ contextMenuTargetEntries.length > 1 ? `复制已选 (${contextMenuTargetEntries.length} 项)` : '复制' }}</span>
              </span>
              <span class="text-[11px] opacity-60 shrink-0">{{ modLabel }}C</span>
            </button>

            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
              @click="copyEntriesToAppClipboard(contextMenuTargetEntries, 'cut')"
            >
              <span class="flex items-center gap-2 min-w-0">
                <MenuIcon name="cut" style="color: var(--gk-muted);" />
                <span class="truncate">{{ contextMenuTargetEntries.length > 1 ? `剪切已选 (${contextMenuTargetEntries.length} 项)` : '剪切' }}</span>
              </span>
              <span class="text-[11px] opacity-60 shrink-0">{{ modLabel }}X</span>
            </button>

            <button
              v-if="contextMenuTargetEntries.length === 1 && contextMenu.target.entry"
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
              @click="emit('requestRenameEntry', contextMenu.target.entry.relPath, contextMenu.target.entry.name); closeContextMenu()"
            >
              <MenuIcon name="rename" style="color: var(--gk-muted);" />
              <span>重命名...</span>
            </button>
          </template>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

          <button
            v-if="contextMenu.target.entry"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="
              copyText(
                contextMenuTargetEntries.length > 1
                  ? contextMenuTargetEntries.map((e) => e.relPath).join('\n')
                  : contextMenu.target.entry.relPath,
                contextMenuTargetEntries.length > 1 ? ` ${contextMenuTargetEntries.length} 条相对路径` : '相对路径'
              )
            "
          >
            <MenuIcon name="copy-path" style="color: var(--gk-muted);" />
            <span class="truncate">{{ contextMenuTargetEntries.length > 1 ? `复制已选相对路径 (${contextMenuTargetEntries.length} 项)` : '复制相对路径' }}</span>
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="
              copyText(
                contextMenuTargetEntries.length > 1
                  ? contextMenuTargetEntries.map((e) => buildAbsPath(e.relPath)).join('\n')
                  : buildAbsPath(contextMenu.target.entry?.relPath || ''),
                contextMenuTargetEntries.length > 1 ? ` ${contextMenuTargetEntries.length} 条绝对路径` : '绝对路径'
              )
            "
          >
            <MenuIcon name="copy-path" style="color: var(--gk-muted);" />
            <span class="truncate">{{ contextMenuTargetEntries.length > 1 ? `复制已选绝对路径 (${contextMenuTargetEntries.length} 项)` : '复制绝对路径' }}</span>
          </button>

          <button
            v-if="contextMenu.target.entry && !contextMenu.target.entry.isDir && contextMenuTargetEntries.length <= 1 && !snap?.notGitRepo"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="emit('requestFileHistory', contextMenu.target.entry.relPath); closeContextMenu()"
          >
            <MenuIcon name="git-history" style="color: var(--gk-teal);" />
            <span>Git 历史记录</span>
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="revealEntryInOS(contextMenu.target.entry?.relPath || '')"
          >
            <MenuIcon name="reveal" style="color: var(--gk-muted);" />
            <span class="truncate">在访达 / 资源管理器中显示</span>
          </button>

          <template v-if="contextMenuTargetEntries.length > 0">
            <div class="my-1 border-t" style="border-color: var(--gk-divider);" />
            <button
              type="button"
              class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
              style="color: var(--gk-red);"
              @click="requestDeleteTreeEntries(contextMenuTargetEntries)"
            >
              <span class="flex items-center gap-2 min-w-0">
                <MenuIcon name="delete" />
                <span class="truncate">
                  {{
                    contextMenuTargetEntries.length > 1
                      ? `删除已选 (${contextMenuTargetEntries.length} 项)...`
                      : `删除${contextMenuTargetEntries[0].isDir ? '文件夹' : '文件'}...`
                  }}
                </span>
              </span>
              <span class="text-[11px] opacity-70 shrink-0">{{ deleteKeyLabel }}</span>
            </button>
          </template>
        </template>
      </div>
  </aside>
</template>
