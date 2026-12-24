<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { basicSetup, EditorView } from 'codemirror'
import { Compartment, EditorState } from '@codemirror/state'
import { oneDark } from '@codemirror/theme-one-dark'
import { javascript } from '@codemirror/lang-javascript'
import { vue } from '@codemirror/lang-vue'
import { html } from '@codemirror/lang-html'
import { css } from '@codemirror/lang-css'
import { json } from '@codemirror/lang-json'
import { go } from '@codemirror/lang-go'
import { markdown } from '@codemirror/lang-markdown'
import { yaml } from '@codemirror/lang-yaml'
import * as api from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { useTerminalStore } from '../stores/terminal'
import { modKeyLabel } from '../utils/platform'
import { getFileIconSpec } from '../utils/fileIcons'
import { resolveGitChangeVisual, type GitStatusVisual } from '../utils/gitStatusColor'
import { getExternalFilePath, isExternalFileKey } from '../utils/externalFile'
import { extractMarkdownImagePaths, renderMarkdownHtml } from '../utils/markdown'
import { cmChineseSearchExtension } from '../utils/cmChineseSearch'
import { createCodeIntelExtension, flashCodeLineEffect, type CodeIntelCoords } from '../utils/cmCodeIntel'
import { createGitBlameExtension } from '../utils/cmGitBlame'
import { createPackageScriptsExtension } from '../utils/cmPackageScripts'
import { buildBlameLineMap, resolveSelectionLineRange, type BlameDisplayLine } from '../utils/gitHistoryHelpers'
import {
  buildScriptRunCommand,
  detectPackageManager,
  getPackageJsonWorkDir,
  isPackageJsonPath,
  type PackageManagerName,
  type PackageScriptEntry
} from '../utils/packageScripts'
import {
  extractLocalExports,
  findLocalSymbolLocations,
  inspectCodePosition,
  mergeDirtySearchResults,
  parseDocumentImports,
  parseDocumentSymbols
} from '../utils/codeIntel'
import SymbolPickerPopover from './SymbolPickerPopover.vue'
import MenuIcon from './MenuIcon.vue'
import type { DiffLine, ExportedSymbol, SymbolLocation } from '../api/wails'
import type { CodeLocation } from '../stores/workspace'

const emit = defineEmits<{
  (e: 'requestFileHistory', filePath: string, initialCommitHash?: string): void
  (e: 'requestRangeHistory', filePath: string, startLine: number, endLine: number): void
}>()

const ws = useWorkspaceStore()
const termStore = useTerminalStore()
const tab = computed(() => ws.activeTab)
const snap = computed(() => ws.activeSnapshot)
const mod = computed(() => modKeyLabel(ws.envInfo?.os))

const editorMount = ref<HTMLElement | null>(null)
let cmView: EditorView | null = null
let editorResizeObserver: ResizeObserver | null = null
let editorMeasureRaf: number | null = null
const langCompartment = new Compartment()
const themeCompartment = new Compartment()
const editableCompartment = new Compartment()
const fontCompartment = new Compartment()
const scriptGutterCompartment = new Compartment()
const blameGutterCompartment = new Compartment()
const detectedPkgManagerHint = ref<PackageManagerName | null>(null)
let ignoreDocUpdate = false
let flashLineTimer: ReturnType<typeof setTimeout> | null = null

const blameEnabledByKey = reactive<Record<string, boolean>>({})
const blameLinesByKey = reactive<Record<string, Map<number, BlameDisplayLine>>>({})
const blameLoading = ref(false)
let blameLoadSeq = 0
let blameRefreshTimer: ReturnType<typeof setTimeout> | null = null

const blamePopover = ref<{ x: number; y: number; line: BlameDisplayLine } | null>(null)
const editorMenu = ref<{
  x: number
  y: number
  zone: 'gutter' | 'content'
  clickedLine: number
  selectionRange: { startLine: number; endLine: number } | null
  selectedText: string
} | null>(null)

const symbolPicker = reactive<{
  visible: boolean
  title: string
  subtitle: string
  symbol: string
  items: SymbolLocation[]
  anchorX: number
  anchorY: number
  anchorTop: number
  fromLoc: CodeLocation | null
}>({
  visible: false,
  title: '',
  subtitle: '',
  symbol: '',
  items: [],
  anchorX: 0,
  anchorY: 0,
  anchorTop: 0,
  fromLoc: null
})

function closeSymbolPicker() {
  symbolPicker.visible = false
}

function getCurrentCodeLocation(): CodeLocation | undefined {
  if (!currentFile.value) return undefined
  if (!cmView) {
    return { filePath: currentFile.value, line: 1, col: 1 }
  }
  const head = cmView.state.selection.main.head
  const lineInfo = cmView.state.doc.lineAt(head)
  return {
    filePath: currentFile.value,
    line: lineInfo.number,
    col: head - lineInfo.from + 1
  }
}

function handleNavigateCodeBack() {
  closeSymbolPicker()
  void ws.navigateCodeBack(getCurrentCodeLocation())
}

function handleNavigateCodeForward() {
  closeSymbolPicker()
  void ws.navigateCodeForward(getCurrentCodeLocation())
}

async function resolveExportLocationInTarget(
  repoPath: string,
  targetRelPath: string,
  exportedName: string,
  isDefault: boolean
): Promise<{ line: number; col: number }> {
  const dirtyText = tab.value?.dirtyFiles[targetRelPath]
  let exportsList: ExportedSymbol[] = []
  if (typeof dirtyText === 'string') {
    exportsList = extractLocalExports(dirtyText, targetRelPath)
  } else {
    try {
      exportsList = await api.extractFileExports(repoPath, targetRelPath)
    } catch {
      exportsList = []
    }
  }

  if (!isDefault && exportedName && exportedName !== '*') {
    const exact = exportsList.find((e) => e.name === exportedName)
    if (exact) return { line: exact.line, col: exact.col }
    // Also check non-exported or local definitions in target file (e.g. `export { foo }` pointing to `function foo`)
    if (typeof dirtyText === 'string') {
      const syms = parseDocumentSymbols(dirtyText, targetRelPath)
      const hit = syms.find((s) => s.name === exportedName)
      if (hit) return { line: hit.line, col: hit.col }
    } else {
      try {
        const fileRes = await api.readTextFile(repoPath, targetRelPath)
        if (!fileRes.isBinary && !fileRes.tooLarge && fileRes.content) {
          const syms = parseDocumentSymbols(fileRes.content, targetRelPath)
          const hit = syms.find((s) => s.name === exportedName)
          if (hit) return { line: hit.line, col: hit.col }
        }
      } catch {
        // Ignore fallback failure
      }
    }
  } else if (isDefault) {
    const defHit = exportsList.find((e) => e.detail.includes('export default')) || exportsList[0]
    if (defHit) return { line: defHit.line, col: defHit.col }
  }

  return { line: 1, col: 1 }
}

async function getImportTargetExports(specifier: string): Promise<ExportedSymbol[]> {
  if (!ws.activeRepoPath || !currentFile.value || isCurrentExternal.value) return []
  try {
    const resolved = await api.resolveImportPath(ws.activeRepoPath, currentFile.value, specifier)
    if (!resolved) return []
    const dirtyText = tab.value?.dirtyFiles[resolved]
    if (typeof dirtyText === 'string') {
      return extractLocalExports(dirtyText, resolved)
    }
    return await api.extractFileExports(ws.activeRepoPath, resolved)
  } catch {
    return []
  }
}

async function getImportPathCandidates(prefix: string) {
  if (!ws.activeRepoPath || !currentFile.value || isCurrentExternal.value) return []
  try {
    return await api.listImportPathCandidates(ws.activeRepoPath, currentFile.value, prefix)
  } catch {
    return []
  }
}

function openSymbolPicker(
  title: string,
  subtitle: string,
  symbol: string,
  items: SymbolLocation[],
  coords: CodeIntelCoords,
  fromLoc: CodeLocation
) {
  symbolPicker.title = title
  symbolPicker.subtitle = subtitle
  symbolPicker.symbol = symbol
  symbolPicker.items = items
  symbolPicker.anchorX = coords.x
  symbolPicker.anchorY = coords.y
  symbolPicker.anchorTop = coords.top
  symbolPicker.fromLoc = fromLoc
  symbolPicker.visible = true
}

function onSelectSymbolLocation(item: SymbolLocation) {
  const fromLoc = symbolPicker.fromLoc || getCurrentCodeLocation()
  closeSymbolPicker()
  void ws.openCodeTabAt(item.relPath, item.line, item.col, item.endCol, fromLoc)
}

async function runFindReferences(
  symbol: string,
  docText: string,
  fromLoc: CodeLocation,
  coords: CodeIntelCoords,
  excludeLoc?: { filePath: string; line: number; col: number }
) {
  let refs: SymbolLocation[] = []
  let truncated = false

  if (isCurrentExternal.value || !ws.activeRepoPath) {
    refs = findLocalSymbolLocations(docText, currentFile.value, symbol).references
  } else {
    try {
      const backend = await api.searchCodeSymbols(ws.activeRepoPath, symbol, currentFile.value)
      const dirtyMap: Record<string, string> = { ...(tab.value?.dirtyFiles || {}) }
      if (!(currentFile.value in dirtyMap)) {
        dirtyMap[currentFile.value] = docText
      }
      const merged = mergeDirtySearchResults(backend, dirtyMap, symbol, currentFile.value)
      refs = merged.references
      truncated = merged.truncated
    } catch {
      refs = findLocalSymbolLocations(docText, currentFile.value, symbol).references
    }
  }

  if (excludeLoc) {
    refs = refs.filter(
      (r) => !(r.relPath === excludeLoc.filePath && r.line === excludeLoc.line && r.col === excludeLoc.col)
    )
  }

  if (refs.length === 0) {
    ws.showNotice({ type: 'info', message: `未找到“${symbol}”的调用或引用` })
    return
  }
  if (refs.length === 1) {
    const only = refs[0]
    await ws.openCodeTabAt(only.relPath, only.line, only.col, only.endCol, fromLoc)
    return
  }

  openSymbolPicker(
    `“${symbol}” 的 ${refs.length} 处调用引用`,
    truncated ? '结果较多，已截断展示前 200 条' : '',
    symbol,
    refs,
    coords,
    fromLoc
  )
}

async function handleSmartJump(view: EditorView, pos: number, coords: CodeIntelCoords) {
  if (!currentFile.value) return
  closeSymbolPicker()
  const docText = view.state.doc.toString()
  const target = inspectCodePosition(docText, currentDisplayPath.value, pos)
  if (!target) return

  const lineInfo = view.state.doc.lineAt(pos)
  const fromLoc: CodeLocation = {
    filePath: currentFile.value,
    line: lineInfo.number,
    col: pos - lineInfo.from + 1
  }

  // 1. Clicked on import / require / src / href path string
  if (target.kind === 'import-path') {
    if (isCurrentExternal.value || !ws.activeRepoPath) {
      ws.showNotice({ type: 'info', message: '外部只读预览文件不支持跨文件跳转' })
      return
    }
    try {
      const resolved = await api.resolveImportPath(ws.activeRepoPath, currentFile.value, target.specifier)
      if (!resolved) {
        ws.showNotice({ type: 'info', message: `未找到对应文件：${target.specifier}` })
        return
      }
      await ws.openCodeTabAt(resolved, 1, 1, undefined, fromLoc)
    } catch (err) {
      ws.showNotice({ type: 'error', message: `解析路径失败：${err instanceof Error ? err.message : String(err)}` })
    }
    return
  }

  // 2. Clicked on imported symbol name inside `import { a as b } from './x'`
  if (target.kind === 'import-symbol') {
    if (isCurrentExternal.value || !ws.activeRepoPath) {
      ws.showNotice({ type: 'info', message: '外部只读预览文件不支持跨文件跳转' })
      return
    }
    try {
      const resolved = await api.resolveImportPath(ws.activeRepoPath, currentFile.value, target.specifier)
      if (!resolved) {
        ws.showNotice({ type: 'info', message: `未找到导入目标文件：${target.specifier}` })
        return
      }
      const loc = await resolveExportLocationInTarget(
        ws.activeRepoPath,
        resolved,
        target.importedName,
        target.isDefault
      )
      await ws.openCodeTabAt(resolved, loc.line, loc.col, undefined, fromLoc)
    } catch (err) {
      ws.showNotice({ type: 'error', message: `跳转导入定义失败：${err instanceof Error ? err.message : String(err)}` })
    }
    return
  }

  // 3. Clicked on a local definition -> Find References (jump to call sites)
  if (target.kind === 'definition') {
    await runFindReferences(target.symbol, docText, fromLoc, coords, {
      filePath: currentFile.value,
      line: target.line,
      col: target.col
    })
    return
  }

  // 4. Clicked on a call / usage site -> Go to Definition
  const symbol = target.symbol
  // 4a. Same-file local definition
  const localDefs = parseDocumentSymbols(docText, currentDisplayPath.value).filter((d) => d.name === symbol)
  if (localDefs.length === 1) {
    const d = localDefs[0]
    await ws.openCodeTabAt(currentFile.value, d.line, d.col, d.col + d.name.length, fromLoc)
    return
  }
  if (localDefs.length > 1) {
    const rawLines = docText.split('\n')
    const locs: SymbolLocation[] = localDefs.map((d) => ({
      relPath: currentFile.value,
      line: d.line,
      col: d.col,
      endCol: d.col + d.name.length,
      preview: (rawLines[d.line - 1] || d.detail).trim(),
      kind: d.kind
    }))
    openSymbolPicker(`“${symbol}” 的 ${locs.length} 处本文件定义`, '', symbol, locs, coords, fromLoc)
    return
  }

  // 4b. Imported symbol (follows alias `importedName`)
  if (!isCurrentExternal.value && ws.activeRepoPath) {
    const imports = parseDocumentImports(docText, currentDisplayPath.value)
    const impHit = imports.find((i) => i.localName === symbol)
    if (impHit) {
      try {
        const resolved = await api.resolveImportPath(ws.activeRepoPath, currentFile.value, impHit.specifier)
        if (resolved) {
          const loc = impHit.isNamespace
            ? { line: 1, col: 1 }
            : await resolveExportLocationInTarget(
                ws.activeRepoPath,
                resolved,
                impHit.importedName,
                impHit.isDefault
              )
          await ws.openCodeTabAt(resolved, loc.line, loc.col, undefined, fromLoc)
          return
        }
      } catch {
        // Fall through to repo-wide search
      }
    }

    // 4c. Repo-wide symbol definition search (merged with unsaved dirtyFiles)
    try {
      const backend = await api.searchCodeSymbols(ws.activeRepoPath, symbol, currentFile.value)
      const dirtyMap: Record<string, string> = { ...(tab.value?.dirtyFiles || {}) }
      if (!(currentFile.value in dirtyMap)) {
        dirtyMap[currentFile.value] = docText
      }
      const merged = mergeDirtySearchResults(backend, dirtyMap, symbol, currentFile.value)
      if (merged.definitions.length === 1) {
        const d = merged.definitions[0]
        await ws.openCodeTabAt(d.relPath, d.line, d.col, d.endCol, fromLoc)
        return
      }
      if (merged.definitions.length > 1) {
        openSymbolPicker(
          `“${symbol}” 的 ${merged.definitions.length} 处定义`,
          merged.truncated ? '结果较多，已截断展示前 200 条' : '',
          symbol,
          merged.definitions,
          coords,
          fromLoc
        )
        return
      }

      // No definition found: gracefully fall back to showing other call/usage references if any
      const otherRefs = merged.references.filter(
        (r) => !(r.relPath === fromLoc.filePath && r.line === fromLoc.line)
      )
      if (otherRefs.length > 0) {
        openSymbolPicker(
          `未找到定义，“${symbol}” 有 ${otherRefs.length} 处相关引用`,
          '',
          symbol,
          otherRefs,
          coords,
          fromLoc
        )
        return
      }
    } catch {
      // Ignore and show not found notice
    }
  }

  ws.showNotice({ type: 'info', message: `未找到“${symbol}”的定义位置` })
}

