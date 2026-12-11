<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { basicSetup } from 'codemirror'
import { Decoration, EditorView, type DecorationSet } from '@codemirror/view'
import { Compartment, EditorState, RangeSetBuilder, StateEffect, StateField } from '@codemirror/state'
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
import type { AIConflictSuggestion, ConflictFileDetail } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'
import { cmChineseSearchExtension } from '../utils/cmChineseSearch'

const emit = defineEmits<{
  (e: 'openAiSettings'): void
}>()
import { getFileIconSpec } from '../utils/fileIcons'
import { countUnresolvedMarkers } from '../utils/conflictParser'
import {
  acceptRegionSide,
  adjustRegionsForLineDelta,
  computeThreeWayModel,
  ignoreRegionSide,
  isRegionResolved,
  joinLinesWithMeta,
  type CenterPatch,
  type MergeRegion,
  type ThreeWayModel
} from '../utils/threeWayMerge'

const ws = useWorkspaceStore()
const tab = computed(() => ws.activeTab)
const snap = computed(() => ws.activeSnapshot)

const conflictFiles = computed(() => snap.value?.state.conflictFiles || [])
const repoMode = computed(() => snap.value?.state.mode || 'normal')
const isActiveConflictMode = computed(() => repoMode.value !== 'normal')

const modeTitle = computed(() => {
  if (repoMode.value === 'merging') return '合并冲突 (Merge)'
  if (repoMode.value === 'rebasing') return '变基冲突 (Rebase)'
  if (repoMode.value === 'cherry-picking') return '拣选冲突 (Cherry-Pick)'
  return '冲突解决器'
})

const continueLabel = computed(() => {
  if (repoMode.value === 'merging') return '继续完成合并'
  if (repoMode.value === 'rebasing') return '继续完成变基'
  if (repoMode.value === 'cherry-picking') return '继续完成拣选'
  return '继续完成操作'
})

const selectedFile = computed({
  get: () => tab.value?.activeConflictFile || '',
  set: (val: string) => {
    if (tab.value) tab.value.activeConflictFile = val || null
  }
})

const fileListCollapsed = ref(false)
const loading = ref(false)
const loadError = ref('')
const detail = ref<ConflictFileDetail | null>(null)
const model = ref<ThreeWayModel | null>(null)
const regions = ref<MergeRegion[]>([])
const resolvedHistory = ref<string[]>([])
const finishMessage = ref('')
const centerManualEdited = ref(false)
const centerTextSnapshot = ref('')
const activeRegionNavIdx = ref(0)
let loadSeq = 0

// AI Conflict Resolution Assistant (A3)
const aiResolvingConflict = ref(false)
const aiConflictError = ref('')
const aiConflictTargetId = ref<number | null>(null)
const aiConflictSuggestion = ref<AIConflictSuggestion | null>(null)

// Three CodeMirror 6 mounts & views
const leftMount = ref<HTMLElement | null>(null)
const centerMount = ref<HTMLElement | null>(null)
const rightMount = ref<HTMLElement | null>(null)
const leftBridgeEl = ref<HTMLElement | null>(null)
const rightBridgeEl = ref<HTMLElement | null>(null)

let leftView: EditorView | null = null
let centerView: EditorView | null = null
let rightView: EditorView | null = null

const leftLangComp = new Compartment()
const centerLangComp = new Compartment()
const rightLangComp = new Compartment()
const leftThemeComp = new Compartment()
const centerThemeComp = new Compartment()
const rightThemeComp = new Compartment()
const leftFontComp = new Compartment()
const centerFontComp = new Compartment()
const rightFontComp = new Compartment()

const codeLineHeightPx = computed(() => Math.round(ws.codeFontSize * 1.65))

function buildMergeCodeFontTheme(fontSize: number) {
  const lh = Math.round(fontSize * 1.65)
  return EditorView.theme({
    '&': { fontSize: `${fontSize}px` },
    '.cm-scroller': { lineHeight: `${lh}px` },
    '.cm-line': { lineHeight: `${lh}px` }
  })
}

let ignoreCenterEdit = false
let syncingScroll = false
let bridgeRafId = 0

// CodeMirror decoration state field shared by all 3 editors
const setMergeDecos = StateEffect.define<DecorationSet>()
const mergeDecoField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(decos, tr) {
    for (const eff of tr.effects) {
      if (eff.is(setMergeDecos)) return eff.value
    }
    return tr.docChanged ? decos.map(tr.changes) : decos
  },
  provide: (f) => EditorView.decorations.from(f)
})

const pendingNonConflictLeftCount = computed(
  () => regions.value.filter((r) => r.kind === 'ours_change' && r.leftState === 'pending').length
)
const pendingNonConflictRightCount = computed(
  () => regions.value.filter((r) => r.kind === 'theirs_change' && r.rightState === 'pending').length
)
const pendingNonConflictAllCount = computed(
  () => pendingNonConflictLeftCount.value + pendingNonConflictRightCount.value
)
const pendingConflictCount = computed(
  () => regions.value.filter((r) => r.kind === 'conflict' && !isRegionResolved(r)).length
)
const totalNonConflictCount = computed(
  () => regions.value.filter((r) => r.kind !== 'conflict').length
)
const totalConflictCount = computed(
  () => regions.value.filter((r) => r.kind === 'conflict').length
)
const unresolvedMarkerCount = computed(() => countUnresolvedMarkers(centerTextSnapshot.value))

interface BridgeGeometry {
  id: number
  kind: 'ours_change' | 'theirs_change' | 'conflict'
  path: string
  fill: string
  stroke: string
  btnTop: number
  showActions: boolean
  isPending: boolean
}

const leftBridges = ref<BridgeGeometry[]>([])
const rightBridges = ref<BridgeGeometry[]>([])

function resolveLanguageExt(fp: string) {
  const lower = fp.toLowerCase()
  if (lower.endsWith('.ts') || lower.endsWith('.mts')) return javascript({ typescript: true })
  if (lower.endsWith('.tsx')) return javascript({ typescript: true, jsx: true })
  if (lower.endsWith('.js') || lower.endsWith('.mjs') || lower.endsWith('.cjs')) return javascript()
  if (lower.endsWith('.jsx')) return javascript({ jsx: true })
  if (lower.endsWith('.vue')) return vue()
  if (lower.endsWith('.html') || lower.endsWith('.htm')) return html()
  if (lower.endsWith('.css') || lower.endsWith('.scss')) return css()
  if (lower.endsWith('.json')) return json()
  if (lower.endsWith('.go')) return go()
  if (lower.endsWith('.md') || lower.endsWith('.markdown')) return markdown()
  if (lower.endsWith('.yml') || lower.endsWith('.yaml')) return yaml()
  return []
}

const wsMergeEditorTheme = EditorView.theme({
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
    borderRight: '1px solid var(--gk-divider)',
    minWidth: '38px'
  },
  '.cm-line.ws-line-conflict': {
    backgroundColor: 'rgba(196, 77, 77, 0.25) !important'
  },
  '.cm-line.ws-line-change-left': {
    backgroundColor: 'rgba(66, 133, 244, 0.20) !important'
  },
  '.cm-line.ws-line-change-right': {
    backgroundColor: 'rgba(154, 102, 232, 0.20) !important'
  },
  '.cm-line.ws-line-resolved-ok': {
    backgroundColor: 'rgba(56, 161, 105, 0.11) !important'
  },
  '.cm-line.ws-line-resolved-dim': {
    backgroundColor: 'rgba(130, 140, 155, 0.06) !important'
  },
  '.cm-line.ws-insert-top-conflict': {
    boxShadow: 'inset 0 2px 0 0 #d96b6b'
  },
  '.cm-line.ws-insert-bottom-conflict': {
    boxShadow: 'inset 0 -2px 0 0 #d96b6b'
  },
  '.cm-line.ws-insert-top-change': {
    boxShadow: 'inset 0 2px 0 0 #589df6'
  },
  '.cm-line.ws-insert-bottom-change': {
    boxShadow: 'inset 0 -2px 0 0 #589df6'
  }
})

