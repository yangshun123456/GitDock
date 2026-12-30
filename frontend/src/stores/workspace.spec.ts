import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useWorkspaceStore } from './workspace'
import * as api from '../api/wails'
import type { RepoSnapshot } from '../api/wails'
import { isCopyRelPathShortcut, isProjectSearchShortcut } from '../utils/platform'

vi.mock('../api/wails', () => ({
  getEnvironmentInfo: vi.fn(),
  loadAppState: vi.fn(),
  saveAppState: vi.fn(),
  validateRepoRoot: vi.fn(),
  resolveWorkspaceDir: vi.fn(),
  initRepository: vi.fn(),
  isDirectory: vi.fn(),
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
  cherryPick: vi.fn(),
  getGitCommandLogs: vi.fn(),
  clearGitCommandLogs: vi.fn(),
  listWorktrees: vi.fn(),
  createWorktree: vi.fn(),
  inspectWorktreeRemoval: vi.fn(),
  removeWorktree: vi.fn(),
  lockWorktree: vi.fn(),
  unlockWorktree: vi.fn(),
  pruneWorktrees: vi.fn(),
  pickWorktreeParentDirectory: vi.fn()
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
    vi.mocked(api.resolveWorkspaceDir).mockImplementation(async (p) => ({ path: p, isGitRepo: true }))
    vi.mocked(api.initRepository).mockResolvedValue({
      success: true,
      code: '',
      message: '已初始化 Git 仓库',
      stdout: '',
      stderr: ''
    })
    vi.mocked(api.isDirectory).mockResolvedValue(false)
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => makeSnapshot(p, p.split('/').pop() || p))
    vi.mocked(api.readTextFile).mockImplementation(async (_repo, relPath) => ({
      relPath,
      content: `// content of ${relPath}`,
      size: 20,
      tooLarge: false,
      isBinary: false
    }))
    vi.mocked(api.writeTextFile).mockResolvedValue(undefined)
    vi.mocked(api.listWorktrees).mockResolvedValue([])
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

  it('tracks code jump targets and back/forward navigation history per repo', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    await store.openCodeTab('holdem.js')

    expect(store.canNavigateCodeBack).toBe(false)
    expect(store.canNavigateCodeForward).toBe(false)

    await store.openCodeTabAt('holdem-core.js', 12, 17, 25, { filePath: 'holdem.js', line: 4, col: 10 })
    expect(store.activeTab?.activeCodeFile).toBe('holdem-core.js')
    expect(store.activeTab?.pendingCodeJump).toMatchObject({
      filePath: 'holdem-core.js',
      line: 12,
      col: 17,
      endCol: 25
    })
    expect(store.canNavigateCodeBack).toBe(true)
    expect(store.canNavigateCodeForward).toBe(false)

    const token = store.activeTab!.pendingCodeJump!.token
    store.clearPendingCodeJump(token + 1)
    expect(store.activeTab?.pendingCodeJump).not.toBeNull()
    store.clearPendingCodeJump(token)
    expect(store.activeTab?.pendingCodeJump).toBeNull()

    await store.navigateCodeBack({ filePath: 'holdem-core.js', line: 12, col: 17 })
    expect(store.activeTab?.activeCodeFile).toBe('holdem.js')
    expect(store.activeTab?.pendingCodeJump).toMatchObject({ filePath: 'holdem.js', line: 4, col: 10 })
    expect(store.canNavigateCodeBack).toBe(false)
    expect(store.canNavigateCodeForward).toBe(true)

    await store.navigateCodeForward({ filePath: 'holdem.js', line: 4, col: 10 })
    expect(store.activeTab?.activeCodeFile).toBe('holdem-core.js')
    expect(store.activeTab?.pendingCodeJump).toMatchObject({ filePath: 'holdem-core.js', line: 12, col: 17 })
    expect(store.canNavigateCodeBack).toBe(true)
    expect(store.canNavigateCodeForward).toBe(false)
  })

  it('bumps fileTreeRevision and syncs clean open code files after pulling code via runGitOp', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    await store.openCodeTab('package.json')
    await store.openCodeTab('src/dirty.ts')
    await store.openCodeTab('src/removed.ts')
    store.updateDirtyBuffer('src/dirty.ts', 'local unsaved edits')

    const prevRev = store.fileTreeRevision
    vi.mocked(api.pullRepo).mockResolvedValueOnce({
      success: true,
      code: '',
      message: '已拉取最新代码',
      stdout: '',
      stderr: ''
    })
    vi.mocked(api.readTextFile).mockImplementation(async (_repo, relPath) => {
      if (relPath === 'package.json') {
        return { relPath, content: '{"version":"2.0.0"}', size: 19, tooLarge: false, isBinary: false }
      }
      if (relPath === 'src/removed.ts') {
        throw new Error('no such file or directory')
      }
      return { relPath, content: `// content of ${relPath}`, size: 20, tooLarge: false, isBinary: false }
    })

    await store.runGitOp((r) => api.pullRepo(r, 'default'))

    expect(store.fileTreeRevision).toBeGreaterThan(prevRev)
    expect(store.activeTab?.loadedFiles['package.json']?.content).toBe('{"version":"2.0.0"}')
    expect(store.activeTab?.dirtyFiles['src/dirty.ts']).toBe('local unsaved edits')
    expect(store.activeTab?.openCodeFiles).toEqual(['package.json', 'src/dirty.ts'])
    expect(store.notice?.type).toBe('success')
  })

  it('bumps fileTreeRevision on conflicted pull, explicit file sync refresh, and returning from terminal to code view', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    await store.openCodeTab('package.json')

    const revBeforeConflict = store.fileTreeRevision
    const conflictSnap = makeSnapshot('/repos/alpha', 'alpha')
    conflictSnap.state = { mode: 'merging', conflictFiles: ['package.json'], pendingMessage: 'Pull conflict' }
    vi.mocked(api.getRepoSnapshot).mockResolvedValueOnce(conflictSnap)
    vi.mocked(api.pullRepo).mockResolvedValueOnce({
      success: false,
      code: 'conflict',
      message: '拉取产生冲突',
      stdout: '',
      stderr: ''
    })

    await store.runGitOp((r) => api.pullRepo(r, 'default'))
    expect(store.fileTreeRevision).toBeGreaterThan(revBeforeConflict)

    const revBeforeSilent = store.fileTreeRevision
    await store.refreshRepo('/repos/alpha', true)
    expect(store.fileTreeRevision).toBe(revBeforeSilent)

    const revBeforeSyncRefresh = store.fileTreeRevision
    await store.refreshRepo('/repos/alpha', false, { syncFiles: true })
    expect(store.fileTreeRevision).toBeGreaterThan(revBeforeSyncRefresh)

    // Returning from terminal view back to code view should also refresh file tree
    store.setActiveView('code')
    store.toggleTerminalView()
    const revBeforeLeaveTerminal = store.fileTreeRevision
    store.toggleTerminalView()
    expect(store.activeTab?.activeView).toBe('code')
    expect(store.fileTreeRevision).toBeGreaterThan(revBeforeLeaveTerminal)
  })

  it('resolves relative path for copy shortcut across tree folders, code tabs, and git diff view', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    expect(store.resolveCopyRelativePath()).toBeNull()

    await store.openCodeTab('agent-gateway-front/package.json')
    expect(store.resolveCopyRelativePath()).toBe('agent-gateway-front/package.json')

    // Selecting a folder in the file tree prioritizes that folder's relative path
    store.selectTreePath('agent-gateway-front/apps/mobile/inpatient-clinic')
    expect(store.resolveCopyRelativePath()).toBe('agent-gateway-front/apps/mobile/inpatient-clinic')

    // Focusing back on editor restores active code file path
    store.markEditorPathFocus()
    expect(store.resolveCopyRelativePath()).toBe('agent-gateway-front/package.json')

    // In Git diff view, prefers opened diff file
    await store.openDiffView('src/index.ts', 'unstaged')
    expect(store.resolveCopyRelativePath()).toBe('src/index.ts')

    // Platform shortcut matchers handle Mac Option+C dead-key (key='ç', code='KeyC') and Cmd+H
    expect(
      isCopyRelPathShortcut(
        { ctrlKey: true, altKey: true, metaKey: true, shiftKey: false, code: 'KeyC', key: 'ç' } as KeyboardEvent,
        'darwin'
      )
    ).toBe(true)
    expect(
      isCopyRelPathShortcut(
        { ctrlKey: false, altKey: false, metaKey: true, shiftKey: false, code: 'KeyC', key: 'c' } as KeyboardEvent,
        'darwin'
      )
    ).toBe(false)
    expect(
      isProjectSearchShortcut(
        { ctrlKey: false, altKey: false, metaKey: true, shiftKey: false, code: 'KeyH', key: 'h' } as KeyboardEvent,
        'darwin'
      )
    ).toBe(true)
    expect(
      isProjectSearchShortcut(
        { ctrlKey: true, altKey: false, metaKey: false, shiftKey: false, code: 'KeyH', key: 'h' } as KeyboardEvent,
        'darwin'
      )
    ).toBe(true)
    expect(
      isProjectSearchShortcut(
        { ctrlKey: true, altKey: false, metaKey: false, shiftKey: false, code: 'KeyH', key: 'h' } as KeyboardEvent,
        'windows'
      )
    ).toBe(true)
  })

  it('locates active project file in the file tree and auto-enables hidden files when needed', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')

    // Dotfiles like .env.local are shown by default
    expect(store.activeTab?.showHiddenFiles).toBe(true)

    // No open file -> returns false cleanly
    expect(store.locateFileInTree()).toBe(false)

    // External preview file cannot be located inside project tree
    vi.mocked(api.readExternalFile).mockResolvedValueOnce({
      relPath: '/tmp/ext.txt',
      content: 'hi',
      size: 2,
      tooLarge: false,
      isBinary: false
    })
    await store.openExternalFile('/tmp/ext.txt')
    expect(store.locateFileInTree()).toBe(false)

    // Nested hidden project file opens sidebar, switches to files tab, enables showHiddenFiles, and emits pendingTreeLocate
    await store.openCodeTab('.github/workflows/ci.yml')
    store.leftCollapsed = true
    store.leftTab = 'git'
    store.activeTab!.showHiddenFiles = false

    expect(store.locateFileInTree()).toBe(true)
    expect(store.leftCollapsed).toBe(false)
    expect(store.leftTab).toBe('files')
    expect(store.activeTab?.showHiddenFiles).toBe(true)
    expect(store.activeTab?.selectedTreePath).toBe('.github/workflows/ci.yml')
    expect(store.pendingTreeLocate).toMatchObject({
      repoPath: '/repos/alpha',
      relPath: '.github/workflows/ci.yml'
    })

    const token = store.pendingTreeLocate!.token
    store.clearPendingTreeLocate(token)
    expect(store.pendingTreeLocate).toBeNull()
  })

  it('tracks live git command logs, dedupes entries, exposes latest action summary, and clears by repo', async () => {
    vi.mocked(api.clearGitCommandLogs).mockResolvedValue(undefined)
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')

    store.appendGitLog({
      id: 'git-1',
      timestamp: 1700000001000,
      repoPath: '/repos/alpha',
      command: 'git status --porcelain=v2',
      subcommand: 'status',
      category: 'query',
      exitCode: 0,
      success: true,
      durationMs: 12,
      stdout: '',
      stderr: ''
    })
    store.appendGitLog({
      id: 'git-2',
      timestamp: 1700000002000,
      repoPath: '/repos/alpha',
      command: 'git pull --rebase',
      subcommand: 'pull',
      category: 'action',
      exitCode: 0,
      success: true,
      durationMs: 320,
      stdout: 'Already up to date.',
      stderr: ''
    })
    // Duplicate ID should not duplicate entry
    store.appendGitLog({
      id: 'git-2',
      timestamp: 1700000002000,
      repoPath: '/repos/alpha',
      command: 'git pull --rebase',
      subcommand: 'pull',
      category: 'action',
      exitCode: 0,
      success: true,
      durationMs: 320,
      stdout: 'Already up to date.',
      stderr: ''
    })
    store.appendGitLog({
      id: 'git-3',
      timestamp: 1700000003000,
      repoPath: '/repos/beta',
      command: 'git push origin main',
      subcommand: 'push',
      category: 'action',
      exitCode: 1,
      success: false,
      durationMs: 510,
      stdout: '',
      stderr: 'rejected'
    })

    expect(store.gitLogs).toHaveLength(3)
    expect(store.activeActionGitLogCount).toBe(1)
    expect(store.latestActionGitLog?.command).toBe('git pull --rebase')

    store.toggleGitLog()
    expect(store.gitLogOpen).toBe(true)

    await store.clearGitLogs('/repos/alpha')
    expect(api.clearGitCommandLogs).toHaveBeenCalledWith('/repos/alpha')
    expect(store.gitLogs.map((l) => l.id)).toEqual(['git-3'])
  })

  it('jumps to exact file/line/col from external inspector across open repos or auto-opens repo', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')
    await store.openRepo('/repos/beta')
    expect(store.activeRepoPath).toBe('/repos/beta')

    // Jump into a file belonging to already-open background repo /repos/alpha
    await store.openExternalLocation('/repos/alpha/src/views/Home.vue', 42, 9)
    expect(store.activeRepoPath).toBe('/repos/alpha')
    expect(store.activeTab?.activeView).toBe('code')
    expect(store.activeTab?.activeCodeFile).toBe('src/views/Home.vue')
    expect(store.activeTab?.pendingCodeJump).toMatchObject({
      filePath: 'src/views/Home.vue',
      line: 42,
      col: 9
    })

    // Jump into a file inside a new git repo not yet opened -> validates root and opens repo
    vi.mocked(api.validateRepoRoot).mockResolvedValueOnce('/repos/gamma')
    await store.openExternalLocation('/repos/gamma/apps/web/App.vue', 15, 3)
    expect(store.activeRepoPath).toBe('/repos/gamma')
    expect(store.activeTab?.activeCodeFile).toBe('apps/web/App.vue')
    expect(store.activeTab?.pendingCodeJump).toMatchObject({
      filePath: 'apps/web/App.vue',
      line: 15,
      col: 3
    })

    // Opening a Git repository directory directly switches/opens that repo
    vi.mocked(api.isDirectory).mockResolvedValueOnce(true)
    vi.mocked(api.resolveWorkspaceDir).mockResolvedValueOnce({ path: '/repos/delta', isGitRepo: true })
    await store.openExternalLocation('/repos/delta/')
    expect(store.activeRepoPath).toBe('/repos/delta')

    // Opening a non-Git directory enters plain folder mode (code view + files sidebar) without error
    const plainSnap = makeSnapshot('/tmp/plain-folder', 'plain-folder')
    plainSnap.notGitRepo = true
    plainSnap.currentBranch = ''
    vi.mocked(api.isDirectory).mockResolvedValueOnce(true)
    vi.mocked(api.resolveWorkspaceDir).mockResolvedValueOnce({ path: '/tmp/plain-folder', isGitRepo: false })
    vi.mocked(api.getRepoSnapshot).mockResolvedValueOnce(plainSnap)
    await store.openExternalLocation('/tmp/plain-folder')
    expect(store.activeRepoPath).toBe('/tmp/plain-folder')
    expect(store.activeTab?.snapshot?.notGitRepo).toBe(true)
    expect(store.activeTab?.activeView).toBe('code')
    expect(store.leftTab).toBe('files')
    expect(api.readExternalFile).not.toHaveBeenCalled()

    // Git operations are cleanly guarded in plain folder mode, and initCurrentRepo upgrades it
    const opMock = vi.fn()
    expect(await store.runGitOp(opMock)).toBeNull()
    expect(opMock).not.toHaveBeenCalled()
    expect(store.notice?.type).toBe('warning')

    await store.initCurrentRepo()
    expect(api.initRepository).toHaveBeenCalledWith('/tmp/plain-folder')
    expect(store.activeTab?.snapshot?.notGitRepo).toBeFalsy()
  })

  it('shows a helpful notice when opening a standalone external file with no open repos', async () => {
    const store = useWorkspaceStore()
    vi.mocked(api.isDirectory).mockResolvedValueOnce(false)
    vi.mocked(api.validateRepoRoot).mockRejectedValueOnce(new Error('not a git repository'))

    await store.openExternalLocation('/Users/demo/notes.md')
    expect(store.notice?.type).toBe('info')
    expect(store.notice?.message).toContain('请先打开一个项目仓库')
    expect(api.readExternalFile).not.toHaveBeenCalled()
  })

  it('persists and restores the detailedCommit checkbox preference in aiConfig', async () => {
    vi.mocked(api.getEnvironmentInfo).mockResolvedValueOnce({
      os: 'darwin',
      gitVersion: '2.45.0',
      gitError: '',
      defaultScanDir: '',
      shells: []
    })
    vi.mocked(api.loadAppState).mockResolvedValueOnce({
      openRepos: [],
      activeRepo: '',
      theme: 'dark',
      defaultScanDir: '',
      ai: {
        protocol: 'openai',
        provider: 'deepseek',
        baseUrl: 'https://api.deepseek.com/v1',
        apiKey: 'sk-test',
        model: 'deepseek-chat',
        commitStyle: 'conventional-zh',
        detailedCommit: true
      }
    })
    const store = useWorkspaceStore()
    await store.initApp()
    expect(store.aiConfig.detailedCommit).toBe(true)

    await store.updateAIConfig({ detailedCommit: false })
    expect(store.aiConfig.detailedCommit).toBe(false)
    expect(api.saveAppState).toHaveBeenLastCalledWith(
      expect.objectContaining({
        ai: expect.objectContaining({ detailedCommit: false })
      })
    )

    await store.updateAIConfig({ detailedCommit: true })
    expect(store.aiConfig.detailedCommit).toBe(true)
    expect(api.saveAppState).toHaveBeenLastCalledWith(
      expect.objectContaining({
        ai: expect.objectContaining({ detailedCommit: true })
      })
    )
  })

  it('tracks multi-select file tree paths, preserves tree focus when opening from tree, and syncs clipboard on delete/rename', async () => {
    const store = useWorkspaceStore()
    await store.openRepo('/repos/alpha')

    store.selectTreePath('src')
    expect(store.activeTab?.selectedTreePath).toBe('src')
    expect(store.activeTab?.selectedTreePaths).toEqual(['src'])
    expect(store.activeTab?.treeSelectionAnchor).toBe('src')
    expect(store.activeTab?.lastPathSource).toBe('tree')

    // Opening a file from the tree can preserve tree focus for subsequent Cmd+C / Cmd+V / Delete
    store.selectTreePath('src/App.vue')
    await store.openCodeTab('src/App.vue', { preserveTreeFocus: true })
    expect(store.activeTab?.lastPathSource).toBe('tree')
    expect(store.activeTab?.activeCodeFile).toBe('src/App.vue')

    // Multi-selection & multi-item clipboard
    store.setTreeSelection(['src/a.ts', 'src/b.ts', 'src/c.ts'], 'src/c.ts', 'src/a.ts')
    expect(store.activeTab?.selectedTreePaths).toEqual(['src/a.ts', 'src/b.ts', 'src/c.ts'])
    expect(store.activeTab?.selectedTreePath).toBe('src/c.ts')
    expect(store.activeTab?.treeSelectionAnchor).toBe('src/a.ts')

    store.setFileClipboard({
      repoPath: '/repos/alpha',
      mode: 'copy',
      entries: [
        { relPath: 'src/a.ts', isDir: false },
        { relPath: 'src/b.ts', isDir: false }
      ]
    })

    // Rename remaps both selection and clipboard
    store.handleRenamedTreePath('src/b.ts', 'src/b-renamed.ts')
    expect(store.activeTab?.selectedTreePaths).toEqual(['src/a.ts', 'src/b-renamed.ts', 'src/c.ts'])
    expect(store.fileClipboard?.entries.map((e) => e.relPath)).toEqual(['src/a.ts', 'src/b-renamed.ts'])

    // Delete prunes affected items from selection and clipboard
    store.handleDeletedTreePath('src/a.ts')
    expect(store.activeTab?.selectedTreePaths).toEqual(['src/b-renamed.ts', 'src/c.ts'])
    expect(store.fileClipboard?.entries.map((e) => e.relPath)).toEqual(['src/b-renamed.ts'])

    store.handleDeletedTreePath('src/b-renamed.ts')
    expect(store.fileClipboard).toBeNull()
    expect(store.activeTab?.selectedTreePaths).toEqual(['src/c.ts'])
  })

  it('merges a linked worktree into its main repo group on openRepo', async () => {
    const mainPath = '/repos/alpha'
    const wtPath = '/repos/alpha.worktrees/feat-login'
    vi.mocked(api.resolveWorkspaceDir).mockImplementation(async (p) => {
      if (p === wtPath) {
        return { path: wtPath, isGitRepo: true, mainRepoPath: mainPath }
      }
      return { path: p, isGitRepo: true, mainRepoPath: p }
    })

    const store = useWorkspaceStore()
    await store.openRepo(wtPath)

    expect(store.openRepos).toEqual([mainPath])
    expect(store.activeRepoPath).toBe(wtPath)
    expect(store.activeMainRepoPath).toBe(mainPath)
    expect(store.activeWorktreeByMainRepo[mainPath]).toBe(wtPath)
    expect(api.saveAppState).toHaveBeenLastCalledWith(
      expect.objectContaining({
        openRepos: [mainPath],
        activeRepo: wtPath,
        activeWorktreeByMainRepo: expect.objectContaining({ [mainPath]: wtPath }),
        worktreePrefs: { copyEnvFiles: false, inheritNeverCommit: false }
      })
    )
  })

  it('deduplicates legacy openRepos containing linked worktrees during initApp state restore', async () => {
    const mainPath = '/repos/alpha'
    const wtPath = '/repos/alpha.worktrees/feat-a'
    vi.mocked(api.getEnvironmentInfo).mockResolvedValueOnce({
      os: 'darwin',
      gitVersion: '2.45.0',
      gitError: '',
      defaultScanDir: '',
      shells: []
    })
    vi.mocked(api.loadAppState).mockResolvedValueOnce({
      openRepos: [mainPath, wtPath],
      activeRepo: wtPath,
      theme: 'dark',
      defaultScanDir: '',
      worktreePrefs: { copyEnvFiles: true, inheritNeverCommit: true }
    })
    vi.mocked(api.resolveWorkspaceDir).mockImplementation(async (p) => {
      if (p === wtPath) {
        return { path: wtPath, isGitRepo: true, mainRepoPath: mainPath }
      }
      return { path: p, isGitRepo: true, mainRepoPath: p }
    })

    const store = useWorkspaceStore()
    await store.initApp()

    expect(store.openRepos).toEqual([mainPath])
    expect(store.activeRepoPath).toBe(wtPath)
    expect(store.activeWorktreeByMainRepo[mainPath]).toBe(wtPath)
    expect(store.worktreePrefs).toEqual({ copyEnvFiles: true, inheritNeverCommit: true })
  })

  it('resolves worktreeForBranch and worktreeForRemoteBranch excluding the active worktree', async () => {
    const mainPath = '/repos/alpha'
    const wtFeat = '/repos/alpha.worktrees/feat-pay'
    const wtFix = '/repos/alpha.worktrees/fix-bug'
    const snap = makeSnapshot(mainPath, 'alpha')
    snap.mainRepoPath = mainPath
    snap.worktrees = [
      {
        path: mainPath,
        head: '1111111',
        branch: 'main',
        branchRef: 'refs/heads/main',
        isMain: true,
        isCurrent: true,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      },
      {
        path: wtFeat,
        head: '2222222',
        branch: 'feat/pay',
        branchRef: 'refs/heads/feat/pay',
        isMain: false,
        isCurrent: false,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      },
      {
        path: wtFix,
        head: '3333333',
        branch: 'fix/bug',
        branchRef: 'refs/heads/fix/bug',
        isMain: false,
        isCurrent: false,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      }
    ]
    vi.mocked(api.getRepoSnapshot).mockResolvedValueOnce(snap)

    const store = useWorkspaceStore()
    await store.openRepo(mainPath)

    expect(store.worktreeForBranch('main', true)).toBeNull()
    expect(store.worktreeForBranch('main', false)?.path).toBe(mainPath)
    expect(store.worktreeForBranch('feat/pay', true)?.path).toBe(wtFeat)
    expect(store.worktreeForRemoteBranch('origin/main')).toBeNull()
    expect(store.worktreeForRemoteBranch('origin/feat/pay')?.path).toBe(wtFeat)
    expect(store.worktreeForRemoteBranch('refs/remotes/origin/fix/bug')?.path).toBe(wtFix)
  })

  it('reports hasDirtyInGroup when only an inactive linked worktree has dirtyFiles', async () => {
    const mainPath = '/repos/alpha'
    const wtPath = '/repos/alpha.worktrees/feat-dirty'
    const snap = makeSnapshot(mainPath, 'alpha')
    snap.mainRepoPath = mainPath
    snap.worktrees = [
      {
        path: mainPath,
        head: '1111111',
        branch: 'main',
        branchRef: 'refs/heads/main',
        isMain: true,
        isCurrent: true,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      },
      {
        path: wtPath,
        head: '2222222',
        branch: 'feat/dirty',
        branchRef: 'refs/heads/feat/dirty',
        isMain: false,
        isCurrent: false,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      }
    ]
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => {
      if (p === mainPath) return snap
      return { ...makeSnapshot(p, 'feat-dirty'), mainRepoPath: mainPath, worktrees: snap.worktrees }
    })

    const store = useWorkspaceStore()
    await store.openRepo(mainPath)
    await store.switchWorktree(mainPath, wtPath)
    await store.openCodeTab('src/dirty.ts')
    store.updateDirtyBuffer('src/dirty.ts', 'unsaved content')

    // Switch back to main repo; active worktree is clean while linked worktree stays dirty
    await store.switchWorktree(mainPath, mainPath)
    expect(store.activeRepoPath).toBe(mainPath)
    expect(store.hasDirtyInRepo(mainPath)).toBe(false)
    expect(store.hasDirtyInGroup(mainPath)).toBe(true)
  })

  it('closeRepoGroup removes main repo and all group repoTabs and switches to adjacent main repo', async () => {
    const mainA = '/repos/alpha'
    const wtA1 = '/repos/alpha.worktrees/feat-a1'
    const mainB = '/repos/beta'
    const snapA = makeSnapshot(mainA, 'alpha')
    snapA.mainRepoPath = mainA
    snapA.worktrees = [
      {
        path: mainA,
        head: '1111111',
        branch: 'main',
        branchRef: 'refs/heads/main',
        isMain: true,
        isCurrent: true,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      },
      {
        path: wtA1,
        head: '2222222',
        branch: 'feat/a1',
        branchRef: 'refs/heads/feat/a1',
        isMain: false,
        isCurrent: false,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      }
    ]
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => {
      if (p === mainA || p === wtA1) return { ...snapA, repoPath: p }
      return makeSnapshot(p, 'beta')
    })

    const store = useWorkspaceStore()
    await store.openRepo(mainB)
    await store.openRepo(mainA)
    await store.switchWorktree(mainA, wtA1)

    expect(store.openRepos).toEqual([mainB, mainA])
    expect(store.activeRepoPath).toBe(wtA1)
    expect(store.repoTabs[mainA]).toBeDefined()
    expect(store.repoTabs[wtA1]).toBeDefined()

    await store.closeRepoGroup(mainA)

    expect(store.openRepos).toEqual([mainB])
    expect(store.activeRepoPath).toBe(mainB)
    expect(store.repoTabs[mainA]).toBeUndefined()
    expect(store.repoTabs[wtA1]).toBeUndefined()
    expect(store.mainRepoByWorktree[wtA1]).toBeUndefined()
    expect(store.activeWorktreeByMainRepo[mainA]).toBeUndefined()
    expect(store.repoWorktrees[mainA]).toBeUndefined()
  })

  it('handleWorktreeRemoved clears removed tab/mappings, falls back to mainRepoPath, and refreshes worktrees', async () => {
    const mainPath = '/repos/alpha'
    const wtPath = '/repos/alpha.worktrees/feat-rm'
    const mainWt = {
      path: mainPath,
      head: '1111111',
      branch: 'main',
      branchRef: 'refs/heads/main',
      isMain: true,
      isCurrent: true,
      isDetached: false,
      isLocked: false,
      lockReason: '',
      isPrunable: false,
      pruneReason: ''
    }
    const linkedWt = {
      path: wtPath,
      head: '2222222',
      branch: 'feat/rm',
      branchRef: 'refs/heads/feat/rm',
      isMain: false,
      isCurrent: false,
      isDetached: false,
      isLocked: false,
      lockReason: '',
      isPrunable: false,
      pruneReason: ''
    }
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => {
      const s = makeSnapshot(p, p === mainPath ? 'alpha' : 'feat-rm')
      s.mainRepoPath = mainPath
      s.worktrees = [mainWt, linkedWt]
      return s
    })
    vi.mocked(api.listWorktrees).mockResolvedValueOnce([mainWt])

    const store = useWorkspaceStore()
    await store.openRepo(mainPath)
    await store.switchWorktree(mainPath, wtPath)
    expect(store.activeRepoPath).toBe(wtPath)

    await store.handleWorktreeRemoved(mainPath, wtPath)

    expect(store.repoTabs[wtPath]).toBeUndefined()
    expect(store.mainRepoByWorktree[wtPath]).toBeUndefined()
    expect(store.activeRepoPath).toBe(mainPath)
    expect(store.activeWorktreeByMainRepo[mainPath]).toBe(mainPath)
    expect(api.listWorktrees).toHaveBeenCalledWith(mainPath)
    expect(store.worktreesForMainRepo(mainPath).map((w) => w.path)).toEqual([mainPath])
  })

  it('openExternalLocation switches to matching linked worktree instead of opening a flat repo tab', async () => {
    const mainPath = '/repos/alpha'
    const wtPath = '/repos/alpha.worktrees/feat-ext'
    const snap = makeSnapshot(mainPath, 'alpha')
    snap.mainRepoPath = mainPath
    snap.worktrees = [
      {
        path: mainPath,
        head: '1111111',
        branch: 'main',
        branchRef: 'refs/heads/main',
        isMain: true,
        isCurrent: true,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      },
      {
        path: wtPath,
        head: '2222222',
        branch: 'feat/ext',
        branchRef: 'refs/heads/feat/ext',
        isMain: false,
        isCurrent: false,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      }
    ]
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => ({
      ...snap,
      repoPath: p
    }))

    const store = useWorkspaceStore()
    await store.openRepo(mainPath)

    // Match a file inside the linked worktree
    await store.openExternalLocation(`${wtPath}/src/index.ts`, 10, 4)
    expect(store.openRepos).toEqual([mainPath])
    expect(store.activeRepoPath).toBe(wtPath)
    expect(store.activeTab?.activeCodeFile).toBe('src/index.ts')
    expect(store.activeTab?.pendingCodeJump).toMatchObject({ filePath: 'src/index.ts', line: 10, col: 4 })

    // Switch back to main and match the linked worktree directory directly
    await store.switchWorktree(mainPath, mainPath)
    vi.mocked(api.isDirectory).mockResolvedValueOnce(true)
    await store.openExternalLocation(wtPath)
    expect(store.openRepos).toEqual([mainPath])
    expect(store.activeRepoPath).toBe(wtPath)
  })

  it('lazily refreshes worktrees on first switchRepo after restart before validating activeWorktreeByMainRepo', async () => {
    const mainA = '/repos/alpha'
    const mainB = '/repos/beta'
    const wtB = '/repos/beta.worktrees/feat-b'
    const makeWt = (path: string, branch: string, isMain: boolean, isPrunable = false) => ({
      path,
      head: isMain ? '1111111' : '2222222',
      branch,
      branchRef: `refs/heads/${branch}`,
      isMain,
      isCurrent: isMain,
      isDetached: false,
      isLocked: false,
      lockReason: '',
      isPrunable,
      pruneReason: isPrunable ? 'gitdir file points to non-existent location' : ''
    })

    // Valid persisted active worktree for inactive group mainB
    vi.mocked(api.getEnvironmentInfo).mockResolvedValueOnce({
      os: 'darwin',
      gitVersion: '2.45.0',
      gitError: '',
      defaultScanDir: '',
      shells: []
    })
    vi.mocked(api.loadAppState).mockResolvedValueOnce({
      openRepos: [mainA, mainB],
      activeRepo: mainA,
      activeWorktreeByMainRepo: { [mainB]: wtB },
      theme: 'dark',
      defaultScanDir: ''
    })
    vi.mocked(api.listWorktrees).mockResolvedValueOnce([makeWt(mainB, 'main', true), makeWt(wtB, 'feat/b', false)])

    const store = useWorkspaceStore()
    await store.initApp()
    expect(store.activeRepoPath).toBe(mainA)
    expect(store.activeWorktreeByMainRepo[mainB]).toBe(wtB)

    await store.switchRepo(mainB)
    expect(api.listWorktrees).toHaveBeenCalledWith(mainB)
    expect(store.activeRepoPath).toBe(wtB)
    expect(store.activeWorktreeByMainRepo[mainB]).toBe(wtB)

    // Missing/prunable persisted active worktree falls back cleanly to mainB
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(api.saveAppState).mockResolvedValue(undefined)
    vi.mocked(api.resolveWorkspaceDir).mockImplementation(async (p) => ({ path: p, isGitRepo: true }))
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => makeSnapshot(p, p.split('/').pop() || p))
    vi.mocked(api.getEnvironmentInfo).mockResolvedValueOnce({
      os: 'darwin',
      gitVersion: '2.45.0',
      gitError: '',
      defaultScanDir: '',
      shells: []
    })
    vi.mocked(api.loadAppState).mockResolvedValueOnce({
      openRepos: [mainA, mainB],
      activeRepo: mainA,
      activeWorktreeByMainRepo: { [mainB]: wtB },
      theme: 'dark',
      defaultScanDir: ''
    })
    vi.mocked(api.listWorktrees).mockResolvedValueOnce([makeWt(mainB, 'main', true), makeWt(wtB, 'feat/b', false, true)])

    const store2 = useWorkspaceStore()
    await store2.initApp()
    await store2.switchRepo(mainB)
    expect(api.listWorktrees).toHaveBeenCalledWith(mainB)
    expect(store2.activeRepoPath).toBe(mainB)
    expect(store2.activeWorktreeByMainRepo[mainB]).toBe(mainB)
  })

  it('openExternalLocation matches exact Windows directory path ignoring drive-letter casing', async () => {
    const mainWin = 'C:\\repo'
    const wtWin = 'C:\\repo.wt'
    const snap = makeSnapshot(mainWin, 'repo')
    snap.mainRepoPath = mainWin
    snap.worktrees = [
      {
        path: mainWin,
        head: '1111111',
        branch: 'main',
        branchRef: 'refs/heads/main',
        isMain: true,
        isCurrent: true,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      },
      {
        path: wtWin,
        head: '2222222',
        branch: 'feat/win',
        branchRef: 'refs/heads/feat/win',
        isMain: false,
        isCurrent: false,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      }
    ]
    vi.mocked(api.resolveWorkspaceDir).mockImplementation(async (p) => ({
      path: p,
      isGitRepo: true,
      mainRepoPath: mainWin
    }))
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => ({
      ...snap,
      repoPath: p
    }))

    const store = useWorkspaceStore()
    await store.openRepo(mainWin)
    vi.mocked(api.isDirectory).mockResolvedValueOnce(true)

    await store.openExternalLocation('c:\\repo.wt')
    expect(store.openRepos).toEqual([mainWin])
    expect(store.activeRepoPath).toBe(wtWin)
  })

  it('matches dirty tabs across Windows drive-letter casing and slash variants in hasDirtyInRepo and hasDirtyInGroup', async () => {
    const mainWin = 'C:\\repo'
    const wtWin = 'C:\\repo.wt'
    const wtVariant = 'c:/repo.wt'
    const snap = makeSnapshot(mainWin, 'repo')
    snap.mainRepoPath = mainWin
    snap.worktrees = [
      {
        path: mainWin,
        head: '1111111',
        branch: 'main',
        branchRef: 'refs/heads/main',
        isMain: true,
        isCurrent: true,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      },
      {
        path: wtWin,
        head: '2222222',
        branch: 'feat/win',
        branchRef: 'refs/heads/feat/win',
        isMain: false,
        isCurrent: false,
        isDetached: false,
        isLocked: false,
        lockReason: '',
        isPrunable: false,
        pruneReason: ''
      }
    ]
    vi.mocked(api.resolveWorkspaceDir).mockImplementation(async (p) => ({
      path: p,
      isGitRepo: true,
      mainRepoPath: mainWin
    }))
    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => ({
      ...snap,
      repoPath: p
    }))

    const store = useWorkspaceStore()
    await store.openRepo(mainWin)
    await store.switchWorktree(mainWin, wtVariant)
    await store.openCodeTab('src/win.ts')
    store.updateDirtyBuffer('src/win.ts', 'dirty windows buffer')

    expect(store.hasDirtyInRepo(wtWin)).toBe(true)
    expect(store.hasDirtyInRepo('C:/REPO.WT')).toBe(true)
    expect(store.hasDirtyInRepo('C:\\repo.wt')).toBe(true)
    expect(store.hasDirtyInRepo('C:\\other')).toBe(false)
    expect(store.hasDirtyInGroup(mainWin)).toBe(true)
    expect(store.hasDirtyInGroup('c:/repo')).toBe(true)
  })

  it('ignores stale refreshRepo and refreshWorktrees responses resolving after worktree removal or group close', async () => {
    const mainPath = '/repos/alpha'
    const wtPath = '/repos/alpha.worktrees/feat-race'
    const mainWt = {
      path: mainPath,
      head: '1111111',
      branch: 'main',
      branchRef: 'refs/heads/main',
      isMain: true,
      isCurrent: true,
      isDetached: false,
      isLocked: false,
      lockReason: '',
      isPrunable: false,
      pruneReason: ''
    }
    const linkedWt = {
      path: wtPath,
      head: '2222222',
      branch: 'feat/race',
      branchRef: 'refs/heads/feat/race',
      isMain: false,
      isCurrent: false,
      isDetached: false,
      isLocked: false,
      lockReason: '',
      isPrunable: false,
      pruneReason: ''
    }
    const bothSnap = makeSnapshot(mainPath, 'alpha')
    bothSnap.mainRepoPath = mainPath
    bothSnap.worktrees = [mainWt, linkedWt]

    vi.mocked(api.getRepoSnapshot).mockImplementation(async (p) => ({
      ...bothSnap,
      repoPath: p
    }))
    vi.mocked(api.listWorktrees).mockResolvedValue([mainWt])

    const store = useWorkspaceStore()
    await store.openRepo(mainPath)
    await store.switchWorktree(mainPath, wtPath)

    // 1. Stale refreshRepo for a removed worktree must not resurrect it in repoWorktrees / mainRepoByWorktree
    let resolveStaleSnap!: (snap: RepoSnapshot) => void
    vi.mocked(api.getRepoSnapshot).mockImplementationOnce(
      () =>
        new Promise<RepoSnapshot>((resolve) => {
          resolveStaleSnap = resolve
        })
    )
    const staleRepoRefresh = store.refreshRepo(wtPath, true)
    await store.handleWorktreeRemoved(mainPath, wtPath)
    resolveStaleSnap({ ...bothSnap, repoPath: wtPath })
    await staleRepoRefresh

    expect(store.repoTabs[wtPath]).toBeUndefined()
    expect(store.mainRepoByWorktree[wtPath]).toBeUndefined()
    expect(store.worktreesForMainRepo(mainPath).map((w) => w.path)).toEqual([mainPath])

    // 2. Stale refreshRepo and refreshWorktrees after closeRepoGroup must not resurrect closed group state
    let resolveClosedSnap!: (snap: RepoSnapshot) => void
    vi.mocked(api.getRepoSnapshot).mockImplementationOnce(
      () =>
        new Promise<RepoSnapshot>((resolve) => {
          resolveClosedSnap = resolve
        })
    )
    let resolveClosedList!: (list: api.WorktreeInfo[]) => void
    vi.mocked(api.listWorktrees).mockImplementationOnce(
      () =>
        new Promise<api.WorktreeInfo[]>((resolve) => {
          resolveClosedList = resolve
        })
    )
    const staleClosedSnapRefresh = store.refreshRepo(mainPath, true)
    const staleClosedWtRefresh = store.refreshWorktrees(mainPath)

    await store.closeRepoGroup(mainPath)
    resolveClosedSnap({ ...bothSnap, repoPath: mainPath })
    resolveClosedList([mainWt, linkedWt])
    const staleListResult = await staleClosedWtRefresh
    await staleClosedSnapRefresh

    expect(staleListResult).toEqual([])
    expect(store.openRepos).toEqual([])
    expect(store.repoTabs[mainPath]).toBeUndefined()
    expect(store.repoWorktrees[mainPath]).toBeUndefined()
    expect(store.mainRepoByWorktree[mainPath]).toBeUndefined()
    expect(store.mainRepoByWorktree[wtPath]).toBeUndefined()
  })
})
