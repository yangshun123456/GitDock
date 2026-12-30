import type { WorktreeInfo } from '../api/wails'

const ILLEGAL_DIR_CHARS_RE = /[:*?"<>|]/

/**
 * Normalizes a local repository or worktree path into a stable lookup key:
 * unifies separators to `/`, strips redundant trailing slashes, and lowercases
 * Windows drive-letter paths.
 */
export function normalizeRepoPathKey(path: string): string {
  const trimmed = path.trim()
  if (!trimmed) return ''

  let normalized = trimmed.replace(/\\/g, '/').replace(/\/+/g, '/')
  if (normalized.length > 1 && !/^[A-Za-z]:\/$/.test(normalized)) {
    normalized = normalized.replace(/\/+$/, '')
  }
  if (/^[A-Za-z]:(?:\/|$)/.test(normalized)) {
    normalized = normalized.toLowerCase()
  }
  return normalized
}

/**
 * Compares two repository or worktree paths after normalization.
 */
export function pathsEqual(a: string, b: string): boolean {
  const ka = normalizeRepoPathKey(a)
  const kb = normalizeRepoPathKey(b)
  return Boolean(ka && kb && ka === kb)
}

/**
 * Converts a branch name into a flat sibling directory name by replacing `/` with `-`.
 */
export function sanitizeWorktreeBranchDir(branch: string): string {
  return branch.trim().replace(/\//g, '-')
}

/**
 * Validates that a branch name can be safely mapped to a sibling worktree directory name.
 * Rejects empty strings, leading `-`, traversal segments (`..`, `.`), absolute paths,
 * backslashes, and illegal filename characters.
 */
export function isSafeWorktreeBranchDir(branch: string): boolean {
  const b = branch.trim()
  if (!b) return false
  if (b.startsWith('-')) return false
  if (b.startsWith('/') || b.startsWith('\\') || /^[A-Za-z]:/.test(b)) return false
  if (b.includes('\\')) return false

  const segments = b.split('/')
  if (segments.some((seg) => seg === '' || seg === '.' || seg === '..')) {
    return false
  }

  const sanitized = sanitizeWorktreeBranchDir(b)
  if (!sanitized || sanitized === '.' || sanitized === '..') return false
  if (ILLEGAL_DIR_CHARS_RE.test(sanitized)) return false
  for (let i = 0; i < sanitized.length; i++) {
    if (sanitized.charCodeAt(i) < 0x20) return false
  }
  return true
}

/**
 * Computes the default target directory for a new worktree:
 * `<mainParent>/<mainName>.worktrees/<sanitizedBranch>`, preserving Windows backslashes.
 */
export function buildDefaultWorktreePath(mainRepoPath: string, branch: string): string {
  const rawMain = mainRepoPath.trim()
  if (!rawMain || !isSafeWorktreeBranchDir(branch)) return ''

  const sep = rawMain.includes('\\') ? '\\' : '/'
  let cleanMain = rawMain.replace(/[\\/]+$/, '')
  if (!cleanMain || /^[A-Za-z]:$/.test(cleanMain)) {
    return ''
  }

  const lastSep = Math.max(cleanMain.lastIndexOf('/'), cleanMain.lastIndexOf('\\'))
  const mainName = lastSep >= 0 ? cleanMain.slice(lastSep + 1) : cleanMain
  if (!mainName || mainName === '.' || mainName === '..') return ''

  const dirName = sanitizeWorktreeBranchDir(branch)
  if (lastSep < 0) {
    return `${mainName}.worktrees${sep}${dirName}`
  }
  const mainParent = cleanMain.slice(0, lastSep)
  const prefix = mainParent === '' ? sep : `${mainParent}${sep}`
  return `${prefix}${mainName}.worktrees${sep}${dirName}`
}

/**
 * Strips the remote prefix (e.g. `origin/feat/a` or `refs/remotes/origin/feat/a`)
 * to obtain the local branch name (`feat/a`).
 */
export function remoteRefToLocalBranch(remoteRef: string): string {
  let s = remoteRef.trim()
  if (!s) return ''
  if (s.startsWith('refs/remotes/')) {
    s = s.slice('refs/remotes/'.length)
  }
  const slashIdx = s.indexOf('/')
  return slashIdx >= 0 ? s.slice(slashIdx + 1) : s
}

/**
 * Finds an active worktree checking out `branchName`, skipping detached entries
 * and an optional `excludePath` (such as the currently active worktree).
 */
export function findWorktreeForBranch(
  worktrees: WorktreeInfo[],
  branchName: string,
  excludePath?: string
): WorktreeInfo | null {
  const target = branchName.trim().replace(/^refs\/heads\//, '')
  if (!target || !worktrees.length) return null

  for (const wt of worktrees) {
    if (wt.isDetached || !wt.branch) continue
    if (excludePath && pathsEqual(wt.path, excludePath)) continue
    if (wt.branch === target) {
      return wt
    }
  }
  return null
}

/**
 * Formats a concise human-readable label for a worktree (branch name or detached HEAD).
 */
export function formatWorktreeLabel(wt: WorktreeInfo): string {
  if (!wt.isDetached && wt.branch) {
    return wt.branch
  }
  const shortHash = (wt.head || '').trim().slice(0, 7)
  return shortHash ? `分离头指针 (${shortHash})` : '分离头指针'
}

/**
 * Builds a confirmation message listing worktrees with unsaved edits or running terminals
 * before closing an entire repository group.
 */
export function buildCloseGroupSummary(
  mainName: string,
  items: Array<{ label: string; dirty: boolean; running: boolean }>
): string {
  const affected = items.filter((item) => item.dirty || item.running)
  if (affected.length === 0) return ''

  const lines = affected.map((item) => {
    const reasons: string[] = []
    if (item.dirty) reasons.push('未保存修改')
    if (item.running) reasons.push('运行中终端')
    return `- ${item.label}：${reasons.join('、')}`
  })

  return [
    `工程「${mainName}」以下 Worktree 存在未保存修改或运行中终端：`,
    ...lines,
    '关闭整个工程标签后，未保存的修改和后台终端会话将被终止。'
  ].join('\n')
}
