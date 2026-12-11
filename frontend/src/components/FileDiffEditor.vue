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
import { modKeyLabel } from '../utils/platform'
import { getFileIconSpec } from '../utils/fileIcons'
import { getExternalFilePath, isExternalFileKey } from '../utils/externalFile'
import { extractMarkdownImagePaths, renderMarkdownHtml } from '../utils/markdown'
import { cmChineseSearchExtension } from '../utils/cmChineseSearch'
import type { DiffLine } from '../api/wails'

const ws = useWorkspaceStore()
const tab = computed(() => ws.activeTab)
const snap = computed(() => ws.activeSnapshot)
const mod = computed(() => modKeyLabel(ws.envInfo?.os))

const editorMount = ref<HTMLElement | null>(null)
let cmView: EditorView | null = null
const langCompartment = new Compartment()
const themeCompartment = new Compartment()
const editableCompartment = new Compartment()
const fontCompartment = new Compartment()
let ignoreDocUpdate = false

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

// Preview state for Markdown (.md/.markdown) and Images (PNG/JPG/GIF/WebP/ICO/SVG)
const previewModes = reactive<Record<string, 'preview' | 'split' | 'code'>>({})
const imageZoomMode = ref<'fit' | number>('fit')
const imageBg = ref<'checker' | 'dark' | 'light'>('checker')
const imageNaturalSize = ref<{ w: number; h: number } | null>(null)
const mdImageCache = reactive<Record<string, string>>({})

const isCurrentExternal = computed(() => isExternalFileKey(currentFile.value))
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
  }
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

function createEditor() {
  if (!editorMount.value) return
  if (cmView) {
    cmView.destroy()
    cmView = null
  }
  const state = EditorState.create({
    doc: editorText.value,
    extensions: [
      basicSetup,
      cmBaseTheme,
      fontCompartment.of(buildCodeFontTheme(ws.codeFontSize)),
      langCompartment.of(resolveLanguageExt(currentDisplayPath.value)),
      themeCompartment.of(ws.theme === 'dark' ? oneDark : []),
      cmChineseSearchExtension,
      editableCompartment.of(EditorView.editable.of(isEditableFile.value)),
      EditorView.updateListener.of((update) => {
        if (update.docChanged && !ignoreDocUpdate && tab.value && currentFile.value && !isCurrentExternal.value) {
          ws.updateDirtyBuffer(currentFile.value, update.state.doc.toString())
        }
      })
    ]
  })
  cmView = new EditorView({ state, parent: editorMount.value })
}

onMounted(() => {
  if (isCodeView.value && currentFile.value) {
    createEditor()
  }
  window.addEventListener('click', closeTabMenu)
  window.addEventListener('keydown', onTabMenuKeydown)
  window.addEventListener('resize', closeTabMenu)
})

onBeforeUnmount(() => {
  window.removeEventListener('click', closeTabMenu)
  window.removeEventListener('keydown', onTabMenuKeydown)
  window.removeEventListener('resize', closeTabMenu)
  cmView?.destroy()
  cmView = null
})

