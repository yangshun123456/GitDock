import { type Completion, type CompletionContext, type CompletionResult } from '@codemirror/autocomplete'
import { EditorState, Prec, StateEffect, StateField, type Extension } from '@codemirror/state'
import { Decoration, type DecorationSet, EditorView, keymap, ViewPlugin, type ViewUpdate } from '@codemirror/view'
import type { ExportedSymbol, ImportPathCandidate } from '../api/wails'
import {
  detectImportContextAtCursor,
  extractDocumentWords,
  getLanguageKeywords,
  inspectCodePosition,
  parseDocumentImports,
  parseDocumentSymbols
} from './codeIntel'

export interface CodeIntelCoords {
  x: number
  y: number
  top: number
}

export interface CodeIntelExtensionOptions {
  getFilePath: () => string
  isExternal: () => boolean
  getImportPathCandidates: (prefix: string) => Promise<ImportPathCandidate[]>
  getImportTargetExports: (specifier: string) => Promise<ExportedSymbol[]>
  onSmartJump: (view: EditorView, pos: number, coords: CodeIntelCoords) => void
  onFindReferences: (view: EditorView, pos: number, coords: CodeIntelCoords) => void
  onNavigateBack: () => void
  onNavigateForward: () => void
}

const setHoverLinkEffect = StateEffect.define<{ from: number; to: number } | null>()

/**
 * Triggers a temporary highlight on a 1-based line number (pass 0 to clear).
 */
export const flashCodeLineEffect = StateEffect.define<number>()

const hoverLinkMark = Decoration.mark({ class: 'cm-codeintel-link' })
const flashLineDeco = Decoration.line({ class: 'cm-codeintel-flash-line' })

const hoverLinkField = StateField.define<DecorationSet>({
  create() {
    return Decoration.none
  },
  update(decos, tr) {
    let next = decos.map(tr.changes)
    for (const eff of tr.effects) {
      if (eff.is(setHoverLinkEffect)) {
        if (!eff.value || eff.value.from >= eff.value.to || eff.value.to > tr.state.doc.length) {
          next = Decoration.none
        } else {
          next = Decoration.set([hoverLinkMark.range(eff.value.from, eff.value.to)])
        }
      }
    }
    return next
  },
  provide: (f) => EditorView.decorations.from(f)
})

const flashLineField = StateField.define<DecorationSet>({
  create() {
    return Decoration.none
  },
  update(decos, tr) {
    let next = decos.map(tr.changes)
    for (const eff of tr.effects) {
      if (eff.is(flashCodeLineEffect)) {
        const lineNo = eff.value
        if (lineNo <= 0 || lineNo > tr.state.doc.lines) {
          next = Decoration.none
        } else {
          const line = tr.state.doc.line(lineNo)
          next = Decoration.set([flashLineDeco.range(line.from)])
        }
      }
    }
    return next
  },
  provide: (f) => EditorView.decorations.from(f)
})

function isMacPlatform(): boolean {
  if (typeof navigator === 'undefined') return false
  return /mac/i.test(navigator.platform || navigator.userAgent || '')
}

function isJumpModifierEvent(ev: MouseEvent | KeyboardEvent): boolean {
  return isMacPlatform() ? ev.metaKey && !ev.ctrlKey && !ev.altKey : ev.ctrlKey && !ev.metaKey && !ev.altKey
}

function mapSymbolKindToCmType(kind: string): string {
  switch (kind) {
    case 'function':
      return 'function'
    case 'method':
      return 'method'
    case 'class':
      return 'class'
    case 'type':
      return 'type'
    case 'const':
      return 'constant'
    case 'variable':
      return 'variable'
    default:
      return 'variable'
  }
}

function getCursorCoords(view: EditorView, pos: number): CodeIntelCoords {
  const rect = view.coordsAtPos(pos)
  if (rect) {
    return { x: rect.left, y: rect.bottom, top: rect.top }
  }
  const box = view.dom.getBoundingClientRect()
  return { x: box.left + 48, y: box.top + 48, top: box.top + 30 }
}