function buildSideDecorations(view: EditorView, side: 'left' | 'center' | 'right'): DecorationSet {
  const builder = new RangeSetBuilder<Decoration>()
  const doc = view.state.doc
  if (doc.lines === 0) return Decoration.none

  const lineClasses = new Map<number, string[]>()
  const addClass = (lineNo: number, cls: string) => {
    if (lineNo < 1 || lineNo > doc.lines) return
    const list = lineClasses.get(lineNo)
    if (list) list.push(cls)
    else lineClasses.set(lineNo, [cls])
  }

  for (const r of regions.value) {
    let start: number
    let end: number
    let cls = ''
    let insertClsPrefix = ''

    if (side === 'left') {
      if (r.kind === 'theirs_change') continue
      start = r.oursStart
      end = r.oursEnd
      if (r.leftState === 'pending') {
        cls = r.kind === 'conflict' ? 'ws-line-conflict' : 'ws-line-change-left'
        insertClsPrefix = r.kind === 'conflict' ? 'conflict' : 'change'
      } else if (r.leftState === 'accepted') {
        cls = 'ws-line-resolved-ok'
      } else {
        cls = 'ws-line-resolved-dim'
      }
    } else if (side === 'right') {
      if (r.kind === 'ours_change') continue
      start = r.theirsStart
      end = r.theirsEnd
      if (r.rightState === 'pending') {
        cls = r.kind === 'conflict' ? 'ws-line-conflict' : 'ws-line-change-right'
        insertClsPrefix = r.kind === 'conflict' ? 'conflict' : 'change'
      } else if (r.rightState === 'accepted') {
        cls = 'ws-line-resolved-ok'
      } else {
        cls = 'ws-line-resolved-dim'
      }
    } else {
      start = r.centerStart
      end = r.centerEnd
      const resolved = isRegionResolved(r)
      if (!resolved) {
        cls =
          r.kind === 'conflict'
            ? 'ws-line-conflict'
            : r.kind === 'ours_change'
              ? 'ws-line-change-left'
              : 'ws-line-change-right'
        insertClsPrefix = r.kind === 'conflict' ? 'conflict' : 'change'
      } else if (r.appliedSides.length > 0) {
        cls = 'ws-line-resolved-ok'
      } else {
        cls = 'ws-line-resolved-dim'
      }
    }

    if (end > start) {
      for (let ln = start + 1; ln <= Math.min(end, doc.lines); ln++) {
        addClass(ln, cls)
      }
    } else if (insertClsPrefix) {
      // Zero-line insertion point (e.g. Base had no line at insertion point): draw crisp hairline
      if (start + 1 <= doc.lines) {
        addClass(start + 1, `ws-insert-top-${insertClsPrefix}`)
      } else if (doc.lines >= 1) {
        addClass(doc.lines, `ws-insert-bottom-${insertClsPrefix}`)
      }
    }
  }

  const sortedLineNos = Array.from(lineClasses.keys()).sort((a, b) => a - b)
  for (const lineNo of sortedLineNos) {
    const line = doc.line(lineNo)
    const classes = lineClasses.get(lineNo)!.join(' ')
    builder.add(line.from, line.from, Decoration.line({ class: classes }))
  }
  return builder.finish()
}

function refreshAllDecorations() {
  if (leftView) {
    leftView.dispatch({ effects: setMergeDecos.of(buildSideDecorations(leftView, 'left')) })
  }
  if (centerView) {
    centerView.dispatch({ effects: setMergeDecos.of(buildSideDecorations(centerView, 'center')) })
  }
  if (rightView) {
    rightView.dispatch({ effects: setMergeDecos.of(buildSideDecorations(rightView, 'right')) })
  }
  scheduleBridgeGeometryUpdate()
}

function getLineSpanPixels(
  view: EditorView,
  startIdx: number,
  endIdx: number,
  containerTop: number
): { top: number; bottom: number } {
  const doc = view.state.doc
  if (doc.lines === 0) return { top: 0, bottom: 2 }

  if (endIdx > startIdx) {
    const firstLine = doc.line(Math.min(Math.max(1, startIdx + 1), doc.lines))
    const lastLine = doc.line(Math.min(Math.max(1, endIdx), doc.lines))
    const b1 = view.lineBlockAt(firstLine.from)
    const b2 = view.lineBlockAt(lastLine.from)
    return {
      top: view.documentTop + b1.top - containerTop,
      bottom: view.documentTop + b2.bottom - containerTop
    }
  }

  // Zero-height insertion line
  if (startIdx + 1 <= doc.lines) {
    const ln = doc.line(Math.max(1, startIdx + 1))
    const b = view.lineBlockAt(ln.from)
    const y = view.documentTop + b.top - containerTop
    return { top: y, bottom: y + 2 }
  }
  const last = doc.line(doc.lines)
  const b = view.lineBlockAt(last.from)
  const y = view.documentTop + b.bottom - containerTop
  return { top: y - 2, bottom: y }
}

function computeBridgeGeometry() {
  if (!leftView || !centerView || !rightView || !leftBridgeEl.value || !rightBridgeEl.value) {
    leftBridges.value = []
    rightBridges.value = []
    return
  }

  const lRect = leftBridgeEl.value.getBoundingClientRect()
  const rRect = rightBridgeEl.value.getBoundingClientRect()
  const wL = lRect.width || 48
  const wR = rRect.width || 48
  const c1L = wL * 0.45
  const c2L = wL * 0.55
  const c1R = wR * 0.45
  const c2R = wR * 0.55

  const nextLeft: BridgeGeometry[] = []
  const nextRight: BridgeGeometry[] = []

  for (const r of regions.value) {
    // Left <-> Center bridge
    if (r.kind !== 'theirs_change') {
      const a = getLineSpanPixels(leftView, r.oursStart, r.oursEnd, lRect.top)
      const b = getLineSpanPixels(centerView, r.centerStart, r.centerEnd, lRect.top)
      const isPending = r.leftState === 'pending'
      const isConflict = r.kind === 'conflict'

      const fill = !isPending
        ? r.leftState === 'accepted'
          ? 'rgba(56, 161, 105, 0.12)'
          : 'rgba(130, 140, 155, 0.07)'
        : isConflict
          ? 'rgba(196, 77, 77, 0.28)'
          : 'rgba(66, 133, 244, 0.24)'
      const stroke = !isPending
        ? 'rgba(130, 140, 155, 0.16)'
        : isConflict
          ? 'rgba(220, 100, 100, 0.6)'
          : 'rgba(96, 165, 250, 0.55)'

      const path = `M 0,${a.top} C ${c1L},${a.top} ${c2L},${b.top} ${wL},${b.top} L ${wL},${b.bottom} C ${c2L},${b.bottom} ${c1L},${a.bottom} 0,${a.bottom} Z`
      nextLeft.push({
        id: r.id,
        kind: r.kind,
        path,
        fill,
        stroke,
        btnTop: Math.max(-24, a.top - 1),
        showActions: isPending && a.bottom > -24 && a.top < lRect.height + 24,
        isPending
      })
    }

    // Center <-> Right bridge
    if (r.kind !== 'ours_change') {
      const a = getLineSpanPixels(centerView, r.centerStart, r.centerEnd, rRect.top)
      const b = getLineSpanPixels(rightView, r.theirsStart, r.theirsEnd, rRect.top)
      const isPending = r.rightState === 'pending'
      const isConflict = r.kind === 'conflict'

      const fill = !isPending
        ? r.rightState === 'accepted'
          ? 'rgba(56, 161, 105, 0.12)'
          : 'rgba(130, 140, 155, 0.07)'
        : isConflict
          ? 'rgba(196, 77, 77, 0.28)'
          : 'rgba(154, 102, 232, 0.24)'
      const stroke = !isPending
        ? 'rgba(130, 140, 155, 0.16)'
        : isConflict
          ? 'rgba(220, 100, 100, 0.6)'
          : 'rgba(182, 138, 250, 0.55)'

      const path = `M 0,${a.top} C ${c1R},${a.top} ${c2R},${b.top} ${wR},${b.top} L ${wR},${b.bottom} C ${c2R},${b.bottom} ${c1R},${a.bottom} 0,${a.bottom} Z`
      nextRight.push({
        id: r.id,
        kind: r.kind,
        path,
        fill,
        stroke,
        btnTop: Math.max(-24, b.top - 1),
        showActions: isPending && b.bottom > -24 && b.top < rRect.height + 24,
        isPending
      })
    }
  }

  leftBridges.value = nextLeft
  rightBridges.value = nextRight
}

