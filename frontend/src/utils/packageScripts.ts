export type PackageManagerName = 'pnpm' | 'yarn' | 'bun' | 'npm'

export interface PackageScriptEntry {
  name: string
  command: string
  line: number
}

export function isPackageJsonPath(filePath: string): boolean {
  const norm = filePath.replace(/\\/g, '/').trim()
  if (!norm) return false
  const parts = norm.split('/')
  const base = parts[parts.length - 1] || ''
  return base.toLowerCase() === 'package.json'
}

export function getPackageJsonWorkDir(relPath: string): string {
  const norm = relPath.replace(/\\/g, '/').replace(/^\/+/, '')
  const idx = norm.lastIndexOf('/')
  return idx > 0 ? norm.slice(0, idx) : ''
}

export function detectPackageManager(docText: string, siblingFiles: string[] = []): PackageManagerName {
  try {
    const parsed = JSON.parse(docText) as { packageManager?: unknown }
    if (typeof parsed?.packageManager === 'string') {
      const lower = parsed.packageManager.trim().toLowerCase()
      if (lower.startsWith('pnpm')) return 'pnpm'
      if (lower.startsWith('yarn')) return 'yarn'
      if (lower.startsWith('bun')) return 'bun'
      if (lower.startsWith('npm')) return 'npm'
    }
  } catch {
    // Fall back to lockfile detection
  }
  const names = new Set(siblingFiles.map((n) => n.toLowerCase()))
  if (names.has('pnpm-lock.yaml')) return 'pnpm'
  if (names.has('yarn.lock')) return 'yarn'
  if (names.has('bun.lockb') || names.has('bun.lock')) return 'bun'
  return 'npm'
}

export function buildScriptRunCommand(pkgManager: PackageManagerName, scriptName: string): string {
  const safe = /^[A-Za-z0-9._:@/-]+$/.test(scriptName) ? scriptName : JSON.stringify(scriptName)
  return `${pkgManager} run ${safe}`
}

/**
 * Parses direct key/value entries inside the top-level "scripts" object of a package.json document
 * along with each entry's 1-based line number.
 */
export function parsePackageJsonScripts(docText: string): PackageScriptEntry[] {
  const out: PackageScriptEntry[] = []
  const len = docText.length
  let i = 0
  let line = 1

  const skipWhitespace = () => {
    while (i < len) {
      const ch = docText[i]
      if (ch === '\n') {
        line++
        i++
      } else if (ch === ' ' || ch === '\t' || ch === '\r') {
        i++
      } else {
        break
      }
    }
  }

  const readString = (): { value: string; startLine: number } | null => {
    if (docText[i] !== '"') return null
    const startIdx = i
    const startLine = line
    i++
    while (i < len) {
      const ch = docText[i]
      if (ch === '\\') {
        i += 2
        continue
      }
      if (ch === '\n') {
        line++
        i++
        continue
      }
      if (ch === '"') {
        i++
        const raw = docText.slice(startIdx, i)
        try {
          return { value: JSON.parse(raw) as string, startLine }
        } catch {
          return { value: raw.slice(1, -1), startLine }
        }
      }
      i++
    }
    return null
  }

  const skipValue = (): boolean => {
    skipWhitespace()
    if (i >= len) return false
    const ch = docText[i]
    if (ch === '"') {
      return readString() !== null
    }
    if (ch === '{' || ch === '[') {
      const open = ch
      const close = ch === '{' ? '}' : ']'
      let depth = 0
      while (i < len) {
        const c = docText[i]
        if (c === '"') {
          if (!readString()) return false
          continue
        }
        if (c === '\n') {
          line++
          i++
          continue
        }
        if (c === open) depth++
        else if (c === close) {
          depth--
          if (depth === 0) {
            i++
            return true
          }
        }
        i++
      }
      return false
    }
    while (i < len) {
      const c = docText[i]
      if (c === ',' || c === '}' || c === ']' || c === ' ' || c === '\t' || c === '\r' || c === '\n') {
        return true
      }
      i++
    }
    return true
  }

  skipWhitespace()
  if (docText[i] !== '{') return out
  i++

  while (i < len) {
    skipWhitespace()
    if (i >= len || docText[i] === '}') break
    if (docText[i] === ',') {
      i++
      continue
    }
    const keyTok = readString()
    if (!keyTok) return []
    skipWhitespace()
    if (docText[i] !== ':') return []
    i++
    skipWhitespace()

    if (keyTok.value === 'scripts' && docText[i] === '{') {
      i++
      while (i < len) {
        skipWhitespace()
        if (i >= len || docText[i] === '}') {
          if (docText[i] === '}') i++
          break
        }
        if (docText[i] === ',') {
          i++
          continue
        }
        const scriptKey = readString()
        if (!scriptKey) return out
        skipWhitespace()
        if (docText[i] !== ':') return out
        i++
        skipWhitespace()
        if (docText[i] === '"') {
          const scriptVal = readString()
          if (!scriptVal) return out
          out.push({
            name: scriptKey.value,
            command: scriptVal.value,
            line: scriptKey.startLine
          })
        } else if (!skipValue()) {
          return out
        }
      }
      continue
    }

    if (!skipValue()) return out
  }

  return out
}
