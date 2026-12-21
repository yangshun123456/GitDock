import { isMacPlatform } from './platform'

export type FileTreeClipboardAction = 'copy' | 'cut' | 'paste' | 'delete'

export interface FileTreeClipboardContext {
  action: FileTreeClipboardAction
  leftTab: 'git' | 'files'
  leftCollapsed: boolean
  activeView: string
  hasActiveRepo: boolean
  hasBlockingModal: boolean
  isActiveElementEditable: boolean
  isFocusInFileTree: boolean
  isBodyOrNullFocus: boolean
  lastPathSource: 'tree' | 'editor'
  hasTextSelection: boolean
}

export function isEditableOrTerminalElement(el: Element | null): boolean {
  if (!el) return false
  const tag = el.tagName?.toUpperCase()
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') {
    return true
  }
  const htmlEl = el as HTMLElement
  if (htmlEl.isContentEditable) {
    return true
  }
  const contentEditableAttr = el.getAttribute?.('contenteditable')
  if (contentEditableAttr && contentEditableAttr.toLowerCase() !== 'false') {
    return true
  }
  if (typeof el.closest === 'function') {
    if (el.closest('.cm-editor, .cm-content, .xterm, [contenteditable="true"], [contenteditable=""]')) {
      return true
    }
  }
  return false
}

export function shouldHandleFileTreeClipboard(ctx: FileTreeClipboardContext): boolean {
  if (!ctx.hasActiveRepo || ctx.leftTab !== 'files' || ctx.leftCollapsed) {
    return false
  }
  if (ctx.activeView !== 'git' && ctx.activeView !== 'code') {
    return false
  }
  if (ctx.hasBlockingModal || ctx.isActiveElementEditable) {
    return false
  }
  if ((ctx.action === 'copy' || ctx.action === 'cut') && ctx.hasTextSelection) {
    return false
  }
  return ctx.isFocusInFileTree || (ctx.lastPathSource === 'tree' && ctx.isBodyOrNullFocus)
}

export function isFileTreeDeleteShortcut(
  e: Pick<KeyboardEvent, 'key' | 'code' | 'metaKey' | 'ctrlKey' | 'altKey' | 'shiftKey'>,
  hostOS?: string
): boolean {
  if (e.altKey || e.shiftKey || e.ctrlKey) {
    return false
  }
  if (e.key === 'Delete' || e.code === 'Delete') {
    return !e.metaKey
  }
  if (e.key === 'Backspace' || e.code === 'Backspace') {
    if (isMacPlatform(hostOS)) {
      return true
    }
    return !e.metaKey
  }
  return false
}

export function normalizeTreeRelPath(path: string | null | undefined): string {
  return (path || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '')
}

export function resolveTreePasteTargetDir(selectedPath: string | null, selectedIsDir: boolean | null): string {
  const norm = normalizeTreeRelPath(selectedPath)
  if (!norm) return ''
  if (selectedIsDir === true) {
    return norm
  }
  const idx = norm.lastIndexOf('/')
  return idx > 0 ? norm.slice(0, idx) : ''
}

export function pruneNestedPaths(paths: string[]): string[] {
  const unique: string[] = []
  const seen = new Set<string>()
  for (const raw of paths) {
    const norm = normalizeTreeRelPath(raw)
    if (!norm || seen.has(norm)) continue
    seen.add(norm)
    unique.push(norm)
  }
  if (unique.length <= 1) return unique
  const sortedByDepth = [...unique].sort((a, b) => a.length - b.length)
  const dropped = new Set<string>()
  for (let i = 0; i < sortedByDepth.length; i++) {
    const anc = sortedByDepth[i]
    if (dropped.has(anc)) continue
    const prefix = `${anc}/`
    for (let j = i + 1; j < sortedByDepth.length; j++) {
      if (sortedByDepth[j].startsWith(prefix)) {
        dropped.add(sortedByDepth[j])
      }
    }
  }
  return unique.filter((p) => !dropped.has(p))
}

export function resolveTreeSelectionRange(
  visiblePaths: string[],
  anchorPath: string | null,
  targetPath: string,
  existingSelected: string[] = [],
  additive = false
): { selectedPaths: string[]; anchorPath: string; focusedPath: string } {
  const targetIdx = visiblePaths.indexOf(targetPath)
  if (targetIdx < 0) {
    return {
      selectedPaths: [targetPath],
      anchorPath: targetPath,
      focusedPath: targetPath
    }
  }
  const anchorIdx = anchorPath ? visiblePaths.indexOf(anchorPath) : -1
  const resolvedAnchor = anchorIdx >= 0 ? visiblePaths[anchorIdx] : targetPath
  const start = anchorIdx >= 0 ? Math.min(anchorIdx, targetIdx) : targetIdx
  const end = anchorIdx >= 0 ? Math.max(anchorIdx, targetIdx) : targetIdx
  const range = visiblePaths.slice(start, end + 1)

  if (!additive) {
    return {
      selectedPaths: range,
      anchorPath: resolvedAnchor,
      focusedPath: targetPath
    }
  }

  const union = new Set<string>([...existingSelected, ...range])
  const ordered = visiblePaths.filter((p) => union.has(p))
  for (const p of existingSelected) {
    if (!ordered.includes(p)) ordered.push(p)
  }
  return {
    selectedPaths: ordered,
    anchorPath: resolvedAnchor,
    focusedPath: targetPath
  }
}

export function toggleTreeSelectionPath(
  selectedPaths: string[],
  targetPath: string,
  visibleOrder?: string[]
): { selectedPaths: string[]; anchorPath: string | null; focusedPath: string | null } {
  const exists = selectedPaths.includes(targetPath)
  if (exists) {
    const next = selectedPaths.filter((p) => p !== targetPath)
    const fallback = next.length > 0 ? next[next.length - 1] : null
    return {
      selectedPaths: next,
      anchorPath: fallback,
      focusedPath: fallback
    }
  }
  const set = new Set([...selectedPaths, targetPath])
  let next: string[]
  if (visibleOrder && visibleOrder.length > 0) {
    next = visibleOrder.filter((p) => set.has(p))
    for (const p of selectedPaths) {
      if (!next.includes(p)) next.push(p)
    }
    if (!next.includes(targetPath)) next.push(targetPath)
  } else {
    next = [...selectedPaths, targetPath]
  }
  return {
    selectedPaths: next,
    anchorPath: targetPath,
    focusedPath: targetPath
  }
}

export function decidePasteSource(opts: {
  hasAppClipboard: boolean
  appClipboardSysSig: string | null
  currentSysSig: string | null
}): 'app-first' | 'system-first' {
  if (!opts.hasAppClipboard) {
    return 'system-first'
  }
  if (opts.appClipboardSysSig !== null && opts.currentSysSig !== null) {
    return opts.appClipboardSysSig === opts.currentSysSig ? 'app-first' : 'system-first'
  }
  if (opts.appClipboardSysSig === null && opts.currentSysSig === null) {
    return 'app-first'
  }
  return 'system-first'
}