function scheduleBridgeGeometryUpdate() {
  if (bridgeRafId) cancelAnimationFrame(bridgeRafId)
  bridgeRafId = requestAnimationFrame(() => {
    bridgeRafId = 0
    computeBridgeGeometry()
  })
}

function syncScrollFrom(source: 'left' | 'center' | 'right') {
  if (syncingScroll) return
  const src = source === 'left' ? leftView : source === 'center' ? centerView : rightView
  if (!src) return
  const top = src.scrollDOM.scrollTop
  syncingScroll = true
  if (source !== 'left' && leftView) leftView.scrollDOM.scrollTop = top
  if (source !== 'center' && centerView) centerView.scrollDOM.scrollTop = top
  if (source !== 'right' && rightView) rightView.scrollDOM.scrollTop = top
  computeBridgeGeometry()
  requestAnimationFrame(() => {
    syncingScroll = false
  })
}

function destroyEditors() {
  if (leftView) {
    leftView.destroy()
    leftView = null
  }
  if (centerView) {
    centerView.destroy()
    centerView = null
  }
  if (rightView) {
    rightView.destroy()
    rightView = null
  }
  leftBridges.value = []
  rightBridges.value = []
}

function mountThreeEditors() {
  destroyEditors()
  if (!model.value || !leftMount.value || !centerMount.value || !rightMount.value) return

  const langExt = resolveLanguageExt(selectedFile.value)
  const themeExt = ws.theme === 'dark' ? oneDark : []
  const fontExt = buildMergeCodeFontTheme(ws.codeFontSize)

  const leftDoc = model.value.oursLines.join('\n')
  const centerDoc = model.value.initialCenterLines.join('\n')
  const rightDoc = model.value.theirsLines.join('\n')
  centerTextSnapshot.value = centerDoc

  leftView = new EditorView({
    state: EditorState.create({
      doc: leftDoc,
      extensions: [
        basicSetup,
        wsMergeEditorTheme,
        mergeDecoField,
        leftLangComp.of(langExt),
        leftThemeComp.of(themeExt),
        cmChineseSearchExtension,
        leftFontComp.of(fontExt),
        EditorView.editable.of(false),
        EditorState.readOnly.of(true)
      ]
    }),
    parent: leftMount.value
  })

  centerView = new EditorView({
    state: EditorState.create({
      doc: centerDoc,
      extensions: [
        basicSetup,
        wsMergeEditorTheme,
        mergeDecoField,
        centerLangComp.of(langExt),
        centerThemeComp.of(themeExt),
        cmChineseSearchExtension,
        centerFontComp.of(fontExt),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            centerTextSnapshot.value = update.state.doc.toString()
            if (!ignoreCenterEdit) {
              centerManualEdited.value = true
              update.changes.iterChanges((fromA, toA, fromB, toB) => {
                const startLineA = update.startState.doc.lineAt(fromA).number - 1
                const endLineA = update.startState.doc.lineAt(toA).number
                const endLineB = update.state.doc.lineAt(toB).number
                const startLineB = update.state.doc.lineAt(fromB).number - 1
                const oldSpan = endLineA - startLineA
                const newSpan = endLineB - startLineB
                adjustRegionsForLineDelta(regions.value, startLineA, startLineA + oldSpan, startLineA + newSpan)
              })
              refreshAllDecorations()
            }
          } else if (update.geometryChanged) {
            scheduleBridgeGeometryUpdate()
          }
        })
      ]
    }),
    parent: centerMount.value
  })

  rightView = new EditorView({
    state: EditorState.create({
      doc: rightDoc,
      extensions: [
        basicSetup,
        wsMergeEditorTheme,
        mergeDecoField,
        rightLangComp.of(langExt),
        rightThemeComp.of(themeExt),
        cmChineseSearchExtension,
        rightFontComp.of(fontExt),
        EditorView.editable.of(false),
        EditorState.readOnly.of(true)
      ]
    }),
    parent: rightMount.value
  })

  leftView.scrollDOM.addEventListener('scroll', () => syncScrollFrom('left'), { passive: true })
  centerView.scrollDOM.addEventListener('scroll', () => syncScrollFrom('center'), { passive: true })
  rightView.scrollDOM.addEventListener('scroll', () => syncScrollFrom('right'), { passive: true })

  refreshAllDecorations()

  // Auto-scroll to the first conflict (or first change) like WebStorm!
  nextTick(() => {
    const firstConflictIdx = regions.value.findIndex((r) => r.kind === 'conflict')
    const targetIdx = firstConflictIdx >= 0 ? firstConflictIdx : regions.value.length > 0 ? 0 : -1
    if (targetIdx >= 0) {
      activeRegionNavIdx.value = targetIdx
      scrollToRegion(regions.value[targetIdx])
    } else {
      scheduleBridgeGeometryUpdate()
    }
  })
}

function dispatchCenterPatch(patch: CenterPatch) {
  if (!centerView) return
  const doc = centerView.state.doc
  let changes: { from: number; to: number; insert: string }

  if (doc.length === 0) {
    changes = { from: 0, to: 0, insert: patch.insertLines.join('\n') }
  } else if (patch.fromLine < patch.toLine) {
    const firstLine = doc.line(Math.min(Math.max(1, patch.fromLine + 1), doc.lines))
    const lastLine = doc.line(Math.min(Math.max(1, patch.toLine), doc.lines))
    if (patch.insertLines.length > 0) {
      changes = { from: firstLine.from, to: lastLine.to, insert: patch.insertLines.join('\n') }
    } else if (lastLine.to < doc.length) {
      changes = { from: firstLine.from, to: lastLine.to + 1, insert: '' }
    } else if (firstLine.from > 0) {
      changes = { from: firstLine.from - 1, to: lastLine.to, insert: '' }
    } else {
      changes = { from: 0, to: doc.length, insert: '' }
    }
  } else {
    if (patch.insertLines.length === 0) return
    if (patch.fromLine < doc.lines) {
      const anchor = doc.line(Math.max(1, patch.fromLine + 1))
      changes = { from: anchor.from, to: anchor.from, insert: patch.insertLines.join('\n') + '\n' }
    } else {
      changes = {
        from: doc.length,
        to: doc.length,
        insert: (doc.length > 0 ? '\n' : '') + patch.insertLines.join('\n')
      }
    }
  }

  ignoreCenterEdit = true
  centerView.dispatch({ changes })
  ignoreCenterEdit = false
}

function handleAccept(regionId: number, side: 'left' | 'right') {
  const patch = acceptRegionSide(regions.value, regionId, side)
  if (!patch) return
  dispatchCenterPatch(patch)
  refreshAllDecorations()
}

function handleIgnore(regionId: number, side: 'left' | 'right') {
  if (!ignoreRegionSide(regions.value, regionId, side)) return
  refreshAllDecorations()
}