export function createCodeIntelExtension(options: CodeIntelExtensionOptions): Extension {
  const completionSource = async (context: CompletionContext): Promise<CompletionResult | null> => {
    const filePath = options.getFilePath()
    if (!filePath) return null
    const docText = context.state.doc.toString()

    // 1. Import path / named import completions
    const importCtx = detectImportContextAtCursor(docText, context.pos)
    if (importCtx?.kind === 'import-path') {
      if (options.isExternal()) return null
      try {
        const candidates = await options.getImportPathCandidates(importCtx.prefix)
        if (!candidates || candidates.length === 0) return null
        return {
          from: importCtx.from,
          to: importCtx.to,
          filter: false,
          options: candidates.map<Completion>((c) => ({
            label: c.insertText,
            displayLabel: c.isDir ? `${c.label}/` : c.label,
            type: c.isDir ? 'namespace' : 'file',
            detail: c.isDir ? '目录' : c.relPath,
            boost: c.isDir ? 10 : 5
          }))
        }
      } catch {
        return null
      }
    }

    if (importCtx?.kind === 'named-import') {
      if (options.isExternal()) return null
      try {
        const exportsList = await options.getImportTargetExports(importCtx.specifier)
        if (!exportsList || exportsList.length === 0) return null
        return {
          from: importCtx.from,
          to: importCtx.to,
          options: exportsList.map<Completion>((e) => ({
            label: e.name,
            type: mapSymbolKindToCmType(e.kind),
            detail: e.detail || `导出自 ${importCtx.specifier}`,
            boost: 20
          }))
        }
      } catch {
        return null
      }
    }

    // 2. Namespace member completion: `ns.` -> target module exports
    const nsMatch = context.matchBefore(/([A-Za-z_$][A-Za-z0-9_$]*)\.([A-Za-z_$][A-Za-z0-9_$]*)?$/)
    if (nsMatch && !options.isExternal()) {
      const dotIdx = nsMatch.text.indexOf('.')
      const nsName = nsMatch.text.slice(0, dotIdx)
      const imports = parseDocumentImports(docText, filePath)
      const nsImp = imports.find((i) => i.isNamespace && i.localName === nsName)
      if (nsImp) {
        try {
          const exportsList = await options.getImportTargetExports(nsImp.specifier)
          if (exportsList.length > 0) {
            return {
              from: nsMatch.from + dotIdx + 1,
              options: exportsList.map<Completion>((e) => ({
                label: e.name,
                type: mapSymbolKindToCmType(e.kind),
                detail: e.detail || `来自 ${nsImp.specifier}`,
                boost: 30
              }))
            }
          }
        } catch {
          // Fall through to general completion
        }
      }
    }

    // 3. General identifier completion (local defs + imported symbols + document words + keywords)
    const word = context.matchBefore(/[A-Za-z_$][A-Za-z0-9_$]*/)
    if (!word) {
      if (!context.explicit) return null
    } else if (word.from === word.to && !context.explicit) {
      return null
    }

    const from = word ? word.from : context.pos
    const seen = new Set<string>()
    const completions: Completion[] = []

    const pushItem = (item: Completion) => {
      if (!item.label || seen.has(item.label)) return
      seen.add(item.label)
      completions.push(item)
    }

    // Local definitions (highest priority)
    for (const def of parseDocumentSymbols(docText, filePath)) {
      pushItem({
        label: def.name,
        type: mapSymbolKindToCmType(def.kind),
        detail: `第 ${def.line} 行`,
        info: def.detail,
        boost: 40
      })
    }

    // Imported symbols
    for (const imp of parseDocumentImports(docText, filePath)) {
      if (!imp.localName) continue
      pushItem({
        label: imp.localName,
        type: imp.isNamespace ? 'namespace' : 'function',
        detail: `来自 ${imp.specifier}`,
        boost: 35
      })
    }

    // Document identifiers
    for (const w of extractDocumentWords(docText, 240)) {
      if (w.length < 2) continue
      pushItem({
        label: w,
        type: 'text',
        boost: 10
      })
    }

    // Language keywords
    for (const kw of getLanguageKeywords(filePath)) {
      pushItem({
        label: kw,
        type: 'keyword',
        boost: 5
      })
    }

    if (completions.length === 0) return null
    return {
      from,
      options: completions,
      validFor: /^[A-Za-z0-9_$]*$/
    }
  }

  const hoverAndClickPlugin = ViewPlugin.fromClass(
    class {
      private view: EditorView
      private lastRangeKey = ''
      private lastPointer: { x: number; y: number } | null = null
      private modHeld = false

      constructor(view: EditorView) {
        this.view = view
        view.dom.addEventListener('mousemove', this.onMouseMove)
        view.dom.addEventListener('mouseleave', this.onMouseLeave)
        view.dom.addEventListener('mousedown', this.onMouseDown)
        window.addEventListener('keydown', this.onKeyDown)
        window.addEventListener('keyup', this.onKeyUp)
        window.addEventListener('blur', this.onBlur)
      }

      update(_update: ViewUpdate) {
        if (!this.modHeld && this.lastRangeKey) {
          this.clearHover()
        }
      }

      destroy() {
        this.view.dom.removeEventListener('mousemove', this.onMouseMove)
        this.view.dom.removeEventListener('mouseleave', this.onMouseLeave)
        this.view.dom.removeEventListener('mousedown', this.onMouseDown)
        window.removeEventListener('keydown', this.onKeyDown)
        window.removeEventListener('keyup', this.onKeyUp)
        window.removeEventListener('blur', this.onBlur)
      }

      private clearHover() {
        if (!this.lastRangeKey) return
        this.lastRangeKey = ''
        this.view.dispatch({ effects: setHoverLinkEffect.of(null) })
      }

      private refreshHoverAt(x: number, y: number) {
        const filePath = options.getFilePath()
        if (!filePath) {
          this.clearHover()
          return
        }
        const pos = this.view.posAtCoords({ x, y })
        if (pos == null) {
          this.clearHover()
          return
        }
        const target = inspectCodePosition(this.view.state.doc.toString(), filePath, pos)
        if (!target || target.from >= target.to) {
          this.clearHover()
          return
        }
        const key = `${target.from}:${target.to}`
        if (key === this.lastRangeKey) return
        this.lastRangeKey = key
        this.view.dispatch({ effects: setHoverLinkEffect.of({ from: target.from, to: target.to }) })
      }

      private onMouseMove = (ev: MouseEvent) => {
        this.lastPointer = { x: ev.clientX, y: ev.clientY }
        this.modHeld = isJumpModifierEvent(ev)
        if (!this.modHeld) {
          this.clearHover()
          return
        }
        this.refreshHoverAt(ev.clientX, ev.clientY)
      }

      private onMouseLeave = () => {
        this.lastPointer = null
        this.clearHover()
      }

      private onKeyDown = (ev: KeyboardEvent) => {
        const nextMod = isJumpModifierEvent(ev)
        if (nextMod !== this.modHeld) {
          this.modHeld = nextMod
          if (this.modHeld && this.lastPointer) {
            this.refreshHoverAt(this.lastPointer.x, this.lastPointer.y)
          } else if (!this.modHeld) {
            this.clearHover()
          }
        }
      }

      private onKeyUp = (ev: KeyboardEvent) => {
        if (!isJumpModifierEvent(ev)) {
          this.modHeld = false
          this.clearHover()
        }
      }

      private onBlur = () => {
        this.modHeld = false
        this.lastPointer = null
        this.clearHover()
      }

      private onMouseDown = (ev: MouseEvent) => {
        if (ev.button !== 0 || !isJumpModifierEvent(ev)) return
        const filePath = options.getFilePath()
        if (!filePath) return
        const pos = this.view.posAtCoords({ x: ev.clientX, y: ev.clientY })
        if (pos == null) return
        const target = inspectCodePosition(this.view.state.doc.toString(), filePath, pos)
        if (!target) return

        ev.preventDefault()
        ev.stopPropagation()
        this.clearHover()
        const rect = this.view.coordsAtPos(pos)
        const coords: CodeIntelCoords = rect
          ? { x: rect.left, y: rect.bottom, top: rect.top }
          : { x: ev.clientX, y: ev.clientY + 10, top: ev.clientY - 10 }
        options.onSmartJump(this.view, pos, coords)
      }
    }
  )

  const navKeymap = Prec.high(
    keymap.of([
      {
        key: 'F12',
        run: (view) => {
          const head = view.state.selection.main.head
          options.onSmartJump(view, head, getCursorCoords(view, head))
          return true
        }
      },
      {
        key: 'Shift-F12',
        run: (view) => {
          const head = view.state.selection.main.head
          options.onFindReferences(view, head, getCursorCoords(view, head))
          return true
        }
      },
      {
        key: 'Alt-ArrowLeft',
        run: () => {
          options.onNavigateBack()
          return true
        }
      },
      {
        key: 'Alt-ArrowRight',
        run: () => {
          options.onNavigateForward()
          return true
        }
      }
    ])
  )

  const intelTheme = EditorView.theme({
    '.cm-codeintel-link': {
      textDecoration: 'underline',
      textUnderlineOffset: '2px',
      cursor: 'pointer',
      color: 'var(--gk-blue, #4c8bf5)'
    },
    '.cm-codeintel-flash-line': {
      backgroundColor: 'rgba(56, 189, 248, 0.22)',
      transition: 'background-color 0.45s ease'
    },
    '.cm-tooltip.cm-tooltip-autocomplete': {
      backgroundColor: 'var(--gk-right)',
      border: '1px solid var(--gk-border)',
      borderRadius: '6px',
      boxShadow: '0 12px 32px rgba(0, 0, 0, 0.42)',
      overflow: 'hidden'
    },
    '.cm-tooltip-autocomplete > ul': {
      fontFamily: 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace',
      fontSize: '12px',
      maxHeight: '240px',
      backgroundColor: 'var(--gk-right)'
    },
    '.cm-tooltip-autocomplete > ul > li': {
      padding: '3px 8px',
      color: 'var(--gk-text)'
    },
    '.cm-tooltip-autocomplete > ul > li[aria-selected]': {
      backgroundColor: 'var(--gk-select)',
      color: 'var(--gk-text)'
    },
    '.cm-completionDetail': {
      marginLeft: '10px',
      fontSize: '11px',
      color: 'var(--gk-muted)',
      fontStyle: 'normal'
    },
    '.cm-completionInfo': {
      backgroundColor: 'var(--gk-right)',
      border: '1px solid var(--gk-border)',
      color: 'var(--gk-text)',
      borderRadius: '6px',
      fontSize: '11.5px',
      padding: '6px 8px'
    }
  })

  return [
    hoverLinkField,
    flashLineField,
    hoverAndClickPlugin,
    navKeymap,
    intelTheme,
    EditorState.languageData.of(() => [{ autocomplete: completionSource }])
  ]
}
