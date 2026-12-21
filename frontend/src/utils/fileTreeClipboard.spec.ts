import { describe, expect, it } from 'vitest'
import {
  decidePasteSource,
  isFileTreeDeleteShortcut,
  pruneNestedPaths,
  resolveTreePasteTargetDir,
  resolveTreeSelectionRange,
  shouldHandleFileTreeClipboard,
  toggleTreeSelectionPath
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

  it('prunes nested descendant paths without false prefix matches', () => {
    expect(pruneNestedPaths(['src', 'src/api', 'src/App.vue', 'src2', 'src2/index.ts', 'README.md'])).toEqual([
      'src',
      'src2',
      'README.md'
    ])
    expect(pruneNestedPaths(['src/api/user.ts', 'src', 'src/api'])).toEqual(['src'])
    expect(pruneNestedPaths(['', '/', 'a.ts', 'a.ts'])).toEqual(['a.ts'])
  })

  it('computes Shift-click contiguous selection ranges in both directions and additive mode', () => {
    const visible = ['public', 'src', 'src/api', 'src/assets', 'src/App.vue', '.env']

    const forward = resolveTreeSelectionRange(visible, 'src', 'src/App.vue')
    expect(forward).toEqual({
      selectedPaths: ['src', 'src/api', 'src/assets', 'src/App.vue'],
      anchorPath: 'src',
      focusedPath: 'src/App.vue'
    })

    const backward = resolveTreeSelectionRange(visible, 'src/App.vue', 'src')
    expect(backward).toEqual({
      selectedPaths: ['src', 'src/api', 'src/assets', 'src/App.vue'],
      anchorPath: 'src/App.vue',
      focusedPath: 'src'
    })

    const additive = resolveTreeSelectionRange(visible, 'src/assets', '.env', ['public'], true)
    expect(additive.selectedPaths).toEqual(['public', 'src/assets', 'src/App.vue', '.env'])
    expect(additive.anchorPath).toBe('src/assets')
    expect(additive.focusedPath).toBe('.env')

    const missingAnchor = resolveTreeSelectionRange(visible, 'collapsed/file.ts', 'src/api')
    expect(missingAnchor).toEqual({
      selectedPaths: ['src/api'],
      anchorPath: 'src/api',
      focusedPath: 'src/api'
    })
  })

  it('toggles individual paths in multi-selection while preserving visible order', () => {
    const visible = ['a', 'b', 'c', 'd']
    const added = toggleTreeSelectionPath(['c'], 'a', visible)
    expect(added).toEqual({
      selectedPaths: ['a', 'c'],
      anchorPath: 'a',
      focusedPath: 'a'
    })

    const removed = toggleTreeSelectionPath(['a', 'c'], 'a', visible)
    expect(removed).toEqual({
      selectedPaths: ['c'],
      anchorPath: 'c',
      focusedPath: 'c'
    })

    const emptied = toggleTreeSelectionPath(['c'], 'c', visible)
    expect(emptied).toEqual({
      selectedPaths: [],
      anchorPath: null,
      focusedPath: null
    })
  })

  it('recognizes delete shortcuts on macOS and Windows without clashing with modifiers', () => {
    expect(
      isFileTreeDeleteShortcut(
        { key: 'Backspace', code: 'Backspace', metaKey: false, ctrlKey: false, altKey: false, shiftKey: false },
        'darwin'
      )
    ).toBe(true)
    expect(
      isFileTreeDeleteShortcut(
        { key: 'Backspace', code: 'Backspace', metaKey: true, ctrlKey: false, altKey: false, shiftKey: false },
        'darwin'
      )
    ).toBe(true)
    expect(
      isFileTreeDeleteShortcut(
        { key: 'Delete', code: 'Delete', metaKey: false, ctrlKey: false, altKey: false, shiftKey: false },
        'windows'
      )
    ).toBe(true)
    expect(
      isFileTreeDeleteShortcut(
        { key: 'Backspace', code: 'Backspace', metaKey: true, ctrlKey: false, altKey: false, shiftKey: false },
        'windows'
      )
    ).toBe(false)
    expect(
      isFileTreeDeleteShortcut(
        { key: 'Backspace', code: 'Backspace', metaKey: false, ctrlKey: false, altKey: true, shiftKey: false },
        'darwin'
      )
    ).toBe(false)
  })

  it('allows delete shortcut in file tree and blocks when editor or modal is active', () => {
    expect(
      shouldHandleFileTreeClipboard({
        action: 'delete',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: false,
        isFocusInFileTree: true,
        isBodyOrNullFocus: false,
        lastPathSource: 'tree',
        hasTextSelection: false
      })
    ).toBe(true)

    expect(
      shouldHandleFileTreeClipboard({
        action: 'delete',
        leftTab: 'files',
        leftCollapsed: false,
        activeView: 'code',
        hasActiveRepo: true,
        hasBlockingModal: false,
        isActiveElementEditable: true,
        isFocusInFileTree: false,
        isBodyOrNullFocus: false,
        lastPathSource: 'tree',
        hasTextSelection: false
      })
    ).toBe(false)
  })
})