watch(
  () => [ws.activeRepoPath, isCodeView.value, currentFile.value, loadedMeta.value, showCodeEditor.value],
  () => {
    if (!isCodeView.value || !currentFile.value || !showCodeEditor.value) return
    if (!cmView && editorMount.value) {
      createEditor()
    } else if (cmView) {
      cmView.dispatch({
        effects: [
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
      cmView.requestMeasure()
    }
  },
  { flush: 'post' }
)

watch(
  () => editorText.value,
  (val) => {
    if (!cmView || !isCodeView.value) return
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
}

function onTabMenuKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && tabMenu.value) {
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
          <span class="truncate max-w-[160px]">{{ baseName(fp) }}</span>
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
            <span
              v-if="isDirty && !isCurrentExternal"
              class="px-2 py-0.5 rounded text-xs shrink-0"
              style="background: rgba(226,164,59,0.22); color: var(--gk-amber);"
            >
              已修改未保存
            </span>
          </div>

          <div class="flex items-center gap-2 shrink-0">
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
              v-if="!isCurrentExternal && hasGitChange"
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

      <!-- Diff Surface + Mini-map -->
      <div class="flex-1 flex min-h-0 overflow-hidden">
        <div
          class="flex-1 overflow-auto font-mono-code"
          style="font-size: var(--code-font); line-height: var(--code-line-height);"
        >
          <div
            v-if="tab.diffResult?.isBinary || tab.diffResult?.tooLarge"
            class="h-full flex items-center justify-center p-8 text-[13px]"
            style="color: var(--gk-muted);"
          >
            {{ tab.diffResult.isBinary ? '二进制文件差异不可直接文本对比' : '文件差异超过 2MB 限制，已跳过渲染' }}
          </div>
          <div
            v-else-if="!tab.diffResult || tab.diffResult.hunks.length === 0"
            class="h-full flex items-center justify-center p-8 text-[13px]"
            style="color: var(--gk-muted);"
          >
            该文件当前无差异内容
          </div>

          <template v-else-if="tab.diffStyle === 'inline'">
            <div v-for="(hunk, hi) in tab.diffResult.hunks" :key="hi" class="min-w-[520px]">
              <div
                class="px-3 py-1 border-y text-xs"
                style="background: rgba(76,139,245,0.1); color: var(--gk-blue); border-color: var(--gk-divider);"
              >
                {{ hunk.header }}
              </div>
              <div
                v-for="(line, li) in hunk.lines"
                :key="li"
                class="flex"
                :style="{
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
                <span class="flex-1 pr-4 whitespace-pre" style="color: var(--gk-text);">{{ line.content }}</span>
              </div>
            </div>
          </template>

          <template v-else>
            <div v-for="(hunk, hi) in tab.diffResult.hunks" :key="hi" class="min-w-[640px]">
              <div
                class="px-3 py-1 border-y text-xs"
                style="background: rgba(76,139,245,0.1); color: var(--gk-blue); border-color: var(--gk-divider);"
              >
                {{ hunk.header }}
              </div>
              <div
                v-for="(pair, pi) in buildSplitRows(hunk.lines)"
                :key="pi"
                class="grid grid-cols-2"
                style="border-bottom: 1px solid var(--gk-divider);"
              >
                <div
                  class="flex border-r"
                  :style="{
                    borderColor: 'var(--gk-border)',
                    background: pair.left?.type === 'del' ? 'var(--gk-diff-del)' : pair.left ? 'transparent' : 'var(--gk-left)'
                  }"
                >
                  <span class="w-10 shrink-0 text-right pr-2 select-none border-r" style="color: var(--gk-dim); border-color: var(--gk-divider);">
                    {{ pair.left?.oldLine || '' }}
                  </span>
                  <span class="flex-1 px-2 whitespace-pre overflow-hidden text-ellipsis" style="color: var(--gk-text);">
                    {{ pair.left?.content ?? '' }}
                  </span>
                </div>
                <div
                  class="flex"
                  :style="{
                    background: pair.right?.type === 'add' ? 'var(--gk-diff-add)' : pair.right ? 'transparent' : 'var(--gk-left)'
                  }"
                >
                  <span class="w-10 shrink-0 text-right pr-2 select-none border-r" style="color: var(--gk-dim); border-color: var(--gk-divider);">
                    {{ pair.right?.newLine || '' }}
                  </span>
                  <span class="flex-1 px-2 whitespace-pre overflow-hidden text-ellipsis" style="color: var(--gk-text);">
                    {{ pair.right?.content ?? '' }}
                  </span>
                </div>
              </div>
            </div>
          </template>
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
          type="button"
          class="w-full text-left px-3 py-1.5 hover:bg-[var(--gk-hover)] cursor-pointer"
          @click="copyTabPathFromMenu"
        >
          📋 复制相对路径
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
