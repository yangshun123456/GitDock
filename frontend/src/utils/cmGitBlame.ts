import { RangeSetBuilder, type Extension } from '@codemirror/state'
import { EditorView, gutter, GutterMarker } from '@codemirror/view'
import type { BlameDisplayLine } from './gitHistoryHelpers'

export interface GitBlameGutterOptions {
  getLineMap: () => Map<number, BlameDisplayLine>
  onClickLine?: (line: BlameDisplayLine, anchor: { x: number; y: number }) => void
}

class GitBlameMarker extends GutterMarker {
  constructor(
    readonly info: BlameDisplayLine,
    readonly onClickLine?: (line: BlameDisplayLine, anchor: { x: number; y: number }) => void
  ) {
    super()
  }

  eq(other: GutterMarker): boolean {
    return (
      other instanceof GitBlameMarker &&
      other.info.line === this.info.line &&
      other.info.hash === this.info.hash &&
      other.info.sameAsPrev === this.info.sameAsPrev &&
      other.info.author === this.info.author &&
      other.info.shortDate === this.info.shortDate
    )
  }

  toDOM(): HTMLElement {
    const el = document.createElement('div')
    el.className =
      !this.info.sameAsPrev && this.info.line > 1
        ? 'cm-git-blame-row cm-git-blame-group-start'
        : 'cm-git-blame-row'
    el.style.setProperty('--blame-accent', this.info.accentColor)
    el.dataset.blameLine = String(this.info.line)

    const tooltipLines = this.info.isUncommitted
      ? ['本地未提交的修改', `第 ${this.info.line} 行`]
      : [
          `${this.info.shortHash} · ${this.info.author}${this.info.email ? ` <${this.info.email}>` : ''}`,
          this.info.fullDateTime,
          this.info.summary || '(无提交说明)',
          '点击查看该提交详情 · 右键可关闭标注'
        ]
    el.title = tooltipLines.join('\n')

    const stripe = document.createElement('span')
    stripe.className = 'cm-git-blame-stripe'
    el.appendChild(stripe)

    const dateSpan = document.createElement('span')
    dateSpan.className = 'cm-git-blame-date'
    dateSpan.textContent = this.info.shortDate
    el.appendChild(dateSpan)

    const authorSpan = document.createElement('span')
    authorSpan.className = 'cm-git-blame-author'
    authorSpan.textContent = this.info.isUncommitted ? '本地修改' : this.info.author || '未知'
    el.appendChild(authorSpan)

    el.addEventListener('mousedown', (ev) => {
      if (ev.button === 0) {
        ev.preventDefault()
        ev.stopPropagation()
      }
    })
    el.addEventListener('click', (ev) => {
      ev.preventDefault()
      ev.stopPropagation()
      const rect = el.getBoundingClientRect()
      this.onClickLine?.(this.info, { x: rect.right + 6, y: rect.top })
    })

    return el
  }
}

const gitBlameTheme = EditorView.baseTheme({
  '.cm-git-blame-gutter': {
    width: '188px',
    minWidth: '188px',
    maxWidth: '188px',
    borderRight: '1px solid var(--gk-divider)',
    backgroundColor: 'var(--gk-left)',
    userSelect: 'none',
    fontSize: '11.5px'
  },
  '.cm-git-blame-gutter .cm-gutterElement': {
    padding: '0',
    display: 'flex',
    alignItems: 'stretch'
  },
  '.cm-git-blame-row': {
    display: 'flex',
    alignItems: 'center',
    gap: '6px',
    width: '100%',
    height: '100%',
    padding: '0 8px 0 0',
    cursor: 'pointer',
    overflow: 'hidden',
    transition: 'background-color 0.1s ease'
  },
  '.cm-git-blame-row:hover': {
    backgroundColor: 'var(--gk-hover)'
  },
  '.cm-git-blame-stripe': {
    width: '3px',
    alignSelf: 'stretch',
    flexShrink: '0',
    backgroundColor: 'var(--blame-accent, var(--gk-blue))',
    opacity: '0.8'
  },
  '.cm-git-blame-group-start': {
    boxShadow: 'inset 0 1px 0 var(--gk-divider)'
  },
  '.cm-git-blame-date': {
    flexShrink: '0',
    width: '74px',
    color: 'var(--gk-dim)',
    fontVariantNumeric: 'tabular-nums',
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap'
  },
  '.cm-git-blame-author': {
    flex: '1 1 auto',
    minWidth: '0',
    color: 'var(--gk-muted)',
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap'
  },
  '.cm-git-blame-row:hover .cm-git-blame-author': {
    color: 'var(--gk-text)'
  }
})

export function createGitBlameExtension(options: GitBlameGutterOptions): Extension {
  const blameGutter = gutter({
    class: 'cm-git-blame-gutter',
    markers(view) {
      const builder = new RangeSetBuilder<GutterMarker>()
      const lineMap = options.getLineMap()
      if (!lineMap || lineMap.size === 0) {
        return builder.finish()
      }
      const total = view.state.doc.lines
      for (let ln = 1; ln <= total; ln++) {
        const info = lineMap.get(ln)
        if (!info) continue
        const lineObj = view.state.doc.line(ln)
        builder.add(lineObj.from, lineObj.from, new GitBlameMarker(info, options.onClickLine))
      }
      return builder.finish()
    }
  })

  return [gitBlameTheme, blameGutter]
}