async function handleFindReferences(view: EditorView, pos: number, coords: CodeIntelCoords) {
  if (!currentFile.value) return
  closeSymbolPicker()
  const docText = view.state.doc.toString()
  const target = inspectCodePosition(docText, currentDisplayPath.value, pos)
  if (!target || target.kind === 'import-path') return

  const symbol = target.kind === 'import-symbol' ? target.localName : target.symbol
  const lineInfo = view.state.doc.lineAt(pos)
  const fromLoc: CodeLocation = {
    filePath: currentFile.value,
    line: lineInfo.number,
    col: pos - lineInfo.from + 1
  }
  await runFindReferences(symbol, docText, fromLoc, coords, {
    filePath: currentFile.value,
    line: fromLoc.line,
    col: fromLoc.col
  })
}

function applyPendingCodeJump() {
  const jump = tab.value?.pendingCodeJump
  if (!jump || !cmView || !isCodeView.value || !showCodeEditor.value) return
  if (jump.filePath !== currentFile.value) return

  const doc = cmView.state.doc
  const safeLine = Math.min(Math.max(1, jump.line), doc.lines)
  const lineInfo = doc.line(safeLine)
  const colOffset = Math.min(Math.max(0, jump.col - 1), lineInfo.length)
  const anchor = lineInfo.from + colOffset

  cmView.dispatch({
    selection: { anchor },
    effects: [
      EditorView.scrollIntoView(anchor, { y: 'center' }),
      flashCodeLineEffect.of(safeLine)
    ]
  })
  cmView.focus()

  if (flashLineTimer) clearTimeout(flashLineTimer)
  flashLineTimer = setTimeout(() => {
    cmView?.dispatch({ effects: flashCodeLineEffect.of(0) })
    flashLineTimer = null
  }, 1500)

  ws.clearPendingCodeJump(jump.token)
}

const isCodeView = computed(() => tab.value?.activeView === 'code')
const currentFile = computed(() => {
  if (!tab.value) return ''
  return isCodeView.value ? (tab.value.activeCodeFile || '') : (tab.value.openedFile || '')
})
const isDirty = computed(() => Boolean(tab.value && currentFile.value && currentFile.value in tab.value.dirtyFiles))
const loadedMeta = computed(() => (tab.value && currentFile.value ? tab.value.loadedFiles[currentFile.value] : undefined))

const editorText = computed(() => {
  if (!tab.value || !currentFile.value) return ''
  if (currentFile.value in tab.value.dirtyFiles) {
    return tab.value.dirtyFiles[currentFile.value]
  }
  return tab.value.loadedFiles[currentFile.value]?.content ?? ''
})

const hasGitChange = computed(() => {
  if (!currentFile.value || !snap.value) return false
  return snap.value.changes.some((c) => c.path === currentFile.value)
})

const gitFileVisualMap = computed(() => {
  const map = new Map<string, GitStatusVisual>()
  for (const c of snap.value?.changes || []) {
    const visual = resolveGitChangeVisual(c)
    if (visual) {
      map.set(c.path, visual)
    }
  }
  return map
})

function tabGitVisual(fp: string): GitStatusVisual | null {
  if (!fp || isExternalFileKey(fp)) return null
  return gitFileVisualMap.value.get(fp) || null
}

// Preview state for Markdown (.md/.markdown) and Images (PNG/JPG/GIF/WebP/ICO/SVG)
const previewModes = reactive<Record<string, 'preview' | 'split' | 'code'>>({})
const imageZoomMode = ref<'fit' | number>('fit')
const imageBg = ref<'checker' | 'dark' | 'light'>('checker')
const imageNaturalSize = ref<{ w: number; h: number } | null>(null)
const mdImageCache = reactive<Record<string, string>>({})

const isCurrentExternal = computed(() => isExternalFileKey(currentFile.value))
const isGitDisabled = computed(() => isCurrentExternal.value || Boolean(snap.value?.notGitRepo))
const currentDisplayPath = computed(() => getExternalFilePath(currentFile.value))
const externalDropActive = ref(false)

const isMarkdownFile = computed(() => {
  const lower = currentDisplayPath.value.toLowerCase()
  return (
    (lower.endsWith('.md') || lower.endsWith('.markdown')) &&
    Boolean(loadedMeta.value) &&
    !loadedMeta.value?.isBinary &&
    !loadedMeta.value?.tooLarge
  )
})

const isSvgFile = computed(() => {
  const lower = currentDisplayPath.value.toLowerCase()
  return lower.endsWith('.svg') && Boolean(loadedMeta.value?.isImage) && !loadedMeta.value?.tooLarge
})

const isRasterImage = computed(() => Boolean(loadedMeta.value?.isImage) && !isSvgFile.value && !loadedMeta.value?.tooLarge)

const isTextViewable = computed(() => Boolean(loadedMeta.value) && !loadedMeta.value?.isBinary && !loadedMeta.value?.tooLarge)
const isEditableFile = computed(() => isTextViewable.value && !isCurrentExternal.value)

const supportsPreviewToggle = computed(() => isMarkdownFile.value || (isSvgFile.value && isTextViewable.value))

const filePreviewKey = computed(() => `${ws.activeRepoPath}::${currentFile.value}`)

const currentPreviewMode = computed<'preview' | 'split' | 'code'>(() => {
  if (isRasterImage.value) return 'preview'
  if (supportsPreviewToggle.value) {
    return previewModes[filePreviewKey.value] || 'preview'
  }
  return 'code'
})

function setPreviewMode(mode: 'preview' | 'split' | 'code') {
  if (!currentFile.value) return
  previewModes[filePreviewKey.value] = mode
}

const showCodeEditor = computed(() => isTextViewable.value && currentPreviewMode.value !== 'preview')
const showMarkdownPreview = computed(
  () => isMarkdownFile.value && (currentPreviewMode.value === 'preview' || currentPreviewMode.value === 'split')
)
const showImagePreview = computed(
  () =>
    (isRasterImage.value || (isSvgFile.value && (currentPreviewMode.value === 'preview' || currentPreviewMode.value === 'split'))) &&
    Boolean(activeImageSrc.value)
)
const showUnsupportedNotice = computed(
  () =>
    Boolean(loadedMeta.value) &&
    !isRasterImage.value &&
    !isSvgFile.value &&
    (Boolean(loadedMeta.value?.isBinary) || Boolean(loadedMeta.value?.tooLarge))
)
const showTooLargeImageNotice = computed(() => Boolean(loadedMeta.value?.isImage && loadedMeta.value?.tooLarge))

