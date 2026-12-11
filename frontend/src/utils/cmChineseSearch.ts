import { search } from '@codemirror/search'
import { EditorState, type Extension } from '@codemirror/state'
import { EditorView } from '@codemirror/view'

const zhSearchPhrases: Record<string, string> = {
  Find: '查找内容...',
  Replace: '替换为...',
  next: '下一个',
  previous: '上一个',
  all: '全部选中',
  'match case': '区分大小写',
  regexp: '正则',
  'by word': '全词匹配',
  replace: '替换',
  'replace all': '全部替换',
  close: '关闭',
  'current match': '当前匹配',
  'replaced $ matches': '已替换 $ 处匹配',
  'replaced match on line $': '已替换第 $ 行的匹配',
  'on line': '位于第',
  'Go to line': '跳转到行',
  go: '跳转',
  'Control character': '控制字符',
  'Selection deleted': '已删除选中内容',
  'Folded lines': '已折叠代码行',
  'Unfolded lines': '已展开代码行',
  to: '至',
  'folded code': '已折叠代码',
  unfold: '展开',
  'Fold line': '折叠此行',
  'Unfold line': '展开此行'
}

const topSearchPanelTheme = EditorView.theme({
  '& .cm-panels': {
    backgroundColor: 'var(--gk-toolbar)',
    color: 'var(--gk-text)',
    zIndex: '20'
  },
  '& .cm-panels.cm-panels-top': {
    borderBottom: '1px solid var(--gk-border)',
    boxShadow: '0 4px 14px rgba(0, 0, 0, 0.22)'
  },
  '& .cm-panel.cm-search': {
    position: 'relative',
    display: 'flex',
    flexWrap: 'wrap',
    alignItems: 'center',
    gap: '8px 8px',
    padding: '10px 44px 10px 14px',
    fontSize: '13.5px',
    fontFamily: 'inherit',
    lineHeight: '1.4',
    backgroundColor: 'var(--gk-toolbar)',
    color: 'var(--gk-text)'
  },
  '& .cm-panel.cm-search br': {
    flexBasis: '100%',
    height: '0',
    margin: '0',
    display: 'block',
    content: '""'
  },
  '& .cm-panel.cm-search input.cm-textfield': {
    minWidth: '240px',
    height: '32px',
    padding: '4px 10px',
    margin: '0',
    fontSize: '13.5px',
    fontFamily: 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace',
    borderRadius: '6px',
    backgroundColor: 'var(--gk-inset)',
    color: 'var(--gk-text)',
    border: '1px solid var(--gk-border)',
    outline: 'none',
    transition: 'border-color 0.15s ease, box-shadow 0.15s ease'
  },
  '& .cm-panel.cm-search input.cm-textfield:focus': {
    borderColor: 'var(--gk-blue)',
    boxShadow: '0 0 0 2px rgba(76, 139, 245, 0.24)'
  },
  '& .cm-panel.cm-search button.cm-button': {
    height: '32px',
    padding: '0 12px',
    margin: '0',
    fontSize: '13px',
    fontWeight: '500',
    borderRadius: '6px',
    backgroundImage: 'none',
    backgroundColor: 'var(--gk-inset)',
    color: 'var(--gk-text)',
    border: '1px solid var(--gk-border)',
    cursor: 'pointer',
    transition: 'background-color 0.15s ease, border-color 0.15s ease'
  },
  '& .cm-panel.cm-search button.cm-button:hover': {
    backgroundColor: 'var(--gk-hover)',
    borderColor: 'var(--gk-blue)'
  },
  '& .cm-panel.cm-search button.cm-button:active': {
    backgroundColor: 'var(--gk-select)'
  },
  '& .cm-panel.cm-search label': {
    display: 'inline-flex',
    alignItems: 'center',
    gap: '6px',
    margin: '0 4px',
    fontSize: '13px',
    color: 'var(--gk-muted)',
    cursor: 'pointer',
    userSelect: 'none'
  },
  '& .cm-panel.cm-search label:hover': {
    color: 'var(--gk-text)'
  },
  '& .cm-panel.cm-search input[type="checkbox"]': {
    width: '15px',
    height: '15px',
    margin: '0',
    accentColor: 'var(--gk-blue)',
    cursor: 'pointer'
  },
  '& .cm-panel.cm-search button[name="close"]': {
    position: 'absolute',
    top: '10px',
    right: '10px',
    width: '28px',
    height: '28px',
    padding: '0',
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: '6px',
    fontSize: '18px',
    lineHeight: '1',
    color: 'var(--gk-muted)',
    backgroundColor: 'transparent',
    border: 'none',
    cursor: 'pointer'
  },
  '& .cm-panel.cm-search button[name="close"]:hover': {
    backgroundColor: 'var(--gk-hover)',
    color: 'var(--gk-text)'
  }
})

/**
 * Shared CodeMirror 6 extension that pins the search/replace bar to the top of the editor,
 * localizes all labels into Simplified Chinese, and enlarges inputs/buttons to match GitDock UI.
 */
export const cmChineseSearchExtension: Extension = [
  search({ top: true }),
  EditorState.phrases.of(zhSearchPhrases),
  topSearchPanelTheme
]
