import { defineStore } from 'pinia'
import * as api from '../api/wails'
import { getExternalFilePath, isExternalFileKey, makeExternalFileKey, resolveRepoRelativeIfInside } from '../utils/externalFile'
import { findWorktreeForBranch, normalizeRepoPathKey, pathsEqual, remoteRefToLocalBranch } from '../utils/worktreeHelpers'
import type {
  AIConfig,
  ChangedFile,
  EnvInfo,
  FileDiffResult,
  GitCommandLogEntry,
  OpResult,
  PullStrategy,
  RepoSnapshot,
  TextFileContent,
  WorktreeInfo,
  WorktreePrefs
} from '../api/wails'

export type SelectedNode =
  | { kind: 'wip' }
  | { kind: 'commit'; hash: string }
  | { kind: 'stash'; ref: string }
export type WorkspaceView = 'git' | 'code' | 'terminal' | 'conflict' | 'tools'

export interface CodeLocation {
  filePath: string
  line: number
  col: number
}

export interface PendingCodeJump {
  filePath: string
  line: number
  col: number
  endCol?: number
  token: number
}

let nextCodeJumpToken = 1
let nextTreeLocateToken = 1
const MAX_CODE_NAV_HISTORY = 50

export interface RepoTabState {
  repoPath: string
  repoName: string
  snapshot: RepoSnapshot | null
  loading: boolean
  loadingMore: boolean
  error: string
  activeView: WorkspaceView
  lastNonTerminalView: 'git' | 'code' | 'conflict' | 'tools'
  lastNonToolsView: 'git' | 'code' | 'conflict' | 'terminal'
  activeConflictFile: string | null
  selectedNode: SelectedNode
  selectedCommitFiles: ChangedFile[]
  selectedStashFiles: ChangedFile[]
  openedFile: string | null
  openedDiffMode: 'unstaged' | 'staged' | 'commit' | 'stash'
  openedDiffCommitHash: string
  fileViewTab: 'diff' | 'file'
  fileEditing: boolean
  diffStyle: 'inline' | 'split'
  diffFullContext: boolean
  diffResult: FileDiffResult | null
  openCodeFiles: string[]
  activeCodeFile: string | null
  loadedFiles: Record<string, TextFileContent>
  dirtyFiles: Record<string, string>
  pendingCodeJump: PendingCodeJump | null
  codeNavBack: CodeLocation[]
  codeNavForward: CodeLocation[]
  commitSummary: string
  commitDesc: string
  amend: boolean
  uncheckedTrackedFiles: string[]
  checkedUntrackedFiles: string[]
  filteredRefs: string[]
  filteredAuthors: string[]
  searchQuery: string
  showHiddenFiles: boolean
  selectedTreePath: string | null
  selectedTreePaths: string[]
  treeSelectionAnchor: string | null
  lastPathSource: 'tree' | 'editor'
  lastSwitchMs: number
}

export interface FileClipboardEntry {
  relPath: string
  isDir: boolean
}

export interface FileClipboardState {
  repoPath: string
  entries: FileClipboardEntry[]
  mode: 'copy' | 'cut'
  sysChangeCount?: string | null
}

function createEmptyTabState(repoPath: string): RepoTabState {
  const parts = repoPath.replace(/\\/g, '/').split('/').filter(Boolean)
  return {
    repoPath,
    repoName: parts[parts.length - 1] || repoPath,
    snapshot: null,
    loading: false,
    loadingMore: false,
    error: '',
    activeView: 'git',
    lastNonTerminalView: 'git',
    lastNonToolsView: 'git',
    activeConflictFile: null,
    selectedNode: { kind: 'wip' },
    selectedCommitFiles: [],
    selectedStashFiles: [],
    openedFile: null,
    openedDiffMode: 'unstaged',
    openedDiffCommitHash: '',
    fileViewTab: 'diff',
    fileEditing: false,
    diffStyle: 'inline',
    diffFullContext: true,
    diffResult: null,
    openCodeFiles: [],
    activeCodeFile: null,
    loadedFiles: {},
    dirtyFiles: {},
    pendingCodeJump: null,
    codeNavBack: [],
    codeNavForward: [],
    commitSummary: '',
    commitDesc: '',
    amend: false,
    uncheckedTrackedFiles: [],
    checkedUntrackedFiles: [],
    filteredRefs: [],
    filteredAuthors: [],
    searchQuery: '',
    showHiddenFiles: true,
    selectedTreePath: null,
    selectedTreePaths: [],
    treeSelectionAnchor: null,
    lastPathSource: 'editor',
    lastSwitchMs: 0
  }
}

export interface NoticeBanner {
  type: 'info' | 'success' | 'warning' | 'error'
  message: string
  code?: string
  rawDetail?: string
  suggestedCmd?: string
}

