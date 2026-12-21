import type { ChangedFile } from '../api/wails'

export interface GitStatusVisual {
  color: string
  strikethrough: boolean
  label: string
}

/**
 * Resolves consistent Git file status text color across file tree, editor tabs, and commit panel.
 * - Added (A): green
 * - Untracked (??): amber
 * - Modified / Renamed / Copied (M, R, C, ...): blue
 * - Deleted (D): red + strikethrough
 * - Conflicted: red
 */
export function resolveGitChangeVisual(
  change: Pick<ChangedFile, 'status' | 'conflicted'> | null | undefined
): GitStatusVisual | null {
  if (!change) return null
  if (change.conflicted) {
    return { color: 'var(--gk-red)', strikethrough: false, label: '!' }
  }
  const status = (change.status || '').trim().toUpperCase()
  if (!status) return null
  if (status === 'D') {
    return { color: 'var(--gk-red)', strikethrough: true, label: 'D' }
  }
  if (status === 'A') {
    return { color: 'var(--gk-green)', strikethrough: false, label: 'A' }
  }
  if (status === '??') {
    return { color: 'var(--gk-amber)', strikethrough: false, label: '??' }
  }
  return { color: 'var(--gk-blue)', strikethrough: false, label: status }
}
