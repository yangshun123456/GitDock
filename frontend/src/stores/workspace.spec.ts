import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useWorkspaceStore } from './workspace'
import * as api from '../api/wails'
import type { RepoSnapshot } from '../api/wails'

vi.mock('../api/wails', () => ({
  getEnvironmentInfo: vi.fn(),
  loadAppState: vi.fn(),
  saveAppState: vi.fn(),
  validateRepoRoot: vi.fn(),
  getRepoSnapshot: vi.fn(),
  getCommitGraphPage: vi.fn(),
  writeTextFile: vi.fn(),
  readTextFile: vi.fn(),
  readExternalFile: vi.fn(),
  getDiff: vi.fn(),
  getCommitFiles: vi.fn(),
  stageFiles: vi.fn(),
  unstageFiles: vi.fn(),
  discardFiles: vi.fn(),
  commitChanges: vi.fn(),
  undoLastCommitSoft: vi.fn(),
  checkoutBranch: vi.fn(),
  createBranch: vi.fn(),
  deleteBranch: vi.fn(),
  mergeBranch: vi.fn(),
  continueOperation: vi.fn(),
  abortOperation: vi.fn(),
  fetchRepo: vi.fn(),
  pullRepo: vi.fn(),
  pushRepo: vi.fn(),
  stashPush: vi.fn(),
  stashPop: vi.fn(),
  cherryPick: vi.fn()
}))

function makeSnapshot(repoPath: string, name: string): RepoSnapshot {
  return {
    repoPath,
    repoName: name,
    currentBranch: 'main',
    isDetached: false,
    isEmpty: false,
    upstream: 'origin/main',
    ahead: 0,
    behind: 0,
    remotes: ['origin'],
    state: { mode: 'normal', conflictFiles: [], pendingMessage: '' },
    localBranches: [
      {
        name: 'main',
        fullName: 'refs/heads/main',
        isCurrent: true,
        isRemote: false,
        remote: '',
        upstream: 'origin/main',
        ahead: 0,
        behind: 0,
        hash: 'abc1234'
      }
    ],
    remoteBranches: [],
    stashes: [],
    tags: [],
    changes: [],
    graph: {
      commits: [
        {
          hash: 'abc1234',
          shortHash: 'abc1234',
          parents: [],
          author: 'Tester',
          email: 't@example.com',
          timestamp: 1700000000,
          relativeTime: '1m ago',
          subject: 'init',
          body: '',
          refs: []
        }
      ],
      hasMore: false
    }
  }
}