const activeImageSrc = computed(() => {
  if (isSvgFile.value) {
    if (isTextViewable.value && editorText.value.trim()) {
      return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(editorText.value)}`
    }
    return loadedMeta.value?.dataUrl || ''
  }
  if (isRasterImage.value) {
    return loadedMeta.value?.dataUrl || ''
  }
  return ''
})

const markdownImageMap = computed(() => {
  const map: Record<string, string> = {}
  const prefix = `${ws.activeRepoPath}::`
  for (const [k, v] of Object.entries(mdImageCache)) {
    if (k.startsWith(prefix) && v) {
      map[k.slice(prefix.length)] = v
    }
  }
  return map
})

const renderedMarkdown = computed(() => {
  if (!showMarkdownPreview.value) return ''
  return renderMarkdownHtml(editorText.value, currentDisplayPath.value, markdownImageMap.value)
})

function formatFileSize(bytes?: number): string {
  if (!bytes || bytes < 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function adjustImageZoom(delta: number) {
  const base = imageZoomMode.value === 'fit' ? 100 : imageZoomMode.value
  imageZoomMode.value = Math.min(400, Math.max(25, base + delta))
}

function onImageWheel(ev: WheelEvent) {
  if (!(ev.ctrlKey || ev.metaKey)) return
  ev.preventDefault()
  adjustImageZoom(ev.deltaY < 0 ? 25 : -25)
}

function onPreviewImageLoad(ev: Event) {
  const img = ev.target as HTMLImageElement | null
  if (img && img.naturalWidth > 0 && img.naturalHeight > 0) {
    imageNaturalSize.value = { w: img.naturalWidth, h: img.naturalHeight }
  }
}

watch(
  () => [ws.activeRepoPath, currentFile.value],
  () => {
    imageZoomMode.value = 'fit'
    imageNaturalSize.value = null
    void refreshPackageManagerHint()
  },
  { immediate: true }
)

watch(
  () => [ws.activeRepoPath, currentFile.value, editorText.value, showMarkdownPreview.value] as const,
  async ([repoPath, fp, mdText, visible]) => {
    if (!visible || !repoPath || !fp || !mdText) return
    const isExt = isExternalFileKey(fp)
    const displayPath = getExternalFilePath(fp)
    const relPaths = extractMarkdownImagePaths(mdText, displayPath)
    for (const rel of relPaths) {
      const cacheKey = `${repoPath}::${rel}`
      if (cacheKey in mdImageCache) continue
      mdImageCache[cacheKey] = ''
      try {
        if (isExt) {
          const absImg = displayPath.startsWith('/') && !rel.startsWith('/') ? `/${rel}` : rel
          const res = await api.readExternalFile(absImg)
          if (res.isImage && res.dataUrl) {
            mdImageCache[cacheKey] = res.dataUrl
          }
        } else {
          const res = await api.readTextFile(repoPath, rel)
          if (res.isImage && res.dataUrl) {
            mdImageCache[cacheKey] = res.dataUrl
          }
        }
      } catch {
        // Ignore missing relative image references in markdown
      }
    }
  },
  { immediate: true }
)

function baseName(fp: string): string {
  const clean = getExternalFilePath(fp)
  const parts = clean.split('/')
  return parts[parts.length - 1] || clean
}

function resolveLanguageExt(fp: string) {
  const lower = fp.toLowerCase()
  if (lower.endsWith('.ts') || lower.endsWith('.mts')) return javascript({ typescript: true })
  if (lower.endsWith('.tsx')) return javascript({ typescript: true, jsx: true })
  if (lower.endsWith('.js') || lower.endsWith('.mjs') || lower.endsWith('.cjs')) return javascript()
  if (lower.endsWith('.jsx')) return javascript({ jsx: true })
  if (lower.endsWith('.vue')) return vue()
  if (lower.endsWith('.html') || lower.endsWith('.htm') || lower.endsWith('.svg')) return html()
  if (lower.endsWith('.css') || lower.endsWith('.scss')) return css()
  if (lower.endsWith('.json')) return json()
  if (lower.endsWith('.go')) return go()
  if (lower.endsWith('.md') || lower.endsWith('.markdown')) return markdown()
  if (lower.endsWith('.yml') || lower.endsWith('.yaml')) return yaml()
  return []
}

const cmBaseTheme = EditorView.theme({
  '&': {
    height: '100%',
    backgroundColor: 'transparent'
  },
  '.cm-scroller': {
    fontFamily: 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace'
  },
  '.cm-gutters': {
    backgroundColor: 'var(--gk-left)',
    color: 'var(--gk-dim)',
    borderRight: '1px solid var(--gk-divider)'
  }
})

function buildCodeFontTheme(fontSize: number) {
  const lh = Math.round(fontSize * 1.65)
  return EditorView.theme({
    '&': { fontSize: `${fontSize}px` },
    '.cm-scroller': { lineHeight: `${lh}px` },
    '.cm-line': { lineHeight: `${lh}px` }
  })
}

function buildScriptGutterExtension() {
  if (!isPackageJsonPath(currentDisplayPath.value) || isCurrentExternal.value) {
    return []
  }
  return createPackageScriptsExtension({
    getFilePath: () => currentDisplayPath.value,
    getPackageManagerHint: () => detectedPkgManagerHint.value,
    onRunScript: (script, pkgManager) => {
      void handleRunPackageScript(script, pkgManager)
    }
  })
}

const currentBlameKey = computed(() => {
  if (!ws.activeRepoPath || !currentFile.value || isGitDisabled.value) return ''
  return `${ws.activeRepoPath}::${currentFile.value}`
})

const isBlameActive = computed(() => Boolean(currentBlameKey.value && blameEnabledByKey[currentBlameKey.value]))

function closeBlamePopover() {
  blamePopover.value = null
}

function closeEditorMenu() {
  editorMenu.value = null
}

function openBlamePopover(line: BlameDisplayLine, anchor: { x: number; y: number }) {
  closeTabMenu()
  closeEditorMenu()
  const cardW = 340
  const cardH = line.isUncommitted ? 140 : 225
  const x = Math.max(8, Math.min(anchor.x, window.innerWidth - cardW - 8))
  const y = Math.max(8, Math.min(anchor.y, window.innerHeight - cardH - 8))
  blamePopover.value = { x, y, line }
}

function buildBlameGutterExtension() {
  const key = currentBlameKey.value
  if (!key || !blameEnabledByKey[key]) {
    return []
  }
  return createGitBlameExtension({
    getLineMap: () => blameLinesByKey[key] || new Map<number, BlameDisplayLine>(),
    onClickLine: openBlamePopover
  })
}

function reconfigureBlameGutter() {
  if (!cmView) return
  cmView.dispatch({
    effects: blameGutterCompartment.reconfigure(buildBlameGutterExtension())
  })
  scheduleEditorMeasure()
}

async function loadBlameForCurrent(silent = false) {
  const repo = ws.activeRepoPath
  const fp = currentFile.value
  const key = currentBlameKey.value
  if (!repo || !fp || !key || isGitDisabled.value) return

  const seq = ++blameLoadSeq
  blameLoading.value = true
  try {
    const hasUnsaved = isDirty.value
    const content = hasUnsaved ? (cmView?.state.doc.toString() ?? editorText.value) : ''
    const lines = await api.getFileBlame(repo, fp, content, hasUnsaved)
    if (seq !== blameLoadSeq || currentBlameKey.value !== key) return
    blameLinesByKey[key] = buildBlameLineMap(lines)
    reconfigureBlameGutter()
  } catch (err) {
    if (seq !== blameLoadSeq || currentBlameKey.value !== key) return
    if (!silent) {
      blameEnabledByKey[key] = false
      delete blameLinesByKey[key]
      reconfigureBlameGutter()
      ws.showNotice({
        type: 'warning',
        message: err instanceof Error ? err.message : String(err)
      })
    }
  } finally {
    if (seq === blameLoadSeq) {
      blameLoading.value = false
    }
  }
}

function toggleBlameForCurrent() {
  const key = currentBlameKey.value
  closeEditorMenu()
  closeBlamePopover()
  if (!key) return
  if (blameEnabledByKey[key]) {
    blameEnabledByKey[key] = false
    reconfigureBlameGutter()
  } else {
    blameEnabledByKey[key] = true
    reconfigureBlameGutter()
    void loadBlameForCurrent(false)
  }
}

function refreshBlameForCurrent() {
  closeEditorMenu()
  if (!isBlameActive.value) return
  void loadBlameForCurrent(false)
}

function handleEditorMouseDown(e: MouseEvent) {
  if (e.button !== 2 || !cmView) return
  const targetEl = e.target as HTMLElement | null
  const isGutter = Boolean(targetEl?.closest('.cm-gutters'))
  const sel = cmView.state.selection.main
  // Prevent macOS WKWebView from collapsing/altering the user's code selection on right-click
  if (isGutter || sel.from !== sel.to) {
    e.preventDefault()
  }
}

function handleEditorContextMenu(e: MouseEvent) {
  if (!cmView || !currentFile.value) return
  const targetEl = e.target as HTMLElement | null
  const isGutter = Boolean(targetEl?.closest('.cm-gutters'))
  if (isGutter && isGitDisabled.value) {
    return
  }

  e.preventDefault()
  e.stopPropagation()
  closeTabMenu()
  closeBlamePopover()

  let clickedLine = 1
  const pos = cmView.posAtCoords({ x: e.clientX, y: e.clientY })
  if (pos !== null) {
    clickedLine = cmView.state.doc.lineAt(pos).number
  } else {
    const rect = cmView.contentDOM.getBoundingClientRect()
    const block = cmView.lineBlockAtHeight(Math.max(0, e.clientY - rect.top))
    clickedLine = cmView.state.doc.lineAt(block.from).number
  }

  const sel = cmView.state.selection.main
  const selectionRange = resolveSelectionLineRange(cmView.state.doc, sel.from, sel.to)
  const selectedText = sel.from !== sel.to ? cmView.state.sliceDoc(sel.from, sel.to) : ''

  const menuW = 264
  const estH = isGutter ? 210 : isGitDisabled.value ? 180 : 300
  const x = Math.max(8, Math.min(e.clientX, window.innerWidth - menuW - 8))
  const y = Math.max(8, Math.min(e.clientY, window.innerHeight - estH - 8))
  editorMenu.value = {
    x,
    y,
    zone: isGutter ? 'gutter' : 'content',
    clickedLine,
    selectionRange,
    selectedText
  }
}

function openFileHistoryFromEditor(initialCommitHash?: string) {
  const fp = currentFile.value
  closeEditorMenu()
  closeBlamePopover()
  if (!fp || isGitDisabled.value) return
  emit('requestFileHistory', fp, initialCommitHash)
}

function openRangeHistoryFromEditor(startLine: number, endLine: number) {
  const fp = currentFile.value
  closeEditorMenu()
  closeBlamePopover()
  if (!fp || isGitDisabled.value) return
  emit('requestRangeHistory', fp, startLine, endLine)
}

async function copySelectionFromEditorMenu() {
  const txt = editorMenu.value?.selectedText || ''
  closeEditorMenu()
  if (!txt) return
  try {
    await navigator.clipboard.writeText(txt)
  } catch {
    ws.showNotice({ type: 'warning', message: '复制选中文本失败' })
  }
}

async function cutSelectionFromEditorMenu() {
  const txt = editorMenu.value?.selectedText || ''
  closeEditorMenu()
  if (!cmView || !isEditableFile.value || !txt) return
  const sel = cmView.state.selection.main
  try {
    await navigator.clipboard.writeText(txt)
    cmView.dispatch({ changes: { from: sel.from, to: sel.to, insert: '' } })
    cmView.focus()
  } catch {
    ws.showNotice({ type: 'warning', message: '剪切选中文本失败' })
  }
}

async function pasteIntoEditorFromMenu() {
  closeEditorMenu()
  if (!cmView || !isEditableFile.value) return
  try {
    const txt = await navigator.clipboard.readText()
    if (!txt) return
    const sel = cmView.state.selection.main
    cmView.dispatch({
      changes: { from: sel.from, to: sel.to, insert: txt },
      selection: { anchor: sel.from + txt.length }
    })
    cmView.focus()
  } catch {
    ws.showNotice({ type: 'warning', message: `读取剪贴板失败，请直接使用 ${mod.value}+V 粘贴` })
  }
}

function selectAllInEditorFromMenu() {
  closeEditorMenu()
  if (!cmView) return
  cmView.dispatch({
    selection: { anchor: 0, head: cmView.state.doc.length }
  })
  cmView.focus()
}

async function copyBlameHash(hash: string) {
  closeBlamePopover()
  try {
    await navigator.clipboard.writeText(hash)
    ws.showNotice({ type: 'info', message: `已复制提交 Hash：${hash.slice(0, 7)}` })
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败：${hash}` })
  }
}

async function openBlameCommitInGraph(line: BlameDisplayLine) {
  const targetFile = line.filename || currentFile.value
  closeBlamePopover()
  if (!line.hash || line.isUncommitted) return
  ws.setActiveView('git')
  ws.rightVisible = true
  await ws.selectCommitNode(line.hash)
  if (targetFile) {
    await ws.openDiffView(targetFile, 'commit', line.hash)
  }
}

async function refreshPackageManagerHint() {
  detectedPkgManagerHint.value = null
  const repoPath = ws.activeRepoPath
  const fp = currentDisplayPath.value
  if (!repoPath || !fp || isCurrentExternal.value || !isPackageJsonPath(fp)) return
  const workDir = getPackageJsonWorkDir(fp)
  try {
    const entries = await api.listDirectory(repoPath, workDir, false)
    const names = entries.map((e) => e.name)
    let mgr = detectPackageManager('{}', names)
    if (mgr === 'npm' && workDir !== '') {
      const rootEntries = await api.listDirectory(repoPath, '', false).catch(() => [])
      mgr = detectPackageManager('{}', rootEntries.map((e) => e.name))
    }
    if (currentDisplayPath.value === fp && ws.activeRepoPath === repoPath) {
      detectedPkgManagerHint.value = mgr
      if (cmView) {
        cmView.dispatch({
          effects: scriptGutterCompartment.reconfigure(buildScriptGutterExtension())
        })
      }
    }
  } catch {
    // Ignore directory probe failure; falls back to packageManager field or npm
  }
}

async function handleRunPackageScript(script: PackageScriptEntry, pkgManager: PackageManagerName) {
  const repoPath = ws.activeRepoPath
  const fp = currentDisplayPath.value
  if (!repoPath || !fp || isCurrentExternal.value) return
  const workDir = getPackageJsonWorkDir(fp)
  const cmd = buildScriptRunCommand(pkgManager, script.name)
  const dirTag = workDir ? `${workDir.split('/').pop()}:${script.name}` : script.name
  try {
    await termStore.runScriptInDir(repoPath, workDir, dirTag, cmd)
    ws.showNotice({
      type: 'info',
      message: `正在终端运行 ${cmd}${workDir ? `（${workDir}）` : ''}`
    })
  } catch (err) {
    ws.showNotice({
      type: 'error',
      message: `运行脚本失败：${err instanceof Error ? err.message : String(err)}`
    })
  }
}

function destroyEditor() {
  if (editorMeasureRaf !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(editorMeasureRaf)
    editorMeasureRaf = null
  }
  if (cmView) {
    cmView.destroy()
    cmView = null
  }
}

function scheduleEditorMeasure() {
  if (!cmView) return
  cmView.requestMeasure()
  if (typeof requestAnimationFrame === 'function') {
    if (editorMeasureRaf !== null && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(editorMeasureRaf)
    }
    editorMeasureRaf = requestAnimationFrame(() => {
      editorMeasureRaf = null
      cmView?.requestMeasure()
    })
  }
}

function createEditor() {
  const mountEl = editorMount.value
  if (!mountEl) return
  destroyEditor()
  mountEl.replaceChildren()
  const state = EditorState.create({
    doc: editorText.value,
    extensions: [
      blameGutterCompartment.of(buildBlameGutterExtension()),
      scriptGutterCompartment.of(buildScriptGutterExtension()),
      basicSetup,
      cmBaseTheme,
      fontCompartment.of(buildCodeFontTheme(ws.codeFontSize)),
      langCompartment.of(resolveLanguageExt(currentDisplayPath.value)),
      themeCompartment.of(ws.theme === 'dark' ? oneDark : []),
      cmChineseSearchExtension,
      createCodeIntelExtension({
        getFilePath: () => currentDisplayPath.value,
        isExternal: () => isCurrentExternal.value,
        getImportPathCandidates,
        getImportTargetExports,
        onSmartJump: (view, pos, coords) => {
          void handleSmartJump(view, pos, coords)
        },
        onFindReferences: (view, pos, coords) => {
          void handleFindReferences(view, pos, coords)
        },
        onNavigateBack: handleNavigateCodeBack,
        onNavigateForward: handleNavigateCodeForward
      }),
      editableCompartment.of(EditorView.editable.of(isEditableFile.value)),
      EditorView.updateListener.of((update) => {
        if (update.docChanged && !ignoreDocUpdate && tab.value && currentFile.value && !isCurrentExternal.value) {
          ws.updateDirtyBuffer(currentFile.value, update.state.doc.toString())
          if (isBlameActive.value) {
            if (blameRefreshTimer) clearTimeout(blameRefreshTimer)
            blameRefreshTimer = setTimeout(() => {
              blameRefreshTimer = null
              if (isBlameActive.value) {
                void loadBlameForCurrent(true)
              }
            }, 450)
          }
        }
      })
    ]
  })
  cmView = new EditorView({ state, parent: mountEl })
  scheduleEditorMeasure()
}

