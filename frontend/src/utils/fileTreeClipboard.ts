export type FileTreeClipboardAction = 'copy' | 'cut' | 'paste'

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

export function resolveTreePasteTargetDir(selectedPath: string | null, selectedIsDir: boolean | null): string {
  const norm = (selectedPath || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '')
  if (!norm) return ''
  if (selectedIsDir === true) {
    return norm
  }
  const idx = norm.lastIndexOf('/')
  return idx > 0 ? norm.slice(0, idx) : ''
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
