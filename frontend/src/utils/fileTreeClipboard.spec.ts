import { describe, expect, it } from 'vitest'
import {
  decidePasteSource,
  resolveTreePasteTargetDir,
  shouldHandleFileTreeClipboard
} from './fileTreeClipboard'

describe('fileTreeClipboard', () => {
  it('allows Cmd+V paste when focus is inside file tree', () => {
    expect(
      shouldHandleFileTreeClipboard({
        action: 'paste',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: false,
        isFocusInFileTree: true,
        isBodyOrNullFocus: false,
        lastPathSource: 'editor',
        hasTextSelection: false
      })
    ).toBe(true)
  })

  it('allows Cmd+V paste after Cmd+Tab back when body has focus and lastPathSource is tree', () => {
    expect(
      shouldHandleFileTreeClipboard({
        action: 'paste',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: false,
        isFocusInFileTree: false,
        isBodyOrNullFocus: true,
        lastPathSource: 'tree',
        hasTextSelection: false
      })
    ).toBe(true)
  })

  it('never intercepts when an input, editor, or terminal is focused', () => {
    expect(
      shouldHandleFileTreeClipboard({
        action: 'paste',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: true,
        isFocusInFileTree: true,
        isBodyOrNullFocus: false,
        lastPathSource: 'tree',
        hasTextSelection: false
      })
    ).toBe(false)
  })

  it('never intercepts when tools/conflict view or modal is active or sidebar is on git tab', () => {
    expect(
      shouldHandleFileTreeClipboard({
        action: 'paste',
        leftTab: 'git',
        leftCollapsed: false,
        activeView: 'git',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: false,
        isFocusInFileTree: true,
        isBodyOrNullFocus: false,
        lastPathSource: 'tree',
        hasTextSelection: false
      })
    ).toBe(false)

    expect(
      shouldHandleFileTreeClipboard({
        action: 'paste',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'tools',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: false,
        isFocusInFileTree: false,
        isBodyOrNullFocus: true,
        lastPathSource: 'tree',
        hasTextSelection: false
      })
    ).toBe(false)

    expect(
      shouldHandleFileTreeClipboard({
        action: 'paste',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: true,
        isActiveElementEditable: false,
        isFocusInFileTree: true,
        isBodyOrNullFocus: false,
        lastPathSource: 'tree',
        hasTextSelection: false
      })
    ).toBe(false)
  })

  it('does not intercept copy/cut when user has text selected, but still allows paste', () => {
    expect(
      shouldHandleFileTreeClipboard({
        action: 'copy',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: false,
        isFocusInFileTree: false,
        isBodyOrNullFocus: true,
        lastPathSource: 'tree',
        hasTextSelection: true
      })
    ).toBe(false)

    expect(
      shouldHandleFileTreeClipboard({
        action: 'paste',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: false,
        isFocusInFileTree: true,
        isBodyOrNullFocus: false,
        lastPathSource: 'tree',
        hasTextSelection: true
      })
    ).toBe(true)
  })

  it('resolves paste target dir for folder, file, and root selections', () => {
    expect(resolveTreePasteTargetDir('apps/mobile/src/doc', true)).toBe('apps/mobile/src/doc')
    expect(resolveTreePasteTargetDir('apps/mobile/src/models/types.ts', false)).toBe('apps/mobile/src/models')
    expect(resolveTreePasteTargetDir('README.md', false)).toBe('')
    expect(resolveTreePasteTargetDir('', true)).toBe('')
    expect(resolveTreePasteTargetDir(null, null)).toBe('')
  })

  it('prefers system clipboard when it changed after in-app copy, and app clipboard otherwise', () => {
    expect(
      decidePasteSource({
        hasAppClipboard: false,
        appClipboardSysSig: null,
        currentSysSig: '12'
      })
    ).toBe('system-first')

    expect(
      decidePasteSource({
        hasAppClipboard: true,
        appClipboardSysSig: '12',
        currentSysSig: '12'
      })
    ).toBe('app-first')

    expect(
      decidePasteSource({
        hasAppClipboard: true,
        appClipboardSysSig: '12',
        currentSysSig: '13'
      })
    ).toBe('system-first')
  })
})