describe('useWorkspaceStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(api.saveAppState).mockResolvedValue(undefined)
    vi.mocked(api.validateRepoRoot).mockImplementation(async (p) => p)
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => makeSnapshot(p, p.split('/').pop() || p))
    vi.mocked(api.readTextFile).mockImplementation(async (_repo, relPath) => ({
      relPath,
      content: `// content of ${relPath}`,
      size: 20,
      tooLarge: false,
      isBinary: false
    }))
    vi.mocked(api.writeTextFile).mockResolvedValue(undefined)
  })

  it('retains multi-file tabs, dirty buffers and view mode per repo across tab switches', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    await store.openRepo('/repos/beta')
    expect(store.activeRepoPath).toBe('/repos/beta')

    // Switch to alpha, open 2 code files, edit one, draft a commit summary
    await store.switchRepo('/repos/alpha')
    await store.openCodeTab('src/a.ts')
    await store.openCodeTab('src/b.ts')
    expect(store.activeTab?.activeView).toBe('code')
    expect(store.activeTab?.openCodeFiles).toEqual(['src/a.ts', 'src/b.ts'])
    expect(store.activeTab?.activeCodeFile).toBe('src/b.ts')

    store.selectCodeTab('src/a.ts')
    store.updateDirtyBuffer('src/a.ts', 'const x = 2')
    store.setCommitDraft('feat: update x', 'notes')

    // Switch to beta and back to alpha
    await store.switchRepo('/repos/beta')
    expect(store.activeTab?.activeView).toBe('git')
    expect(store.activeTab?.openCodeFiles).toEqual([])

    await store.switchRepo('/repos/alpha')
    expect(store.activeTab?.activeView).toBe('code')
    expect(store.activeTab?.openCodeFiles).toEqual(['src/a.ts', 'src/b.ts'])
    expect(store.activeTab?.activeCodeFile).toBe('src/a.ts')
    expect(store.activeTab?.dirtyFiles['src/a.ts']).toBe('const x = 2')
    expect(store.activeTab?.commitSummary).toBe('feat: update x')

    // Closing active tab selects neighbor
    store.closeCodeTab('src/a.ts')
    expect(store.activeTab?.openCodeFiles).toEqual(['src/b.ts'])
    expect(store.activeTab?.activeCodeFile).toBe('src/b.ts')
  })

  it('toggles full-screen terminal view and restores previous git or code view', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')

    expect(store.activeTab?.activeView).toBe('git')
    store.toggleTerminalView()
    expect(store.activeTab?.activeView).toBe('terminal')
    store.toggleTerminalView()
    expect(store.activeTab?.activeView).toBe('git')

    await store.openCodeTab('src/a.ts')
    expect(store.activeTab?.activeView).toBe('code')
    store.toggleTerminalView()
    expect(store.activeTab?.activeView).toBe('terminal')
    store.toggleTerminalView()
    expect(store.activeTab?.activeView).toBe('code')
  })

  it('filters commit graph by branch refs and search query, and clears dirty state on save', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    vi.mocked(api.getCommitGraphPage).mockResolvedValue({ commits: [], hasMore: false })

    await store.toggleBranchFilter('refs/heads/main')
    expect(api.getCommitGraphPage).toHaveBeenCalledWith('/repos/alpha', {
      refs: ['refs/heads/main'],
      authors: [],
      query: '',
      limit: 150,
      skip: 0
    })

    await store.toggleAuthorFilter('Alice')
    expect(api.getCommitGraphPage).toHaveBeenLastCalledWith('/repos/alpha', {
      refs: ['refs/heads/main'],
      authors: ['Alice'],
      query: '',
      limit: 150,
      skip: 0
    })

    await store.setSearchQuery('fix bug')
    expect(api.getCommitGraphPage).toHaveBeenLastCalledWith('/repos/alpha', {
      refs: ['refs/heads/main'],
      authors: ['Alice'],
      query: 'fix bug',
      limit: 150,
      skip: 0
    })

    await store.openCodeTab('src/a.ts')
    store.updateDirtyBuffer('src/a.ts', 'const x = 99')
    await store.saveOpenedFile()
    expect(api.writeTextFile).toHaveBeenCalledWith('/repos/alpha', 'src/a.ts', 'const x = 99')
    expect(store.activeTab?.dirtyFiles['src/a.ts']).toBeUndefined()
  })

  it('guards concurrent runGitOp calls while busyOp is active and surfaces file errors cleanly', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')

    let resolveOp!: (val: api.OpResult) => void
    const slowOp = vi.fn(
      () =>
        new Promise<api.OpResult>((r) => {
          resolveOp = r
        })
    )

    const p1 = store.runGitOp(slowOp)
    const p2 = store.runGitOp(slowOp)
    expect(await p2).toBeNull()
    expect(slowOp).toHaveBeenCalledTimes(1)

    resolveOp({ success: true, code: '', message: 'ok', stdout: '', stderr: '' })
    await p1

    // Error handling when readTextFile fails
    vi.mocked(api.readTextFile).mockRejectedValueOnce(new Error('文件不存在'))
    await store.openCodeTab('missing.ts')
    expect(store.activeTab?.openCodeFiles).toEqual([])
    expect(store.notice?.type).toBe('error')

    // Error handling when writeTextFile fails preserves dirtyFiles
    await store.openCodeTab('src/a.ts')
    store.updateDirtyBuffer('src/a.ts', 'const x = 42')
    vi.mocked(api.writeTextFile).mockRejectedValueOnce(new Error('超过 2MB 上限'))
    await store.saveOpenedFile()
    expect(store.activeTab?.dirtyFiles['src/a.ts']).toBe('const x = 42')
    expect(store.notice?.type).toBe('error')
  })

  it('preserves user leftCollapsed state across view switches and opens conflict resolver on conflict result', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')

    store.leftCollapsed = true
    store.setActiveView('code')
    expect(store.leftCollapsed).toBe(true)
    store.setActiveView('git')
    expect(store.leftCollapsed).toBe(true)
    store.toggleTerminalView()
    store.toggleTerminalView()
    expect(store.leftCollapsed).toBe(true)

    const conflictSnap = makeSnapshot('/repos/alpha', 'alpha')
    conflictSnap.state = { mode: 'merging', conflictFiles: ['src/app.ts'], pendingMessage: 'Merge feat' }
    vi.mocked(api.getRepoSnapshot).mockResolvedValueOnce(conflictSnap)
    vi.mocked(api.mergeBranch).mockResolvedValueOnce({
      success: false,
      code: 'conflict',
      message: '合并冲突',
      stdout: '',
      stderr: ''
    })

    await store.runGitOp((r) => api.mergeBranch(r, 'feat/x'))
    expect(store.activeTab?.activeView).toBe('conflict')
    expect(store.activeTab?.activeConflictFile).toBe('src/app.ts')

    // Font settings clamp and persist properly
    store.setUIFontSize(16)
    store.setCodeFontSize(11)
    expect(store.uiFontSize).toBe(16)
    expect(store.codeFontSize).toBe(11)
    store.setUIFontSize(99)
    store.setCodeFontSize(4)
    expect(store.uiFontSize).toBe(18)
    expect(store.codeFontSize).toBe(10)
    store.resetFontSizes()
    expect(store.uiFontSize).toBe(14)
    expect(store.codeFontSize).toBe(12)

    // Sidebar widths clamp cleanly
    store.setLeftSidebarWidth(900)
    store.setRightPanelWidth(100)
    expect(store.leftSidebarWidth).toBe(480)
    expect(store.rightPanelWidth).toBe(260)

    // Never-commit file automatically unstages if currently staged and persists per repo
    const stagedSnap = makeSnapshot('/repos/alpha', 'alpha')
    stagedSnap.changes = [
      { path: '.idea/workspace.xml', oldPath: '', status: 'A', staged: true, unstaged: false, conflicted: false }
    ]
    store.activeTab!.snapshot = stagedSnap
    vi.mocked(api.unstageFiles).mockResolvedValueOnce({
      success: true,
      code: '',
      message: '已取消暂存',
      stdout: '',
      stderr: ''
    })
    await store.addNeverCommitFile('.idea/workspace.xml')
    expect(store.activeNeverCommitFiles).toEqual(['.idea/workspace.xml'])
    expect(api.unstageFiles).toHaveBeenCalledWith('/repos/alpha', ['.idea/workspace.xml'])

    await store.removeNeverCommitFile('.idea/workspace.xml')
    expect(store.activeNeverCommitFiles).toEqual([])

    // Tracked changes default to checked, untracked ('??') default to unchecked
    const mixSnap = makeSnapshot('/repos/alpha', 'alpha')
    mixSnap.changes = [
      { path: 'src/a.ts', oldPath: '', status: 'M', staged: false, unstaged: true, conflicted: false },
      { path: 'src/new.ts', oldPath: '', status: '??', staged: false, unstaged: true, conflicted: false }
    ]
    store.activeTab!.snapshot = mixSnap
    expect(store.activeCheckedFiles).toEqual(['src/a.ts'])
    expect(store.activeExcludedForAI).toContain('src/new.ts')

    store.toggleFileCommitCheck('src/new.ts', true)
    expect(store.activeCheckedFiles).toEqual(['src/a.ts', 'src/new.ts'])
    store.toggleFileCommitCheck('src/a.ts', false)
    expect(store.activeCheckedFiles).toEqual(['src/new.ts'])
    expect(store.activeExcludedForAI).toContain('src/a.ts')
  })

  it('closes code tabs by category while keeping active selection valid', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    await store.openCodeTab('assets/vue.svg')
    await store.openCodeTab('assets/a.png')
    await store.openCodeTab('assets/b.png')
    await store.openCodeTab('src/app.ts')
    store.updateDirtyBuffer('src/app.ts', 'edited')
    store.selectCodeTab('assets/a.png')

    // Close all .png tabs
    store.closeCodeTabs((fp) => fp.endsWith('.png'))
    expect(store.activeTab?.openCodeFiles).toEqual(['assets/vue.svg', 'src/app.ts'])
    expect(store.activeTab?.activeCodeFile).toBe('src/app.ts')

    // Close unmodified tabs (keep dirty src/app.ts)
    store.closeCodeTabs((fp) => !(fp in store.activeTab!.dirtyFiles))
    expect(store.activeTab?.openCodeFiles).toEqual(['src/app.ts'])
    expect(store.activeTab?.activeCodeFile).toBe('src/app.ts')

    // Close all remaining tabs
    store.closeCodeTabs(() => true)
    expect(store.activeTab?.openCodeFiles).toEqual([])
    expect(store.activeTab?.activeCodeFile).toBeNull()
  })

  it('opens external preview files distinctly and syncs tabs on rename/delete', async () => {
    vi.mocked(api.readExternalFile).mockResolvedValueOnce({
      relPath: '/tmp/outside/spec.md',
      content: '# External Spec',
      size: 15,
      tooLarge: false,
      isBinary: false
    })
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    await store.openCodeTab('docs/a.md')
    await store.openExternalFile('/tmp/outside/spec.md')

    expect(store.activeTab?.openCodeFiles).toEqual(['docs/a.md', '__ext__::/tmp/outside/spec.md'])
    expect(store.activeTab?.activeCodeFile).toBe('__ext__::/tmp/outside/spec.md')

    // Renaming project folder updates project tab only, leaving external tab untouched
    store.handleRenamedTreePath('docs', 'guides')
    expect(store.activeTab?.openCodeFiles).toEqual(['guides/a.md', '__ext__::/tmp/outside/spec.md'])

    // Deleting project folder removes project tab while preserving external preview tab
    store.handleDeletedTreePath('guides')
    expect(store.activeTab?.openCodeFiles).toEqual(['__ext__::/tmp/outside/spec.md'])
  })
})