export const useWorkspaceStore = defineStore('workspace', {
  state: () => ({
    envInfo: null as EnvInfo | null,
    openRepos: [] as string[],
    activeRepoPath: '' as string,
    activeWorktreeByMainRepo: {} as Record<string, string>,
    worktreePrefs: {
      copyEnvFiles: false,
      inheritNeverCommit: false
    } as WorktreePrefs,
    repoWorktrees: {} as Record<string, WorktreeInfo[]>,
    mainRepoByWorktree: {} as Record<string, string>,
    repoTabs: {} as Record<string, RepoTabState>,
    theme: 'dark' as 'dark' | 'light',
    uiFontSize: 14,
    codeFontSize: 12,
    leftSidebarWidth: 256,
    rightPanelWidth: 352,
    defaultPullStrategy: 'default' as PullStrategy,
    neverCommitFiles: {} as Record<string, string[]>,
    aiConfig: {
      protocol: 'openai',
      provider: 'deepseek',
      baseUrl: 'https://api.deepseek.com/v1',
      apiKey: '',
      model: 'deepseek-chat',
      commitStyle: 'conventional-zh',
      detailedCommit: false
    } as AIConfig,
    defaultScanDir: '' as string,
    leftTab: 'git' as 'git' | 'files',
    leftCollapsed: false,
    rightVisible: true,
    notice: null as NoticeBanner | null,
    busyOp: false,
    autoFetching: false,
    lastAutoFetchAt: {} as Record<string, number>,
    fileTreeRevision: 0,
    pendingTreeLocate: null as { repoPath: string; relPath: string; token: number } | null,
    fileClipboard: null as FileClipboardState | null,
    gitLogs: [] as GitCommandLogEntry[],
    gitLogOpen: false
  }),

  getters: {
    activeTab(state): RepoTabState | null {
      if (!state.activeRepoPath) return null
      return state.repoTabs[state.activeRepoPath] || null
    },
    activeSnapshot(): RepoSnapshot | null {
      return this.activeTab?.snapshot || null
    },
    activeNeverCommitFiles(state): string[] {
      if (!state.activeRepoPath) return []
      return state.neverCommitFiles[state.activeRepoPath] || []
    },
    activeCheckedFiles(state): string[] {
      const tab = state.repoTabs[state.activeRepoPath]
      const snap = tab?.snapshot
      if (!tab || !snap) return []
      const neverSet = new Set(state.neverCommitFiles[state.activeRepoPath] || [])
      const uncheckedTracked = new Set(tab.uncheckedTrackedFiles)
      const checkedUntracked = new Set(tab.checkedUntrackedFiles)
      const out: string[] = []
      for (const c of snap.changes) {
        if (c.conflicted || neverSet.has(c.path)) continue
        if (c.status === '??') {
          if (checkedUntracked.has(c.path)) out.push(c.path)
        } else if (!uncheckedTracked.has(c.path)) {
          out.push(c.path)
        }
      }
      return out
    },
    activeExcludedForAI(state): string[] {
      const tab = state.repoTabs[state.activeRepoPath]
      const snap = tab?.snapshot
      const neverList = state.neverCommitFiles[state.activeRepoPath] || []
      if (!tab || !snap) return [...neverList]
      const neverSet = new Set(neverList)
      const uncheckedTracked = new Set(tab.uncheckedTrackedFiles)
      const checkedUntracked = new Set(tab.checkedUntrackedFiles)
      const excluded = new Set(neverList)
      for (const c of snap.changes) {
        if (c.conflicted || neverSet.has(c.path)) {
          excluded.add(c.path)
        } else if (c.status === '??') {
          if (!checkedUntracked.has(c.path)) excluded.add(c.path)
        } else if (uncheckedTracked.has(c.path)) {
          excluded.add(c.path)
        }
      }
      return Array.from(excluded)
    },
    isAIConfigured(state): boolean {
      const cfg = state.aiConfig
      if (!cfg.baseUrl?.trim() || !cfg.model?.trim()) return false
      const lower = cfg.baseUrl.toLowerCase()
      const isLocal = cfg.provider === 'ollama' || lower.includes('localhost') || lower.includes('127.0.0.1')
      return isLocal || Boolean(cfg.apiKey?.trim())
    },
    hasDirtyInRepo: (state) => (repoPath: string): boolean => {
      if (!repoPath) return false
      const exactTab = state.repoTabs[repoPath]
      if (exactTab) return Object.keys(exactTab.dirtyFiles).length > 0
      for (const key of Object.keys(state.repoTabs)) {
        if (pathsEqual(key, repoPath) && Object.keys(state.repoTabs[key].dirtyFiles).length > 0) {
          return true
        }
      }
      return false
    },
    mainRepoPathFor: (state) => (repoPath: string): string => {
      if (!repoPath) return ''
      const key = normalizeRepoPathKey(repoPath)
      if (key && state.mainRepoByWorktree[key]) {
        return state.mainRepoByWorktree[key]
      }
      const tabMain = state.repoTabs[repoPath]?.snapshot?.mainRepoPath
      if (tabMain) return tabMain
      return repoPath
    },
    activeMainRepoPath(): string {
      return this.activeRepoPath ? this.mainRepoPathFor(this.activeRepoPath) : ''
    },
    worktreesForMainRepo: (state) => (mainRepoPath: string): WorktreeInfo[] => {
      if (!mainRepoPath) return []
      const key = normalizeRepoPathKey(mainRepoPath)
      return key ? state.repoWorktrees[key] || [] : []
    },
    worktreeForBranch(): (branchName: string, excludeCurrent?: boolean) => WorktreeInfo | null {
      return (branchName: string, excludeCurrent = false): WorktreeInfo | null => {
        const mainPath = this.activeMainRepoPath
        if (!mainPath) return null
        const list = this.worktreesForMainRepo(mainPath)
        return findWorktreeForBranch(list, branchName, excludeCurrent ? this.activeRepoPath : undefined)
      }
    },
    worktreeForRemoteBranch(): (remoteRef: string) => WorktreeInfo | null {
      return (remoteRef: string): WorktreeInfo | null => {
        const localBranch = remoteRefToLocalBranch(remoteRef)
        if (!localBranch) return null
        return this.worktreeForBranch(localBranch, true)
      }
    },
    groupWorktreePaths: (state) => (mainRepoPath: string): string[] => {
      if (!mainRepoPath) return []
      const mainKey = normalizeRepoPathKey(mainRepoPath)
      if (!mainKey) return []
      const result: string[] = []
      const seen = new Set<string>()
      const add = (p: string) => {
        const k = normalizeRepoPathKey(p)
        if (!k || seen.has(k)) return
        seen.add(k)
        result.push(p)
      }
      add(mainRepoPath)
      for (const wt of state.repoWorktrees[mainKey] || []) {
        if (wt.path) add(wt.path)
      }
      for (const tabPath of Object.keys(state.repoTabs)) {
        const tabKey = normalizeRepoPathKey(tabPath)
        const mappedMain =
          (tabKey ? state.mainRepoByWorktree[tabKey] : '') || state.repoTabs[tabPath]?.snapshot?.mainRepoPath || ''
        if (mappedMain && pathsEqual(mappedMain, mainRepoPath)) {
          add(tabPath)
        }
      }
      const remembered = state.activeWorktreeByMainRepo[mainKey]
      if (remembered) add(remembered)
      return result
    },
    hasDirtyInGroup(): (mainRepoPath: string) => boolean {
      return (mainRepoPath: string): boolean => {
        for (const p of this.groupWorktreePaths(mainRepoPath)) {
          if (this.hasDirtyInRepo(p)) return true
        }
        return false
      }
    },
    canNavigateCodeBack(): boolean {
      return Boolean(this.activeTab && this.activeTab.codeNavBack.length > 0)
    },
    canNavigateCodeForward(): boolean {
      return Boolean(this.activeTab && this.activeTab.codeNavForward.length > 0)
    },
    totalDirtyCount(state): number {
      return Object.values(state.repoTabs).reduce((acc, tab) => acc + Object.keys(tab.dirtyFiles).length, 0)
    },
    latestActionGitLog(state): GitCommandLogEntry | null {
      const repo = state.activeRepoPath
      for (let i = state.gitLogs.length - 1; i >= 0; i--) {
        const item = state.gitLogs[i]
        if (item.category === 'action' && (!repo || item.repoPath === repo)) {
          return item
        }
      }
      for (let i = state.gitLogs.length - 1; i >= 0; i--) {
        if (state.gitLogs[i].category === 'action') {
          return state.gitLogs[i]
        }
      }
      return null
    },
    activeActionGitLogCount(state): number {
      const repo = state.activeRepoPath
      let count = 0
      for (const item of state.gitLogs) {
        if (item.category === 'action' && (!repo || item.repoPath === repo)) {
          count++
        }
      }
      return count
    }
  },

  actions: {
    showNotice(n: NoticeBanner, autoClearMs = 4500) {
      this.notice = n
      if (autoClearMs > 0 && n.type !== 'error' && n.code !== 'auth_required' && n.code !== 'non_fast_forward') {
        setTimeout(() => {
          if (this.notice === n) this.notice = null
        }, autoClearMs)
      }
    },

    async checkRemoteUpdatesSilent(repoPath?: string, force = false) {
      const targetPath = repoPath ?? this.activeRepoPath
      if (!targetPath) return
      const tab = this.repoTabs[targetPath]
      const snap = tab?.snapshot
      if (!tab || !snap || snap.notGitRepo || snap.remotes.length === 0 || snap.state.mode !== 'normal') return
      if (this.busyOp || this.autoFetching) return
      const lastAt = this.lastAutoFetchAt[targetPath] || 0
      if (!force && Date.now() - lastAt < 15 * 60 * 1000) return

      this.autoFetching = true
      this.lastAutoFetchAt[targetPath] = Date.now()
      const prevBehind = snap.behind || 0
      try {
        const res = await api.fetchRepo(targetPath)
        if (res.success && this.repoTabs[targetPath]) {
          await this.refreshRepo(targetPath, true)
          const nextBehind = this.repoTabs[targetPath]?.snapshot?.behind || 0
          if (
            targetPath === this.activeRepoPath &&
            nextBehind > prevBehind &&
            nextBehind > 0 &&
            this.notice?.type !== 'error'
          ) {
            this.showNotice({ type: 'info', message: `远端检测到 ${nextBehind} 条新提交可拉取` }, 5000)
          }
        }
      } catch {
        // Silent background check: ignore offline or auth errors without disturbing the user
      } finally {
        this.autoFetching = false
      }
    },

    clearNotice() {
      this.notice = null
    },

    appendGitLog(entry: GitCommandLogEntry) {
      if (!entry || !entry.id) return
      if (this.gitLogs.some((item) => item.id === entry.id)) return
      this.gitLogs.push(entry)
      if (this.gitLogs.length > 500) {
        this.gitLogs.splice(0, this.gitLogs.length - 500)
      }
    },

    async loadGitLogs() {
      try {
        const list = await api.getGitCommandLogs('')
        if (Array.isArray(list)) {
          for (const entry of list) {
            this.appendGitLog(entry)
          }
        }
      } catch {
        // Ignore outside Wails runtime
      }
    },

    async clearGitLogs(repoPath = '') {
      try {
        await api.clearGitCommandLogs(repoPath)
      } catch {
        // Ignore outside Wails runtime
      }
      if (!repoPath) {
        this.gitLogs = []
      } else {
        this.gitLogs = this.gitLogs.filter((item) => item.repoPath !== repoPath)
      }
    },

    toggleGitLog(force?: boolean) {
      this.gitLogOpen = typeof force === 'boolean' ? force : !this.gitLogOpen
    },

    async initApp() {
      const [env, saved] = await Promise.all([
        api.getEnvironmentInfo().catch(() => null),
        api.loadAppState().catch(
          () =>
            ({
              openRepos: [],
              activeRepo: '',
              theme: 'dark',
              defaultScanDir: '',
              uiFontSize: 14,
              codeFontSize: 12,
              leftSidebarWidth: 256,
              rightPanelWidth: 352,
              neverCommitFiles: {},
              ai: undefined
            }) as api.AppState
        )
      ])
      if (env) {
        this.envInfo = env
      }
      this.theme = saved.theme === 'light' ? 'light' : 'dark'
      this.uiFontSize =
        typeof saved.uiFontSize === 'number' && saved.uiFontSize >= 12 && saved.uiFontSize <= 18
          ? Math.round(saved.uiFontSize)
          : 14
      this.codeFontSize =
        typeof saved.codeFontSize === 'number' && saved.codeFontSize >= 10 && saved.codeFontSize <= 18
          ? Math.round(saved.codeFontSize)
          : 12
      this.leftSidebarWidth =
        typeof saved.leftSidebarWidth === 'number' && saved.leftSidebarWidth >= 180 && saved.leftSidebarWidth <= 480
          ? Math.round(saved.leftSidebarWidth)
          : 256
      this.rightPanelWidth =
        typeof saved.rightPanelWidth === 'number' && saved.rightPanelWidth >= 260 && saved.rightPanelWidth <= 620
          ? Math.round(saved.rightPanelWidth)
          : 352
      const validPull: PullStrategy[] = ['default', 'ff-only', 'rebase', 'merge', 'fetch']
      this.defaultPullStrategy = validPull.includes(saved.defaultPullStrategy as PullStrategy)
        ? (saved.defaultPullStrategy as PullStrategy)
        : 'default'
      this.neverCommitFiles =
        saved.neverCommitFiles && typeof saved.neverCommitFiles === 'object' ? { ...saved.neverCommitFiles } : {}
      if (saved.ai && typeof saved.ai === 'object') {
        this.aiConfig = {
          protocol: saved.ai.protocol || 'openai',
          provider: saved.ai.provider || 'deepseek',
          baseUrl: saved.ai.baseUrl || 'https://api.deepseek.com/v1',
          apiKey: saved.ai.apiKey || '',
          model: saved.ai.model || 'deepseek-chat',
          commitStyle: saved.ai.commitStyle || 'conventional-zh',
          detailedCommit: Boolean(saved.ai.detailedCommit)
        }
      }
      this.defaultScanDir = saved.defaultScanDir || env?.defaultScanDir || ''

      const nextActiveWt: Record<string, string> = {}
      if (saved.activeWorktreeByMainRepo && typeof saved.activeWorktreeByMainRepo === 'object') {
        for (const [k, v] of Object.entries(saved.activeWorktreeByMainRepo)) {
          const nk = normalizeRepoPathKey(k)
          if (nk && typeof v === 'string' && v.trim()) {
            nextActiveWt[nk] = v
          }
        }
      }
      this.activeWorktreeByMainRepo = nextActiveWt
      this.worktreePrefs = {
        copyEnvFiles: Boolean(saved.worktreePrefs?.copyEnvFiles),
        inheritNeverCommit: Boolean(saved.worktreePrefs?.inheritNeverCommit)
      }

      const validRepos: string[] = []
      const validRepoKeys = new Set<string>()
      const restoredMainByWt: Record<string, string> = {}
      for (const p of saved.openRepos || []) {
        try {
          const info = await api.resolveWorkspaceDir(p)
          if (!info?.path) continue
          const groupMain = info.mainRepoPath || info.path
          const mainKey = normalizeRepoPathKey(groupMain)
          const pathKey = normalizeRepoPathKey(info.path)
          if (!mainKey) continue
          if (!validRepoKeys.has(mainKey)) {
            validRepoKeys.add(mainKey)
            validRepos.push(groupMain)
            if (!this.repoTabs[groupMain]) {
              this.repoTabs[groupMain] = createEmptyTabState(groupMain)
            }
          }
          restoredMainByWt[mainKey] = groupMain
          if (pathKey && pathKey !== mainKey) {
            restoredMainByWt[pathKey] = groupMain
            if (!this.repoTabs[info.path]) {
              this.repoTabs[info.path] = createEmptyTabState(info.path)
            }
            if (!this.activeWorktreeByMainRepo[mainKey]) {
              this.activeWorktreeByMainRepo[mainKey] = info.path
            }
          }
        } catch {
          // Drop missing or inaccessible folders silently on restore
        }
      }
      this.mainRepoByWorktree = restoredMainByWt
      this.openRepos = validRepos
      if (validRepos.length > 0) {
        let restoredGroup = ''
        let restoredTarget = ''
        if (saved.activeRepo) {
          try {
            const activeInfo = await api.resolveWorkspaceDir(saved.activeRepo)
            if (activeInfo?.path) {
              const activeMain = activeInfo.mainRepoPath || activeInfo.path
              const matchedMain = validRepos.find((r) => pathsEqual(r, activeMain))
              if (matchedMain) {
                restoredGroup = matchedMain
                restoredTarget = activeInfo.path
              }
            }
          } catch {
            // Fall back to matching restored mapping or first open repo
          }
          if (!restoredGroup) {
            const savedKey = normalizeRepoPathKey(saved.activeRepo)
            const mappedMain = savedKey ? this.mainRepoByWorktree[savedKey] : ''
            const matchedMain = validRepos.find((r) => pathsEqual(r, mappedMain || saved.activeRepo))
            if (matchedMain) {
              restoredGroup = matchedMain
              restoredTarget = saved.activeRepo
            }
          }
        }
        if (restoredGroup && restoredTarget) {
          await this.switchWorktree(restoredGroup, restoredTarget)
        } else {
          await this.switchRepo(validRepos[0])
        }
      }
    },

    async persistState() {
      try {
        await api.saveAppState({
          openRepos: [...this.openRepos],
          activeRepo: this.activeRepoPath,
          theme: this.theme,
          defaultScanDir: this.defaultScanDir,
          uiFontSize: this.uiFontSize,
          codeFontSize: this.codeFontSize,
          leftSidebarWidth: this.leftSidebarWidth,
          rightPanelWidth: this.rightPanelWidth,
          defaultPullStrategy: this.defaultPullStrategy,
          neverCommitFiles: this.neverCommitFiles,
          activeWorktreeByMainRepo: { ...this.activeWorktreeByMainRepo },
          worktreePrefs: { ...this.worktreePrefs },
          ai: { ...this.aiConfig }
        })
      } catch {
        // Ignore non-fatal config persistence error
      }
    },

    async toggleTheme() {
      this.theme = this.theme === 'dark' ? 'light' : 'dark'
      await this.persistState()
    },

    async setTheme(theme: 'dark' | 'light') {
      if (this.theme === theme) return
      this.theme = theme
      await this.persistState()
    },

    async setDefaultScanDir(dir: string) {
      if (!dir || dir === this.defaultScanDir) return
      this.defaultScanDir = dir
      await this.persistState()
    },

    async setDefaultPullStrategy(strategy: PullStrategy) {
      if (this.defaultPullStrategy === strategy) return
      this.defaultPullStrategy = strategy
      await this.persistState()
    },

    async updateAIConfig(partial: Partial<AIConfig>) {
      this.aiConfig = { ...this.aiConfig, ...partial }
      await this.persistState()
    },

    setUIFontSize(size: number) {
      const clamped = Math.min(18, Math.max(12, Math.round(size)))
      if (clamped === this.uiFontSize) return
      this.uiFontSize = clamped
      void this.persistState()
    },

    setCodeFontSize(size: number) {
      const clamped = Math.min(18, Math.max(10, Math.round(size)))
      if (clamped === this.codeFontSize) return
      this.codeFontSize = clamped
      void this.persistState()
    },

    resetFontSizes() {
      this.uiFontSize = 14
      this.codeFontSize = 12
      void this.persistState()
    },

    setLeftSidebarWidth(width: number, persist = false) {
      this.leftSidebarWidth = Math.min(480, Math.max(180, Math.round(width)))
      if (persist) void this.persistState()
    },

    setRightPanelWidth(width: number, persist = false) {
      this.rightPanelWidth = Math.min(620, Math.max(260, Math.round(width)))
      if (persist) void this.persistState()
    },

    async addNeverCommitFile(filePath: string) {
      const repoPath = this.activeRepoPath
      if (!repoPath || !filePath) return
      const cur = this.neverCommitFiles[repoPath] ? [...this.neverCommitFiles[repoPath]] : []
      if (!cur.includes(filePath)) {
        cur.push(filePath)
        this.neverCommitFiles = { ...this.neverCommitFiles, [repoPath]: cur }
        await this.persistState()
      }
      // Automatically pull the file out of staging if it was staged so it can never be committed accidentally
      const change = this.activeSnapshot?.changes.find((c) => c.path === filePath)
      if (change?.staged) {
        await this.runGitOp((r) => api.unstageFiles(r, [filePath]))
      } else {
        this.showNotice({ type: 'info', message: `已加入「永不提交文件」：${filePath}` })
      }
    },

    async removeNeverCommitFile(filePath: string) {
      const repoPath = this.activeRepoPath
      if (!repoPath || !filePath) return
      const cur = this.neverCommitFiles[repoPath] || []
      const next = cur.filter((p) => p !== filePath)
      this.neverCommitFiles = { ...this.neverCommitFiles, [repoPath]: next }
      await this.persistState()
      this.showNotice({ type: 'info', message: `已移出「永不提交文件」：${filePath}` })
    },

    async clearNeverCommitFiles() {
      const repoPath = this.activeRepoPath
      if (!repoPath) return
      this.neverCommitFiles = { ...this.neverCommitFiles, [repoPath]: [] }
      await this.persistState()
      this.showNotice({ type: 'info', message: '已清空当前仓库的「永不提交文件」列表' })
    },

    syncWorktreesFromSnapshot(snap: RepoSnapshot) {
      if (!snap || !snap.repoPath) return
      const repoKey = normalizeRepoPathKey(snap.repoPath)
      const inferredFromList = Array.isArray(snap.worktrees) ? snap.worktrees.find((wt) => wt.isMain)?.path : ''
      const existingMain = repoKey ? this.mainRepoByWorktree[repoKey] : ''
      const mainPath = snap.mainRepoPath || inferredFromList || existingMain || snap.repoPath
      const mainKey = normalizeRepoPathKey(mainPath)
      if (!mainKey) return
      this.mainRepoByWorktree[mainKey] = mainPath
      if (repoKey) {
        this.mainRepoByWorktree[repoKey] = mainPath
      }
      if (!Array.isArray(snap.worktrees)) return
      if (snap.worktrees.length > 0) {
        this.repoWorktrees[mainKey] = snap.worktrees.map((wt) => ({ ...wt }))
        const nextKeys = new Set<string>([mainKey])
        if (repoKey) nextKeys.add(repoKey)
        for (const wt of snap.worktrees) {
          const wtKey = normalizeRepoPathKey(wt.path)
          if (wtKey) {
            nextKeys.add(wtKey)
            this.mainRepoByWorktree[wtKey] = mainPath
          }
        }
        for (const [k, m] of Object.entries(this.mainRepoByWorktree)) {
          if (pathsEqual(m, mainPath) && !nextKeys.has(k)) {
            delete this.mainRepoByWorktree[k]
          }
        }
      } else if (snap.notGitRepo) {
        delete this.repoWorktrees[mainKey]
      }
    },

    async refreshWorktrees(repoPath?: string): Promise<WorktreeInfo[]> {
      const targetPath = repoPath ?? this.activeRepoPath
      if (!targetPath) return []
      if (this.repoTabs[targetPath]?.snapshot?.notGitRepo) return []
      const mainPath = this.mainRepoPathFor(targetPath)
      if (!mainPath) return []
      try {
        const list = await api.listWorktrees(mainPath)
        if (!Array.isArray(list) || list.length === 0) {
          return this.worktreesForMainRepo(mainPath)
        }
        const resolvedMain = list.find((wt) => wt.isMain)?.path || mainPath
        if (!this.openRepos.some((p) => pathsEqual(p, resolvedMain) || pathsEqual(p, mainPath))) {
          return []
        }
        const mainKey = normalizeRepoPathKey(resolvedMain)
        this.repoWorktrees[mainKey] = list.map((wt) => ({ ...wt }))
        const nextKeys = new Set<string>([mainKey])
        this.mainRepoByWorktree[mainKey] = resolvedMain
        for (const wt of list) {
          const wtKey = normalizeRepoPathKey(wt.path)
          if (wtKey) {
            nextKeys.add(wtKey)
            this.mainRepoByWorktree[wtKey] = resolvedMain
          }
        }
        for (const [k, m] of Object.entries(this.mainRepoByWorktree)) {
          if (pathsEqual(m, resolvedMain) && !nextKeys.has(k)) {
            delete this.mainRepoByWorktree[k]
          }
        }
        return this.repoWorktrees[mainKey]
      } catch {
        return this.worktreesForMainRepo(mainPath)
      }
    },

    async setWorktreePrefs(partial: Partial<WorktreePrefs>) {
      this.worktreePrefs = {
        ...this.worktreePrefs,
        ...partial
      }
      await this.persistState()
    },

    async inheritNeverCommitFiles(mainRepoPath: string, targetPath: string) {
      if (!mainRepoPath || !targetPath || pathsEqual(mainRepoPath, targetPath)) return
      const sourceKey =
        mainRepoPath in this.neverCommitFiles
          ? mainRepoPath
          : Object.keys(this.neverCommitFiles).find((k) => pathsEqual(k, mainRepoPath))
      if (!sourceKey) return
      const sourceList = this.neverCommitFiles[sourceKey] || []
      if (sourceList.length === 0) return
      const targetList = this.neverCommitFiles[targetPath] || []
      const merged = Array.from(new Set([...targetList, ...sourceList]))
      this.neverCommitFiles = { ...this.neverCommitFiles, [targetPath]: merged }
      await this.persistState()
    },

    async switchWorktree(mainRepoPath: string, targetPath: string) {
      if (!targetPath) return
      const effectiveMain = mainRepoPath || this.mainRepoPathFor(targetPath) || targetPath
      const mainKey = normalizeRepoPathKey(effectiveMain)
      const targetKey = normalizeRepoPathKey(targetPath)
      if (!this.repoTabs[targetPath]) {
        this.repoTabs[targetPath] = createEmptyTabState(targetPath)
      }
      if (mainKey) {
        this.mainRepoByWorktree[mainKey] = effectiveMain
        this.activeWorktreeByMainRepo[mainKey] = targetPath
      }
      if (targetKey) {
        this.mainRepoByWorktree[targetKey] = effectiveMain
      }
      const t0 = typeof performance !== 'undefined' ? performance.now() : Date.now()
      this.activeRepoPath = targetPath
      const tab = this.repoTabs[targetPath]
      const dt = (typeof performance !== 'undefined' ? performance.now() : Date.now()) - t0
      tab.lastSwitchMs = Math.max(0.2, Number(dt.toFixed(1)))

      if (tab.activeView === 'code') {
        this.leftTab = 'files'
      } else if (tab.activeView === 'git') {
        this.leftTab = 'git'
      }

      void this.persistState()
      await this.refreshRepo(targetPath, Boolean(tab.snapshot))
    },

    async handleWorktreeRemoved(mainRepoPath: string, targetPath: string) {
      if (!targetPath) return
      const effectiveMain = mainRepoPath || this.mainRepoPathFor(targetPath)
      const mainKey = normalizeRepoPathKey(effectiveMain)
      const targetKey = normalizeRepoPathKey(targetPath)
      const wasActive = pathsEqual(this.activeRepoPath, targetPath)

      for (const tabKey of Object.keys(this.repoTabs)) {
        if (pathsEqual(tabKey, targetPath)) {
          delete this.repoTabs[tabKey]
        }
      }
      if (targetKey && !pathsEqual(targetPath, effectiveMain)) {
        delete this.mainRepoByWorktree[targetKey]
      }
      if (mainKey && this.repoWorktrees[mainKey]) {
        this.repoWorktrees[mainKey] = this.repoWorktrees[mainKey].filter((wt) => !pathsEqual(wt.path, targetPath))
      }
      if (mainKey && this.activeWorktreeByMainRepo[mainKey] && pathsEqual(this.activeWorktreeByMainRepo[mainKey], targetPath)) {
        delete this.activeWorktreeByMainRepo[mainKey]
      }

      if (wasActive && effectiveMain) {
        await this.switchWorktree(effectiveMain, effectiveMain)
      } else {
        await this.persistState()
      }
      if (effectiveMain) {
        await this.refreshWorktrees(effectiveMain)
      }
    },

    async openRepo(rawPath: string) {
      const cleaned = rawPath.trim().replace(/[/\\]+$/, '') || rawPath.trim()
      if (!cleaned) return
      try {
        const info = await api.resolveWorkspaceDir(cleaned)
        const target = info.path
        const groupKey = info.mainRepoPath || target
        const isLinked = !pathsEqual(groupKey, target)
        const existingGroup = this.openRepos.find((p) => pathsEqual(p, groupKey))
        const canonicalGroup = existingGroup || groupKey
        const existed = Boolean(this.repoTabs[canonicalGroup])
        if (!existingGroup) {
          this.openRepos.push(canonicalGroup)
        }
        if (!existed) {
          this.repoTabs[canonicalGroup] = createEmptyTabState(canonicalGroup)
        }
        if (!info.isGitRepo && !existed) {
          const tab = this.repoTabs[canonicalGroup]
          tab.activeView = 'code'
          tab.lastNonTerminalView = 'code'
          this.leftTab = 'files'
          this.leftCollapsed = false
        }
        if (isLinked) {
          const mainKey = normalizeRepoPathKey(canonicalGroup)
          const targetKey = normalizeRepoPathKey(target)
          if (mainKey) this.mainRepoByWorktree[mainKey] = canonicalGroup
          if (targetKey) this.mainRepoByWorktree[targetKey] = canonicalGroup
          await this.switchWorktree(canonicalGroup, target)
        } else {
          await this.switchRepo(canonicalGroup)
        }
        await this.persistState()
      } catch (err) {
        this.showNotice({
          type: 'error',
          message: `打开目录失败：${err instanceof Error ? err.message : String(err)}`
        })
      }
    },

    async initCurrentRepo() {
      const tab = this.activeTab
      if (!tab || this.busyOp) return
      this.busyOp = true
      try {
        const res = await api.initRepository(tab.repoPath)
        await this.refreshRepo(tab.repoPath, true, { syncFiles: true })
        if (res.success) {
          this.showNotice({ type: 'success', message: res.message || '已初始化 Git 仓库' })
        } else {
          this.showNotice({
            type: 'error',
            message: res.message || '初始化 Git 仓库失败',
            rawDetail: res.stderr || res.stdout
          })
        }
      } catch (err) {
        this.showNotice({
          type: 'error',
          message: `初始化 Git 仓库失败：${err instanceof Error ? err.message : String(err)}`
        })
      } finally {
        this.busyOp = false
      }
    },

    async switchRepo(repoPath: string) {
      if (!repoPath) return
      const mappedMain = this.mainRepoPathFor(repoPath)
      if (mappedMain && !pathsEqual(mappedMain, repoPath)) {
        await this.switchWorktree(mappedMain, repoPath)
        return
      }
      const mainKey = normalizeRepoPathKey(repoPath)
      const remembered = mainKey ? this.activeWorktreeByMainRepo[mainKey] : ''
      if (remembered && !pathsEqual(remembered, repoPath)) {
        let known = mainKey ? this.repoWorktrees[mainKey] : undefined
        const remKey = normalizeRepoPathKey(remembered)
        const preConfirmed = Boolean(
          (remKey && this.mainRepoByWorktree[remKey] && pathsEqual(this.mainRepoByWorktree[remKey], repoPath)) ||
            this.repoTabs[remembered]
        )
        if ((!known || known.length === 0) && !preConfirmed) {
          try {
            known = await this.refreshWorktrees(repoPath)
          } catch {
            known = undefined
          }
        }
        const matchedWt =
          known && known.length > 0 ? known.find((wt) => pathsEqual(wt.path, remembered) && !wt.isPrunable) : undefined
        const isValid = known && known.length > 0 ? Boolean(matchedWt) : preConfirmed
        if (isValid) {
          await this.switchWorktree(repoPath, matchedWt?.path || remembered)
          return
        }
        if (mainKey) {
          this.activeWorktreeByMainRepo[mainKey] = repoPath
        }
      }

      if (!this.repoTabs[repoPath]) {
        this.repoTabs[repoPath] = createEmptyTabState(repoPath)
      }
      const t0 = typeof performance !== 'undefined' ? performance.now() : Date.now()
      this.activeRepoPath = repoPath
      const tab = this.repoTabs[repoPath]
      const dt = (typeof performance !== 'undefined' ? performance.now() : Date.now()) - t0
      tab.lastSwitchMs = Math.max(0.2, Number(dt.toFixed(1)))

      if (tab.activeView === 'code') {
        this.leftTab = 'files'
      } else if (tab.activeView === 'git') {
        this.leftTab = 'git'
      }

      void this.persistState()
      await this.refreshRepo(repoPath, Boolean(tab.snapshot))
    },

    async closeRepoGroup(mainRepoPath: string) {
      const idx = this.openRepos.findIndex((p) => pathsEqual(p, mainRepoPath))
      if (idx < 0) return
      const canonicalMain = this.openRepos[idx]
      const mainKey = normalizeRepoPathKey(canonicalMain)
      const groupPaths = this.groupWorktreePaths(canonicalMain)
      const groupKeys = new Set(groupPaths.map((p) => normalizeRepoPathKey(p)).filter(Boolean))
      const wasActiveInGroup = groupKeys.has(normalizeRepoPathKey(this.activeRepoPath))

      this.openRepos.splice(idx, 1)
      for (const tabKey of Object.keys(this.repoTabs)) {
        if (groupKeys.has(normalizeRepoPathKey(tabKey))) {
          delete this.repoTabs[tabKey]
        }
      }
      if (mainKey) {
        delete this.repoWorktrees[mainKey]
        delete this.activeWorktreeByMainRepo[mainKey]
      }
      for (const [k, m] of Object.entries(this.mainRepoByWorktree)) {
        if (groupKeys.has(k) || pathsEqual(m, canonicalMain)) {
          delete this.mainRepoByWorktree[k]
        }
      }

      if (wasActiveInGroup) {
        const nextMain = this.openRepos[Math.max(0, idx - 1)] || ''
        if (nextMain) {
          await this.switchRepo(nextMain)
        } else {
          this.activeRepoPath = ''
        }
      }
      await this.persistState()
    },

    async closeRepo(repoPath: string) {
      const mainPath = this.mainRepoPathFor(repoPath) || repoPath
      await this.closeRepoGroup(mainPath)
    },

    setActiveView(view: WorkspaceView) {
      const tab = this.activeTab
      if (!tab) return
      const prevView = tab.activeView
      if (tab.activeView !== 'terminal') {
        tab.lastNonTerminalView = tab.activeView
      }
      if (tab.activeView !== 'tools') {
        tab.lastNonToolsView = tab.activeView
      }
      tab.activeView = view
      if (view === 'git') {
        this.leftTab = 'git'
      } else if (view === 'code') {
        this.leftTab = 'files'
      }
      if (prevView === 'terminal' && view !== 'terminal') {
        if (view === 'code') {
          this.bumpFileTree()
          void this.syncOpenCodeFilesFromDisk(tab)
          void this.refreshRepo(tab.repoPath, true)
        } else {
          void this.refreshRepo(tab.repoPath, true, { syncFiles: true })
        }
      }
    },

    toggleTerminalView() {
      const tab = this.activeTab
      if (!tab) return
      if (tab.activeView === 'terminal') {
        this.setActiveView(tab.lastNonTerminalView || 'git')
      } else {
        this.setActiveView('terminal')
      }
    },

    toggleToolsView() {
      const tab = this.activeTab
      if (!tab) return
      if (tab.activeView === 'tools') {
        this.setActiveView(tab.lastNonToolsView || 'git')
      } else {
        this.setActiveView('tools')
      }
    },

    openConflictResolver(filePath?: string) {
      const tab = this.activeTab
      if (!tab) return
      tab.activeView = 'conflict'
      tab.lastNonTerminalView = 'conflict'
      const conflicts = tab.snapshot?.state.conflictFiles || []
      if (filePath) {
        tab.activeConflictFile = filePath
      } else if (!tab.activeConflictFile || !conflicts.includes(tab.activeConflictFile)) {
        tab.activeConflictFile = conflicts[0] || null
      }
    },

    async syncOpenCodeFilesFromDisk(tab: RepoTabState) {
      const candidates = tab.openCodeFiles.filter((fp) => !isExternalFileKey(fp) && !(fp in tab.dirtyFiles))
      if (candidates.length === 0) return
      const missingFiles: string[] = []
      await Promise.all(
        candidates.map(async (fp) => {
          try {
            const next = await api.readTextFile(tab.repoPath, fp)
            const prev = tab.loadedFiles[fp]
            if (
              !prev ||
              prev.content !== next.content ||
              prev.size !== next.size ||
              prev.tooLarge !== next.tooLarge ||
              prev.isBinary !== next.isBinary ||
              prev.dataUrl !== next.dataUrl
            ) {
              tab.loadedFiles[fp] = next
            }
          } catch (err) {
            const msg = err instanceof Error ? err.message : String(err)
            if (/no such file|cannot find the (file|path)|not exist|enoent|不存在|目标是目录/i.test(msg)) {
              missingFiles.push(fp)
            }
          }
        })
      )
      if (missingFiles.length > 0) {
        const missingSet = new Set(missingFiles)
        const prevActive = tab.activeCodeFile
        const prevIdx = prevActive ? tab.openCodeFiles.indexOf(prevActive) : -1
        tab.openCodeFiles = tab.openCodeFiles.filter((fp) => !missingSet.has(fp))
        for (const fp of missingFiles) {
          delete tab.loadedFiles[fp]
        }
        if (prevActive && missingSet.has(prevActive)) {
          if (tab.openCodeFiles.length === 0) {
            tab.activeCodeFile = null
          } else {
            const nextIdx = prevIdx >= 0 ? Math.min(prevIdx, tab.openCodeFiles.length - 1) : tab.openCodeFiles.length - 1
            tab.activeCodeFile = tab.openCodeFiles[Math.max(0, nextIdx)] || null
          }
        }
      }
    },

    async refreshRepo(repoPath?: string, silent = false, options?: { syncFiles?: boolean }) {
      const targetPath = repoPath ?? this.activeRepoPath
      const tab = this.repoTabs[targetPath]
      if (!tab) return
      if (!silent) tab.loading = true
      tab.error = ''
      try {
        const snap = await api.getRepoSnapshot(targetPath, {
          refs: tab.filteredRefs,
          authors: tab.filteredAuthors,
          query: tab.searchQuery,
          limit: 150,
          skip: 0
        })
        if (this.repoTabs[targetPath] !== tab) return
        const hadSnap = Boolean(tab.snapshot)
        tab.snapshot = snap
        tab.repoName = snap.repoName || tab.repoName
        this.syncWorktreesFromSnapshot(snap)
        if (snap.notGitRepo) {
          if (!hadSnap) {
            tab.activeView = 'code'
            tab.lastNonTerminalView = 'code'
            if (targetPath === this.activeRepoPath) {
              this.leftTab = 'files'
              this.leftCollapsed = false
            }
          }
          if (options?.syncFiles) {
            if (targetPath === this.activeRepoPath) {
              this.bumpFileTree()
            }
            await this.syncOpenCodeFilesFromDisk(tab)
          }
          return
        }
        if (tab.selectedNode.kind === 'commit') {
          const stillExists = snap.graph.commits.some(
            (c) => c.hash === (tab.selectedNode as { kind: 'commit'; hash: string }).hash
          )
          if (!stillExists) {
            tab.selectedNode = { kind: 'wip' }
            tab.selectedCommitFiles = []
          }
        } else if (tab.selectedNode.kind === 'stash') {
          const ref = tab.selectedNode.ref
          const stillExists = snap.stashes.some((s) => s.ref === ref)
          if (!stillExists) {
            tab.selectedNode = { kind: 'wip' }
            tab.selectedStashFiles = []
            if (tab.openedDiffMode === 'stash') {
              tab.openedFile = null
              tab.diffResult = null
            }
          } else {
            try {
              const stashFiles = await api.getStashFiles(tab.repoPath, ref)
              if (this.repoTabs[targetPath] !== tab) return
              tab.selectedStashFiles = stashFiles
            } catch {
              if (this.repoTabs[targetPath] !== tab) return
              tab.selectedStashFiles = []
            }
          }
        }
        if (tab.activeView === 'git' && tab.openedFile && tab.fileViewTab === 'diff' && !tab.fileEditing) {
          await this.reloadCurrentDiff(tab)
          if (this.repoTabs[targetPath] !== tab) return
        }
        if (options?.syncFiles) {
          if (targetPath === this.activeRepoPath) {
            this.bumpFileTree()
          }
          await this.syncOpenCodeFilesFromDisk(tab)
        }
      } catch (err) {
        if (this.repoTabs[targetPath] !== tab) return
        tab.error = err instanceof Error ? err.message : String(err)
      } finally {
        if (this.repoTabs[targetPath] === tab) {
          tab.loading = false
        }
      }
    },

    async reloadGraphOnly(tab: RepoTabState) {
      if (tab.snapshot?.notGitRepo) return
      const page = await api.getCommitGraphPage(tab.repoPath, {
        refs: tab.filteredRefs,
        authors: tab.filteredAuthors,
        query: tab.searchQuery,
        limit: 150,
        skip: 0
      })
      if (tab.snapshot) {
        tab.snapshot.graph = page
      }
    },

    async loadMoreCommits() {
      const tab = this.activeTab
      if (!tab || !tab.snapshot || tab.snapshot.notGitRepo || !tab.snapshot.graph.hasMore || tab.loadingMore) return
      tab.loadingMore = true
      try {
        const nextPage = await api.getCommitGraphPage(tab.repoPath, {
          refs: tab.filteredRefs,
          authors: tab.filteredAuthors,
          query: tab.searchQuery,
          limit: 150,
          skip: tab.snapshot.graph.commits.length
        })
        tab.snapshot.graph.commits.push(...nextPage.commits)
        tab.snapshot.graph.hasMore = nextPage.hasMore
      } finally {
        tab.loadingMore = false
      }
    },

    async toggleBranchFilter(fullRef: string) {
      const tab = this.activeTab
      if (!tab) return
      const idx = tab.filteredRefs.indexOf(fullRef)
      if (idx >= 0) {
        tab.filteredRefs.splice(idx, 1)
      } else {
        tab.filteredRefs.push(fullRef)
      }
      await this.reloadGraphOnly(tab)
    },

    async clearBranchFilter() {
      const tab = this.activeTab
      if (!tab || tab.filteredRefs.length === 0) return
      tab.filteredRefs = []
      await this.reloadGraphOnly(tab)
    },

    async toggleAuthorFilter(author: string) {
      const tab = this.activeTab
      if (!tab) return
      const idx = tab.filteredAuthors.indexOf(author)
      if (idx >= 0) {
        tab.filteredAuthors.splice(idx, 1)
      } else {
        tab.filteredAuthors.push(author)
      }
      await this.reloadGraphOnly(tab)
    },

    async clearAuthorFilter() {
      const tab = this.activeTab
      if (!tab || tab.filteredAuthors.length === 0) return
      tab.filteredAuthors = []
      await this.reloadGraphOnly(tab)
    },

    async clearAllGraphFilters() {
      const tab = this.activeTab
      if (!tab) return
      tab.searchQuery = ''
      tab.filteredRefs = []
      tab.filteredAuthors = []
      await this.reloadGraphOnly(tab)
    },

    async setSearchQuery(query: string) {
      const tab = this.activeTab
      if (!tab) return
      tab.searchQuery = query
      await this.reloadGraphOnly(tab)
    },

    async selectWipNode() {
      const tab = this.activeTab
      if (!tab) return
      tab.selectedNode = { kind: 'wip' }
      tab.selectedCommitFiles = []
      tab.selectedStashFiles = []
      if (tab.openedDiffMode === 'stash') {
        tab.openedFile = null
        tab.diffResult = null
      }
    },

    async selectCommitNode(hash: string) {
      const tab = this.activeTab
      if (!tab) return
      tab.selectedNode = { kind: 'commit', hash }
      tab.selectedStashFiles = []
      if (tab.openedDiffMode === 'stash') {
        tab.openedFile = null
        tab.diffResult = null
      }
      try {
        tab.selectedCommitFiles = await api.getCommitFiles(tab.repoPath, hash)
      } catch {
        tab.selectedCommitFiles = []
      }
    },

    async selectStashNode(ref: string) {
      const tab = this.activeTab
      if (!tab) return
      tab.activeView = 'git'
      tab.lastNonTerminalView = 'git'
      this.leftTab = 'git'
      this.rightVisible = true
      tab.selectedNode = { kind: 'stash', ref }
      tab.selectedCommitFiles = []
      try {
        const files = await api.getStashFiles(tab.repoPath, ref)
        tab.selectedStashFiles = files
        if (files.length > 0) {
          await this.openDiffView(files[0].path, 'stash', ref)
        } else if (tab.openedDiffMode === 'stash') {
          tab.openedFile = null
          tab.diffResult = null
        }
      } catch {
        tab.selectedStashFiles = []
        if (tab.openedDiffMode === 'stash') {
          tab.openedFile = null
          tab.diffResult = null
        }
      }
    },

    async openDiffView(filePath: string, mode: 'unstaged' | 'staged' | 'commit' | 'stash', commitHash = '') {
      const tab = this.activeTab
      if (!tab) return
      tab.activeView = 'git'
      tab.lastNonTerminalView = 'git'
      this.leftTab = 'git'
      tab.openedFile = filePath
      tab.openedDiffMode = mode
      tab.openedDiffCommitHash = commitHash
      tab.fileViewTab = 'diff'
      tab.fileEditing = false
      await this.reloadCurrentDiff(tab)
    },

    async reloadCurrentDiff(tab: RepoTabState) {
      if (!tab.openedFile) return
      try {
        const contextLines = tab.diffFullContext ? 999999 : 3
        let res = await api.getDiff(
          tab.repoPath,
          tab.openedFile,
          tab.openedDiffMode,
          tab.openedDiffCommitHash,
          contextLines
        )
        // If full-file context exceeds the 2MB diff limit, gracefully fall back to compact 3-line context.
        if (tab.diffFullContext && res?.tooLarge) {
          res = await api.getDiff(
            tab.repoPath,
            tab.openedFile,
            tab.openedDiffMode,
            tab.openedDiffCommitHash,
            3
          )
        }
        tab.diffResult = res
      } catch {
        tab.diffResult = null
      }
    },

    async setDiffFullContext(full: boolean) {
      const tab = this.activeTab
      if (!tab) return
      if (tab.diffFullContext === full) return
      tab.diffFullContext = full
      if (tab.openedFile) {
        await this.reloadCurrentDiff(tab)
      }
    },

    async openCodeTab(filePath: string, opts?: { preserveTreeFocus?: boolean }) {
      const tab = this.activeTab
      if (!tab) return
      try {
        if (!(filePath in tab.dirtyFiles)) {
          const res = await api.readTextFile(tab.repoPath, filePath)
          tab.loadedFiles[filePath] = res
        }
        if (!tab.openCodeFiles.includes(filePath)) {
          tab.openCodeFiles.push(filePath)
        }
        tab.activeCodeFile = filePath
        tab.activeView = 'code'
        tab.lastNonTerminalView = 'code'
        if (!opts?.preserveTreeFocus) {
          tab.lastPathSource = 'editor'
        }
        this.leftTab = 'files'
      } catch (err) {
        this.showNotice({
          type: 'error',
          message: `打开文件失败：${err instanceof Error ? err.message : String(err)}`
        })
      }
    },

    selectCodeTab(filePath: string) {
      const tab = this.activeTab
      if (!tab || !tab.openCodeFiles.includes(filePath)) return
      tab.activeCodeFile = filePath
      tab.activeView = 'code'
      tab.lastNonTerminalView = 'code'
      tab.lastPathSource = 'editor'
      if (!(filePath in tab.loadedFiles) && !(filePath in tab.dirtyFiles) && !isExternalFileKey(filePath)) {
        void this.openCodeTab(filePath)
      }
    },

    selectTreePath(relPath: string | null) {
      const tab = this.activeTab
      if (!tab) return
      tab.selectedTreePath = relPath
      tab.selectedTreePaths = relPath ? [relPath] : []
      tab.treeSelectionAnchor = relPath || null
      tab.lastPathSource = 'tree'
    },

    setTreeSelection(paths: string[], focusedPath: string | null, anchorPath?: string | null) {
      const tab = this.activeTab
      if (!tab) return
      const unique: string[] = []
      const seen = new Set<string>()
      for (const p of paths) {
        if (!p || seen.has(p)) continue
        seen.add(p)
        unique.push(p)
      }
      tab.selectedTreePaths = unique
      tab.selectedTreePath = focusedPath !== null ? focusedPath : unique[unique.length - 1] ?? null
      tab.treeSelectionAnchor = anchorPath !== undefined ? anchorPath : tab.selectedTreePath || null
      tab.lastPathSource = 'tree'
    },

    markEditorPathFocus() {
      const tab = this.activeTab
      if (!tab) return
      tab.lastPathSource = 'editor'
    },

    resolveCopyRelativePath(): string | null {
      const tab = this.activeTab
      if (!tab) return null
      if (tab.activeView === 'conflict' && tab.activeConflictFile) {
        return tab.activeConflictFile
      }
      if (tab.activeView === 'git') {
        if (tab.openedFile) return tab.openedFile
        if (tab.selectedTreePath) return tab.selectedTreePath
        return null
      }
      if (tab.lastPathSource === 'tree' && tab.selectedTreePath) {
        return tab.selectedTreePath
      }
      if (tab.activeCodeFile) {
        return isExternalFileKey(tab.activeCodeFile) ? getExternalFilePath(tab.activeCodeFile) : tab.activeCodeFile
      }
      if (tab.selectedTreePath) {
        return tab.selectedTreePath
      }
      if (tab.openedFile) {
        return tab.openedFile
      }
      return null
    },

    locateFileInTree(relPath?: string): boolean {
      const tab = this.activeTab
      if (!tab) return false
      const rawTarget =
        relPath ??
        (tab.activeView === 'code'
          ? tab.activeCodeFile
          : tab.activeView === 'git'
            ? tab.openedFile
            : tab.activeView === 'conflict'
              ? tab.activeConflictFile
              : tab.activeCodeFile || tab.openedFile)
      if (!rawTarget) {
        this.showNotice({ type: 'info', message: '当前没有已打开的工程文件可定位' })
        return false
      }
      if (isExternalFileKey(rawTarget)) {
        this.showNotice({ type: 'info', message: '外部预览文件不属于当前工程目录，无法在项目树中定位' })
        return false
      }
      const normalized = rawTarget.replace(/\\/g, '/').replace(/^\/+/, '')
      if (!normalized) return false
      if (tab.activeView === 'terminal' || tab.activeView === 'tools' || tab.activeView === 'conflict') {
        tab.activeView = 'code'
        tab.lastNonTerminalView = 'code'
      }
      this.leftCollapsed = false
      this.leftTab = 'files'
      if (normalized.split('/').some((seg) => seg.startsWith('.'))) {
        tab.showHiddenFiles = true
      }
      tab.selectedTreePath = normalized
      tab.selectedTreePaths = [normalized]
      tab.treeSelectionAnchor = normalized
      tab.lastPathSource = 'tree'
      this.pendingTreeLocate = {
        repoPath: tab.repoPath,
        relPath: normalized,
        token: nextTreeLocateToken++
      }
      return true
    },

    clearPendingTreeLocate(token: number) {
      if (this.pendingTreeLocate && this.pendingTreeLocate.token === token) {
        this.pendingTreeLocate = null
      }
    },

    async openCodeTabAt(
      filePath: string,
      line: number,
      col = 1,
      endCol?: number,
      fromLoc?: CodeLocation
    ) {
      const tab = this.activeTab
      if (!tab || !filePath) return

      if (fromLoc && fromLoc.filePath) {
        const prevTop = tab.codeNavBack[tab.codeNavBack.length - 1]
        const sameAsTop =
          prevTop &&
          prevTop.filePath === fromLoc.filePath &&
          prevTop.line === fromLoc.line &&
          prevTop.col === fromLoc.col
        if (!sameAsTop) {
          tab.codeNavBack.push({ ...fromLoc })
          if (tab.codeNavBack.length > MAX_CODE_NAV_HISTORY) {
            tab.codeNavBack.shift()
          }
        }
        tab.codeNavForward = []
      }

      if (isExternalFileKey(filePath)) {
        if (tab.openCodeFiles.includes(filePath)) {
          this.selectCodeTab(filePath)
        } else {
          return
        }
      } else if (tab.activeCodeFile === filePath && tab.activeView === 'code' && tab.loadedFiles[filePath]) {
        // Same already-loaded file: no need to re-read from disk
      } else {
        await this.openCodeTab(filePath)
      }

      tab.pendingCodeJump = {
        filePath,
        line: Math.max(1, line),
        col: Math.max(1, col),
        endCol,
        token: nextCodeJumpToken++
      }
    },

    async navigateCodeBack(currentLoc?: CodeLocation) {
      const tab = this.activeTab
      if (!tab || tab.codeNavBack.length === 0) return
      const target = tab.codeNavBack.pop()!
      if (currentLoc && currentLoc.filePath) {
        tab.codeNavForward.push({ ...currentLoc })
        if (tab.codeNavForward.length > MAX_CODE_NAV_HISTORY) {
          tab.codeNavForward.shift()
        }
      }
      if (isExternalFileKey(target.filePath)) {
        if (tab.openCodeFiles.includes(target.filePath)) {
          this.selectCodeTab(target.filePath)
        }
      } else if (!(tab.activeCodeFile === target.filePath && tab.activeView === 'code' && tab.loadedFiles[target.filePath])) {
        await this.openCodeTab(target.filePath)
      }
      tab.pendingCodeJump = {
        filePath: target.filePath,
        line: Math.max(1, target.line),
        col: Math.max(1, target.col),
        token: nextCodeJumpToken++
      }
    },

    async navigateCodeForward(currentLoc?: CodeLocation) {
      const tab = this.activeTab
      if (!tab || tab.codeNavForward.length === 0) return
      const target = tab.codeNavForward.pop()!
      if (currentLoc && currentLoc.filePath) {
        tab.codeNavBack.push({ ...currentLoc })
        if (tab.codeNavBack.length > MAX_CODE_NAV_HISTORY) {
          tab.codeNavBack.shift()
        }
      }
      if (isExternalFileKey(target.filePath)) {
        if (tab.openCodeFiles.includes(target.filePath)) {
          this.selectCodeTab(target.filePath)
        }
      } else if (!(tab.activeCodeFile === target.filePath && tab.activeView === 'code' && tab.loadedFiles[target.filePath])) {
        await this.openCodeTab(target.filePath)
      }
      tab.pendingCodeJump = {
        filePath: target.filePath,
        line: Math.max(1, target.line),
        col: Math.max(1, target.col),
        token: nextCodeJumpToken++
      }
    },

    clearPendingCodeJump(token: number) {
      const tab = this.activeTab
      if (!tab || !tab.pendingCodeJump) return
      if (tab.pendingCodeJump.token === token) {
        tab.pendingCodeJump = null
      }
    },

    closeCodeTab(filePath: string) {
      const tab = this.activeTab
      if (!tab) return
      const idx = tab.openCodeFiles.indexOf(filePath)
      if (idx < 0) return
      tab.openCodeFiles.splice(idx, 1)
      if (tab.activeCodeFile === filePath) {
        tab.activeCodeFile = tab.openCodeFiles[Math.max(0, idx - 1)] || null
      }
    },

    closeCodeTabs(shouldClose: (filePath: string, index: number) => boolean) {
      const tab = this.activeTab
      if (!tab || tab.openCodeFiles.length === 0) return
      const prevActive = tab.activeCodeFile
      const prevIdx = prevActive ? tab.openCodeFiles.indexOf(prevActive) : -1
      const remaining = tab.openCodeFiles.filter((fp, idx) => !shouldClose(fp, idx))
      tab.openCodeFiles = remaining
      if (!prevActive || !remaining.includes(prevActive)) {
        if (remaining.length === 0) {
          tab.activeCodeFile = null
        } else {
          const nextIdx = prevIdx >= 0 ? Math.min(prevIdx, remaining.length - 1) : remaining.length - 1
          tab.activeCodeFile = remaining[Math.max(0, nextIdx)] || null
        }
      }
    },

    bumpFileTree() {
      this.fileTreeRevision++
    },

    setFileClipboard(payload: FileClipboardState | null) {
      if (!payload || payload.entries.length === 0) {
        this.fileClipboard = null
        return
      }
      this.fileClipboard = payload
    },

    async openExternalFile(absPath: string) {
      const tab = this.activeTab
      if (!tab || !absPath.trim()) return
      const insideRel = resolveRepoRelativeIfInside(tab.repoPath, absPath)
      if (insideRel) {
        await this.openCodeTab(insideRel)
        return
      }
      try {
        const res = await api.readExternalFile(absPath)
        const key = makeExternalFileKey(absPath)
        tab.loadedFiles[key] = res
        if (!tab.openCodeFiles.includes(key)) {
          tab.openCodeFiles.push(key)
        }
        tab.activeCodeFile = key
        tab.activeView = 'code'
        tab.lastNonTerminalView = 'code'
        this.leftTab = 'files'
        this.showNotice({
          type: 'info',
          message: `已打开外部文件预览（仅只读预览，不属于当前工程）：${absPath}`
        })
      } catch (err) {
        this.showNotice({
          type: 'error',
          message: `无法预览外部文件：${err instanceof Error ? err.message : String(err)}`
        })
      }
    },

    async openExternalLocation(absPath: string, line = 1, col = 1) {
      const rawTrimmed = absPath.trim()
      if (!rawTrimmed) return
      const trimmed = rawTrimmed.replace(/[/\\]+$/, '') || rawTrimmed
      const targetLine = Math.max(1, line || 1)
      const targetCol = Math.max(1, col || 1)

      const candidates: Array<{ repoPath: string; mainRepoPath: string }> = []
      const seenCand = new Set<string>()
      for (const mp of this.openRepos) {
        for (const wp of this.groupWorktreePaths(mp)) {
          const wk = normalizeRepoPathKey(wp)
          if (!wk || seenCand.has(wk)) continue
          seenCand.add(wk)
          candidates.push({ repoPath: wp, mainRepoPath: mp })
        }
      }

      // 0. If the OS opened a directory (e.g. Finder "Open With -> GitDock" or Dock drop),
      // open it as a Git repo when inside one, or in plain folder mode otherwise.
      const isDir = await api.isDirectory(trimmed).catch(() => false)
      if (isDir) {
        let matchedRepo = ''
        let matchedMain = ''
        let matchedSubRel = ''
        for (const cand of candidates) {
          const rp = cand.repoPath
          if (pathsEqual(trimmed, rp) && rp.length > matchedRepo.length) {
            matchedRepo = rp
            matchedMain = cand.mainRepoPath
            matchedSubRel = ''
            continue
          }
          const rel = resolveRepoRelativeIfInside(rp, trimmed)
          if (rel && rp.length > matchedRepo.length) {
            matchedRepo = rp
            matchedMain = cand.mainRepoPath
            matchedSubRel = rel
          }
        }
        if (matchedRepo) {
          if (!pathsEqual(this.activeRepoPath, matchedRepo)) {
            await this.switchWorktree(matchedMain, matchedRepo)
          }
          if (matchedSubRel && !this.leftCollapsed) {
            this.locateFileInTree(matchedSubRel)
          }
          return
        }
        await this.openRepo(trimmed)
        const openedRoot = this.activeRepoPath
        if (openedRoot) {
          const rel = resolveRepoRelativeIfInside(openedRoot, trimmed)
          if (rel && !this.leftCollapsed) {
            this.locateFileInTree(rel)
          }
        }
        return
      }

      // 1. Prefer an already-open repo or linked worktree containing this file (longest prefix wins for nested repos)
      let matchedRepo = ''
      let matchedMain = ''
      let matchedRel = ''
      for (const cand of candidates) {
        const rp = cand.repoPath
        const rel = resolveRepoRelativeIfInside(rp, trimmed)
        if (rel && rp.length > matchedRepo.length) {
          matchedRepo = rp
          matchedMain = cand.mainRepoPath
          matchedRel = rel
        }
      }

      if (matchedRepo && matchedRel) {
        if (!pathsEqual(this.activeRepoPath, matchedRepo)) {
          await this.switchWorktree(matchedMain, matchedRepo)
        }
        await this.openCodeTabAt(matchedRel, targetLine, targetCol)
        if (!this.leftCollapsed) {
          this.locateFileInTree(matchedRel)
        }
        return
      }

      // 2. Otherwise check if the file belongs to a Git repository on disk and auto-open it
      const parentDir = trimmed.replace(/[/\\][^/\\]+$/, '')
      if (parentDir && parentDir !== trimmed) {
        try {
          const root = await api.validateRepoRoot(parentDir)
          const rel = root ? resolveRepoRelativeIfInside(root, trimmed) : null
          if (root && rel) {
            await this.openRepo(root)
            await this.openCodeTabAt(rel, targetLine, targetCol)
            if (!this.leftCollapsed) {
              this.locateFileInTree(rel)
            }
            return
          }
        } catch {
          // Not inside a git repo; fall through to external read-only preview
        }
      }

      // 3. Fallback: open as external preview in the active workspace and jump to line/col
      if (this.activeTab) {
        await this.openExternalFile(trimmed)
        const key = this.activeTab.activeCodeFile
        if (key) {
          this.activeTab.pendingCodeJump = {
            filePath: key,
            line: targetLine,
            col: targetCol,
            token: nextCodeJumpToken++
          }
        }
      } else {
        this.showNotice({
          type: 'info',
          message: `请先打开一个项目仓库后再预览外部文件：${trimmed}`
        })
      }
    },

    openExternalMemoryFile(name: string, meta: TextFileContent) {
      const tab = this.activeTab
      if (!tab) return
      const key = makeExternalFileKey(`[外部]/${name}`)
      tab.loadedFiles[key] = meta
      if (!tab.openCodeFiles.includes(key)) {
        tab.openCodeFiles.push(key)
      }
      tab.activeCodeFile = key
      tab.activeView = 'code'
      tab.lastNonTerminalView = 'code'
      this.leftTab = 'files'
      this.showNotice({
        type: 'info',
        message: `已打开外部文件预览（仅只读预览，不属于当前工程）：${name}`
      })
    },

    handleDeletedTreePath(relPath: string) {
      const tab = this.activeTab
      if (!tab) return
      const prefix = `${relPath}/`
      const isAffected = (p: string) => !isExternalFileKey(p) && (p === relPath || p.startsWith(prefix))
      this.closeCodeTabs((fp) => isAffected(fp))
      for (const k of Object.keys(tab.dirtyFiles)) {
        if (isAffected(k)) delete tab.dirtyFiles[k]
      }
      for (const k of Object.keys(tab.loadedFiles)) {
        if (isAffected(k)) delete tab.loadedFiles[k]
      }
      if (this.fileClipboard && this.fileClipboard.repoPath === tab.repoPath) {
        const remaining = this.fileClipboard.entries.filter((e) => !isAffected(e.relPath))
        this.fileClipboard = remaining.length > 0 ? { ...this.fileClipboard, entries: remaining } : null
      }
      tab.selectedTreePaths = tab.selectedTreePaths.filter((p) => !isAffected(p))
      if (tab.selectedTreePath && isAffected(tab.selectedTreePath)) {
        tab.selectedTreePath = tab.selectedTreePaths[tab.selectedTreePaths.length - 1] ?? null
      }
      if (tab.treeSelectionAnchor && isAffected(tab.treeSelectionAnchor)) {
        tab.treeSelectionAnchor = tab.selectedTreePath || null
      }
    },

    handleRenamedTreePath(oldRelPath: string, newRelPath: string) {
      const tab = this.activeTab
      if (!tab) return
      const prefix = `${oldRelPath}/`
      const remap = (p: string) => {
        if (isExternalFileKey(p)) return p
        if (p === oldRelPath) return newRelPath
        if (p.startsWith(prefix)) return `${newRelPath}/${p.slice(prefix.length)}`
        return p
      }
      tab.openCodeFiles = tab.openCodeFiles.map(remap)
      if (tab.activeCodeFile) {
        tab.activeCodeFile = remap(tab.activeCodeFile)
      }
      if (tab.selectedTreePaths.length > 0) {
        tab.selectedTreePaths = tab.selectedTreePaths.map(remap)
      }
      if (tab.selectedTreePath) {
        tab.selectedTreePath = remap(tab.selectedTreePath)
      }
      if (tab.treeSelectionAnchor) {
        tab.treeSelectionAnchor = remap(tab.treeSelectionAnchor)
      }
      if (this.fileClipboard && this.fileClipboard.repoPath === tab.repoPath) {
        this.fileClipboard = {
          ...this.fileClipboard,
          entries: this.fileClipboard.entries.map((e) => ({
            ...e,
            relPath: remap(e.relPath)
          }))
        }
      }
      const nextDirty: Record<string, string> = {}
      for (const [k, v] of Object.entries(tab.dirtyFiles)) {
        nextDirty[remap(k)] = v
      }
      tab.dirtyFiles = nextDirty
      const nextLoaded: Record<string, TextFileContent> = {}
      for (const [k, v] of Object.entries(tab.loadedFiles)) {
        const nk = remap(k)
        nextLoaded[nk] = nk === k ? v : { ...v, relPath: nk }
      }
      tab.loadedFiles = nextLoaded
    },

    async openFileView(filePath: string, viewTab: 'file' | 'diff' = 'file', startEditing = false) {
      if (viewTab === 'file' || startEditing) {
        await this.openCodeTab(filePath)
        return
      }
      await this.openDiffView(filePath, 'unstaged')
    },

    closeOpenedFile() {
      const tab = this.activeTab
      if (!tab) return
      tab.openedFile = null
      tab.fileEditing = false
      tab.diffResult = null
    },

    updateDirtyBuffer(filePath: string, content: string) {
      const tab = this.activeTab
      if (!tab) return
      const base = tab.loadedFiles[filePath]?.content
      if (base !== undefined && content === base) {
        delete tab.dirtyFiles[filePath]
      } else {
        tab.dirtyFiles[filePath] = content
      }
    },

    revertDirtyBuffer(filePath: string) {
      const tab = this.activeTab
      if (!tab) return
      delete tab.dirtyFiles[filePath]
    },

    async saveOpenedFile() {
      const tab = this.activeTab
      if (!tab) return
      const fp = tab.activeView === 'code' ? tab.activeCodeFile : tab.openedFile
      if (!fp || isExternalFileKey(fp) || !(fp in tab.dirtyFiles)) return
      const content = tab.dirtyFiles[fp]
      try {
        await api.writeTextFile(tab.repoPath, fp, content)
        tab.loadedFiles[fp] = {
          relPath: fp,
          content,
          size: content.length,
          tooLarge: false,
          isBinary: false
        }
        delete tab.dirtyFiles[fp]
        if (fp === '.gitignore' || fp.endsWith('/.gitignore')) {
          this.bumpFileTree()
        }
        await this.refreshRepo(tab.repoPath, true)
        this.showNotice({
          type: 'success',
          message: tab.snapshot?.notGitRepo ? `已保存 ${fp}` : `已保存 ${fp} 并同步 Git 变更`
        })
      } catch (err) {
        this.showNotice({
          type: 'error',
          message: `保存失败：${err instanceof Error ? err.message : String(err)}`
        })
      }
    },

    setCommitDraft(summary: string, desc: string, amend?: boolean) {
      const tab = this.activeTab
      if (!tab) return
      tab.commitSummary = summary
      tab.commitDesc = desc
      if (amend !== undefined) tab.amend = amend
    },

    toggleFileCommitCheck(filePath: string, isUntracked: boolean) {
      const tab = this.activeTab
      if (!tab) return
      if (isUntracked) {
        const idx = tab.checkedUntrackedFiles.indexOf(filePath)
        if (idx >= 0) tab.checkedUntrackedFiles.splice(idx, 1)
        else tab.checkedUntrackedFiles.push(filePath)
      } else {
        const idx = tab.uncheckedTrackedFiles.indexOf(filePath)
        if (idx >= 0) tab.uncheckedTrackedFiles.splice(idx, 1)
        else tab.uncheckedTrackedFiles.push(filePath)
      }
    },

    setGroupCommitCheck(paths: string[], isUntracked: boolean, checked: boolean) {
      const tab = this.activeTab
      if (!tab) return
      if (isUntracked) {
        const set = new Set(tab.checkedUntrackedFiles)
        for (const p of paths) {
          if (checked) set.add(p)
          else set.delete(p)
        }
        tab.checkedUntrackedFiles = Array.from(set)
      } else {
        const set = new Set(tab.uncheckedTrackedFiles)
        for (const p of paths) {
          if (checked) set.delete(p)
          else set.add(p)
        }
        tab.uncheckedTrackedFiles = Array.from(set)
      }
    },

    resetCommitChecks() {
      const tab = this.activeTab
      if (!tab) return
      tab.uncheckedTrackedFiles = []
      tab.checkedUntrackedFiles = []
    },

    async runGitOp(
      opFn: (repoPath: string) => Promise<OpResult>,
      options?: { suggestedCmd?: string; onAfterSuccess?: () => void }
    ): Promise<OpResult | null> {
      const tab = this.activeTab
      if (!tab || this.busyOp) return null
      if (tab.snapshot?.notGitRepo) {
        this.showNotice({ type: 'warning', message: '当前文件夹不是 Git 仓库，请先初始化 Git 仓库' })
        return null
      }
      this.busyOp = true
      try {
        const res = await opFn(tab.repoPath)
        await this.refreshRepo(tab.repoPath, true, { syncFiles: true })
        if (res.success) {
          options?.onAfterSuccess?.()
          this.showNotice({ type: 'success', message: res.message })
        } else {
          if (res.code === 'conflict') {
            this.openConflictResolver()
          }
          this.showNotice(
            {
              type: res.code === 'conflict' ? 'warning' : 'error',
              message: res.message,
              code: res.code,
              rawDetail: res.stderr || res.stdout,
              suggestedCmd: options?.suggestedCmd
            },
            res.code === 'auth_required' || res.code === 'non_fast_forward' ? 0 : 6000
          )
        }
        return res
      } finally {
        this.busyOp = false
      }
    }
  }
})
