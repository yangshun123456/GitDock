export const EXT_FILE_PREFIX = '__ext__::'

export function isExternalFileKey(key: string | null | undefined): boolean {
  return Boolean(key && key.startsWith(EXT_FILE_PREFIX))
}

export function makeExternalFileKey(absPath: string): string {
  const norm = absPath.replace(/\\/g, '/')
  return `${EXT_FILE_PREFIX}${norm}`
}

export function getExternalFilePath(key: string): string {
  if (!isExternalFileKey(key)) return key
  return key.slice(EXT_FILE_PREFIX.length)
}

/**
 * Checks whether absPath resides inside repoPath.
 * Returns normalized repo-relative path if inside, or null if external.
 */
export function resolveRepoRelativeIfInside(repoPath: string, absPath: string): string | null {
  const normRepo = repoPath.replace(/\\/g, '/').replace(/\/+$/, '')
  const normAbs = absPath.replace(/\\/g, '/')
  if (!normRepo || !normAbs) return null
  const prefix = `${normRepo}/`
  if (normAbs.startsWith(prefix)) {
    const rel = normAbs.slice(prefix.length)
    if (rel && !rel.startsWith('.git/') && rel !== '.git') {
      return rel
    }
  }
  return null
}
