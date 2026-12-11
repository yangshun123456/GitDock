import { defineStore } from 'pinia'
import * as api from '../api/wails'
import { isExternalFileKey, makeExternalFileKey, resolveRepoRelativeIfInside } from '../utils/externalFile'
import type {
  AIConfig,
  ChangedFile,
  EnvInfo,
  FileDiffResult,
  OpResult,
  PullStrategy,
  RepoSnapshot,
  TextFileContent
} from '../api/wails'

export type SelectedNode =
  | { kind: 'wip' }
  | { kind: 'commit'; hash: string }
  | { kind: 'stash'; ref: string }
export type WorkspaceView = 'git' | 'code' | 'terminal' | 'conflict' | 'tools'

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
  diffResult: FileDiffResult | null
  openCodeFiles: string[]
  activeCodeFile: string | null
  loadedFiles: Record<string, TextFileContent>
  dirtyFiles: Record<string, string>
  commitSummary: string
  commitDesc: string
  amend: boolean
  uncheckedTrackedFiles: string[]
  checkedUntrackedFiles: string[]
  filteredRefs: string[]
  filteredAuthors: string[]
  searchQuery: string
  showHiddenFiles: boolean
  lastSwitchMs: number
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
    diffResult: null,
    openCodeFiles: [],
    activeCodeFile: null,
    loadedFiles: {},
    dirtyFiles: {},
    commitSummary: '',
    commitDesc: '',
    amend: false,
    uncheckedTrackedFiles: [],
    checkedUntrackedFiles: [],
    filteredRefs: [],
    filteredAuthors: [],
    searchQuery: '',
    showHiddenFiles: false,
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
      commitStyle: 'conventional-zh'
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
    fileClipboard: null as { repoPath: string; relPath: string; isDir: boolean; mode: 'copy' | 'cut' } | null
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
      const tab = state.repoTabs[repoPath]
      return tab ? Object.keys(tab.dirtyFiles).length > 0 : false
    },
    totalDirtyCount(state): number {
      return Object.values(state.repoTabs).reduce((acc, tab) => acc + Object.keys(tab.dirtyFiles).length, 0)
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
      if (!tab || !snap || snap.remotes.length === 0 || snap.state.mode !== 'normal') return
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
          commitStyle: saved.ai.commitStyle || 'conventional-zh'
        }
      }
      this.defaultScanDir = saved.defaultScanDir || env?.defaultScanDir || ''

      const validRepos: string[] = []
      for (const p of saved.openRepos || []) {
        try {
          const root = await api.validateRepoRoot(p)
          if (root && !validRepos.includes(root)) {
            validRepos.push(root)
            this.repoTabs[root] = createEmptyTabState(root)
          }
        } catch {
          // Drop missing or moved repositories silently on restore
        }
      }
      this.openRepos = validRepos
      if (validRepos.length > 0) {
        const target = validRepos.includes(saved.activeRepo) ? saved.activeRepo : validRepos[0]
        await this.switchRepo(target)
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

    async openRepo(rawPath: string) {
      try {
        const root = await api.validateRepoRoot(rawPath)
        if (!this.openRepos.includes(root)) {
          this.openRepos.push(root)
        }
        if (!this.repoTabs[root]) {
          this.repoTabs[root] = createEmptyTabState(root)
        }
        await this.switchRepo(root)
        await this.persistState()
      } catch (err) {
        this.showNotice({
          type: 'error',
          message: `打开仓库失败：${err instanceof Error ? err.message : String(err)}`
        })
      }
    },

    async switchRepo(repoPath: string) {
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

    async closeRepo(repoPath: string) {
      const idx = this.openRepos.indexOf(repoPath)
      if (idx < 0) return
      this.openRepos.splice(idx, 1)
      delete this.repoTabs[repoPath]
      if (this.activeRepoPath === repoPath) {
        const next = this.openRepos[Math.max(0, idx - 1)] || ''
        this.activeRepoPath = next
        if (next) {
          await this.refreshRepo(next, Boolean(this.repoTabs[next]?.snapshot))
        }
      }
      await this.persistState()
    },

    setActiveView(view: WorkspaceView) {
      const tab = this.activeTab
      if (!tab) return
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

    async refreshRepo(repoPath?: string, silent = false) {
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
        tab.snapshot = snap
        tab.repoName = snap.repoName || tab.repoName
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
              tab.selectedStashFiles = await api.getStashFiles(tab.repoPath, ref)
            } catch {
              tab.selectedStashFiles = []
            }
          }
        }
        if (tab.activeView === 'git' && tab.openedFile && tab.fileViewTab === 'diff' && !tab.fileEditing) {
          await this.reloadCurrentDiff(tab)
        }
      } catch (err) {
        tab.error = err instanceof Error ? err.message : String(err)
      } finally {
        tab.loading = false
      }
    },

    async reloadGraphOnly(tab: RepoTabState) {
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
      if (!tab || !tab.snapshot || !tab.snapshot.graph.hasMore || tab.loadingMore) return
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
        tab.diffResult = await api.getDiff(
          tab.repoPath,
          tab.openedFile,
          tab.openedDiffMode,
          tab.openedDiffCommitHash
        )
      } catch {
        tab.diffResult = null
      }
    },

    async openCodeTab(filePath: string) {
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

    setFileClipboard(payload: { repoPath: string; relPath: string; isDir: boolean; mode: 'copy' | 'cut' } | null) {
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
      if (this.fileClipboard && this.fileClipboard.repoPath === tab.repoPath && isAffected(this.fileClipboard.relPath)) {
        this.fileClipboard = null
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
        await this.refreshRepo(tab.repoPath, true)
        this.showNotice({ type: 'success', message: `已保存 ${fp} 并同步 Git 变更` })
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
      this.busyOp = true
      try {
        const res = await opFn(tab.repoPath)
        await this.refreshRepo(tab.repoPath, true)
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
