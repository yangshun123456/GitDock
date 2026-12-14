import { RangeSetBuilder, type Extension } from '@codemirror/state'
import { EditorView, gutter, GutterMarker } from '@codemirror/view'
import {
  buildScriptRunCommand,
  detectPackageManager,
  isPackageJsonPath,
  parsePackageJsonScripts,
  type PackageManagerName,
  type PackageScriptEntry
} from './packageScripts'

export interface PackageScriptsGutterOptions {
  getFilePath: () => string
  getPackageManagerHint?: () => PackageManagerName | null
  onRunScript: (script: PackageScriptEntry, pkgManager: PackageManagerName) => void
}

class ScriptRunMarker extends GutterMarker {
  constructor(
    readonly script: PackageScriptEntry,
    readonly pkgManager: PackageManagerName,
    readonly onRun: (script: PackageScriptEntry, pkgManager: PackageManagerName) => void
  ) {
    super()
  }

  eq(other: GutterMarker): boolean {
    return (
      other instanceof ScriptRunMarker &&
      other.script.name === this.script.name &&
      other.script.command === this.script.command &&
      other.pkgManager === this.pkgManager
    )
  }

  toDOM(): HTMLElement {
    const btn = document.createElement('button')
    btn.type = 'button'
    btn.className = 'cm-script-run-btn'
    const cmd = buildScriptRunCommand(this.pkgManager, this.script.name)
    btn.title = `运行 ${cmd}\n${this.script.command}`
    btn.setAttribute('aria-label', `运行脚本 ${this.script.name}`)
    btn.innerHTML =
      '<svg width="11" height="11" viewBox="0 0 12 12" fill="currentColor" aria-hidden="true"><path d="M2.5 1.75L10.25 6L2.5 10.25V1.75Z"/></svg>'
    btn.addEventListener('mousedown', (ev) => {
      ev.preventDefault()
      ev.stopPropagation()
    })
    btn.addEventListener('click', (ev) => {
      ev.preventDefault()
      ev.stopPropagation()
      this.onRun(this.script, this.pkgManager)
    })
    return btn
  }
}

const scriptGutterTheme = EditorView.baseTheme({
  '.cm-script-run-gutter': {
    width: '20px',
    minWidth: '20px'
  },
  '.cm-script-run-gutter .cm-gutterElement': {
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    padding: '0 2px'
  },
  '.cm-script-run-btn': {
    display: 'inline-flex',
    alignItems: 'center',
    justifyContent: 'center',
    width: '16px',
    height: '16px',
    padding: '0',
    border: 'none',
    borderRadius: '4px',
    background: 'transparent',
    color: '#3fb950',
    cursor: 'pointer',
    transition: 'background-color 0.12s ease, transform 0.12s ease, color 0.12s ease'
  },
  '.cm-script-run-btn:hover': {
    background: 'rgba(63, 185, 80, 0.2)',
    color: '#56d364',
    transform: 'scale(1.08)'
  },
  '.cm-script-run-btn:active': {
    transform: 'scale(0.95)'
  }
})

export function createPackageScriptsExtension(options: PackageScriptsGutterOptions): Extension {
  const runGutter = gutter({
    class: 'cm-script-run-gutter',
    markers(view) {
      const builder = new RangeSetBuilder<GutterMarker>()
      const filePath = options.getFilePath()
      if (!isPackageJsonPath(filePath)) {
        return builder.finish()
      }
      const docText = view.state.doc.toString()
      const scripts = parsePackageJsonScripts(docText)
      if (scripts.length === 0) {
        return builder.finish()
      }
      const hint = options.getPackageManagerHint?.()
      const declared = docText.includes('"packageManager"') ? detectPackageManager(docText) : null
      const pkgManager: PackageManagerName = declared || hint || detectPackageManager(docText)
      for (const entry of scripts) {
        if (entry.line >= 1 && entry.line <= view.state.doc.lines) {
          const lineInfo = view.state.doc.line(entry.line)
          builder.add(lineInfo.from, lineInfo.from, new ScriptRunMarker(entry, pkgManager, options.onRunScript))
        }
      }
      return builder.finish()
    }
  })

  return [scriptGutterTheme, runGutter]
}