function applyNonConflicting(scope: 'left' | 'right' | 'all') {
  // Snapshot matching ids first so mutations don't disturb iteration
  const targets = regions.value.filter((r) => {
    if (scope === 'left') return r.kind === 'ours_change' && r.leftState === 'pending'
    if (scope === 'right') return r.kind === 'theirs_change' && r.rightState === 'pending'
    return (
      (r.kind === 'ours_change' && r.leftState === 'pending') ||
      (r.kind === 'theirs_change' && r.rightState === 'pending')
    )
  })
  for (const r of targets) {
    const side = r.kind === 'ours_change' ? 'left' : 'right'
    const patch = acceptRegionSide(regions.value, r.id, side)
    if (patch) dispatchCenterPatch(patch)
  }
  refreshAllDecorations()
}

function scrollToRegion(r: MergeRegion) {
  if (!leftView || !centerView || !rightView) return
  const cLine = Math.min(Math.max(1, r.centerStart + 1), centerView.state.doc.lines)
  const lLine = Math.min(Math.max(1, r.oursStart + 1), leftView.state.doc.lines)
  const rLine = Math.min(Math.max(1, r.theirsStart + 1), rightView.state.doc.lines)

  syncingScroll = true
  leftView.dispatch({ effects: EditorView.scrollIntoView(leftView.state.doc.line(lLine).from, { y: 'center' }) })
  centerView.dispatch({ effects: EditorView.scrollIntoView(centerView.state.doc.line(cLine).from, { y: 'center' }) })
  rightView.dispatch({ effects: EditorView.scrollIntoView(rightView.state.doc.line(rLine).from, { y: 'center' }) })
  requestAnimationFrame(() => {
    syncingScroll = false
    computeBridgeGeometry()
  })
}

function jumpRegion(delta: number) {
  const unresolved = regions.value.filter((r) => !isRegionResolved(r))
  const pool = unresolved.length > 0 ? unresolved : regions.value
  if (pool.length === 0) return
  activeRegionNavIdx.value = (activeRegionNavIdx.value + delta + pool.length) % pool.length
  scrollToRegion(pool[activeRegionNavIdx.value])
}

function resetMergeState() {
  if (!detail.value) return
  aiConflictSuggestion.value = null
  aiConflictError.value = ''
  aiConflictTargetId.value = null
  const m = computeThreeWayModel(
    detail.value.baseContent,
    detail.value.oursContent,
    detail.value.theirsContent,
    detail.value.workContent
  )
  model.value = m
  regions.value = m.regions
  centerManualEdited.value = false
  mountThreeEditors()
}

async function handleAIConflictSuggest() {
  if (!detail.value || !model.value || aiResolvingConflict.value) return
  if (!ws.isAIConfigured) {
    ws.showNotice({ type: 'warning', message: '请先在设置页配置 AI API Key 后再使用 AI 冲突合并建议' })
    emit('openAiSettings')
    return
  }

  const pendingConflicts = regions.value.filter((r) => r.kind === 'conflict' && !isRegionResolved(r))
  const target = pendingConflicts[0] || regions.value.find((r) => r.kind === 'conflict')
  if (!target) {
    ws.showNotice({ type: 'info', message: '当前文件没有待处理的冲突块' })
    return
  }

  scrollToRegion(target)
  aiResolvingConflict.value = true
  aiConflictError.value = ''
  aiConflictSuggestion.value = null
  aiConflictTargetId.value = target.id

  const ctxStart = Math.max(0, target.oursStart - 5)
  const ctxEnd = Math.min(model.value.oursLines.length, target.oursEnd + 5)
  const contextHint = model.value.oursLines.slice(ctxStart, ctxEnd).join('\n')

  try {
    aiConflictSuggestion.value = await api.aiSuggestConflictResolution(
      { ...ws.aiConfig },
      {
        filePath: detail.value.path,
        oursLabel: detail.value.oursLabel,
        theirsLabel: detail.value.theirsLabel,
        baseCode: target.baseLines.join('\n'),
        oursCode: target.oursLines.join('\n'),
        theirsCode: target.theirsLines.join('\n'),
        contextHint
      }
    )
  } catch (err) {
    aiConflictError.value = err instanceof Error ? err.message : String(err)
  } finally {
    aiResolvingConflict.value = false
  }
}

function applyAIConflictSuggestion() {
  if (!aiConflictSuggestion.value || aiConflictTargetId.value === null) return
  const idx = regions.value.findIndex((r) => r.id === aiConflictTargetId.value)
  if (idx < 0) return
  const r = regions.value[idx]
  const rawCode = aiConflictSuggestion.value.resolvedCode.replace(/\r\n/g, '\n')
  const insertLines = rawCode === '' ? [] : rawCode.split('\n')

  const patch: CenterPatch = {
    fromLine: r.centerStart,
    toLine: r.centerEnd,
    insertLines
  }
  const lineDelta = insertLines.length - (r.centerEnd - r.centerStart)
  dispatchCenterPatch(patch)

  r.centerEnd = r.centerStart + insertLines.length
  r.leftState = 'accepted'
  r.rightState = 'accepted'
  r.appliedSides = ['left', 'right']

  if (lineDelta !== 0) {
    for (let i = idx + 1; i < regions.value.length; i++) {
      regions.value[i].centerStart += lineDelta
      regions.value[i].centerEnd += lineDelta
    }
  }

  aiConflictSuggestion.value = null
  aiConflictTargetId.value = null
  refreshAllDecorations()
  ws.showNotice({ type: 'success', message: '已将 AI 建议代码写入中间结果栏，请审阅后点击应用更改' })
}