function syncEditorInstance() {
  const mountEl = editorMount.value
  if (!mountEl || !isCodeView.value || !currentFile.value) {
    destroyEditor()
    return
  }
  if (!showCodeEditor.value) {
    if (cmView && cmView.dom.parentElement !== mountEl) {
      destroyEditor()
    }
    return
  }
  if (!cmView || cmView.dom.parentElement !== mountEl) {
    createEditor()
  } else {
    cmView.dispatch({
      effects: [
        blameGutterCompartment.reconfigure(buildBlameGutterExtension()),
        scriptGutterCompartment.reconfigure(buildScriptGutterExtension()),
        langCompartment.reconfigure(resolveLanguageExt(currentDisplayPath.value)),
        editableCompartment.reconfigure(EditorView.editable.of(isEditableFile.value))
      ]
    })
    const currentDoc = cmView.state.doc.toString()
    if (currentDoc !== editorText.value) {
      ignoreDocUpdate = true
      cmView.dispatch({
        changes: { from: 0, to: currentDoc.length, insert: editorText.value }
      })
      ignoreDocUpdate = false
    }
    scheduleEditorMeasure()
  }
  applyPendingCodeJump()
}

watch(
  editorMount,
  (mountEl) => {
    editorResizeObserver?.disconnect()
    editorResizeObserver = null
    if (!mountEl) {
      destroyEditor()
      return
    }
    if (typeof ResizeObserver !== 'undefined') {
      editorResizeObserver = new ResizeObserver((entries) => {
        const rect = entries[0]?.contentRect
        if (rect && rect.width > 0 && rect.height > 0) {
          cmView?.requestMeasure()
        }
      })
      editorResizeObserver.observe(mountEl)
    }
    syncEditorInstance()
  },
  { flush: 'post' }
)

onMounted(() => {
  syncEditorInstance()
  window.addEventListener('click', closeTabMenu)
  window.addEventListener('keydown', onTabMenuKeydown)
  window.addEventListener('resize', closeTabMenu)
})

onBeforeUnmount(() => {
  if (flashLineTimer) {
    clearTimeout(flashLineTimer)
    flashLineTimer = null
  }
  if (blameRefreshTimer) {
    clearTimeout(blameRefreshTimer)
    blameRefreshTimer = null
  }
  if (syncingSplitRaf !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(syncingSplitRaf)
    syncingSplitRaf = null
  }
  editorResizeObserver?.disconnect()
  editorResizeObserver = null
  window.removeEventListener('click', closeTabMenu)
  window.removeEventListener('keydown', onTabMenuKeydown)
  window.removeEventListener('resize', closeTabMenu)
  destroyEditor()
})

watch(
  () => [currentBlameKey.value, isCodeView.value, showCodeEditor.value, isDirty.value, snap.value?.graph.commits?.[0]?.hash],
  ([nextKey], [prevKey]) => {
    if (nextKey !== prevKey) {
      closeEditorMenu()
      closeBlamePopover()
    }
    if (isCodeView.value && showCodeEditor.value && isBlameActive.value) {
      void loadBlameForCurrent(true)
    }
  }
)

watch(
  () => [ws.activeRepoPath, isCodeView.value, currentFile.value, loadedMeta.value, showCodeEditor.value],
  () => {
    syncEditorInstance()
  },
  { flush: 'post' }
)

watch(
  () => tab.value?.pendingCodeJump?.token,
  () => {
    applyPendingCodeJump()
  },
  { flush: 'post' }
)

watch(
  () => editorText.value,
  (val) => {
    if (!cmView || !isCodeView.value || !editorMount.value || cmView.dom.parentElement !== editorMount.value) return
    const cur = cmView.state.doc.toString()
    if (cur !== val) {
      ignoreDocUpdate = true
      cmView.dispatch({ changes: { from: 0, to: cur.length, insert: val } })
      ignoreDocUpdate = false
    }
  }
)

watch(
  () => ws.theme,
  (theme) => {
    if (!cmView) return
    cmView.dispatch({
      effects: themeCompartment.reconfigure(theme === 'dark' ? oneDark : [])
    })
  }
)

watch(
  () => ws.codeFontSize,
  (size) => {
    if (!cmView) return
    cmView.dispatch({
      effects: fontCompartment.reconfigure(buildCodeFontTheme(size))
    })
  }
)

function revertFile() {
  if (!currentFile.value) return
  ws.revertDirtyBuffer(currentFile.value)
}

function jumpToDiffForCurrent() {
  if (!currentFile.value) return
  const change = snap.value?.changes.find((c) => c.path === currentFile.value)
  const mode = change?.staged && !change.unstaged ? 'staged' : 'unstaged'
  void ws.openDiffView(currentFile.value, mode)
}

interface SplitPair {
  left: DiffLine | null
  right: DiffLine | null
}

const inlineDiffScrollRef = ref<HTMLElement | null>(null)
const splitLeftScrollRef = ref<HTMLElement | null>(null)
const splitRightScrollRef = ref<HTMLElement | null>(null)
let syncingSplitSource: 'left' | 'right' | null = null
let syncingSplitRaf: number | null = null

function syncSplitScroll(source: 'left' | 'right') {
  const from = source === 'left' ? splitLeftScrollRef.value : splitRightScrollRef.value
  const to = source === 'left' ? splitRightScrollRef.value : splitLeftScrollRef.value
  if (!from || !to) return
  if (syncingSplitSource && syncingSplitSource !== source) return
  syncingSplitSource = source
  if (Math.abs(to.scrollTop - from.scrollTop) > 0.5) {
    to.scrollTop = from.scrollTop
  }
  const maxTargetLeft = Math.max(0, to.scrollWidth - to.clientWidth)
  const targetLeft = Math.min(from.scrollLeft, maxTargetLeft)
  if (Math.abs(to.scrollLeft - targetLeft) > 0.5) {
    to.scrollLeft = targetLeft
  }
  if (syncingSplitRaf !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(syncingSplitRaf)
  }
  if (typeof requestAnimationFrame === 'function') {
    syncingSplitRaf = requestAnimationFrame(() => {
      syncingSplitSource = null
      syncingSplitRaf = null
    })
  } else {
    syncingSplitSource = null
  }
}

const splitDiffHunks = computed(() =>
  (tab.value?.diffResult?.hunks || []).map((hunk) => ({
    header: hunk.header,
    pairs: buildSplitRows(hunk.lines)
  }))
)

function scrollDiffToFirstChange() {
  if (isCodeView.value || !tab.value?.diffResult || tab.value.diffResult.hunks.length === 0) return
  const full = tab.value.diffFullContext
  if (tab.value.diffStyle === 'inline') {
    const el = inlineDiffScrollRef.value
    if (!el) return
    if (!full) {
      el.scrollTop = 0
      el.scrollLeft = 0
      return
    }
    const first = el.querySelector<HTMLElement>('[data-diff-changed="true"]')
    el.scrollTop = first ? Math.max(0, first.offsetTop - 96) : 0
    el.scrollLeft = 0
    return
  }
  const left = splitLeftScrollRef.value
  const right = splitRightScrollRef.value
  if (!left || !right) return
  if (!full) {
    left.scrollTop = 0
    right.scrollTop = 0
    left.scrollLeft = 0
    right.scrollLeft = 0
    return
  }
  const first =
    right.querySelector<HTMLElement>('[data-diff-changed="true"]') ||
    left.querySelector<HTMLElement>('[data-diff-changed="true"]')
  const nextTop = first ? Math.max(0, first.offsetTop - 96) : 0
  left.scrollTop = nextTop
  right.scrollTop = nextTop
  left.scrollLeft = 0
  right.scrollLeft = 0
}

watch(
  () => [isCodeView.value, tab.value?.openedFile, tab.value?.diffResult, tab.value?.diffStyle],
  () => {
    scrollDiffToFirstChange()
  },
  { flush: 'post' }
)

function buildSplitRows(lines: DiffLine[]): SplitPair[] {
  const pairs: SplitPair[] = []
  let i = 0
  while (i < lines.length) {
    const cur = lines[i]
    if (cur.type === 'ctx') {
      pairs.push({ left: cur, right: cur })
      i++
      continue
    }
    const dels: DiffLine[] = []
    const adds: DiffLine[] = []
    while (i < lines.length && lines[i].type === 'del') {
      dels.push(lines[i])
      i++
    }
    while (i < lines.length && lines[i].type === 'add') {
      adds.push(lines[i])
      i++
    }
    const max = Math.max(dels.length, adds.length)
    for (let k = 0; k < max; k++) {
      pairs.push({ left: dels[k] || null, right: adds[k] || null })
    }
  }
  return pairs
}

async function handleHtml5EditorDrop(ev: DragEvent) {
  externalDropActive.value = false
  // Skip if Wails native OnFileDrop already handled this drop
  const lastNative = (window as unknown as { __gitdockLastNativeDropAt?: number }).__gitdockLastNativeDropAt || 0
  if (Date.now() - lastNative < 450) return
  const files = ev.dataTransfer?.files
  if (!files || files.length === 0) return

  for (const file of Array.from(files)) {
    const isImg = file.type.startsWith('image/') || /\.(png|jpe?g|gif|webp|bmp|ico|avif|svg)$/i.test(file.name)
    if (isImg) {
      if (file.size > 10 * 1024 * 1024) {
        ws.openExternalMemoryFile(file.name, {
          relPath: file.name,
          content: '',
          size: file.size,
          tooLarge: true,
          isBinary: true,
          isImage: true,
          mimeType: file.type
        })
        continue
      }
      const isSvg = file.name.toLowerCase().endsWith('.svg') || file.type === 'image/svg+xml'
      const dataUrl = await new Promise<string>((resolve) => {
        const reader = new FileReader()
        reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
        reader.onerror = () => resolve('')
        reader.readAsDataURL(file)
      })
      const textContent = isSvg && file.size <= 2 * 1024 * 1024 ? await file.text() : ''
      ws.openExternalMemoryFile(file.name, {
        relPath: file.name,
        content: textContent,
        size: file.size,
        tooLarge: false,
        isBinary: !isSvg,
        isImage: true,
        mimeType: file.type || (isSvg ? 'image/svg+xml' : 'image/png'),
        dataUrl
      })
    } else if (file.size > 2 * 1024 * 1024) {
      ws.openExternalMemoryFile(file.name, {
        relPath: file.name,
        content: '',
        size: file.size,
        tooLarge: true,
        isBinary: false
      })
    } else {
      const text = await file.text()
      ws.openExternalMemoryFile(file.name, {
        relPath: file.name,
        content: text,
        size: file.size,
        tooLarge: false,
        isBinary: text.includes('\u0000')
      })
    }
  }
}

