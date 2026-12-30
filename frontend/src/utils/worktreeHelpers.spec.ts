import { describe, expect, it } from 'vitest'
import type { WorktreeInfo } from '../api/wails'
import {
  buildCloseGroupSummary,
  buildDefaultWorktreePath,
  findWorktreeForBranch,
  formatWorktreeLabel,
  isSafeWorktreeBranchDir,
  normalizeRepoPathKey,
  pathsEqual,
  remoteRefToLocalBranch,
  sanitizeWorktreeBranchDir
} from './worktreeHelpers'

function makeWorktree(overrides: Partial<WorktreeInfo>): WorktreeInfo {
  return {
    path: '/Users/me/demo',
    head: 'abcdef1234567890',
    branch: 'main',
    branchRef: 'refs/heads/main',
    isMain: false,
    isCurrent: false,
    isDetached: false,
    isLocked: false,
    lockReason: '',
    isPrunable: false,
    pruneReason: '',
    ...overrides
  }
}

describe('worktreeHelpers', () => {
  describe('normalizeRepoPathKey & pathsEqual', () => {
    it('normalizes slashes and trims trailing separators on POSIX paths', () => {
      expect(normalizeRepoPathKey('/Users/me/demo/')).toBe('/Users/me/demo')
      expect(normalizeRepoPathKey('/Users/me//demo///')).toBe('/Users/me/demo')
      expect(normalizeRepoPathKey('  /Users/me/demo/  ')).toBe('/Users/me/demo')
      expect(normalizeRepoPathKey('/')).toBe('/')
      expect(normalizeRepoPathKey('   ')).toBe('')
    })

    it('normalizes Windows backslashes, trailing slashes, and drive-letter casing', () => {
      expect(normalizeRepoPathKey('C:\\src\\demo\\')).toBe('c:/src/demo')
      expect(normalizeRepoPathKey('D:\\Repos\\MyApp\\\\')).toBe('d:/repos/myapp')
      expect(normalizeRepoPathKey('C:\\')).toBe('c:/')
      expect(pathsEqual('C:\\src\\demo\\', 'c:/src/demo')).toBe(true)
      expect(pathsEqual('/Users/me/demo/', '/Users/me/demo')).toBe(true)
      expect(pathsEqual('/Users/me/demo', '/Users/me/other')).toBe(false)
      expect(pathsEqual('', '')).toBe(false)
    })
  })

  describe('sanitizeWorktreeBranchDir & isSafeWorktreeBranchDir', () => {
    it('replaces slashes with hyphens after trimming', () => {
      expect(sanitizeWorktreeBranchDir('feature/login/v2')).toBe('feature-login-v2')
      expect(sanitizeWorktreeBranchDir('  feat/a  ')).toBe('feat-a')
    })

    it('validates safe branch names and rejects empty, traversal, and absolute paths', () => {
      expect(isSafeWorktreeBranchDir('feat/a')).toBe(true)
      expect(isSafeWorktreeBranchDir('feature/login/v2')).toBe(true)
      expect(isSafeWorktreeBranchDir('fix-123_ok')).toBe(true)

      expect(isSafeWorktreeBranchDir('')).toBe(false)
      expect(isSafeWorktreeBranchDir('   ')).toBe(false)
      expect(isSafeWorktreeBranchDir('../escape')).toBe(false)
      expect(isSafeWorktreeBranchDir('a/../b')).toBe(false)
      expect(isSafeWorktreeBranchDir('a/./b')).toBe(false)
      expect(isSafeWorktreeBranchDir('/abs/path')).toBe(false)
      expect(isSafeWorktreeBranchDir('\\abs\\path')).toBe(false)
      expect(isSafeWorktreeBranchDir('C:\\abs\\path')).toBe(false)
      expect(isSafeWorktreeBranchDir('C:/abs/path')).toBe(false)
      expect(isSafeWorktreeBranchDir('a\\b')).toBe(false)
      expect(isSafeWorktreeBranchDir('-leading-dash')).toBe(false)
      expect(isSafeWorktreeBranchDir('feat/a/')).toBe(false)
      expect(isSafeWorktreeBranchDir('a//b')).toBe(false)
      expect(isSafeWorktreeBranchDir('bad:name')).toBe(false)
    })
  })

  describe('buildDefaultWorktreePath', () => {
    it('derives sibling .worktrees path on POSIX and trims trailing slash', () => {
      expect(buildDefaultWorktreePath('/Users/me/demo', 'feat/a')).toBe('/Users/me/demo.worktrees/feat-a')
      expect(buildDefaultWorktreePath('/Users/me/demo/', 'feature/login/v2')).toBe(
        '/Users/me/demo.worktrees/feature-login-v2'
      )
      expect(buildDefaultWorktreePath('/demo', 'feat/a')).toBe('/demo.worktrees/feat-a')
    })

    it('preserves Windows backslash separators', () => {
      expect(buildDefaultWorktreePath('C:\\src\\demo', 'feat/a')).toBe('C:\\src\\demo.worktrees\\feat-a')
      expect(buildDefaultWorktreePath('C:\\src\\demo\\', 'feat/a')).toBe('C:\\src\\demo.worktrees\\feat-a')
      expect(buildDefaultWorktreePath('C:\\demo', 'feat/a')).toBe('C:\\demo.worktrees\\feat-a')
    })

    it('returns empty string when repo path or branch is invalid', () => {
      expect(buildDefaultWorktreePath('', 'feat/a')).toBe('')
      expect(buildDefaultWorktreePath('/Users/me/demo', '../escape')).toBe('')
      expect(buildDefaultWorktreePath('/Users/me/demo', '')).toBe('')
      expect(buildDefaultWorktreePath('/', 'feat/a')).toBe('')
    })
  })

  describe('remoteRefToLocalBranch', () => {
    it('strips remote prefix from remote branch names', () => {
      expect(remoteRefToLocalBranch('origin/feat/a')).toBe('feat/a')
      expect(remoteRefToLocalBranch('upstream/main')).toBe('main')
      expect(remoteRefToLocalBranch('refs/remotes/origin/feat/a')).toBe('feat/a')
      expect(remoteRefToLocalBranch('  origin/release/v1  ')).toBe('release/v1')
      expect(remoteRefToLocalBranch('main')).toBe('main')
      expect(remoteRefToLocalBranch('   ')).toBe('')
    })
  })

  describe('findWorktreeForBranch', () => {
    const worktrees: WorktreeInfo[] = [
      makeWorktree({ path: '/Users/me/demo', branch: 'main', isMain: true }),
      makeWorktree({ path: '/Users/me/demo.worktrees/feat-a', branch: 'feat/a' }),
      makeWorktree({ path: '/Users/me/demo.worktrees/detached', branch: '', isDetached: true })
    ]

    it('finds matching worktree while skipping excludePath and detached entries', () => {
      expect(findWorktreeForBranch(worktrees, 'feat/a')?.path).toBe('/Users/me/demo.worktrees/feat-a')
      expect(findWorktreeForBranch(worktrees, 'refs/heads/feat/a')?.path).toBe('/Users/me/demo.worktrees/feat-a')
      expect(findWorktreeForBranch(worktrees, 'feat/a', '/Users/me/demo.worktrees/feat-a/')).toBeNull()
      expect(findWorktreeForBranch(worktrees, 'main', '/Users/me/demo')).toBeNull()
      expect(findWorktreeForBranch(worktrees, '')).toBeNull()
      expect(findWorktreeForBranch(worktrees, 'non-existent')).toBeNull()
    })
  })

  describe('formatWorktreeLabel', () => {
    it('formats branch name or detached HEAD with short hash', () => {
      expect(formatWorktreeLabel(makeWorktree({ branch: 'feat/a', isDetached: false }))).toBe('feat/a')
      expect(
        formatWorktreeLabel(makeWorktree({ branch: '', isDetached: true, head: '1234567890abcdef' }))
      ).toBe('分离头指针 (1234567)')
      expect(formatWorktreeLabel(makeWorktree({ branch: '', isDetached: true, head: '' }))).toBe('分离头指针')
    })
  })

  describe('buildCloseGroupSummary', () => {
    it('formats affected worktree details with dirty and running statuses', () => {
      const msg = buildCloseGroupSummary('demo', [
        { label: 'main', dirty: false, running: false },
        { label: 'feat/a', dirty: true, running: false },
        { label: 'feat/b', dirty: true, running: true }
      ])
      expect(msg).toContain('demo')
      expect(msg).not.toContain('- main')
      expect(msg).toContain('feat/a')
      expect(msg).toContain('未保存修改')
      expect(msg).toContain('feat/b')
      expect(msg).toContain('运行中终端')
    })

    it('returns empty string when no worktrees are affected', () => {
      expect(buildCloseGroupSummary('demo', [{ label: 'main', dirty: false, running: false }])).toBe('')
    })
  })
})