async function loadSelectedConflict(filePath: string) {
  const repoPath = ws.activeRepoPath
  if (!repoPath || !filePath) {
    detail.value = null
    model.value = null
    regions.value = []
    destroyEditors()
    return
  }
  const seq = ++loadSeq
  loading.value = true
  loadError.value = ''
  centerManualEdited.value = false
  activeRegionNavIdx.value = 0
  try {
    const res = await api.getConflictDetail(repoPath, filePath)
    if (seq !== loadSeq) return
    detail.value = res
    if (res.kind === 'content' && !res.isBinary && !res.tooLarge) {
      const m = computeThreeWayModel(res.baseContent, res.oursContent, res.theirsContent, res.workContent)
      model.value = m
      regions.value = m.regions
    } else {
      model.value = null
      regions.value = []
      destroyEditors()
    }
  } catch (err) {
    if (seq !== loadSeq) return
    loadError.value = err instanceof Error ? err.message : String(err)
    detail.value = null
    model.value = null
    regions.value = []
    destroyEditors()
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

watch(
  () => [ws.activeRepoPath, conflictFiles.value.join('\0')],
  () => {
    const files = conflictFiles.value
    if (files.length === 0) {
      selectedFile.value = ''
      detail.value = null
      model.value = null
      regions.value = []
      destroyEditors()
      if (snap.value?.state.pendingMessage && !finishMessage.value) {
        finishMessage.value = snap.value.state.pendingMessage
      }
      return
    }
    if (!selectedFile.value || !files.includes(selectedFile.value)) {
      selectedFile.value = files[0]
    }
  },
  { immediate: true }
)

watch(
  () => [ws.activeRepoPath, selectedFile.value],
  ([, fp]) => {
    if (fp) {
      void loadSelectedConflict(fp)
    }
  },
  { immediate: true }
)

watch(
  () => [model.value, leftMount.value, centerMount.value, rightMount.value],
  () => {
    if (model.value && leftMount.value && centerMount.value && rightMount.value) {
      mountThreeEditors()
    }
  },
  { flush: 'post' }
)

watch(
  () => ws.theme,
  (theme) => {
    const ext = theme === 'dark' ? oneDark : []
    leftView?.dispatch({ effects: leftThemeComp.reconfigure(ext) })
    centerView?.dispatch({ effects: centerThemeComp.reconfigure(ext) })
    rightView?.dispatch({ effects: rightThemeComp.reconfigure(ext) })
  }
)

watch(
  () => ws.codeFontSize,
  (size) => {
    const ext = buildMergeCodeFontTheme(size)
    leftView?.dispatch({ effects: leftFontComp.reconfigure(ext) })
    centerView?.dispatch({ effects: centerFontComp.reconfigure(ext) })
    rightView?.dispatch({ effects: rightFontComp.reconfigure(ext) })
    nextTick(() => scheduleBridgeGeometryUpdate())
  }
)

watch(
  () => fileListCollapsed.value,
  () => {
    nextTick(() => scheduleBridgeGeometryUpdate())
  }
)

watch(
  () => ws.activeRepoPath,
  () => {
    resolvedHistory.value = []
    finishMessage.value = snap.value?.state.pendingMessage || ''
  }
)

function onWindowResize() {
  scheduleBridgeGeometryUpdate()
}

onMounted(() => {
  if (snap.value?.state.pendingMessage) {
    finishMessage.value = snap.value.state.pendingMessage
  }
  window.addEventListener('resize', onWindowResize)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', onWindowResize)
  if (bridgeRafId) cancelAnimationFrame(bridgeRafId)
  destroyEditors()
})

function invalidateFileCache(fp: string) {
  if (!tab.value) return
  delete tab.value.loadedFiles[fp]
  delete tab.value.dirtyFiles[fp]
}

function recordResolved(fp: string) {
  if (!resolvedHistory.value.includes(fp)) {
    resolvedHistory.value.push(fp)
  }
}

async function handleApplyChanges() {
  const fp = selectedFile.value
  if (!fp || !centerView || !model.value) return
  if (unresolvedMarkerCount.value > 0) return

  const rawLines = centerView.state.doc.toString().split('\n')
  const finalContent = joinLinesWithMeta(rawLines, model.value.eol, model.value.hasTrailingNewline)
  const res = await ws.runGitOp((repo) => api.saveResolvedConflict(repo, fp, finalContent), {
    onAfterSuccess: () => {
      invalidateFileCache(fp)
      recordResolved(fp)
    }
  })
  if (res?.success && conflictFiles.value.length > 0) {
    selectedFile.value = conflictFiles.value[0]
  }
}

async function handleResolveSide(side: 'ours' | 'theirs' | 'delete') {
  const fp = selectedFile.value
  if (!fp) return
  const res = await ws.runGitOp((repo) => api.resolveConflictWithSide(repo, fp, side), {
    onAfterSuccess: () => {
      invalidateFileCache(fp)
      recordResolved(fp)
    }
  })
  if (res?.success && conflictFiles.value.length > 0) {
    selectedFile.value = conflictFiles.value[0]
  }
}

async function handleContinue() {
  const msg = finishMessage.value.trim() || snap.value?.state.pendingMessage || ''
  const res = await ws.runGitOp((repo) => api.continueOperation(repo, msg), {
    onAfterSuccess: () => {
      ws.setCommitDraft('', '', false)
      resolvedHistory.value = []
      finishMessage.value = ''
    }
  })
  if (res?.success) {
    ws.setActiveView('git')
  }
}

async function handleAbort() {
  const res = await ws.runGitOp((repo) => api.abortOperation(repo), {
    onAfterSuccess: () => {
      ws.closeOpenedFile()
      resolvedHistory.value = []
      finishMessage.value = ''
    }
  })
  if (res?.success) {
    ws.setActiveView('git')
  }
}

function fileDirName(fp: string): string {
  const idx = fp.lastIndexOf('/')
  return idx >= 0 ? fp.slice(0, idx) : ''
}

function fileBaseName(fp: string): string {
  const idx = fp.lastIndexOf('/')
  return idx >= 0 ? fp.slice(idx + 1) : fp
}
</script>

<template>
  <section class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden" style="background: var(--gk-canvas);">
    <!-- Top WebStorm-Style Merge Toolbar -->
    <header
      class="px-3.5 py-2 border-b flex flex-wrap items-center justify-between gap-2.5 shrink-0 select-none"
      style="background: var(--gk-toolbar); border-color: var(--gk-border); font-size: var(--ui-font-sm);"
    >
      <!-- Left controls -->
      <div class="flex flex-wrap items-center gap-2 min-w-0">
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 flex items-center gap-1 font-medium"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          :title="fileListCollapsed ? '展开左侧冲突文件列表' : '收起左侧冲突文件列表'"
          @click="fileListCollapsed = !fileListCollapsed"
        >
          <span>{{ fileListCollapsed ? '› 文件列表' : '‹ 收起文件' }}</span>
          <span
            v-if="fileListCollapsed && conflictFiles.length > 0"
            class="font-mono-code px-1.5 rounded"
            style="background: rgba(229,83,75,0.28); color: #ffb4ae; font-size: var(--ui-font-xs);"
          >
            {{ conflictFiles.length }}
          </span>
        </button>

        <span
          class="px-2.5 py-1 rounded font-semibold shrink-0"
          :style="{
            background: conflictFiles.length > 0 ? 'rgba(229, 83, 75, 0.2)' : 'rgba(56, 161, 105, 0.2)',
            color: conflictFiles.length > 0 ? '#ff9b95' : '#68d391'
          }"
        >
          {{ modeTitle }}
        </span>

        <template v-if="detail && detail.kind === 'content' && model">
          <span class="mx-0.5" style="color: var(--gk-border);">|</span>

          <!-- Jump Prev / Next Conflict or Change -->
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35 font-semibold"
            style="border: 1px solid var(--gk-border); color: var(--gk-text);"
            :disabled="regions.length === 0"
            title="跳到上一处更改或冲突"
            @click="jumpRegion(-1)"
          >
            ↑
          </button>
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35 font-semibold"
            style="border: 1px solid var(--gk-border); color: var(--gk-text);"
            :disabled="regions.length === 0"
            title="跳到下一处更改或冲突"
            @click="jumpRegion(1)"
          >
            ↓
          </button>

          <span class="mx-0.5" style="color: var(--gk-border);">|</span>

          <!-- Apply Non-Conflicting Changes (exact WebStorm toolbar!) -->
          <span class="hidden lg:inline" style="color: var(--gk-muted);">应用不冲突的更改：</span>
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35 font-medium"
            style="border: 1px solid var(--gk-border); color: #8ab4ff;"
            :disabled="pendingNonConflictLeftCount === 0"
            title="应用左侧所有无冲突更改到中间结果"
            @click="applyNonConflicting('left')"
          >
            » 左侧
          </button>
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35 font-medium"
            style="border: 1px solid var(--gk-border); color: var(--gk-text);"
            :disabled="pendingNonConflictAllCount === 0"
            title="应用左右两侧所有无冲突更改到中间结果"
            @click="applyNonConflicting('all')"
          >
            »« 所有
          </button>
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35 font-medium"
            style="border: 1px solid var(--gk-border); color: #d29bff;"
            :disabled="pendingNonConflictRightCount === 0"
            title="应用右侧所有无冲突更改到中间结果"
            @click="applyNonConflicting('right')"
          >
            « 右侧
          </button>

          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            title="重置中间结果与所有区块选择"
            @click="resetMergeState"
          >
            ↩ 重置
          </button>

          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer font-medium disabled:opacity-45"
            style="border: 1px solid rgba(177,92,230,0.55); color: #d6a8ff; background: rgba(177,92,230,0.14);"
            :disabled="aiResolvingConflict || pendingConflictCount === 0"
            title="让 AI 分析当前冲突块的 Base/Ours/Theirs 并给出合并建议代码"
            @click="handleAIConflictSuggest"
          >
            {{ aiResolvingConflict ? '✨ 分析冲突中...' : '✨ AI 建议合并' }}
          </button>
        </template>
      </div>

      <!-- Right status & repo conflict session actions -->
      <div class="flex items-center gap-2.5 shrink-0">
        <span
          v-if="detail && detail.kind === 'content' && model"
          class="font-medium"
          :style="{ color: pendingConflictCount > 0 ? '#ff9b95' : '#68d391' }"
        >
          <template v-if="pendingConflictCount > 0">
            {{ totalNonConflictCount }} 个更改，{{ pendingConflictCount }}/{{ totalConflictCount }} 个冲突待处理
          </template>
          <template v-else>
            ✓ {{ totalNonConflictCount }} 个更改，0 个未解决冲突
          </template>
        </span>

        <button
          v-if="isActiveConflictMode && conflictFiles.length === 0"
          type="button"
          class="px-3 py-1 rounded font-semibold cursor-pointer disabled:opacity-40"
          style="background: var(--gk-green-btn-active); color: #fff;"
          :disabled="ws.busyOp"
          @click="handleContinue"
        >
          {{ continueLabel }}
        </button>

        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer font-medium"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          @click="ws.setActiveView('git')"
        >
          返回图谱
        </button>
      </div>
    </header>

    <!-- Main Content: Collapsible Left Conflict File Sidebar + Right WebStorm 3-Way Editor -->
    <div class="flex-1 flex min-h-0 overflow-hidden">
      <!-- Collapsed File Rail -->
      <aside
        v-if="fileListCollapsed"
        class="w-10 shrink-0 border-r flex flex-col items-center py-2.5 gap-3 select-none"
        style="background: var(--gk-left); border-color: var(--gk-border);"
      >
        <button
          type="button"
          class="w-6 h-6 rounded-full flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer text-sm"
          style="border: 1px solid var(--gk-border); color: var(--gk-text);"
          title="展开冲突文件列表"
          @click="fileListCollapsed = false"
        >
          ›
        </button>
        <button
          type="button"
          class="flex flex-col items-center gap-0.5 px-1 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          title="查看冲突文件列表"
          @click="fileListCollapsed = false"
        >
          <span class="text-xs font-bold" style="color: var(--gk-red);">!</span>
          <span class="font-mono-code text-xs" style="color: var(--gk-text);">{{ conflictFiles.length }}</span>
        </button>
      </aside>

      <!-- Expanded File Sidebar -->
      <aside
        v-else
        class="w-56 shrink-0 border-r flex flex-col min-h-0 overflow-hidden"
        style="background: var(--gk-left); border-color: var(--gk-border);"
      >
        <div
          class="px-3 py-2 border-b font-semibold flex items-center justify-between shrink-0"
          style="border-color: var(--gk-divider); color: var(--gk-muted); font-size: var(--ui-font-sm);"
        >
          <div class="flex items-center gap-1.5">
            <span>冲突文件</span>
            <span class="font-mono-code" style="color: var(--gk-red);">{{ conflictFiles.length }}</span>
          </div>
          <button
            type="button"
            class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer text-base"
            style="color: var(--gk-muted);"
            title="收起冲突文件列表"
            @click="fileListCollapsed = true"
          >
            ‹
          </button>
        </div>

        <div class="flex-1 overflow-y-auto py-1">
          <div
            v-if="conflictFiles.length === 0"
            class="px-3 py-4 text-xs text-center"
            style="color: var(--gk-dim);"
          >
            {{ isActiveConflictMode ? '已无未解决冲突文件' : '当前仓库无冲突' }}
          </div>

          <button
            v-for="fp in conflictFiles"
            :key="fp"
            type="button"
            class="w-full px-3 py-2 flex items-center gap-2 text-left hover:bg-[var(--gk-hover)] cursor-pointer border-l-2"
            :style="{
              background: selectedFile === fp ? 'var(--gk-select)' : 'transparent',
              borderLeftColor: selectedFile === fp ? 'var(--gk-blue)' : 'transparent'
            }"
            @click="selectedFile = fp"
          >
            <span
              class="font-mono-code text-[11px] font-bold w-4 text-center shrink-0"
              :style="{ color: getFileIconSpec(fileBaseName(fp)).color }"
            >
              {{ getFileIconSpec(fileBaseName(fp)).badge }}
            </span>
            <div class="min-w-0 flex-1">
              <div class="font-mono-code text-[13px] truncate" style="color: var(--gk-text);">
                {{ fileBaseName(fp) }}
              </div>
              <div v-if="fileDirName(fp)" class="font-mono-code text-[11px] truncate" style="color: var(--gk-dim);">
                {{ fileDirName(fp) }}
              </div>
            </div>
            <span class="font-mono-code text-xs font-bold shrink-0" style="color: var(--gk-red);">!</span>
          </button>

          <template v-if="resolvedHistory.length > 0">
            <div
              class="mt-3 px-3 py-1.5 border-t text-xs font-semibold flex items-center justify-between"
              style="border-color: var(--gk-divider); color: var(--gk-muted);"
            >
              <span>本次已解决</span>
              <span class="font-mono-code" style="color: #68d391;">{{ resolvedHistory.length }}</span>
            </div>
            <div
              v-for="rf in resolvedHistory"
              :key="'done:' + rf"
              class="px-3 py-1.5 flex items-center gap-2 text-xs opacity-75"
            >
              <span style="color: #68d391;">✓</span>
              <span class="font-mono-code truncate" style="color: var(--gk-muted);" :title="rf">{{ rf }}</span>
            </div>
          </template>
        </div>
      </aside>

      <!-- Right Workspace Area -->
      <main class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden">
        <!-- All Conflicts Resolved / Empty State -->
        <div v-if="!selectedFile" class="flex-1 flex flex-col items-center justify-center p-6">
          <div
            class="w-full max-w-lg rounded-xl border p-6 space-y-4 shadow-lg"
            style="background: var(--gk-right); border-color: var(--gk-border);"
          >
            <template v-if="isActiveConflictMode && conflictFiles.length === 0">
              <div class="flex items-center gap-2.5 text-base font-semibold" style="color: #68d391;">
                <span>✓</span>
                <span>所有冲突文件均已标记解决！</span>
              </div>
              <p class="text-[13.5px]" style="color: var(--gk-muted);">
                现在可以继续完成本次{{ repoMode === 'merging' ? '合并提交' : repoMode === 'rebasing' ? '变基 (Rebase)' : '拣选提交' }}，返回提交图谱。
              </p>
              <div v-if="repoMode === 'merging'" class="space-y-1.5">
                <label class="text-xs font-medium" style="color: var(--gk-muted);">合并提交说明（可留空使用默认信息）</label>
                <textarea
                  v-model="finishMessage"
                  rows="3"
                  class="w-full px-3 py-2 rounded-lg border text-[13px] font-mono-code focus:outline-none resize-none"
                  style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
                  placeholder="Merge branch ..."
                />
              </div>
              <div class="flex items-center justify-end gap-2.5 pt-1">
                <button
                  type="button"
                  class="px-3.5 py-1.5 rounded text-[13px] hover:bg-[var(--gk-hover)] cursor-pointer"
                  style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @click="ws.setActiveView('git')"
                >
                  稍后处理
                </button>
                <button
                  type="button"
                  class="px-4 py-1.5 rounded text-[13px] font-semibold cursor-pointer disabled:opacity-40"
                  style="background: var(--gk-green-btn-active); color: #fff;"
                  :disabled="ws.busyOp"
                  @click="handleContinue"
                >
                  {{ continueLabel }}
                </button>
              </div>
            </template>

            <template v-else>
              <div class="text-base font-semibold">当前仓库没有未解决的冲突</div>
              <p class="text-[13.5px]" style="color: var(--gk-muted);">
                当合并、变基或拣选出现文件冲突时，会自动进入此 WebStorm 风格三栏冲突解决器。
              </p>
              <div class="flex justify-end">
                <button
                  type="button"
                  class="px-4 py-1.5 rounded text-[13px] font-semibold cursor-pointer"
                  style="background: var(--gk-blue); color: #fff;"
                  @click="ws.setActiveView('git')"
                >
                  返回提交图谱
                </button>
              </div>
            </template>
          </div>
        </div>

        <!-- Loading / Error -->
        <div v-else-if="loading" class="flex-1 flex items-center justify-center text-[13.5px]" style="color: var(--gk-muted);">
          正在加载三方版本（Base / Ours / Theirs）...
        </div>

        <div v-else-if="loadError" class="p-6">
          <div
            class="p-4 rounded-lg border text-[13.5px]"
            style="background: rgba(229,83,75,0.12); border-color: rgba(229,83,75,0.45); color: #ffb4ae;"
          >
            读取冲突文件失败：{{ loadError }}
          </div>
        </div>

        <!-- Loaded Conflict File -->
        <template v-else-if="detail">
          <!-- CASE A: Delete/Modify or Binary or TooLarge -->
          <div
            v-if="detail.kind !== 'content' || detail.isBinary || detail.tooLarge"
            class="flex-1 overflow-y-auto p-5 space-y-4"
          >
            <div
              class="p-3.5 rounded-lg border text-[13px]"
              style="background: rgba(226,164,59,0.12); border-color: rgba(226,164,59,0.45); color: #f6d38b;"
            >
              <template v-if="detail.kind === 'delete_modify'">
                该文件在一侧被修改，在另一侧被删除。请直接决定保留哪一侧的版本或删除该文件。
              </template>
              <template v-else-if="detail.isBinary">
                该文件为二进制文件，不支持逐行合并，请直接选择采用左侧或右侧版本。
              </template>
              <template v-else>
                该文件超过 2MB，请直接点击下方按钮接受左侧或右侧版本。
              </template>
            </div>

            <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
              <div
                class="rounded-xl border p-4 flex flex-col gap-3"
                style="background: var(--gk-right); border-color: rgba(76, 139, 245, 0.45);"
              >
                <div class="flex items-center justify-between gap-2">
                  <span class="font-semibold text-[13.5px]" style="color: #8ab4ff;">{{ detail.oursLabel }}</span>
                  <span
                    class="px-2 py-0.5 rounded text-xs"
                    :style="{
                      background: detail.oursExists ? 'rgba(56,161,105,0.18)' : 'rgba(229,83,75,0.18)',
                      color: detail.oursExists ? '#68d391' : '#ff9b95'
                    }"
                  >
                    {{ detail.oursExists ? '保留 / 已修改' : '已删除' }}
                  </span>
                </div>
                <pre
                  v-if="detail.oursExists && detail.oursContent"
                  class="p-3 rounded-lg font-mono-code text-xs overflow-auto max-h-64 whitespace-pre"
                  style="background: var(--gk-inset); color: var(--gk-text);"
                >{{ detail.oursContent }}</pre>
                <div v-else class="p-6 rounded-lg text-center text-xs" style="background: var(--gk-inset); color: var(--gk-dim);">
                  {{ detail.oursExists ? '二进制或空内容' : '当前分支已删除该文件' }}
                </div>
                <button
                  type="button"
                  class="mt-auto py-2 rounded-lg text-[13px] font-semibold cursor-pointer disabled:opacity-40"
                  style="background: var(--gk-blue); color: #fff;"
                  :disabled="ws.busyOp"
                  @click="handleResolveSide('ours')"
                >
                  {{ detail.oursExists ? '接受左侧版本' : '接受左侧（删除文件）' }}
                </button>
              </div>

              <div
                class="rounded-xl border p-4 flex flex-col gap-3"
                style="background: var(--gk-right); border-color: rgba(177, 92, 230, 0.45);"
              >
                <div class="flex items-center justify-between gap-2">
                  <span class="font-semibold text-[13.5px]" style="color: #d29bff;">{{ detail.theirsLabel }}</span>
                  <span
                    class="px-2 py-0.5 rounded text-xs"
                    :style="{
                      background: detail.theirsExists ? 'rgba(56,161,105,0.18)' : 'rgba(229,83,75,0.18)',
                      color: detail.theirsExists ? '#68d391' : '#ff9b95'
                    }"
                  >
                    {{ detail.theirsExists ? '保留 / 已修改' : '已删除' }}
                  </span>
                </div>
                <pre
                  v-if="detail.theirsExists && detail.theirsContent"
                  class="p-3 rounded-lg font-mono-code text-xs overflow-auto max-h-64 whitespace-pre"
                  style="background: var(--gk-inset); color: var(--gk-text);"
                >{{ detail.theirsContent }}</pre>
                <div v-else class="p-6 rounded-lg text-center text-xs" style="background: var(--gk-inset); color: var(--gk-dim);">
                  {{ detail.theirsExists ? '二进制或空内容' : '传入分支已删除该文件' }}
                </div>
                <button
                  type="button"
                  class="mt-auto py-2 rounded-lg text-[13px] font-semibold cursor-pointer disabled:opacity-40"
                  style="background: #805ad5; color: #fff;"
                  :disabled="ws.busyOp"
                  @click="handleResolveSide('theirs')"
                >
                  {{ detail.theirsExists ? '接受右侧版本' : '接受右侧（删除文件）' }}
                </button>
              </div>
            </div>
          </div>

          <!-- CASE B: WEBSTORM 3-WAY SYNCHRONIZED EDITORS + SVG CURVE BRIDGES -->
          <template v-else-if="model">
            <!-- Three Column Titles Bar -->
            <div
              class="min-h-9 py-1 border-b flex items-center shrink-0 select-none"
              style="background: var(--gk-left); border-color: var(--gk-border); font-size: var(--ui-font-sm);"
            >
              <div class="flex-1 min-w-0 px-3 flex items-center justify-between gap-2">
                <span class="font-semibold truncate" style="color: #9dc1ff;" :title="detail.oursLabel">
                  ⎇ {{ detail.oursLabel }}
                </span>
              </div>
              <div class="w-12 shrink-0" />
              <div class="flex-1 min-w-0 px-3 flex items-center justify-between gap-2">
                <span class="font-semibold truncate" style="color: var(--gk-text);" :title="detail.path">
                  结果 {{ fileBaseName(detail.path) }}
                </span>
                <span class="shrink-0" style="color: var(--gk-dim); font-size: var(--ui-font-xs);">可自由编辑</span>
              </div>
              <div class="w-12 shrink-0" />
              <div class="flex-1 min-w-0 px-3 flex items-center justify-between gap-2">
                <span class="font-semibold truncate" style="color: #d6a8ff;" :title="detail.theirsLabel">
                  ⎇ {{ detail.theirsLabel }}
                </span>
              </div>
            </div>

            <!-- Synchronized 3-Pane CodeMirror + 2 Bridge Columns -->
            <div class="flex-1 flex min-h-0 overflow-hidden">
              <!-- PANE 1: LEFT (OURS) -->
              <div ref="leftMount" class="flex-1 min-w-0 min-h-0 overflow-hidden" />

              <!-- BRIDGE 1: LEFT <-> CENTER (SVG polygons + inline × / » buttons) -->
              <div
                ref="leftBridgeEl"
                class="w-12 shrink-0 relative overflow-hidden border-x select-none"
                style="background: var(--gk-left); border-color: var(--gk-divider);"
              >
                <svg class="absolute inset-0 w-full h-full pointer-events-none">
                  <path
                    v-for="b in leftBridges"
                    :key="'lp-' + b.id"
                    :d="b.path"
                    :fill="b.fill"
                    :stroke="b.stroke"
                    stroke-width="1"
                  />
                </svg>

                <template v-for="b in leftBridges" :key="'lb-' + b.id">
                  <div
                    v-if="b.showActions"
                    class="absolute inset-x-0.5 flex items-center justify-center gap-0.5 z-10"
                    :style="{ top: `${b.btnTop}px`, height: `${codeLineHeightPx}px` }"
                  >
                    <button
                      type="button"
                      class="w-5 h-5 rounded flex items-center justify-center text-[12px] font-bold hover:bg-black/40 cursor-pointer transition-colors"
                      style="color: #cfd6e4;"
                      title="忽略左侧此更改 (×)"
                      @click="handleIgnore(b.id, 'left')"
                    >
                      ×
                    </button>
                    <button
                      type="button"
                      class="w-5 h-5 rounded flex items-center justify-center text-[13px] font-bold hover:bg-black/40 cursor-pointer transition-colors"
                      :style="{ color: b.kind === 'conflict' ? '#ff9b95' : '#8ab4ff' }"
                      title="接受左侧更改并插入中间结果 (»)"
                      @click="handleAccept(b.id, 'left')"
                    >
                      »
                    </button>
                  </div>
                </template>
              </div>

              <!-- PANE 2: CENTER (LIVE RESULT) -->
              <div ref="centerMount" class="flex-1 min-w-0 min-h-0 overflow-hidden" />

              <!-- BRIDGE 2: CENTER <-> RIGHT (SVG polygons + inline « / × buttons) -->
              <div
                ref="rightBridgeEl"
                class="w-12 shrink-0 relative overflow-hidden border-x select-none"
                style="background: var(--gk-left); border-color: var(--gk-divider);"
              >
                <svg class="absolute inset-0 w-full h-full pointer-events-none">
                  <path
                    v-for="b in rightBridges"
                    :key="'rp-' + b.id"
                    :d="b.path"
                    :fill="b.fill"
                    :stroke="b.stroke"
                    stroke-width="1"
                  />
                </svg>

                <template v-for="b in rightBridges" :key="'rb-' + b.id">
                  <div
                    v-if="b.showActions"
                    class="absolute inset-x-0.5 flex items-center justify-center gap-0.5 z-10"
                    :style="{ top: `${b.btnTop}px`, height: `${codeLineHeightPx}px` }"
                  >
                    <button
                      type="button"
                      class="w-5 h-5 rounded flex items-center justify-center text-[13px] font-bold hover:bg-black/40 cursor-pointer transition-colors"
                      :style="{ color: b.kind === 'conflict' ? '#ff9b95' : '#d29bff' }"
                      title="接受右侧更改并插入中间结果 («)"
                      @click="handleAccept(b.id, 'right')"
                    >
                      «
                    </button>
                    <button
                      type="button"
                      class="w-5 h-5 rounded flex items-center justify-center text-[12px] font-bold hover:bg-black/40 cursor-pointer transition-colors"
                      style="color: #cfd6e4;"
                      title="忽略右侧此更改 (×)"
                      @click="handleIgnore(b.id, 'right')"
                    >
                      ×
                    </button>
                  </div>
                </template>
              </div>

              <!-- PANE 3: RIGHT (THEIRS) -->
              <div ref="rightMount" class="flex-1 min-w-0 min-h-0 overflow-hidden" />
            </div>

            <!-- AI Conflict Suggestion Review Strip (A3) -->
            <div
              v-if="aiConflictError || aiConflictSuggestion"
              class="px-4 py-2.5 border-t shrink-0 space-y-2"
              style="background: var(--gk-right); border-color: rgba(177,92,230,0.5);"
            >
              <div v-if="aiConflictError" class="flex items-center justify-between gap-2 text-xs" style="color: #ffb4ae;">
                <span>AI 冲突建议失败：{{ aiConflictError }}</span>
                <button type="button" class="cursor-pointer underline" @click="aiConflictError = ''">关闭</button>
              </div>
              <template v-else-if="aiConflictSuggestion">
                <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
                  <div class="flex items-center gap-2 min-w-0">
                    <span class="font-semibold shrink-0" style="color: #d6a8ff;">✨ AI 合并建议</span>
                    <span class="truncate" style="color: var(--gk-text);">{{ aiConflictSuggestion.explanation }}</span>
                  </div>
                  <div class="flex items-center gap-2 shrink-0">
                    <button
                      type="button"
                      class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                      style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                      @click="aiConflictSuggestion = null"
                    >
                      忽略
                    </button>
                    <button
                      type="button"
                      class="px-3 py-1 rounded font-semibold cursor-pointer"
                      style="background: var(--gk-green-btn-active); color: #fff;"
                      @click="applyAIConflictSuggestion"
                    >
                      应用到中间结果
                    </button>
                  </div>
                </div>
                <pre
                  class="p-2.5 rounded border font-mono-code overflow-auto max-h-28 whitespace-pre"
                  style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text); font-size: var(--code-font);"
                >{{ aiConflictSuggestion.resolvedCode || '（建议删除该冲突块）' }}</pre>
              </template>
            </div>

            <!-- Bottom WebStorm-Style Footer Bar -->
            <footer
              class="px-4 py-2 border-t flex flex-wrap items-center justify-between gap-3 shrink-0 select-none"
              style="background: var(--gk-toolbar); border-color: var(--gk-border); font-size: var(--ui-font-sm);"
            >
              <div class="flex items-center gap-2">
                <button
                  type="button"
                  class="px-3 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 font-medium"
                  style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                  :disabled="ws.busyOp"
                  title="整文件直接采用左侧版本并标记已解决"
                  @click="handleResolveSide('ours')"
                >
                  接受左侧
                </button>
                <button
                  type="button"
                  class="px-3 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 font-medium"
                  style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                  :disabled="ws.busyOp"
                  title="整文件直接采用右侧版本并标记已解决"
                  @click="handleResolveSide('theirs')"
                >
                  接受右侧
                </button>
                <span class="hidden xl:inline ml-1" style="color: var(--gk-dim); font-size: var(--ui-font-xs);">
                  提示：先点左侧 » 再点右侧 «（或反之），即可按点击顺序同时保留两边代码
                </span>
              </div>

              <div class="flex items-center gap-2">
                <button
                  v-if="isActiveConflictMode"
                  type="button"
                  class="px-3 py-1.5 rounded cursor-pointer disabled:opacity-40"
                  style="border: 1px solid rgba(229,83,75,0.65); color: #ff9b95;"
                  :disabled="ws.busyOp"
                  @click="handleAbort"
                >
                  中止操作
                </button>
                <button
                  type="button"
                  class="px-3 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                  style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @click="ws.setActiveView('git')"
                >
                  取消
                </button>
                <button
                  v-if="pendingConflictCount > 0 && centerManualEdited && unresolvedMarkerCount === 0"
                  type="button"
                  class="px-3.5 py-1.5 rounded font-medium cursor-pointer disabled:opacity-45"
                  style="border: 1px solid var(--gk-amber); color: var(--gk-amber);"
                  :disabled="ws.busyOp"
                  title="忽略未勾选区块，直接按中间编辑器当前文本保存并标记已解决"
                  @click="handleApplyChanges"
                >
                  按当前编辑结果强制应用
                </button>
                <button
                  type="button"
                  class="px-4 py-1.5 rounded font-semibold cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed"
                  style="background: var(--gk-blue); color: #fff;"
                  :disabled="pendingConflictCount > 0 || unresolvedMarkerCount > 0 || ws.busyOp"
                  :title="
                    pendingConflictCount > 0
                      ? `还有 ${pendingConflictCount} 处冲突待处理，请点击中间两侧的 » / « / × 按钮`
                      : '保存中间最终结果并执行 git add 标记该文件已解决'
                  "
                  @click="handleApplyChanges"
                >
                  {{ pendingConflictCount > 0 ? `应用更改（剩余 ${pendingConflictCount} 冲突）` : '应用更改并标记解决' }}
                </button>
              </div>
            </footer>
          </template>
        </template>
      </main>
    </div>
  </section>
</template>