async function copyExternalPath() {
  if (!currentDisplayPath.value) return
  try {
    await navigator.clipboard.writeText(currentDisplayPath.value)
    ws.showNotice({ type: 'info', message: `已复制外部路径：${currentDisplayPath.value}` })
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败：${currentDisplayPath.value}` })
  }
}

async function importCurrentExternalToRepo() {
  const repo = ws.activeRepoPath
  const extPath = currentDisplayPath.value
  if (!repo || !extPath || extPath.startsWith('[外部]/')) return
  try {
    const imported = await api.importExternalPaths(repo, '', [extPath])
    if (imported.length > 0) {
      ws.bumpFileTree()
      await ws.refreshRepo(repo, true)
      await ws.openCodeTab(imported[0])
      ws.showNotice({ type: 'success', message: `已复制到当前工程根目录：${imported[0]}` })
    }
  } catch (err) {
    ws.showNotice({ type: 'error', message: `复制到本工程失败：${err instanceof Error ? err.message : String(err)}` })
  }
}

function parentDirOf(fp: string): string {
  const norm = getExternalFilePath(fp).replace(/\\/g, '/')
  const idx = norm.lastIndexOf('/')
  return idx > 0 ? norm.slice(0, idx) : ''
}

function isMediaFilePath(fp: string): boolean {
  const badge = getFileIconSpec(baseName(fp)).badge
  return badge === 'IMG' || badge === 'SVG'
}

const tabMenu = ref<{ x: number; y: number; filePath: string | null } | null>(null)

function closeTabMenu() {
  tabMenu.value = null
  closeEditorMenu()
  closeBlamePopover()
}

function onTabMenuKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && (tabMenu.value || editorMenu.value || blamePopover.value)) {
    closeTabMenu()
  }
}

function openTabMenu(e: MouseEvent, filePath: string | null) {
  if (!tab.value || tab.value.openCodeFiles.length === 0) return
  e.preventDefault()
  e.stopPropagation()
  const menuW = 256
  const estH = filePath ? 355 : 150
  const x = Math.max(8, Math.min(e.clientX, window.innerWidth - menuW - 8))
  const y = Math.max(8, Math.min(e.clientY, window.innerHeight - estH - 8))
  tabMenu.value = { x, y, filePath }
}

const tabMenuStats = computed(() => {
  const t = tab.value
  const m = tabMenu.value
  if (!t || !m) return null
  const files = t.openCodeFiles
  const total = files.length
  const cleanCount = files.filter((f) => !(f in t.dirtyFiles)).length
  const mediaCount = files.filter((f) => isMediaFilePath(f)).length
  const externalCount = files.filter((f) => isExternalFileKey(f)).length

  if (!m.filePath) {
    return {
      filePath: null as string | null,
      idx: -1,
      total,
      otherCount: 0,
      leftCount: 0,
      rightCount: 0,
      badge: '',
      sameBadgeCount: 0,
      parentDir: '',
      sameDirCount: 0,
      cleanCount,
      mediaCount,
      externalCount
    }
  }

  const idx = files.indexOf(m.filePath)
  const badge = getFileIconSpec(baseName(m.filePath)).badge
  const sameBadgeCount = files.filter((f) => getFileIconSpec(baseName(f)).badge === badge).length
  const dir = parentDirOf(m.filePath)
  const sameDirCount = dir ? files.filter((f) => parentDirOf(f) === dir).length : 0

  return {
    filePath: m.filePath,
    idx,
    total,
    otherCount: Math.max(0, total - 1),
    leftCount: idx > 0 ? idx : 0,
    rightCount: idx >= 0 ? Math.max(0, total - 1 - idx) : 0,
    badge,
    sameBadgeCount,
    parentDir: dir,
    sameDirCount,
    cleanCount,
    mediaCount,
    externalCount
  }
})

function closeCurrentTabFromMenu() {
  const fp = tabMenu.value?.filePath
  closeTabMenu()
  if (fp) ws.closeCodeTab(fp)
}

function closeOtherTabsFromMenu() {
  const fp = tabMenu.value?.filePath
  closeTabMenu()
  if (fp) ws.closeCodeTabs((f) => f !== fp)
}

function closeLeftTabsFromMenu() {
  const idx = tabMenuStats.value?.idx ?? -1
  closeTabMenu()
  if (idx > 0) ws.closeCodeTabs((_f, i) => i < idx)
}

function closeRightTabsFromMenu() {
  const idx = tabMenuStats.value?.idx ?? -1
  closeTabMenu()
  if (idx >= 0) ws.closeCodeTabs((_f, i) => i > idx)
}

function closeSameBadgeTabsFromMenu() {
  const badge = tabMenuStats.value?.badge || ''
  closeTabMenu()
  if (badge) ws.closeCodeTabs((f) => getFileIconSpec(baseName(f)).badge === badge)
}

function closeAllMediaTabsFromMenu() {
  closeTabMenu()
  ws.closeCodeTabs((f) => isMediaFilePath(f))
}

function closeSameDirTabsFromMenu() {
  const dir = tabMenuStats.value?.parentDir || ''
  closeTabMenu()
  if (dir) ws.closeCodeTabs((f) => parentDirOf(f) === dir)
}

function closeCleanTabsFromMenu() {
  const dirty = tab.value?.dirtyFiles || {}
  closeTabMenu()
  ws.closeCodeTabs((f) => !(f in dirty))
}

function closeExternalTabsFromMenu() {
  closeTabMenu()
  ws.closeCodeTabs((f) => isExternalFileKey(f))
}

function closeAllTabsFromMenu() {
  closeTabMenu()
  ws.closeCodeTabs(() => true)
}

function locateTabFromMenu() {
  const fp = tabMenu.value?.filePath
  closeTabMenu()
  if (!fp) return
  ws.locateFileInTree(fp)
}

function openTabHistoryFromMenu() {
  const fp = tabMenu.value?.filePath
  closeTabMenu()
  if (!fp || isExternalFileKey(fp)) return
  emit('requestFileHistory', fp)
}

async function copyTabPathFromMenu() {
  const fp = tabMenu.value?.filePath
  closeTabMenu()
  if (!fp) return
  const display = getExternalFilePath(fp)
  try {
    await navigator.clipboard.writeText(display)
    ws.showNotice({ type: 'info', message: `已复制文件路径：${display}` })
  } catch {
    ws.showNotice({ type: 'warning', message: `复制失败：${display}` })
  }
}

const minimapTicks = computed(() => {
  const diff = tab.value?.diffResult
  if (!diff || diff.hunks.length === 0) return []
  const all = diff.hunks.flatMap((h) => h.lines)
  if (all.length === 0) return []
  const ticks: Array<{ top: number; color: string }> = []
  all.forEach((l, idx) => {
    if (l.type === 'add' || l.type === 'del') {
      ticks.push({
        top: Math.round((idx / all.length) * 92) + 2,
        color: l.type === 'add' ? 'var(--gk-green)' : 'var(--gk-red)'
      })
    }
  })
  return ticks.slice(0, 140)
})
</script>

<template>
  <div
    v-if="tab"
    class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden relative"
    style="background: var(--gk-canvas);"
    data-code-editor-drop="true"
    @mousedown="ws.markEditorPathFocus()"
    @dragenter.prevent="externalDropActive = true"
    @dragover.prevent="externalDropActive = true"
    @dragleave.self="externalDropActive = false"
    @drop.prevent="handleHtml5EditorDrop"
  >
    <!-- External File Drop Preview Hint Overlay -->
    <div
      v-if="externalDropActive && isCodeView"
      class="absolute inset-3 z-30 rounded-xl border-2 border-dashed flex flex-col items-center justify-center gap-1.5 pointer-events-none"
      style="background: rgba(15, 23, 42, 0.76); border-color: var(--gk-amber); color: #fcd34d;"
    >
      <div class="text-sm font-semibold">松开鼠标，以「外部文件 · 只读预览」打开</div>
      <div class="text-xs" style="color: var(--gk-muted);">不会修改或污染当前工程；如需复制到工程内，请拖到左侧工程目录</div>
    </div>

    <!-- =============================================================== -->
    <!-- MODE A: MULTI-FILE CODE EDITOR VIEW (activeView === 'code')     -->
    <!-- =============================================================== -->
    <template v-if="isCodeView">
      <!-- Multi-file Tab Strip (wraps automatically onto multiple rows with zero scrollbar) -->
      <div
        class="min-h-10 px-2.5 py-1.5 flex flex-wrap items-center gap-1.5 border-b shrink-0 select-none"
        style="background: var(--gk-left); border-color: var(--gk-border);"
        @contextmenu="openTabMenu($event, null)"
      >
        <div
          v-if="tab.openCodeFiles.length === 0"
          class="px-2 text-xs"
          style="color: var(--gk-muted);"
        >
          未打开代码文件
        </div>

        <div
          v-for="fp in tab.openCodeFiles"
          :key="fp"
          class="group h-7.5 px-2.5 rounded-md flex items-center gap-1.5 text-[13px] cursor-pointer shrink-0 transition-colors hover:bg-[var(--gk-hover)]"
          :style="
            isExternalFileKey(fp)
              ? fp === tab.activeCodeFile
                ? 'background: rgba(245,158,11,0.14); color: var(--gk-text); border: 1px dashed var(--gk-amber); font-weight: 500;'
                : 'color: var(--gk-muted); border: 1px dashed rgba(245,158,11,0.5); background: rgba(245,158,11,0.06);'
              : fp === tab.activeCodeFile
                ? 'background: var(--gk-canvas); color: var(--gk-text); border: 1px solid var(--gk-blue); font-weight: 500;'
                : tabMenu?.filePath === fp
                  ? 'background: var(--gk-hover); color: var(--gk-text); border: 1px solid var(--gk-border);'
                  : 'color: var(--gk-muted); border: 1px solid var(--gk-border); background: transparent;'
          "
          :title="isExternalFileKey(fp) ? `[外部文件 · 仅预览] ${getExternalFilePath(fp)}（右键可分类关闭）` : `${fp}（右键可分类关闭）`"
          @click="ws.selectCodeTab(fp)"
          @contextmenu="openTabMenu($event, fp)"
        >
          <span
            v-if="isExternalFileKey(fp)"
            class="px-1 py-0.2 rounded text-[10px] font-semibold shrink-0 leading-tight"
            style="background: rgba(245,158,11,0.22); color: var(--gk-amber);"
          >
            外部
          </span>
          <span
            class="font-mono-code text-[11px] font-bold shrink-0"
            :style="{ color: getFileIconSpec(baseName(fp)).color }"
          >
            {{ getFileIconSpec(baseName(fp)).badge }}
          </span>
          <span
            class="truncate max-w-[160px]"
            :class="tabGitVisual(fp)?.strikethrough ? 'line-through' : ''"
            :style="tabGitVisual(fp) ? { color: tabGitVisual(fp)!.color } : undefined"
          >
            {{ baseName(fp) }}
          </span>
          <span
            v-if="fp in tab.dirtyFiles"
            class="w-2 h-2 rounded-full shrink-0"
            style="background: var(--gk-amber);"
            title="未保存"
          />
          <button
            type="button"
            class="ml-0.5 px-1 rounded opacity-60 hover:opacity-100 hover:bg-[var(--gk-hover)] cursor-pointer text-sm leading-none"
            title="关闭此文件标签"
            @click.stop="ws.closeCodeTab(fp)"
          >
            ×
          </button>
        </div>
      </div>

      <!-- Empty Code Workspace Placeholder -->
      <div
        v-if="!currentFile"
        class="flex-1 flex flex-col items-center justify-center p-8 text-center space-y-2"
      >
        <div class="text-sm font-medium" style="color: var(--gk-text);">轻量代码查看与编辑区</div>
        <div class="text-[13px]" style="color: var(--gk-muted);">
          点击左侧「项目」目录中的文件打开，或直接从访达/其他文件夹拖入文件到这里进行只读预览。
        </div>
      </div>

      <!-- Active File Sub-toolbar & CodeMirror 6 -->
      <template v-else>
        <div
          class="h-10 px-3.5 flex items-center justify-between gap-2 border-b shrink-0 select-none"
          :style="
            isCurrentExternal
              ? 'background: rgba(245,158,11,0.08); border-color: rgba(245,158,11,0.4);'
              : 'background: var(--gk-toolbar); border-color: var(--gk-border);'
          "
        >
          <div class="flex items-center gap-2 min-w-0">
            <div
              v-if="showCodeEditor"
              class="flex items-center gap-0.5 shrink-0"
            >
              <button
                type="button"
                class="w-6 h-6 rounded flex items-center justify-center text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-30 disabled:cursor-default"
                style="color: var(--gk-muted);"
                :disabled="!ws.canNavigateCodeBack"
                title="返回上一跳转位置 (Alt+←)"
                @click="handleNavigateCodeBack"
              >
                ←
              </button>
              <button
                type="button"
                class="w-6 h-6 rounded flex items-center justify-center text-xs hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-30 disabled:cursor-default"
                style="color: var(--gk-muted);"
                :disabled="!ws.canNavigateCodeForward"
                title="前进到下一位置 (Alt+→)"
                @click="handleNavigateCodeForward"
              >
                →
              </button>
            </div>
            <span
              v-if="isCurrentExternal"
              class="px-2 py-0.5 rounded text-xs font-semibold shrink-0"
              style="background: rgba(245,158,11,0.2); color: var(--gk-amber); border: 1px dashed rgba(245,158,11,0.55);"
            >
              外部文件 · 仅预览
            </span>
            <span class="font-mono-code text-[13px] truncate" style="color: var(--gk-text);" :title="currentDisplayPath">
              {{ currentDisplayPath }}
            </span>
            <button
              v-if="!isCurrentExternal"
              type="button"
              class="w-6 h-6 rounded flex items-center justify-center shrink-0 hover:bg-[var(--gk-hover)] cursor-pointer"
              style="color: var(--gk-muted);"
              title="在左侧工程目录中定位此文件"
              @click="ws.locateFileInTree(currentFile)"
            >
              <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
                <circle cx="8" cy="8" r="4.5" />
                <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
                <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
              </svg>
            </button>
            <span
              v-if="isDirty && !isCurrentExternal"
              class="px-2 py-0.5 rounded text-xs shrink-0"
              style="background: rgba(226,164,59,0.22); color: var(--gk-amber);"
            >
              已修改未保存
            </span>
          </div>

          <div class="flex items-center gap-2 shrink-0">
            <span
              v-if="showCodeEditor && !isCurrentExternal"
              class="hidden xl:inline text-[11px] shrink-0"
              style="color: var(--gk-dim);"
              :title="`按住 ${mod} 点击路径/函数可跳转，F12 跳定义，Shift+F12 查引用`"
            >
              {{ mod }}+点击跳转 · F12
            </span>
            <!-- Markdown / SVG Mode Switcher: Preview | Split | Code -->
            <div
              v-if="supportsPreviewToggle"
              class="flex items-center p-0.5 rounded border text-xs"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <button
                type="button"
                class="px-2.5 py-0.5 rounded cursor-pointer transition-colors"
                :style="currentPreviewMode === 'preview' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="setPreviewMode('preview')"
              >
                预览
              </button>
              <button
                type="button"
                class="px-2.5 py-0.5 rounded cursor-pointer transition-colors"
                :style="currentPreviewMode === 'split' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="setPreviewMode('split')"
              >
                分屏
              </button>
              <button
                type="button"
                class="px-2.5 py-0.5 rounded cursor-pointer transition-colors"
                :style="currentPreviewMode === 'code' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="setPreviewMode('code')"
              >
                源码
              </button>
            </div>

            <template v-if="isCurrentExternal">
              <button
                type="button"
                class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                @click="copyExternalPath"
              >
                复制路径
              </button>
              <button
                v-if="!currentDisplayPath.startsWith('[外部]/')"
                type="button"
                class="px-2.5 py-1 rounded text-xs font-medium cursor-pointer"
                style="border: 1px solid rgba(245,158,11,0.55); background: rgba(245,158,11,0.16); color: var(--gk-amber);"
                title="将该外部文件复制到当前工程根目录并打开"
                @click="importCurrentExternalToRepo"
              >
                复制到本工程
              </button>
            </template>

            <button
              v-if="showCodeEditor && !isGitDisabled && isBlameActive"
              type="button"
              class="px-2 py-0.5 rounded text-xs cursor-pointer shrink-0 hover:opacity-90"
              style="border: 1px solid rgba(63,182,198,0.45); background: rgba(63,182,198,0.14); color: var(--gk-teal);"
              title="点击关闭 Git Blame 标注"
              @click="toggleBlameForCurrent"
            >
              {{ blameLoading ? 'Blame 加载中...' : 'Git Blame ✓' }}
            </button>

            <button
              v-if="!isGitDisabled && hasGitChange"
              type="button"
              class="px-2.5 py-1 rounded text-xs cursor-pointer"
              style="border: 1px solid var(--gk-blue); color: var(--gk-blue); background: rgba(76,139,245,0.1);"
              @click="jumpToDiffForCurrent"
            >
              查看 Git 差异
            </button>
            <button
              v-if="isEditableFile && isDirty"
              type="button"
              class="px-2.5 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
              style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
              @click="revertFile"
            >
              还原
            </button>
            <button
              v-if="isEditableFile"
              type="button"
              class="px-3 py-1 rounded text-xs font-medium cursor-pointer disabled:opacity-40"
              style="background: var(--gk-green-btn-active); color: #fff;"
              :disabled="!isDirty"
              @click="ws.saveOpenedFile()"
            >
              保存 ({{ mod }}+S)
            </button>
          </div>
        </div>

        <div class="flex-1 min-w-0 min-h-0 flex overflow-hidden">
          <!-- Unsupported Binary or Oversized File Notice -->
          <div
            v-if="showUnsupportedNotice || showTooLargeImageNotice"
            class="flex-1 flex flex-col items-center justify-center p-8 text-center space-y-2"
          >
            <div class="text-sm font-medium" style="color: var(--gk-text);">
              {{
                showTooLargeImageNotice
                  ? '图片超过 10MB 预览上限'
                  : loadedMeta?.isBinary
                    ? '二进制文件不支持文本预览'
                    : '文件超过 2MB 轻量编辑上限'
              }}
            </div>
            <div class="text-[13px]" style="color: var(--gk-muted);">
              为保持多工程秒切体验，请在外部工具中处理超大或非图片二进制文件。
            </div>
          </div>

          <!-- CodeMirror 6 Editor Pane (full width in code mode, left half in split mode) -->
          <div
            v-show="showCodeEditor"
            ref="editorMount"
            class="min-w-0 min-h-0 overflow-hidden"
            :class="currentPreviewMode === 'split' ? 'w-1/2 border-r' : 'flex-1'"
            :style="currentPreviewMode === 'split' ? 'border-color: var(--gk-border);' : undefined"
            @mousedown.capture="handleEditorMouseDown"
            @contextmenu="handleEditorContextMenu"
          />

          <!-- Markdown Rendered Preview Pane -->
          <div
            v-if="showMarkdownPreview"
            class="min-w-0 min-h-0 overflow-y-auto px-8 py-6"
            :class="currentPreviewMode === 'split' ? 'w-1/2' : 'flex-1'"
            style="background: var(--gk-canvas);"
          >
            <article class="md-preview max-w-4xl mx-auto" v-html="renderedMarkdown" />
          </div>

          <!-- Image / SVG Preview Canvas -->
          <div
            v-else-if="showImagePreview"
            class="min-w-0 min-h-0 flex flex-col overflow-hidden"
            :class="currentPreviewMode === 'split' ? 'w-1/2' : 'flex-1'"
          >
            <!-- Image Controls Bar -->
            <div
              class="h-9 px-3.5 border-b flex flex-wrap items-center justify-between gap-2 text-xs shrink-0 select-none"
              style="background: var(--gk-left); border-color: var(--gk-divider); color: var(--gk-muted);"
            >
              <div class="flex items-center gap-2 font-mono-code">
                <span v-if="loadedMeta?.mimeType">{{ loadedMeta.mimeType }}</span>
                <span v-if="imageNaturalSize">· {{ imageNaturalSize.w }} × {{ imageNaturalSize.h }} px</span>
                <span v-if="loadedMeta?.size">· {{ formatFileSize(loadedMeta.size) }}</span>
              </div>

              <div class="flex items-center gap-2">
                <!-- Background Switcher -->
                <div class="flex items-center p-0.5 rounded border" style="background: var(--gk-inset); border-color: var(--gk-border);">
                  <button
                    type="button"
                    class="px-2 py-0.5 rounded cursor-pointer"
                    :style="imageBg === 'checker' ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                    @click="imageBg = 'checker'"
                  >
                    棋盘格
                  </button>
                  <button
                    type="button"
                    class="px-2 py-0.5 rounded cursor-pointer"
                    :style="imageBg === 'dark' ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                    @click="imageBg = 'dark'"
                  >
                    深色
                  </button>
                  <button
                    type="button"
                    class="px-2 py-0.5 rounded cursor-pointer"
                    :style="imageBg === 'light' ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
                    @click="imageBg = 'light'"
                  >
                    浅色
                  </button>
                </div>

                <!-- Zoom Controls -->
                <div class="flex items-center gap-1">
                  <button
                    type="button"
                    class="w-6 h-6 rounded border flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer"
                    style="border-color: var(--gk-border); color: var(--gk-text);"
                    title="缩小"
                    @click="adjustImageZoom(-25)"
                  >
                    −
                  </button>
                  <button
                    type="button"
                    class="px-2 h-6 rounded border font-mono-code hover:bg-[var(--gk-hover)] cursor-pointer min-w-[54px]"
                    style="border-color: var(--gk-border); color: var(--gk-text);"
                    title="重置为 100%"
                    @click="imageZoomMode = 100"
                  >
                    {{ imageZoomMode === 'fit' ? '适应' : `${imageZoomMode}%` }}
                  </button>
                  <button
                    type="button"
                    class="w-6 h-6 rounded border flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer"
                    style="border-color: var(--gk-border); color: var(--gk-text);"
                    title="放大"
                    @click="adjustImageZoom(25)"
                  >
                    +
                  </button>
                  <button
                    v-if="imageZoomMode !== 'fit'"
                    type="button"
                    class="px-2 h-6 rounded border hover:bg-[var(--gk-hover)] cursor-pointer"
                    style="border-color: var(--gk-border); color: var(--gk-teal);"
                    @click="imageZoomMode = 'fit'"
                  >
                    适应窗口
                  </button>
                </div>
              </div>
            </div>

            <!-- Zoomable Preview Stage -->
            <div
              class="flex-1 min-h-0 overflow-auto p-6 flex items-center justify-center"
              :class="imageBg === 'checker' ? 'img-checkerboard' : ''"
              :style="
                imageBg === 'dark'
                  ? 'background: #14171d;'
                  : imageBg === 'light'
                    ? 'background: #f5f7fa;'
                    : undefined
              "
              @wheel="onImageWheel"
            >
              <img
                :src="activeImageSrc"
                :alt="baseName(currentFile)"
                class="block shadow-lg rounded-sm transition-transform duration-100 select-none"
                :class="imageZoomMode === 'fit' ? 'max-w-full max-h-full object-contain' : 'max-w-none'"
                :style="
                  imageZoomMode === 'fit'
                    ? undefined
                    : imageNaturalSize
                      ? { width: `${Math.round((imageNaturalSize.w * imageZoomMode) / 100)}px`, height: 'auto' }
                      : { transform: `scale(${imageZoomMode / 100})`, transformOrigin: 'center center' }
                "
                @load="onPreviewImageLoad"
              />
            </div>
          </div>
        </div>
      </template>
    </template>

    <!-- =============================================================== -->
    <!-- MODE B: GIT DIFF INSPECTOR VIEW (activeView === 'git')          -->
    <!-- =============================================================== -->
    <template v-else-if="currentFile">
      <!-- Top File Header -->
      <div
        class="h-10 px-3.5 flex items-center justify-between gap-2 border-b shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2 min-w-0">
          <span class="text-sm" style="color: var(--gk-amber);">✎</span>
          <span class="font-mono-code text-[13px] font-medium truncate" style="color: var(--gk-text);">{{ currentFile }}</span>
          <button
            type="button"
            class="w-6 h-6 rounded flex items-center justify-center shrink-0 hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-muted);"
            title="在左侧工程目录中定位此文件"
            @click="ws.locateFileInTree(currentFile)"
          >
            <svg class="w-3.5 h-3.5" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
              <circle cx="8" cy="8" r="4.5" />
              <circle cx="8" cy="8" r="1.4" fill="currentColor" stroke="none" />
              <path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2" />
            </svg>
          </button>
          <span
            v-if="tab.openedDiffMode === 'stash'"
            class="px-2 py-0.5 rounded text-[11px] font-mono-code shrink-0"
            style="background: rgba(63,182,198,0.18); color: var(--gk-teal); border: 1px solid rgba(63,182,198,0.35);"
          >
            储藏 {{ tab.openedDiffCommitHash }}
          </span>
          <span
            v-else-if="tab.openedDiffMode === 'commit'"
            class="px-2 py-0.5 rounded text-[11px] font-mono-code shrink-0"
            style="background: rgba(76,139,245,0.16); color: #9dc1ff; border: 1px solid rgba(76,139,245,0.35);"
          >
            提交 {{ tab.openedDiffCommitHash.slice(0, 7) }}
          </span>
        </div>

        <div class="flex items-center gap-3 shrink-0 text-xs" style="color: var(--gk-muted);">
          <span class="font-mono-code">UTF-8</span>
          <button
            type="button"
            class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer text-base leading-none"
            style="color: var(--gk-text);"
            title="关闭文件返回提交图谱"
            @click="ws.closeOpenedFile()"
          >
            ×
          </button>
        </div>
      </div>

      <!-- Diff Sub-toolbar -->
      <div
        class="h-10 px-3.5 flex items-center justify-between gap-2 border-b shrink-0 select-none"
        style="background: var(--gk-left); border-color: var(--gk-border);"
      >
        <button
          type="button"
          class="inline-flex items-center gap-1.5 px-3 py-1 rounded text-xs font-medium cursor-pointer"
          style="border: 1px solid var(--gk-blue); color: var(--gk-blue); background: rgba(76,139,245,0.12);"
          @click="ws.openCodeTab(currentFile)"
        >
          <span>✎</span>
          <span>在工作区编辑</span>
        </button>

        <div class="flex items-center gap-2">
          <div
            class="flex items-center p-0.5 rounded border"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <button
              type="button"
              class="px-2.5 py-0.5 rounded text-xs cursor-pointer"
              :style="tab.diffFullContext ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
              title="显示整个文件上下文，可上下完整浏览全部代码"
              @click="ws.setDiffFullContext(true)"
            >
              完整文件
            </button>
            <button
              type="button"
              class="px-2.5 py-0.5 rounded text-xs cursor-pointer"
              :style="!tab.diffFullContext ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
              title="仅显示改动前后 3 行上下文"
              @click="ws.setDiffFullContext(false)"
            >
              仅看差异
            </button>
          </div>

          <div
            class="flex items-center p-0.5 rounded border"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <button
              type="button"
              class="px-2.5 py-0.5 rounded text-xs cursor-pointer"
              :style="tab.diffStyle === 'inline' ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
              @click="tab.diffStyle = 'inline'"
            >
              行内对比
            </button>
            <button
              type="button"
              class="px-2.5 py-0.5 rounded text-xs cursor-pointer"
              :style="tab.diffStyle === 'split' ? 'background: var(--gk-toolbar); color: var(--gk-text);' : 'color: var(--gk-muted);'"
              @click="tab.diffStyle = 'split'"
            >
              并排对比
            </button>
          </div>
        </div>
      </div>

      <!-- Diff Surface + Mini-map -->
      <div class="flex-1 flex min-w-0 min-h-0 overflow-hidden">
        <!-- Empty / Binary / Too-Large States -->
        <div
          v-if="tab.diffResult?.isBinary || tab.diffResult?.tooLarge"
          class="flex-1 min-w-0 min-h-0 flex items-center justify-center p-8 text-[13px]"
          style="color: var(--gk-muted);"
        >
          {{ tab.diffResult.isBinary ? '二进制文件差异不可直接文本对比' : '文件差异超过 2MB 限制，已跳过渲染' }}
        </div>
        <div
          v-else-if="!tab.diffResult || tab.diffResult.hunks.length === 0"
          class="flex-1 min-w-0 min-h-0 flex items-center justify-center p-8 text-[13px]"
          style="color: var(--gk-muted);"
        >
          该文件当前无差异内容
        </div>

        <!-- Inline Diff (full vertical & horizontal scroll with full-width highlight bars) -->
        <div
          v-else-if="tab.diffStyle === 'inline'"
          ref="inlineDiffScrollRef"
          class="flex-1 min-w-0 min-h-0 overflow-auto font-mono-code"
          style="font-size: var(--code-font); line-height: var(--code-line-height);"
        >
          <div class="w-max min-w-full pb-8">
            <div v-for="(hunk, hi) in tab.diffResult.hunks" :key="hi">
              <div
                class="px-3 py-1 border-y text-xs whitespace-pre"
                style="background: rgba(76,139,245,0.1); color: var(--gk-blue); border-color: var(--gk-divider);"
              >
                {{ hunk.header }}
              </div>
              <div
                v-for="(line, li) in hunk.lines"
                :key="li"
                class="flex min-w-full"
                :data-diff-changed="line.type === 'add' || line.type === 'del' ? 'true' : undefined"
                :style="{
                  minHeight: 'var(--code-line-height)',
                  background:
                    line.type === 'add'
                      ? 'var(--gk-diff-add)'
                      : line.type === 'del'
                        ? 'var(--gk-diff-del)'
                        : 'transparent'
                }"
              >
                <span class="w-11 shrink-0 text-right pr-2 select-none border-r" style="color: var(--gk-dim); border-color: var(--gk-divider);">
                  {{ line.oldLine || '' }}
                </span>
                <span class="w-11 shrink-0 text-right pr-2 select-none border-r" style="color: var(--gk-dim); border-color: var(--gk-divider);">
                  {{ line.newLine || '' }}
                </span>
                <span
                  class="w-6 shrink-0 text-center font-bold select-none"
                  :style="{
                    color: line.type === 'add' ? 'var(--gk-green)' : line.type === 'del' ? 'var(--gk-red)' : 'var(--gk-dim)'
                  }"
                >
                  {{ line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' ' }}
                </span>
                <span class="flex-1 pr-6 whitespace-pre" style="color: var(--gk-text);">{{ line.content }}</span>
              </div>
            </div>
            <button
              v-if="!tab.diffFullContext"
              type="button"
              class="w-full py-2.5 text-center text-xs hover:bg-[var(--gk-hover)] cursor-pointer border-t"
              style="color: var(--gk-teal); border-color: var(--gk-divider);"
              @click="ws.setDiffFullContext(true)"
            >
              当前仅展示改动附近 3 行上下文 · 点击展开完整文件对比
            </button>
          </div>
        </div>

        <!-- Split Diff (two synchronized scrollable panes with independent/synced horizontal & vertical scrollbars) -->
        <div
          v-else
          class="flex-1 min-w-0 min-h-0 grid grid-cols-2 font-mono-code"
          style="font-size: var(--code-font); line-height: var(--code-line-height);"
        >
          <!-- Left Pane (Old) -->
          <div
            ref="splitLeftScrollRef"
            class="min-w-0 min-h-0 overflow-auto border-r"
            style="border-color: var(--gk-border);"
            @scroll="syncSplitScroll('left')"
          >
            <div class="w-max min-w-full pb-8">
              <div v-for="(hunk, hi) in splitDiffHunks" :key="`sl-${hi}`">
                <div
                  class="h-7 px-3 flex items-center border-y text-xs whitespace-pre"
                  style="background: rgba(76,139,245,0.1); color: var(--gk-blue); border-color: var(--gk-divider);"
                >
                  {{ hunk.header }}
                </div>
                <div
                  v-for="(pair, pi) in hunk.pairs"
                  :key="pi"
                  class="flex min-w-full"
                  :data-diff-changed="pair.left?.type === 'del' || pair.right?.type === 'add' ? 'true' : undefined"
                  :style="{
                    minHeight: 'var(--code-line-height)',
                    borderBottom: '1px solid var(--gk-divider)',
                    background: pair.left?.type === 'del' ? 'var(--gk-diff-del)' : pair.left ? 'transparent' : 'var(--gk-left)'
                  }"
                >
                  <span class="w-10 shrink-0 text-right pr-2 select-none border-r" style="color: var(--gk-dim); border-color: var(--gk-divider);">
                    {{ pair.left?.oldLine || '' }}
                  </span>
                  <span class="flex-1 px-2 pr-6 whitespace-pre" style="color: var(--gk-text);">{{ pair.left?.content ?? '' }}</span>
                </div>
              </div>
              <button
                v-if="!tab.diffFullContext"
                type="button"
                class="w-full py-2.5 text-center text-xs hover:bg-[var(--gk-hover)] cursor-pointer border-t"
                style="color: var(--gk-teal); border-color: var(--gk-divider);"
                @click="ws.setDiffFullContext(true)"
              >
                点击展开完整文件对比
              </button>
            </div>
          </div>

          <!-- Right Pane (New) -->
          <div
            ref="splitRightScrollRef"
            class="min-w-0 min-h-0 overflow-auto"
            @scroll="syncSplitScroll('right')"
          >
            <div class="w-max min-w-full pb-8">
              <div v-for="(hunk, hi) in splitDiffHunks" :key="`sr-${hi}`">
                <div
                  class="h-7 px-3 flex items-center border-y text-xs whitespace-pre"
                  style="background: rgba(76,139,245,0.1); color: var(--gk-blue); border-color: var(--gk-divider);"
                >
                  {{ hunk.header }}
                </div>
                <div
                  v-for="(pair, pi) in hunk.pairs"
                  :key="pi"
                  class="flex min-w-full"
                  :data-diff-changed="pair.left?.type === 'del' || pair.right?.type === 'add' ? 'true' : undefined"
                  :style="{
                    minHeight: 'var(--code-line-height)',
                    borderBottom: '1px solid var(--gk-divider)',
                    background: pair.right?.type === 'add' ? 'var(--gk-diff-add)' : pair.right ? 'transparent' : 'var(--gk-left)'
                  }"
                >
                  <span class="w-10 shrink-0 text-right pr-2 select-none border-r" style="color: var(--gk-dim); border-color: var(--gk-divider);">
                    {{ pair.right?.newLine || '' }}
                  </span>
                  <span class="flex-1 px-2 pr-6 whitespace-pre" style="color: var(--gk-text);">{{ pair.right?.content ?? '' }}</span>
                </div>
              </div>
              <button
                v-if="!tab.diffFullContext"
                type="button"
                class="w-full py-2.5 text-center text-xs hover:bg-[var(--gk-hover)] cursor-pointer border-t"
                style="color: var(--gk-teal); border-color: var(--gk-divider);"
                @click="ws.setDiffFullContext(true)"
              >
                点击展开完整文件对比
              </button>
            </div>
          </div>
        </div>

        <!-- Diff Mini-map Strip -->
        <div class="w-3 shrink-0 border-l relative hidden sm:block" style="background: var(--gk-left); border-color: var(--gk-divider);">
          <span
            v-for="(tk, ti) in minimapTicks"
            :key="ti"
            class="absolute left-0.5 right-0.5 h-1 rounded-sm"
            :style="{ top: `${tk.top}%`, background: tk.color }"
          />
        </div>
      </div>
    </template>

    <!-- Code Tab Right-Click Context Menu (stays inside .gk-shell to inherit theme variables) -->
    <div
      v-if="tabMenu && tabMenuStats"
      class="fixed z-50 w-[256px] rounded-lg border shadow-2xl py-1.5 text-[13px] select-none"
      :style="{
        left: `${tabMenu.x}px`,
        top: `${tabMenu.y}px`,
        background: 'var(--gk-right)',
        borderColor: 'var(--gk-border)',
        color: 'var(--gk-text)'
      }"
      @click.stop
      @contextmenu.prevent
    >
      <template v-if="tabMenuStats.filePath">
        <div class="px-3 py-1.5 border-b mb-1" style="border-color: var(--gk-divider);">
          <div class="flex items-center gap-1.5">
            <span
              class="font-mono-code text-[11px] font-bold shrink-0"
              :style="{ color: getFileIconSpec(baseName(tabMenuStats.filePath)).color }"
            >
              {{ tabMenuStats.badge }}
            </span>
            <span class="text-xs font-medium truncate" style="color: var(--gk-text);">
              {{ baseName(tabMenuStats.filePath) }}
            </span>
          </div>
          <div class="font-mono-code text-[11px] truncate mt-0.5" style="color: var(--gk-dim);">
            {{ getExternalFilePath(tabMenuStats.filePath) }}
          </div>
        </div>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="closeCurrentTabFromMenu"
        >
          <span>关闭当前标签</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 flex items-center justify-between gap-2"
          :disabled="tabMenuStats.otherCount === 0"
          @click="closeOtherTabsFromMenu"
        >
          <span>关闭其他标签</span>
          <span class="font-mono-code text-xs" style="color: var(--gk-dim);">{{ tabMenuStats.otherCount }}</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 flex items-center justify-between gap-2"
          :disabled="tabMenuStats.leftCount === 0"
          @click="closeLeftTabsFromMenu"
        >
          <span>关闭左侧标签</span>
          <span class="font-mono-code text-xs" style="color: var(--gk-dim);">{{ tabMenuStats.leftCount }}</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 flex items-center justify-between gap-2"
          :disabled="tabMenuStats.rightCount === 0"
          @click="closeRightTabsFromMenu"
        >
          <span>关闭右侧标签</span>
          <span class="font-mono-code text-xs" style="color: var(--gk-dim);">{{ tabMenuStats.rightCount }}</span>
        </button>

        <div class="my-1 border-t" style="border-color: var(--gk-divider);" />
        <div class="px-3 py-0.5 text-[11px] font-medium" style="color: var(--gk-dim);">分类关闭</div>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="closeSameBadgeTabsFromMenu"
        >
          <span class="truncate">关闭所有 {{ tabMenuStats.badge }} 标签</span>
          <span class="font-mono-code text-xs shrink-0" style="color: var(--gk-teal);">{{ tabMenuStats.sameBadgeCount }}</span>
        </button>

        <button
          v-if="tabMenuStats.mediaCount > 0 && tabMenuStats.mediaCount !== tabMenuStats.sameBadgeCount"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="closeAllMediaTabsFromMenu"
        >
          <span>关闭所有图片 / SVG</span>
          <span class="font-mono-code text-xs shrink-0" style="color: var(--gk-teal);">{{ tabMenuStats.mediaCount }}</span>
        </button>

        <button
          v-if="tabMenuStats.parentDir && tabMenuStats.sameDirCount >= 2"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          :title="`关闭目录 ${tabMenuStats.parentDir} 下所有已打开标签`"
          @click="closeSameDirTabsFromMenu"
        >
          <span class="truncate">关闭同目录 ({{ baseName(tabMenuStats.parentDir) }})</span>
          <span class="font-mono-code text-xs shrink-0" style="color: var(--gk-teal);">{{ tabMenuStats.sameDirCount }}</span>
        </button>

        <button
          v-if="tabMenuStats.externalCount > 0"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="closeExternalTabsFromMenu"
        >
          <span>关闭所有外部预览</span>
          <span class="font-mono-code text-xs shrink-0" style="color: var(--gk-amber);">{{ tabMenuStats.externalCount }}</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 flex items-center justify-between gap-2"
          :disabled="tabMenuStats.cleanCount === 0"
          @click="closeCleanTabsFromMenu"
        >
          <span>关闭所有未修改标签</span>
          <span class="font-mono-code text-xs shrink-0" style="color: var(--gk-dim);">{{ tabMenuStats.cleanCount }}</span>
        </button>

        <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

        <button
          v-if="tabMenu.filePath && !isExternalFileKey(tabMenu.filePath) && !snap?.notGitRepo"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
          @click="openTabHistoryFromMenu"
        >
          <MenuIcon name="git-history" style="color: var(--gk-teal);" />
          <span>Git 历史记录</span>
        </button>

        <button
          v-if="tabMenu.filePath && !isExternalFileKey(tabMenu.filePath)"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
          @click="locateTabFromMenu"
        >
          <MenuIcon name="locate" style="color: var(--gk-muted);" />
          <span>在工程目录中定位</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
          @click="copyTabPathFromMenu"
        >
          <MenuIcon name="copy-path" style="color: var(--gk-muted);" />
          <span>复制相对路径</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          style="color: var(--gk-red);"
          @click="closeAllTabsFromMenu"
        >
          <span>关闭全部标签</span>
          <span class="font-mono-code text-xs">{{ tabMenuStats.total }}</span>
        </button>
      </template>

      <!-- Empty Tab Bar Background Menu -->
      <template v-else>
        <div class="px-3 py-1 text-[11px] font-medium border-b mb-1" style="border-color: var(--gk-divider); color: var(--gk-dim);">
          批量关闭标签 ({{ tabMenuStats.total }})
        </div>

        <button
          v-if="tabMenuStats.externalCount > 0"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="closeExternalTabsFromMenu"
        >
          <span>关闭所有外部预览</span>
          <span class="font-mono-code text-xs" style="color: var(--gk-amber);">{{ tabMenuStats.externalCount }}</span>
        </button>

        <button
          v-if="tabMenuStats.mediaCount > 0"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="closeAllMediaTabsFromMenu"
        >
          <span>关闭所有图片 / SVG</span>
          <span class="font-mono-code text-xs" style="color: var(--gk-teal);">{{ tabMenuStats.mediaCount }}</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 flex items-center justify-between gap-2"
          :disabled="tabMenuStats.cleanCount === 0"
          @click="closeCleanTabsFromMenu"
        >
          <span>关闭所有未修改标签</span>
          <span class="font-mono-code text-xs" style="color: var(--gk-dim);">{{ tabMenuStats.cleanCount }}</span>
        </button>

        <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          style="color: var(--gk-red);"
          @click="closeAllTabsFromMenu"
        >
          <span>关闭全部标签</span>
          <span class="font-mono-code text-xs">{{ tabMenuStats.total }}</span>
        </button>
      </template>
    </div>

    <!-- Editor Gutter & Code Selection Context Menu -->
    <div
      v-if="editorMenu"
      class="fixed z-50 w-[264px] rounded-lg border shadow-2xl py-1.5 text-[13px] select-none"
      :style="{
        left: `${editorMenu.x}px`,
        top: `${editorMenu.y}px`,
        background: 'var(--gk-right)',
        borderColor: 'var(--gk-border)',
        color: 'var(--gk-text)'
      }"
      @click.stop
      @contextmenu.prevent
    >
      <template v-if="editorMenu.zone === 'gutter'">
        <div class="px-3 py-1.5 border-b mb-1" style="border-color: var(--gk-divider);">
          <div class="text-xs font-medium truncate" style="color: var(--gk-teal);">
            第 {{ editorMenu.clickedLine }} 行 · {{ baseName(currentDisplayPath) }}
          </div>
          <div class="text-[11px] truncate" style="color: var(--gk-dim);">
            Git 溯源标注与修改历史
          </div>
        </div>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
          :style="isBlameActive ? 'color: var(--gk-amber);' : 'color: var(--gk-text);'"
          @click="toggleBlameForCurrent"
        >
          <MenuIcon :name="isBlameActive ? 'close' : 'git-blame'" :style="{ color: isBlameActive ? 'var(--gk-amber)' : 'var(--gk-teal)' }" />
          <span>{{ isBlameActive ? '关闭 Git Blame 标注' : '使用 Git Blame 标注' }}</span>
        </button>

        <button
          v-if="isBlameActive"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
          @click="refreshBlameForCurrent"
        >
          <MenuIcon name="refresh" style="color: var(--gk-muted);" />
          <span>刷新 Git Blame 标注</span>
        </button>

        <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
          @click="openRangeHistoryFromEditor(editorMenu.clickedLine, editorMenu.clickedLine)"
        >
          <MenuIcon name="git-range-history" style="color: var(--gk-muted);" />
          <span>查看第 {{ editorMenu.clickedLine }} 行修改历史</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
          @click="openFileHistoryFromEditor()"
        >
          <MenuIcon name="git-history" style="color: var(--gk-muted);" />
          <span>查看此文件 Git 历史记录</span>
        </button>
      </template>

      <template v-else>
        <template v-if="!isGitDisabled">
          <button
            v-if="editorMenu.selectionRange"
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2 font-medium"
            @click="openRangeHistoryFromEditor(editorMenu.selectionRange.startLine, editorMenu.selectionRange.endLine)"
          >
            <MenuIcon name="git-range-history" style="color: var(--gk-teal);" />
            <span class="truncate">查看所选区域历史 (第 {{ editorMenu.selectionRange.startLine }}–{{ editorMenu.selectionRange.endLine }} 行)</span>
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="openFileHistoryFromEditor()"
          >
            <MenuIcon name="git-history" style="color: var(--gk-muted);" />
            <span>查看此文件 Git 历史记录</span>
          </button>

          <button
            type="button"
            class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center gap-2"
            @click="toggleBlameForCurrent"
          >
            <MenuIcon :name="isBlameActive ? 'close' : 'git-blame'" :style="{ color: isBlameActive ? 'var(--gk-amber)' : 'var(--gk-muted)' }" />
            <span>{{ isBlameActive ? '关闭 Git Blame 标注' : '使用 Git Blame 标注' }}</span>
          </button>

          <div class="my-1 border-t" style="border-color: var(--gk-divider);" />
        </template>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 flex items-center justify-between gap-2"
          :disabled="!editorMenu.selectedText"
          @click="copySelectionFromEditorMenu"
        >
          <span class="flex items-center gap-2">
            <MenuIcon name="copy" style="color: var(--gk-muted);" />
            <span>复制</span>
          </span>
          <span class="text-[11px] opacity-60">{{ mod }}+C</span>
        </button>

        <button
          v-if="isEditableFile"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 flex items-center justify-between gap-2"
          :disabled="!editorMenu.selectedText"
          @click="cutSelectionFromEditorMenu"
        >
          <span class="flex items-center gap-2">
            <MenuIcon name="cut" style="color: var(--gk-muted);" />
            <span>剪切</span>
          </span>
          <span class="text-[11px] opacity-60">{{ mod }}+X</span>
        </button>

        <button
          v-if="isEditableFile"
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="pasteIntoEditorFromMenu"
        >
          <span class="flex items-center gap-2">
            <MenuIcon name="paste" style="color: var(--gk-muted);" />
            <span>粘贴</span>
          </span>
          <span class="text-[11px] opacity-60">{{ mod }}+V</span>
        </button>

        <button
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer flex items-center justify-between gap-2"
          @click="selectAllInEditorFromMenu"
        >
          <span class="flex items-center gap-2">
            <MenuIcon name="select-all" style="color: var(--gk-muted);" />
            <span>全选</span>
          </span>
          <span class="text-[11px] opacity-60">{{ mod }}+A</span>
        </button>
      </template>
    </div>

    <!-- Git Blame Line Commit Detail Popover -->
    <div
      v-if="blamePopover"
      class="fixed z-50 w-[340px] rounded-xl border shadow-2xl p-3 text-xs space-y-2"
      :style="{
        left: `${blamePopover.x}px`,
        top: `${blamePopover.y}px`,
        background: 'var(--gk-right)',
        borderColor: 'var(--gk-border)',
        color: 'var(--gk-text)'
      }"
      @click.stop
      @contextmenu.prevent
    >
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-1.5 min-w-0">
          <span
            class="w-2 h-2 rounded-full shrink-0"
            :style="{ background: blamePopover.line.accentColor }"
          />
          <span v-if="!blamePopover.line.isUncommitted" class="font-mono-code font-semibold" style="color: var(--gk-teal);">
            {{ blamePopover.line.shortHash }}
          </span>
          <span v-else class="font-semibold" style="color: var(--gk-amber);">
            未提交修改
          </span>
          <span style="color: var(--gk-dim);">· 第 {{ blamePopover.line.line }} 行</span>
        </div>
        <button
          type="button"
          class="w-5 h-5 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer text-sm"
          style="color: var(--gk-muted);"
          @click="closeBlamePopover"
        >
          ×
        </button>
      </div>

      <div class="text-[13px] font-medium leading-snug break-words" style="color: var(--gk-text);">
        {{ blamePopover.line.summary || '(无提交说明)' }}
      </div>

      <div class="space-y-0.5 text-[11.5px]" style="color: var(--gk-muted);">
        <div>
          作者：{{ blamePopover.line.author }}
          <template v-if="blamePopover.line.email && !blamePopover.line.isUncommitted">
            &lt;{{ blamePopover.line.email }}&gt;
          </template>
        </div>
        <div>时间：{{ blamePopover.line.fullDateTime }}</div>
      </div>

      <div class="pt-1.5 border-t flex flex-wrap items-center gap-1.5" style="border-color: var(--gk-divider);">
        <button
          v-if="!blamePopover.line.isUncommitted"
          type="button"
          class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
          @click="copyBlameHash(blamePopover.line.hash)"
        >
          复制 Hash
        </button>
        <button
          type="button"
          class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          @click="openFileHistoryFromEditor(blamePopover.line.isUncommitted ? undefined : blamePopover.line.hash)"
        >
          文件历史
        </button>
        <button
          v-if="!blamePopover.line.isUncommitted"
          type="button"
          class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-blue); color: var(--gk-blue); background: rgba(76, 139, 245, 0.1);"
          @click="openBlameCommitInGraph(blamePopover.line)"
        >
          查看此提交
        </button>
        <button
          type="button"
          class="ml-auto px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="color: var(--gk-muted);"
          @click="toggleBlameForCurrent"
        >
          关闭标注
        </button>
      </div>
    </div>

    <SymbolPickerPopover
      :visible="symbolPicker.visible"
      :title="symbolPicker.title"
      :subtitle="symbolPicker.subtitle"
      :items="symbolPicker.items"
      :anchor-x="symbolPicker.anchorX"
      :anchor-y="symbolPicker.anchorY"
      :anchor-top="symbolPicker.anchorTop"
      :current-file="currentFile"
      :symbol="symbolPicker.symbol"
      @select="onSelectSymbolLocation"
      @close="closeSymbolPicker"
    />
  </div>
</template>

<style scoped>
.img-checkerboard {
  background-color: var(--gk-canvas);
  background-image:
    linear-gradient(45deg, rgba(148, 163, 184, 0.16) 25%, transparent 25%),
    linear-gradient(-45deg, rgba(148, 163, 184, 0.16) 25%, transparent 25%),
    linear-gradient(45deg, transparent 75%, rgba(148, 163, 184, 0.16) 75%),
    linear-gradient(-45deg, transparent 75%, rgba(148, 163, 184, 0.16) 75%);
  background-size: 20px 20px;
  background-position: 0 0, 0 10px, 10px -10px, -10px 0;
}

.md-preview {
  color: var(--gk-text);
  font-size: 14px;
  line-height: 1.75;
  word-break: break-word;
}

.md-preview :deep(h1),
.md-preview :deep(h2),
.md-preview :deep(h3),
.md-preview :deep(h4),
.md-preview :deep(h5),
.md-preview :deep(h6) {
  font-weight: 600;
  line-height: 1.35;
  margin-top: 1.4em;
  margin-bottom: 0.6em;
  color: var(--gk-text);
}

.md-preview :deep(h1:first-child),
.md-preview :deep(h2:first-child) {
  margin-top: 0;
}

.md-preview :deep(h1) {
  font-size: 1.75em;
  padding-bottom: 0.3em;
  border-bottom: 1px solid var(--gk-border);
}

.md-preview :deep(h2) {
  font-size: 1.38em;
  padding-bottom: 0.25em;
  border-bottom: 1px solid var(--gk-divider);
}

.md-preview :deep(h3) {
  font-size: 1.15em;
}

.md-preview :deep(p) {
  margin: 0.7em 0;
}

.md-preview :deep(a) {
  color: var(--gk-blue);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.md-preview :deep(ul),
.md-preview :deep(ol) {
  margin: 0.65em 0;
  padding-left: 1.6em;
}

.md-preview :deep(ul) {
  list-style-type: disc;
}

.md-preview :deep(ol) {
  list-style-type: decimal;
}

.md-preview :deep(li) {
  margin: 0.25em 0;
}

.md-preview :deep(li.md-task-item) {
  list-style: none;
  margin-left: -1.3em;
  display: flex;
  align-items: baseline;
  gap: 0.45em;
}

.md-preview :deep(blockquote) {
  margin: 0.85em 0;
  padding: 0.4em 1em;
  border-left: 3px solid var(--gk-teal);
  background: var(--gk-inset);
  color: var(--gk-muted);
  border-radius: 0 6px 6px 0;
}

.md-preview :deep(code) {
  font-family: ui-monospace, SFMono-Regular, 'SF Mono', Menlo, Consolas, monospace;
  font-size: 0.88em;
  padding: 0.15em 0.4em;
  border-radius: 4px;
  background: var(--gk-inset);
  border: 1px solid var(--gk-divider);
  color: var(--gk-teal);
}

.md-preview :deep(.md-code-block) {
  margin: 0.9em 0;
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid var(--gk-border);
  background: var(--gk-inset);
}

.md-preview :deep(.md-code-lang) {
  padding: 0.25rem 0.75rem;
  font-size: 11px;
  font-family: ui-monospace, SFMono-Regular, 'SF Mono', Menlo, Consolas, monospace;
  color: var(--gk-dim);
  background: var(--gk-toolbar);
  border-bottom: 1px solid var(--gk-divider);
}

.md-preview :deep(.md-code-block pre) {
  margin: 0;
  padding: 0.85rem 1rem;
  overflow-x: auto;
  font-size: 12.5px;
  line-height: 1.6;
}

.md-preview :deep(.md-code-block pre code) {
  padding: 0;
  border: none;
  background: transparent;
  color: var(--gk-text);
  font-size: inherit;
}

.md-preview :deep(.md-table-wrap) {
  overflow-x: auto;
  margin: 0.9em 0;
}

.md-preview :deep(table) {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}

.md-preview :deep(th),
.md-preview :deep(td) {
  padding: 0.45rem 0.75rem;
  border: 1px solid var(--gk-border);
}

.md-preview :deep(th) {
  background: var(--gk-toolbar);
  font-weight: 600;
}

.md-preview :deep(tr:nth-child(even) td) {
  background: var(--gk-inset);
}

.md-preview :deep(hr) {
  margin: 1.3em 0;
  border: none;
  border-top: 1px solid var(--gk-border);
}

.md-preview :deep(img) {
  max-width: 100%;
  height: auto;
  border-radius: 6px;
  margin: 0.6em 0;
  border: 1px solid var(--gk-divider);
}

.md-preview :deep(.md-missing-img) {
  display: inline-block;
  padding: 0.2em 0.5em;
  border-radius: 4px;
  font-size: 12px;
  color: var(--gk-muted);
  background: var(--gk-inset);
  border: 1px dashed var(--gk-border);
}
</style>
