<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { basicSetup, EditorView } from 'codemirror'
import { Compartment, EditorState, type Extension } from '@codemirror/state'
import { oneDark } from '@codemirror/theme-one-dark'
import { json } from '@codemirror/lang-json'
import { html } from '@codemirror/lang-html'
import { javascript } from '@codemirror/lang-javascript'
import { css } from '@codemirror/lang-css'
import { yaml } from '@codemirror/lang-yaml'
import { markdown } from '@codemirror/lang-markdown'
import type { ProxyEntryDetail, ProxyKeyValue, ProxyWSFrame } from '../../api/wails'
import { useWorkspaceStore } from '../../stores/workspace'
import { cmChineseSearchExtension } from '../../utils/cmChineseSearch'
import JsonTreeNode from '../JsonTreeNode.vue'

const props = defineProps<{
  detail: ProxyEntryDetail | null
  loading: boolean
}>()

const emit = defineEmits<{
  (e: 'replay', id: string): void
  (e: 'compose', detail: ProxyEntryDetail): void
  (e: 'copy-curl', id: string): void
  (e: 'send-to-json', jsonText: string): void
  (e: 'add-https-rule', host: string, listType: 'blacklist' | 'whitelist'): void
  (e: 'ignore-upstream-tls', host: string): void
}>()

const ws = useWorkspaceStore()

type MainTab = 'request' | 'response' | 'ws'
type ReqSubTab = 'headers' | 'query' | 'cookies' | 'body' | 'raw'
type ResSubTab = 'headers' | 'cookies' | 'body' | 'raw'
type CmLang = 'json' | 'html' | 'js' | 'css' | 'yaml' | 'markdown' | 'text'

const mainTab = ref<MainTab>('response')
const reqSubTab = ref<ReqSubTab>('headers')
const resSubTab = ref<ResSubTab>('body')
const bodyViewMode = ref<'code' | 'tree'>('code')
const prettyJson = ref(true)
const binaryViewMode = ref<'hex' | 'base64'>('hex')
const kvFilter = ref('')
const showTimingBreakdown = ref(false)
const treeExpandSignal = ref(0)
const treeCollapseSignal = ref(0)

// WebSocket state
const wsDirectionFilter = ref<'all' | 'send' | 'recv'>('all')
const wsKeyword = ref('')
const selectedWsFrameId = ref('')

// Local copy feedback timers
const curlCopied = ref(false)
const urlCopied = ref(false)
const inlineCopied = ref('')
let curlCopyTimer: ReturnType<typeof setTimeout> | null = null
let urlCopyTimer: ReturnType<typeof setTimeout> | null = null
let inlineCopyTimer: ReturnType<typeof setTimeout> | null = null

// CodeMirror 6 viewer instance
const cmMount = ref<HTMLElement | null>(null)
let cmView: EditorView | null = null
const cmThemeComp = new Compartment()
const cmFontComp = new Compartment()
const cmLangComp = new Compartment()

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

function buildFontTheme(size: number) {
  const lh = Math.round(size * 1.6)
  return EditorView.theme({
    '&': { fontSize: `${size}px` },
    '.cm-scroller': { lineHeight: `${lh}px` },
    '.cm-line': { lineHeight: `${lh}px` }
  })
}

function resolveLangExt(lang: CmLang): Extension {
  switch (lang) {
    case 'json':
      return json()
    case 'html':
      return html()
    case 'js':
      return javascript()
    case 'css':
      return css()
    case 'yaml':
      return yaml()
    case 'markdown':
      return markdown()
    default:
      return []
  }
}

function destroyCmEditor() {
  cmView?.destroy()
  cmView = null
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes < 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function formatTimeMs(ts?: number): string {
  if (!ts) return '-'
  const d = new Date(ts)
  const pad = (n: number, len = 2) => String(n).padStart(len, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`
}

function methodBadgeStyle(method: string): string {
  const m = (method || '').toUpperCase()
  if (m === 'GET') return 'background: rgba(76, 139, 245, 0.16); color: var(--gk-blue); border: 1px solid rgba(76, 139, 245, 0.35);'
  if (m === 'POST') return 'background: rgba(56, 161, 105, 0.16); color: var(--gk-green); border: 1px solid rgba(56, 161, 105, 0.35);'
  if (m === 'PUT' || m === 'PATCH') return 'background: rgba(226, 164, 59, 0.16); color: var(--gk-amber); border: 1px solid rgba(226, 164, 59, 0.35);'
  if (m === 'DELETE') return 'background: rgba(224, 93, 93, 0.16); color: var(--gk-red); border: 1px solid rgba(224, 93, 93, 0.35);'
  if (m === 'CONNECT') return 'background: rgba(177, 92, 230, 0.16); color: var(--gk-purple); border: 1px solid rgba(177, 92, 230, 0.35);'
  return 'background: var(--gk-toolbar); color: var(--gk-muted); border: 1px solid var(--gk-border);'
}

function statusBadgeMeta(d: ProxyEntryDetail): { label: string; style: string } {
  if (d.hasError || d.status === 0) {
    return {
      label: d.status > 0 ? `${d.status} ERR` : 'ERROR',
      style: 'background: rgba(224, 93, 93, 0.18); color: var(--gk-red); border: 1px solid rgba(224, 93, 93, 0.4);'
    }
  }
  const label = d.statusText ? `${d.status} ${d.statusText}` : String(d.status)
  if (d.status === 101) {
    return {
      label,
      style: 'background: rgba(177, 92, 230, 0.16); color: var(--gk-purple); border: 1px solid rgba(177, 92, 230, 0.38);'
    }
  }
  if (d.status >= 200 && d.status < 300) {
    return {
      label,
      style: 'background: rgba(56, 161, 105, 0.16); color: var(--gk-green); border: 1px solid rgba(56, 161, 105, 0.38);'
    }
  }
  if (d.status >= 300 && d.status < 400) {
    return {
      label,
      style: 'background: rgba(63, 182, 198, 0.16); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.38);'
    }
  }
  if (d.status >= 400 && d.status < 500) {
    return {
      label,
      style: 'background: rgba(226, 164, 59, 0.18); color: var(--gk-amber); border: 1px solid rgba(226, 164, 59, 0.4);'
    }
  }
  return {
    label,
    style: 'background: rgba(224, 93, 93, 0.18); color: var(--gk-red); border: 1px solid rgba(224, 93, 93, 0.4);'
  }
}

function stageLabel(stage: string): string {
  const s = (stage || '').toLowerCase()
  if (s === 'rewrite_response') return '响应改写'
  if (s === 'rewrite_request') return '请求改写'
  if (s === 'breakpoint_response') return '响应断点'
  if (s === 'breakpoint_request') return '请求断点'
  if (s === 'map_remote') return 'Map Remote'
  if (s === 'map_local') return 'Map Local'
  if (s === 'mock') return 'Mock'
  return stage || '规则'
}

function tryParseJson(raw: string): { ok: true; value: unknown; formatted: string } | { ok: false } {
  const trimmed = raw.trim()
  if (!trimmed) return { ok: false }
  try {
    const val = JSON.parse(trimmed)
    return { ok: true, value: val, formatted: JSON.stringify(val, null, 2) }
  } catch {
    return { ok: false }
  }
}

function detectLanguage(contentType: string, text: string, isValidJson: boolean): CmLang {
  const ct = (contentType || '').toLowerCase()
  if (ct.includes('json') || (isValidJson && /^\s*[\[{]/.test(text))) return 'json'
  if (ct.includes('html') || ct.includes('xml') || ct.includes('svg')) return 'html'
  if (ct.includes('javascript') || ct.includes('ecmascript') || ct.includes('typescript')) return 'js'
  if (ct.includes('css')) return 'css'
  if (ct.includes('yaml') || ct.includes('yml')) return 'yaml'
  if (ct.includes('markdown')) return 'markdown'
  const trimmed = text.trimStart()
  if (trimmed.startsWith('<!DOCTYPE') || trimmed.startsWith('<html') || trimmed.startsWith('<?xml')) {
    return 'html'
  }
  return 'text'
}

function findHeaderValue(headers: ProxyKeyValue[], name: string): string {
  const target = name.toLowerCase()
  for (const h of headers) {
    if ((h.key || '').toLowerCase() === target) {
      return h.value || ''
    }
  }
  return ''
}

interface AnalyzedBody {
  kind: 'empty' | 'image' | 'binary' | 'text'
  imageSrc: string
  base64: string
  rawText: string
  displayText: string
  isJson: boolean
  parsedValue: unknown
  lang: CmLang
  truncated: boolean
  rawSize: number
  contentType: string
}

function analyzeBody(side: 'request' | 'response', d: ProxyEntryDetail): AnalyzedBody {
  const contentType =
    side === 'request' ? findHeaderValue(d.reqHeaders, 'content-type') : d.contentType || findHeaderValue(d.resHeaders, 'content-type')
  const ct = contentType.toLowerCase()
  const rawText = side === 'request' ? d.reqBody || '' : d.resBody || ''
  const b64 = side === 'request' ? d.reqBodyBase64 || '' : d.resBodyBase64 || ''
  const isBinary = side === 'request' ? d.reqBodyIsBinary : d.resBodyIsBinary
  const truncated = side === 'request' ? d.reqBodyTruncated : d.resBodyTruncated || d.bodyTruncated
  const rawSize = side === 'request' ? d.reqSize : d.resRawSize || d.resSize

  if (!rawText && !b64) {
    return {
      kind: 'empty',
      imageSrc: '',
      base64: '',
      rawText: '',
      displayText: '',
      isJson: false,
      parsedValue: null,
      lang: 'text',
      truncated,
      rawSize,
      contentType
    }
  }

  if (ct.startsWith('image/')) {
    const mime = ct.split(';')[0].trim()
    if (b64) {
      return {
        kind: 'image',
        imageSrc: `data:${mime};base64,${b64}`,
        base64: b64,
        rawText,
        displayText: rawText,
        isJson: false,
        parsedValue: null,
        lang: 'html',
        truncated,
        rawSize,
        contentType
      }
    }
    if (mime.includes('svg') && rawText.trim()) {
      return {
        kind: 'image',
        imageSrc: `data:image/svg+xml;charset=utf-8,${encodeURIComponent(rawText)}`,
        base64: b64,
        rawText,
        displayText: rawText,
        isJson: false,
        parsedValue: null,
        lang: 'html',
        truncated,
        rawSize,
        contentType
      }
    }
  }

  if (isBinary || (!rawText && b64)) {
    return {
      kind: 'binary',
      imageSrc: '',
      base64: b64,
      rawText: '',
      displayText: '',
      isJson: false,
      parsedValue: null,
      lang: 'text',
      truncated,
      rawSize,
      contentType
    }
  }

  const parsed = tryParseJson(rawText)
  const isStructuredJson = parsed.ok && (ct.includes('json') || /^\s*[\[{]/.test(rawText))
  const lang = detectLanguage(contentType, rawText, parsed.ok)
  const displayText = isStructuredJson && prettyJson.value && parsed.ok ? parsed.formatted : rawText

  return {
    kind: 'text',
    imageSrc: '',
    base64: b64,
    rawText,
    displayText,
    isJson: isStructuredJson,
    parsedValue: isStructuredJson && parsed.ok ? parsed.value : null,
    lang,
    truncated,
    rawSize,
    contentType
  }
}

const reqBodyMeta = computed<AnalyzedBody | null>(() => (props.detail ? analyzeBody('request', props.detail) : null))
const resBodyMeta = computed<AnalyzedBody | null>(() => (props.detail ? analyzeBody('response', props.detail) : null))

const activeSide = computed<'request' | 'response'>(() => (mainTab.value === 'request' ? 'request' : 'response'))
const activeSubTab = computed<ReqSubTab>(() => (activeSide.value === 'request' ? reqSubTab.value : resSubTab.value))
const activeBodyMeta = computed<AnalyzedBody | null>(() =>
  activeSide.value === 'request' ? reqBodyMeta.value : resBodyMeta.value
)

function setSubTab(tab: ReqSubTab) {
  if (activeSide.value === 'request') {
    reqSubTab.value = tab
  } else if (tab !== 'query') {
    resSubTab.value = tab
  }
}

function buildRawRequest(d: ProxyEntryDetail): string {
  let pathPart = d.path || '/'
  if (d.url) {
    try {
      const u = new URL(d.url)
      pathPart = `${u.pathname || '/'}${u.search || ''}`
    } catch {
      // Keep fallback pathPart
    }
  }
  const lines: string[] = [`${(d.method || 'GET').toUpperCase()} ${pathPart} ${d.protocol || 'HTTP/1.1'}`]
  const hasHost = d.reqHeaders.some((h) => h.key.toLowerCase() === 'host')
  if (!hasHost && d.host) {
    lines.push(`Host: ${d.host}`)
  }
  for (const h of d.reqHeaders) {
    lines.push(`${h.key}: ${h.value}`)
  }
  const hasCookie = d.reqHeaders.some((h) => h.key.toLowerCase() === 'cookie')
  if (!hasCookie && d.reqCookies.length > 0) {
    lines.push(`Cookie: ${d.reqCookies.map((c) => `${c.key}=${c.value}`).join('; ')}`)
  }
  lines.push('')
  if (d.reqBody) {
    lines.push(d.reqBody)
  } else if (d.reqBodyBase64) {
    lines.push(`[Binary Request Body · ${formatBytes(d.reqSize)} · Base64 ${d.reqBodyBase64.length} chars]`)
  }
  return lines.join('\n')
}

function buildRawResponse(d: ProxyEntryDetail): string {
  const statusLine = `${d.protocol || 'HTTP/1.1'} ${d.status}${d.statusText ? ` ${d.statusText}` : ''}`
  const lines: string[] = [statusLine]
  for (const h of d.resHeaders) {
    lines.push(`${h.key}: ${h.value}`)
  }
  lines.push('')
  if (d.resBody) {
    lines.push(d.resBody)
  } else if (d.resBodyBase64) {
    lines.push(`[Binary Response Body · ${formatBytes(d.resRawSize || d.resSize)} · Base64 ${d.resBodyBase64.length} chars]`)
  }
  return lines.join('\n')
}

// WebSocket frames inspection
const filteredWsFrames = computed<ProxyWSFrame[]>(() => {
  const frames = props.detail?.wsFrames || []
  const dir = wsDirectionFilter.value
  const kw = wsKeyword.value.trim().toLowerCase()
  return frames.filter((f) => {
    if (dir !== 'all' && f.direction !== dir) return false
    if (kw) {
      const hay = `${f.type} ${f.payload || ''}`.toLowerCase()
      if (!hay.includes(kw)) return false
    }
    return true
  })
})

const selectedWsFrame = computed<ProxyWSFrame | null>(() => {
  const list = filteredWsFrames.value
  if (list.length === 0) return null
  if (selectedWsFrameId.value) {
    const hit = list.find((f) => f.id === selectedWsFrameId.value)
    if (hit) return hit
  }
  return list[list.length - 1]
})

const selectedWsFrameFormatted = computed(() => {
  const f = selectedWsFrame.value
  if (!f) return { text: '', isJson: false }
  if (f.payload) {
    const parsed = tryParseJson(f.payload)
    if (parsed.ok && /^\s*[\[{]/.test(f.payload)) {
      return { text: parsed.formatted, isJson: true }
    }
    return { text: f.payload, isJson: false }
  }
  if (f.payloadBase64) {
    return { text: formatHexDumpFromBase64(f.payloadBase64).text, isJson: false }
  }
  return { text: '', isJson: false }
})

// Active JSON body available for "发送到 JSON 转换"
const activeSendableJson = computed<string>(() => {
  const d = props.detail
  if (!d) return ''
  if (mainTab.value === 'ws') {
    const f = selectedWsFrame.value
    if (f?.payload && tryParseJson(f.payload).ok) {
      return f.payload
    }
    return ''
  }
  const bodyText = mainTab.value === 'request' ? d.reqBody || '' : d.resBody || ''
  return tryParseJson(bodyText).ok ? bodyText : ''
})

// Binary hex dump builder (capped to 16KB preview so large binaries never stall UI)
const HEX_PREVIEW_LIMIT = 16 * 1024

function formatHexDumpFromBase64(b64: string): { text: string; byteLength: number; truncatedHex: boolean } {
  if (!b64) return { text: '', byteLength: 0, truncatedHex: false }
  try {
    const bin = atob(b64)
    const total = bin.length
    const limit = Math.min(total, HEX_PREVIEW_LIMIT)
    const lines: string[] = []
    for (let offset = 0; offset < limit; offset += 16) {
      const hexParts: string[] = []
      let ascii = ''
      for (let i = 0; i < 16; i++) {
        if (offset + i < limit) {
          const code = bin.charCodeAt(offset + i)
          hexParts.push(code.toString(16).padStart(2, '0'))
          ascii += code >= 32 && code <= 126 ? String.fromCharCode(code) : '.'
        } else {
          hexParts.push('  ')
        }
      }
      const left = hexParts.slice(0, 8).join(' ')
      const right = hexParts.slice(8).join(' ')
      const addr = offset.toString(16).padStart(8, '0')
      lines.push(`${addr}  ${left}  ${right}  |${ascii}|`)
    }
    return {
      text: lines.join('\n'),
      byteLength: total,
      truncatedHex: total > HEX_PREVIEW_LIMIT
    }
  } catch {
    return { text: '[无法解码 Base64 二进制内容]', byteLength: 0, truncatedHex: false }
  }
}

const activeBinaryDump = computed(() => {
  const meta = activeBodyMeta.value
  if (!meta || meta.kind !== 'binary') {
    return { text: '', byteLength: 0, truncatedHex: false }
  }
  return formatHexDumpFromBase64(meta.base64)
})

// Key-value list for Headers / Query / Cookies sub-tabs
const activeKvItems = computed<ProxyKeyValue[]>(() => {
  const d = props.detail
  if (!d) return []
  let source: ProxyKeyValue[] = []
  if (activeSide.value === 'request') {
    if (reqSubTab.value === 'headers') source = d.reqHeaders || []
    else if (reqSubTab.value === 'query') source = d.queryParams || []
    else if (reqSubTab.value === 'cookies') source = d.reqCookies || []
  } else {
    if (resSubTab.value === 'headers') source = d.resHeaders || []
    else if (resSubTab.value === 'cookies') source = d.resCookies || []
  }
  const kw = kvFilter.value.trim().toLowerCase()
  if (!kw) return source
  return source.filter(
    (kv) => (kv.key || '').toLowerCase().includes(kw) || (kv.value || '').toLowerCase().includes(kw)
  )
})

// Decide whether CodeMirror 6 viewer should be visible & what text/language to render
const showCmViewer = computed(() => {
  const d = props.detail
  if (!d || mainTab.value === 'ws') return false
  if (activeSubTab.value === 'raw') return true
  if (activeSubTab.value === 'body') {
    const meta = activeBodyMeta.value
    if (!meta || meta.kind !== 'text') return false
    return !meta.isJson || bodyViewMode.value === 'code'
  }
  return false
})

const cmPayload = computed<{ doc: string; lang: CmLang }>(() => {
  const d = props.detail
  if (!d) return { doc: '', lang: 'text' }
  if (activeSubTab.value === 'raw') {
    return {
      doc: activeSide.value === 'request' ? buildRawRequest(d) : buildRawResponse(d),
      lang: 'text'
    }
  }
  if (activeSubTab.value === 'body' && activeBodyMeta.value?.kind === 'text') {
    return {
      doc: activeBodyMeta.value.displayText,
      lang: activeBodyMeta.value.lang
    }
  }
  return { doc: '', lang: 'text' }
})

function syncOrCreateCmEditor(resetScroll = false) {
  if (!props.detail || !cmMount.value) {
    destroyCmEditor()
    return
  }
  if (!showCmViewer.value) {
    return
  }
  const { doc, lang } = cmPayload.value
  if (!cmView) {
    cmView = new EditorView({
      state: EditorState.create({
        doc,
        extensions: [
          basicSetup,
          cmBaseTheme,
          EditorState.readOnly.of(true),
          EditorView.editable.of(false),
          EditorView.lineWrapping,
          cmLangComp.of(resolveLangExt(lang)),
          cmThemeComp.of(ws.theme === 'dark' ? oneDark : []),
          cmChineseSearchExtension,
          cmFontComp.of(buildFontTheme(ws.codeFontSize))
        ]
      }),
      parent: cmMount.value
    })
    return
  }
  const currentDoc = cmView.state.doc.toString()
  cmView.dispatch({
    effects: resetScroll
      ? [cmLangComp.reconfigure(resolveLangExt(lang)), EditorView.scrollIntoView(0)]
      : cmLangComp.reconfigure(resolveLangExt(lang)),
    changes: currentDoc !== doc ? { from: 0, to: currentDoc.length, insert: doc } : undefined,
    selection: resetScroll ? { anchor: 0 } : undefined
  })
}

watch(
  () => props.detail?.id,
  (id, prevId) => {
    kvFilter.value = ''
    wsKeyword.value = ''
    selectedWsFrameId.value = ''
    showTimingBreakdown.value = false
    if (mainTab.value === 'ws' && !props.detail?.isWebSocket) {
      mainTab.value = 'response'
    }
    if (!id) {
      destroyCmEditor()
      return
    }
    if (id !== prevId) {
      void nextTick(() => {
        if (showCmViewer.value) {
          syncOrCreateCmEditor(true)
        }
      })
    }
  }
)

watch(
  [cmMount, () => cmPayload.value.doc, () => cmPayload.value.lang, showCmViewer],
  async ([, , , visible], prev) => {
    if (!props.detail || !cmMount.value) {
      destroyCmEditor()
      return
    }
    if (visible) {
      await nextTick()
      if (!showCmViewer.value) return
      syncOrCreateCmEditor(Boolean(prev && !prev[3]))
      cmView?.requestMeasure()
    }
  },
  { immediate: true }
)

watch(
  () => ws.theme,
  (theme) => {
    cmView?.dispatch({ effects: cmThemeComp.reconfigure(theme === 'dark' ? oneDark : []) })
  }
)

watch(
  () => ws.codeFontSize,
  (size) => {
    cmView?.dispatch({ effects: cmFontComp.reconfigure(buildFontTheme(size)) })
  }
)

onBeforeUnmount(() => {
  destroyCmEditor()
  if (curlCopyTimer) clearTimeout(curlCopyTimer)
  if (urlCopyTimer) clearTimeout(urlCopyTimer)
  if (inlineCopyTimer) clearTimeout(inlineCopyTimer)
})

const canReplay = computed(() => {
  const d = props.detail
  if (!d) return false
  if (d.isTunnel || (d.method || '').toUpperCase() === 'CONNECT') return false
  if (d.isWebSocket || d.url.startsWith('ws://') || d.url.startsWith('wss://')) return false
  return true
})

function handleCopyCurlClick() {
  if (!props.detail) return
  emit('copy-curl', props.detail.id)
  curlCopied.value = true
  if (curlCopyTimer) clearTimeout(curlCopyTimer)
  curlCopyTimer = setTimeout(() => {
    curlCopied.value = false
  }, 1800)
}

async function copyUrl() {
  if (!props.detail?.url) return
  try {
    await navigator.clipboard.writeText(props.detail.url)
    urlCopied.value = true
    if (urlCopyTimer) clearTimeout(urlCopyTimer)
    urlCopyTimer = setTimeout(() => {
      urlCopied.value = false
    }, 1500)
  } catch {
    // Ignore clipboard failure
  }
}

async function copyTextWithBadge(text: string, tag = '已复制') {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    inlineCopied.value = tag
    if (inlineCopyTimer) clearTimeout(inlineCopyTimer)
    inlineCopyTimer = setTimeout(() => {
      inlineCopied.value = ''
    }, 1500)
  } catch {
    // Ignore clipboard failure
  }
}

function copyAllKv() {
  const lines = activeKvItems.value.map((kv) => `${kv.key}: ${kv.value}`).join('\n')
  void copyTextWithBadge(lines, 'all-kv')
}

function copyActiveBody() {
  const meta = activeBodyMeta.value
  if (!meta) return
  const text = meta.kind === 'binary' ? meta.base64 : meta.displayText || meta.rawText
  void copyTextWithBadge(text, 'body')
}

function handleSendToJson() {
  if (!activeSendableJson.value) return
  emit('send-to-json', activeSendableJson.value)
}

const hasTimingBreakdown = computed(() => {
  const t = props.detail?.timing
  if (!t) return false
  return t.dnsMs > 0 || t.connectMs > 0 || t.tlsMs > 0 || t.ttfbMs > 0 || t.downloadMs > 0
})
</script>

<template>
  <section class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden" style="background: var(--gk-canvas); color: var(--gk-text);">
    <!-- Empty State -->
    <div
      v-if="!detail && !loading"
      class="flex-1 flex flex-col items-center justify-center p-6 text-center select-none gap-2.5"
      style="color: var(--gk-dim);"
    >
      <div
        class="w-11 h-11 rounded-xl flex items-center justify-center"
        style="background: var(--gk-toolbar); border: 1px solid var(--gk-border); color: var(--gk-muted);"
      >
        <svg class="w-5 h-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
          <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
          <path d="M14 2v6h6" />
          <path d="M16 13H8" />
          <path d="M16 17H8" />
          <path d="M10 9H8" />
        </svg>
      </div>
      <div class="text-xs font-medium" style="color: var(--gk-muted);">选择一条抓包记录查看请求与响应详情</div>
      <div class="text-[11px] max-w-xs leading-relaxed">
        支持 Headers / Query / Cookies / JSON 树形与高亮 / 图片预览 / Raw 报文 / WebSocket 双向消息帧检查，并可一键重发或发送到 JSON 转换
      </div>
    </div>

    <!-- Loading Initial State -->
    <div
      v-else-if="!detail && loading"
      class="flex-1 flex items-center justify-center text-xs gap-2"
      style="color: var(--gk-muted);"
    >
      <span class="w-3.5 h-3.5 rounded-full border-2 border-current border-t-transparent animate-spin" />
      <span>正在加载请求详情...</span>
    </div>

    <!-- Detail View -->
    <template v-else-if="detail">
      <!-- Top Header & Actions -->
      <div class="px-3.5 py-2.5 border-b space-y-2 shrink-0" style="background: var(--gk-left); border-color: var(--gk-divider);">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <!-- Method / Status / Flags -->
          <div class="flex flex-wrap items-center gap-1.5 min-w-0">
            <span
              class="px-1.5 py-0.5 rounded font-mono-code text-[11px] font-bold uppercase shrink-0"
              :style="methodBadgeStyle(detail.method)"
            >
              {{ detail.method }}
            </span>
            <span
              class="px-1.5 py-0.5 rounded font-mono-code text-[11px] font-semibold shrink-0"
              :style="statusBadgeMeta(detail).style"
            >
              {{ statusBadgeMeta(detail).label }}
            </span>
            <span
              v-if="detail.isWebSocket"
              class="px-1.5 py-0.5 rounded font-mono-code text-[10px] font-semibold shrink-0"
              style="background: rgba(177, 92, 230, 0.16); color: var(--gk-purple); border: 1px solid rgba(177, 92, 230, 0.35);"
            >
              WS
            </span>
            <span
              v-if="detail.isTunnel"
              class="px-1.5 py-0.5 rounded font-mono-code text-[10px] font-semibold shrink-0"
              style="background: var(--gk-toolbar); color: var(--gk-muted); border: 1px solid var(--gk-border);"
            >
              TUNNEL
            </span>
            <span
              v-if="detail.imported"
              class="px-1.5 py-0.5 rounded text-[10px] font-medium shrink-0"
              style="background: rgba(63, 182, 198, 0.15); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.35);"
            >
              HAR 导入
            </span>
            <span
              v-if="loading"
              class="inline-flex items-center gap-1 text-[11px]"
              style="color: var(--gk-dim);"
            >
              <span class="w-3 h-3 rounded-full border-2 border-current border-t-transparent animate-spin" />
              刷新中
            </span>
          </div>

          <!-- Action Buttons -->
          <div class="flex flex-wrap items-center gap-1.5 shrink-0 text-[11.5px]">
            <button
              type="button"
              class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed transition-colors"
              style="border: 1px solid var(--gk-border); color: var(--gk-text); background: var(--gk-inset);"
              :disabled="!canReplay"
              :title="canReplay ? '按原始参数直接重发此请求' : '透传隧道或 WebSocket 连接不支持直接重发'"
              @click="emit('replay', detail.id)"
            >
              重发
            </button>
            <button
              type="button"
              class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer transition-colors"
              style="border: 1px solid var(--gk-border); color: var(--gk-text); background: var(--gk-inset);"
              title="在 Composer 中修改后发送"
              @click="emit('compose', detail)"
            >
              编辑重发
            </button>
            <button
              type="button"
              class="px-2 py-1 rounded cursor-pointer transition-colors"
              :style="
                curlCopied
                  ? 'background: rgba(56, 161, 105, 0.18); color: var(--gk-green); border: 1px solid rgba(56, 161, 105, 0.45);'
                  : 'background: var(--gk-inset); color: var(--gk-text); border: 1px solid var(--gk-border);'
              "
              title="复制等效 cURL 命令到剪贴板"
              @click="handleCopyCurlClick"
            >
              {{ curlCopied ? '✓ 已复制' : '复制 cURL' }}
            </button>
            <button
              type="button"
              class="px-2.5 py-1 rounded font-medium cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed transition-colors"
              :style="
                activeSendableJson
                  ? 'background: rgba(177, 92, 230, 0.16); color: var(--gk-purple); border: 1px solid rgba(177, 92, 230, 0.42);'
                  : 'background: var(--gk-inset); color: var(--gk-dim); border: 1px solid var(--gk-border);'
              "
              :disabled="!activeSendableJson"
              :title="activeSendableJson ? '将当前 JSON 内容发送到 JSON 转换工具' : '当前标签页 Body 不是合法 JSON'"
              @click="handleSendToJson"
            >
              发送到 JSON 转换
            </button>
          </div>
        </div>

        <!-- Full Selectable URL -->
        <div
          class="flex items-start gap-1.5 px-2.5 py-1.5 rounded-md border"
          style="background: var(--gk-inset); border-color: var(--gk-border);"
        >
          <span class="flex-1 font-mono-code text-[11.5px] leading-relaxed select-text break-all" style="color: var(--gk-text);">
            {{ detail.url }}
          </span>
          <button
            type="button"
            class="px-1.5 py-0.5 rounded text-[10.5px] shrink-0 hover:bg-[var(--gk-hover)] cursor-pointer"
            :style="urlCopied ? 'color: var(--gk-green);' : 'color: var(--gk-muted);'"
            title="复制完整 URL"
            @click="copyUrl"
          >
            {{ urlCopied ? '✓ 已复制' : '复制' }}
          </button>
        </div>

        <!-- Protocol / Timing / Size / Upstream Meta -->
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px]" style="color: var(--gk-muted);">
          <span v-if="detail.appName">
            应用：<strong class="font-medium" style="color: var(--gk-teal);">{{ detail.appName }}</strong>
            <span v-if="detail.processPid" class="font-mono-code ml-0.5" style="color: var(--gk-dim);">#{{ detail.processPid }}</span>
          </span>
          <span>
            协议：<strong class="font-mono-code font-medium" style="color: var(--gk-text);">{{ detail.protocol || 'HTTP/1.1' }}</strong>
          </span>
          <button
            type="button"
            class="inline-flex items-center gap-1 hover:underline cursor-pointer"
            :title="hasTimingBreakdown ? '点击展开/收起各阶段耗时' : '总耗时'"
            @click="hasTimingBreakdown && (showTimingBreakdown = !showTimingBreakdown)"
          >
            <span>耗时：</span>
            <strong class="font-mono-code font-medium" style="color: var(--gk-text);">{{ detail.durationMs }} ms</strong>
            <span v-if="hasTimingBreakdown" class="text-[10px]" style="color: var(--gk-teal);">
              {{ showTimingBreakdown ? '▲' : '▼' }}
            </span>
          </button>
          <span>
            请求大小：<strong class="font-mono-code font-medium" style="color: var(--gk-text);">{{ formatBytes(detail.reqSize) }}</strong>
          </span>
          <span>
            响应大小：<strong class="font-mono-code font-medium" style="color: var(--gk-text);">{{ formatBytes(detail.resRawSize || detail.resSize) }}</strong>
            <span v-if="detail.resContentEncoding" class="font-mono-code ml-1" style="color: var(--gk-dim);">
              ({{ detail.resContentEncoding }} · 传输 {{ formatBytes(detail.resSize) }})
            </span>
          </span>
          <span v-if="detail.upstreamUsed">
            上游：<strong class="font-mono-code font-medium" style="color: var(--gk-text);">{{ detail.upstreamUsed }}</strong>
          </span>
          <span v-if="detail.startedAt" class="font-mono-code ml-auto" style="color: var(--gk-dim);">
            {{ formatTimeMs(detail.startedAt) }}
          </span>
        </div>

        <!-- Expandable Timing Breakdown -->
        <div
          v-if="showTimingBreakdown && detail.timing"
          class="flex flex-wrap items-center gap-3 px-2.5 py-1.5 rounded text-[11px] font-mono-code"
          style="background: var(--gk-inset); border: 1px solid var(--gk-divider); color: var(--gk-muted);"
        >
          <span>DNS: {{ detail.timing.dnsMs }}ms</span>
          <span>TCP: {{ detail.timing.connectMs }}ms</span>
          <span>TLS: {{ detail.timing.tlsMs }}ms</span>
          <span>TTFB: {{ detail.timing.ttfbMs }}ms</span>
          <span>下载: {{ detail.timing.downloadMs }}ms</span>
          <span style="color: var(--gk-text);">总计: {{ detail.timing.totalMs }}ms</span>
        </div>

        <!-- Mapped Remote Banner -->
        <div
          v-if="detail.mappedUrl"
          class="px-2.5 py-1 rounded text-[11px] flex items-center gap-1.5 break-all"
          style="background: rgba(76, 139, 245, 0.12); border: 1px solid rgba(76, 139, 245, 0.32); color: var(--gk-blue);"
        >
          <span class="font-semibold shrink-0">Mapped Remote →</span>
          <span class="font-mono-code select-text">{{ detail.mappedUrl }}</span>
        </div>

        <!-- Matched Rules Chips -->
        <div v-if="detail.matchedRules && detail.matchedRules.length > 0" class="flex flex-wrap items-center gap-1.5 text-[11px]">
          <span style="color: var(--gk-muted);">命中规则：</span>
          <span
            v-for="(ruleName, idx) in detail.matchedRules"
            :key="`${ruleName}-${idx}`"
            class="px-1.5 py-0.5 rounded font-medium"
            style="background: rgba(63, 182, 198, 0.14); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.35);"
          >
            {{ ruleName }}
          </span>
        </div>

        <!-- Skipped Rules Amber Warning -->
        <div
          v-if="detail.skippedRules && detail.skippedRules.length > 0"
          class="px-2.5 py-1.5 rounded text-[11px] space-y-0.5"
          style="background: rgba(226, 164, 59, 0.14); border: 1px solid rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
        >
          <div class="font-semibold">已跳过部分改包/断点规则（流式或超限自动降级透传）：</div>
          <div v-for="(sr, idx) in detail.skippedRules" :key="`${sr.ruleName}-${idx}`" class="pl-2">
            • {{ sr.ruleName }} [{{ stageLabel(sr.stage) }}]：{{ sr.reason }}
          </div>
        </div>

        <!-- Error Message Banner -->
        <div
          v-if="detail.hasError && detail.errorMessage"
          class="px-2.5 py-1.5 rounded text-[11px] font-mono-code break-all select-text"
          style="background: rgba(224, 93, 93, 0.14); border: 1px solid rgba(224, 93, 93, 0.4); color: var(--gk-red);"
        >
          错误详情：{{ detail.errorMessage }}
        </div>

        <!-- Diagnostic Banner: SSL Pinning Suspected -->
        <div
          v-if="detail.sslPinningSuspected"
          class="px-2.5 py-1.5 rounded text-[11px] flex flex-wrap items-center justify-between gap-2"
          style="background: rgba(226, 164, 59, 0.14); border: 1px solid rgba(226, 164, 59, 0.45); color: var(--gk-amber);"
        >
          <span>检测到客户端可能启用了 SSL Pinning 或未信任根证书，导致 TLS 握手失败</span>
          <button
            v-if="detail.host"
            type="button"
            class="px-2 py-0.5 rounded font-semibold cursor-pointer shrink-0 transition-colors"
            style="background: var(--gk-amber); color: #111318;"
            @click="emit('add-https-rule', detail.host, 'blacklist')"
          >
            加入 HTTPS 透传黑名单
          </button>
        </div>

        <!-- Diagnostic Banner: Upstream TLS Error -->
        <div
          v-if="detail.upstreamTLSError"
          class="px-2.5 py-1.5 rounded text-[11px] flex flex-wrap items-center justify-between gap-2"
          style="background: rgba(226, 164, 59, 0.14); border: 1px solid rgba(226, 164, 59, 0.45); color: var(--gk-amber);"
        >
          <span>上游目标服务器证书校验失败（可能是自签名证书或内网测试环境）</span>
          <button
            v-if="detail.host"
            type="button"
            class="px-2 py-0.5 rounded font-semibold cursor-pointer shrink-0 transition-colors"
            style="background: var(--gk-amber); color: #111318;"
            @click="emit('ignore-upstream-tls', detail.host)"
          >
            忽略该域名自签名证书
          </button>
        </div>
      </div>

      <!-- Main Tabs Bar: Request / Response / WebSocket Frames -->
      <div
        class="px-3.5 pt-1.5 border-b flex items-center justify-between gap-2 shrink-0 select-none"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-1">
          <button
            type="button"
            class="px-3 py-1.5 text-xs font-medium rounded-t-md cursor-pointer transition-colors border-b-2"
            :style="
              mainTab === 'request'
                ? 'color: var(--gk-text); border-color: var(--gk-blue); background: var(--gk-canvas);'
                : 'color: var(--gk-muted); border-color: transparent;'
            "
            @click="mainTab = 'request'"
          >
            请求 (Request)
          </button>
          <button
            type="button"
            class="px-3 py-1.5 text-xs font-medium rounded-t-md cursor-pointer transition-colors border-b-2"
            :style="
              mainTab === 'response'
                ? 'color: var(--gk-text); border-color: var(--gk-blue); background: var(--gk-canvas);'
                : 'color: var(--gk-muted); border-color: transparent;'
            "
            @click="mainTab = 'response'"
          >
            响应 (Response)
          </button>
          <button
            v-if="detail.isWebSocket || (detail.wsFrames && detail.wsFrames.length > 0)"
            type="button"
            class="px-3 py-1.5 text-xs font-medium rounded-t-md cursor-pointer transition-colors border-b-2 inline-flex items-center gap-1.5"
            :style="
              mainTab === 'ws'
                ? 'color: var(--gk-text); border-color: var(--gk-purple); background: var(--gk-canvas);'
                : 'color: var(--gk-muted); border-color: transparent;'
            "
            @click="mainTab = 'ws'"
          >
            <span>WebSocket 帧</span>
            <span
              class="px-1.5 py-0 rounded-full font-mono-code text-[10px]"
              style="background: rgba(177, 92, 230, 0.2); color: var(--gk-purple);"
            >
              {{ detail.wsFrames.length }}
            </span>
          </button>
        </div>
      </div>

      <!-- Request / Response Sub-tabs Bar -->
      <div
        v-if="mainTab !== 'ws'"
        class="px-3.5 py-1.5 border-b flex flex-wrap items-center justify-between gap-2 text-[11.5px] shrink-0 select-none"
        style="background: var(--gk-left); border-color: var(--gk-divider);"
      >
        <div class="flex items-center gap-1">
          <button
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors"
            :style="activeSubTab === 'headers' ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
            @click="setSubTab('headers')"
          >
            Headers ({{ activeSide === 'request' ? detail.reqHeaders.length : detail.resHeaders.length }})
          </button>
          <button
            v-if="activeSide === 'request'"
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors"
            :style="activeSubTab === 'query' ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
            @click="setSubTab('query')"
          >
            Query ({{ detail.queryParams.length }})
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors"
            :style="activeSubTab === 'cookies' ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
            @click="setSubTab('cookies')"
          >
            Cookies ({{ activeSide === 'request' ? detail.reqCookies.length : detail.resCookies.length }})
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors inline-flex items-center gap-1"
            :style="activeSubTab === 'body' ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
            @click="setSubTab('body')"
          >
            <span>Body</span>
            <span
              v-if="activeBodyMeta && activeBodyMeta.kind !== 'empty'"
              class="w-1.5 h-1.5 rounded-full"
              style="background: var(--gk-teal);"
            />
          </button>
          <button
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer transition-colors"
            :style="activeSubTab === 'raw' ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
            @click="setSubTab('raw')"
          >
            Raw
          </button>
        </div>

        <!-- Contextual Controls for Headers/Query/Cookies OR Body -->
        <div v-if="activeSubTab === 'headers' || activeSubTab === 'query' || activeSubTab === 'cookies'" class="flex items-center gap-1.5">
          <input
            v-model="kvFilter"
            type="text"
            placeholder="过滤字段..."
            class="w-32 px-2 py-0.5 rounded text-[11px] focus:outline-none"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          />
          <button
            type="button"
            class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            :disabled="activeKvItems.length === 0"
            @click="copyAllKv"
          >
            {{ inlineCopied === 'all-kv' ? '✓ 已复制' : '复制全部' }}
          </button>
        </div>

        <div v-else-if="activeSubTab === 'body' && activeBodyMeta && activeBodyMeta.kind !== 'empty'" class="flex flex-wrap items-center gap-1.5">
          <span v-if="activeBodyMeta.contentType" class="font-mono-code text-[10.5px] max-w-[180px] truncate" style="color: var(--gk-dim);" :title="activeBodyMeta.contentType">
            {{ activeBodyMeta.contentType }}
          </span>

          <!-- JSON view mode switcher -->
          <div
            v-if="activeBodyMeta.kind === 'text' && activeBodyMeta.isJson"
            class="flex items-center p-0.5 rounded border text-[11px]"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <button
              type="button"
              class="px-2 py-0.5 rounded cursor-pointer"
              :style="bodyViewMode === 'code' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
              @click="bodyViewMode = 'code'"
            >
              高亮代码
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded cursor-pointer"
              :style="bodyViewMode === 'tree' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
              @click="bodyViewMode = 'tree'"
            >
              树形视图
            </button>
          </div>

          <button
            v-if="activeBodyMeta.kind === 'text' && activeBodyMeta.isJson && bodyViewMode === 'code'"
            type="button"
            class="px-2 py-0.5 rounded cursor-pointer"
            :style="prettyJson ? 'background: rgba(63, 182, 198, 0.14); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.35);' : 'border: 1px solid var(--gk-border); color: var(--gk-muted);'"
            @click="prettyJson = !prettyJson"
          >
            {{ prettyJson ? '已格式化' : '原始文本' }}
          </button>

          <template v-if="activeBodyMeta.kind === 'text' && activeBodyMeta.isJson && bodyViewMode === 'tree'">
            <button
              type="button"
              class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
              style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
              @click="treeExpandSignal++"
            >
              全展开
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
              style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
              @click="treeCollapseSignal++"
            >
              全收起
            </button>
          </template>

          <div
            v-if="activeBodyMeta.kind === 'binary'"
            class="flex items-center p-0.5 rounded border text-[11px]"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <button
              type="button"
              class="px-2 py-0.5 rounded cursor-pointer"
              :style="binaryViewMode === 'hex' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
              @click="binaryViewMode = 'hex'"
            >
              Hex
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded cursor-pointer"
              :style="binaryViewMode === 'base64' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
              @click="binaryViewMode = 'base64'"
            >
              Base64
            </button>
          </div>

          <button
            v-if="activeBodyMeta.kind !== 'image'"
            type="button"
            class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            @click="copyActiveBody"
          >
            {{ inlineCopied === 'body' ? '✓ 已复制' : '复制 Body' }}
          </button>
        </div>

        <div v-else-if="activeSubTab === 'raw'" class="flex items-center gap-1.5">
          <button
            type="button"
            class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            @click="copyTextWithBadge(cmPayload.doc, 'raw')"
          >
            {{ inlineCopied === 'raw' ? '✓ 已复制' : '复制 Raw' }}
          </button>
        </div>
      </div>

      <!-- Main Tab Content Area -->
      <div class="flex-1 flex flex-col min-h-0 overflow-hidden">
        <!-- Key-Value Table (Headers / Query / Cookies) -->
        <div
          v-if="mainTab !== 'ws' && (activeSubTab === 'headers' || activeSubTab === 'query' || activeSubTab === 'cookies')"
          class="flex-1 min-h-0 overflow-auto"
        >
          <div
            v-if="activeKvItems.length === 0"
            class="h-full flex items-center justify-center text-xs select-none"
            style="color: var(--gk-dim);"
          >
            {{ kvFilter ? '没有匹配的字段' : activeSubTab === 'headers' ? '无 Header 数据' : activeSubTab === 'query' ? '无 Query 查询参数' : '无 Cookie 数据' }}
          </div>
          <table v-else class="w-full border-collapse text-xs font-mono-code">
            <thead>
              <tr class="border-b text-left" style="background: var(--gk-left); border-color: var(--gk-divider); color: var(--gk-dim);">
                <th class="py-1.5 px-3 font-medium w-[34%]">名称 (Name)</th>
                <th class="py-1.5 px-3 font-medium">值 (Value)</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="(kv, idx) in activeKvItems"
                :key="`${kv.key}-${idx}`"
                class="group border-b hover:bg-[var(--gk-hover)] align-top"
                style="border-color: var(--gk-divider);"
              >
                <td class="py-1.5 px-3 select-text break-all font-medium" style="color: var(--gk-teal);">
                  {{ kv.key }}
                </td>
                <td class="py-1.5 px-3 select-text break-all relative pr-14" style="color: var(--gk-text);">
                  <span>{{ kv.value }}</span>
                  <button
                    type="button"
                    class="absolute right-2 top-1 px-1.5 py-0.5 rounded text-[10px] opacity-0 group-hover:opacity-100 hover:bg-[var(--gk-toolbar)] cursor-pointer"
                    style="color: var(--gk-muted); border: 1px solid var(--gk-border);"
                    @click="copyTextWithBadge(`${kv.key}: ${kv.value}`, `kv-${idx}`)"
                  >
                    {{ inlineCopied === `kv-${idx}` ? '✓' : '复制' }}
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <!-- Body / Raw Views -->
        <div v-if="mainTab !== 'ws' && (activeSubTab === 'body' || activeSubTab === 'raw')" class="flex-1 flex flex-col min-h-0 overflow-hidden">
          <!-- Body Truncated Amber Notice -->
          <div
            v-if="activeSubTab === 'body' && activeBodyMeta?.truncated"
            class="px-3.5 py-1.5 border-b text-[11px] shrink-0 flex items-center justify-between gap-2"
            style="background: rgba(226, 164, 59, 0.14); border-color: rgba(226, 164, 59, 0.35); color: var(--gk-amber);"
          >
            <span>
              ⚠ Body 超过内存捕获上限（2 MB）或为流式数据，已截断展示前段内容（总大小 {{ formatBytes(activeBodyMeta.rawSize) }}，原始连接透传不受影响）。
            </span>
          </div>

          <!-- Empty Body State -->
          <div
            v-if="activeSubTab === 'body' && activeBodyMeta?.kind === 'empty'"
            class="flex-1 flex items-center justify-center text-xs select-none"
            style="color: var(--gk-dim);"
          >
            {{ activeSide === 'request' ? '此请求无请求体 (Body)' : '此响应无响应体 (Body)' }}
          </div>

          <!-- Image Preview -->
          <div
            v-else-if="activeSubTab === 'body' && activeBodyMeta?.kind === 'image'"
            class="flex-1 min-h-0 overflow-auto p-4 flex flex-col items-center justify-center gap-3"
          >
            <div
              class="p-3 rounded-lg border max-w-full overflow-auto"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <img
                :src="activeBodyMeta.imageSrc"
                alt="响应图片预览"
                class="max-w-full max-h-[380px] object-contain block"
              />
            </div>
            <div class="text-[11px] font-mono-code" style="color: var(--gk-muted);">
              {{ activeBodyMeta.contentType }} · {{ formatBytes(activeBodyMeta.rawSize) }}
            </div>
          </div>

          <!-- Binary Hex / Base64 Summary -->
          <div
            v-else-if="activeSubTab === 'body' && activeBodyMeta?.kind === 'binary'"
            class="flex-1 flex flex-col min-h-0 overflow-hidden"
          >
            <div
              class="px-3.5 py-1.5 border-b text-[11px] flex items-center justify-between gap-2 shrink-0"
              style="background: var(--gk-inset); border-color: var(--gk-divider); color: var(--gk-muted);"
            >
              <span>
                二进制载荷 · 捕获大小 <strong style="color: var(--gk-text);">{{ formatBytes(activeBinaryDump.byteLength || activeBodyMeta.rawSize) }}</strong>
              </span>
              <span v-if="binaryViewMode === 'hex' && activeBinaryDump.truncatedHex" style="color: var(--gk-amber);">
                Hex 仅展示前 16 KB
              </span>
            </div>
            <pre
              class="flex-1 m-0 p-3.5 overflow-auto font-mono-code text-[11.5px] leading-5 select-text whitespace-pre"
              style="color: var(--gk-text);"
            >{{ binaryViewMode === 'hex' ? activeBinaryDump.text : activeBodyMeta.base64 }}</pre>
          </div>

          <!-- JSON Collapsible Tree -->
          <div
            v-else-if="activeSubTab === 'body' && activeBodyMeta?.kind === 'text' && activeBodyMeta.isJson && bodyViewMode === 'tree'"
            class="flex-1 min-h-0 overflow-auto p-3.5"
          >
            <JsonTreeNode
              :value="activeBodyMeta.parsedValue"
              :depth="0"
              :expand-signal="treeExpandSignal"
              :collapse-signal="treeCollapseSignal"
              :is-last="true"
              @copy-value="copyTextWithBadge($event, 'tree-node')"
            />
          </div>

          <!-- CodeMirror 6 Mount (kept alive while detail is present so tab switches preserve CM cleanly) -->
          <div
            v-show="showCmViewer"
            ref="cmMount"
            class="flex-1 min-h-0 overflow-hidden"
          />
        </div>

        <!-- WebSocket Frames View -->
        <div v-if="mainTab === 'ws'" class="flex-1 flex flex-col min-h-0 overflow-hidden">
          <div
            class="px-3.5 py-1.5 border-b flex flex-wrap items-center justify-between gap-2 text-[11.5px] shrink-0"
            style="background: var(--gk-left); border-color: var(--gk-divider);"
          >
            <div class="flex items-center gap-1">
              <button
                type="button"
                class="px-2 py-0.5 rounded cursor-pointer"
                :style="wsDirectionFilter === 'all' ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="wsDirectionFilter = 'all'"
              >
                全部 ({{ detail.wsFrames.length }})
              </button>
              <button
                type="button"
                class="px-2 py-0.5 rounded cursor-pointer"
                :style="wsDirectionFilter === 'send' ? 'background: rgba(63, 182, 198, 0.18); color: var(--gk-teal); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="wsDirectionFilter = 'send'"
              >
                ↑ 发送
              </button>
              <button
                type="button"
                class="px-2 py-0.5 rounded cursor-pointer"
                :style="wsDirectionFilter === 'recv' ? 'background: rgba(56, 161, 105, 0.18); color: var(--gk-green); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="wsDirectionFilter = 'recv'"
              >
                ↓ 接收
              </button>
            </div>
            <input
              v-model="wsKeyword"
              type="text"
              placeholder="搜索帧内容..."
              class="w-40 px-2 py-0.5 rounded text-[11px] focus:outline-none"
              style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
            />
          </div>

          <div v-if="filteredWsFrames.length === 0" class="flex-1 flex items-center justify-center text-xs" style="color: var(--gk-dim);">
            {{ detail.wsFrames.length === 0 ? '暂无 WebSocket 消息帧（等待连接收发消息...）' : '没有匹配的 WebSocket 消息帧' }}
          </div>

          <div v-else class="flex-1 flex flex-col min-h-0 overflow-hidden divide-y" style="border-color: var(--gk-border);">
            <!-- Frames list -->
            <div class="flex-1 min-h-[120px] overflow-auto">
              <div
                v-for="frame in filteredWsFrames"
                :key="frame.id"
                class="px-3 py-1.5 border-b flex items-center gap-2 text-xs cursor-pointer hover:bg-[var(--gk-hover)]"
                :style="{
                  borderColor: 'var(--gk-divider)',
                  background: selectedWsFrame?.id === frame.id ? 'var(--gk-select)' : 'transparent'
                }"
                @click="selectedWsFrameId = frame.id"
              >
                <span class="font-mono-code text-[10.5px] w-8 shrink-0" style="color: var(--gk-dim);">#{{ frame.seq }}</span>
                <span
                  class="px-1.5 py-0.5 rounded font-mono-code text-[10px] font-semibold shrink-0"
                  :style="
                    frame.direction === 'send'
                      ? 'background: rgba(63, 182, 198, 0.16); color: var(--gk-teal);'
                      : 'background: rgba(56, 161, 105, 0.16); color: var(--gk-green);'
                  "
                >
                  {{ frame.direction === 'send' ? '↑ 发送' : '↓ 接收' }}
                </span>
                <span
                  class="px-1.5 py-0.5 rounded font-mono-code text-[10px] uppercase shrink-0"
                  style="background: var(--gk-toolbar); color: var(--gk-muted);"
                >
                  {{ frame.type }}
                </span>
                <span class="flex-1 font-mono-code text-[11.5px] truncate" style="color: var(--gk-text);">
                  {{ frame.payload || `[Binary ${formatBytes(frame.size)}]` }}
                </span>
                <span v-if="frame.truncated" class="text-[10px] shrink-0" style="color: var(--gk-amber);">截断</span>
                <span class="font-mono-code text-[10.5px] shrink-0" style="color: var(--gk-dim);">{{ formatBytes(frame.size) }}</span>
                <span class="font-mono-code text-[10.5px] shrink-0" style="color: var(--gk-dim);">{{ formatTimeMs(frame.timestampMs) }}</span>
              </div>
            </div>

            <!-- Selected WS frame payload inspector -->
            <div v-if="selectedWsFrame" class="h-[42%] min-h-[120px] flex flex-col overflow-hidden" style="background: var(--gk-inset);">
              <div
                class="px-3 py-1.5 border-b flex items-center justify-between gap-2 text-[11px] shrink-0"
                style="background: var(--gk-left); border-color: var(--gk-divider);"
              >
                <div class="flex items-center gap-2">
                  <span class="font-semibold" style="color: var(--gk-text);">帧 #{{ selectedWsFrame.seq }} 载荷详情</span>
                  <span class="font-mono-code" style="color: var(--gk-dim);">Opcode {{ selectedWsFrame.opcode }} · {{ formatBytes(selectedWsFrame.size) }}</span>
                  <span v-if="selectedWsFrame.truncated" style="color: var(--gk-amber);">（单帧超 256KB 已截断）</span>
                </div>
                <div class="flex items-center gap-1.5">
                  <button
                    v-if="selectedWsFrameFormatted.isJson"
                    type="button"
                    class="px-2 py-0.5 rounded cursor-pointer"
                    style="background: rgba(177, 92, 230, 0.16); color: var(--gk-purple); border: 1px solid rgba(177, 92, 230, 0.35);"
                    @click="emit('send-to-json', selectedWsFrame.payload)"
                  >
                    发送到 JSON 转换
                  </button>
                  <button
                    type="button"
                    class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                    style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                    @click="copyTextWithBadge(selectedWsFrameFormatted.text, 'ws-frame')"
                  >
                    {{ inlineCopied === 'ws-frame' ? '✓ 已复制' : '复制载荷' }}
                  </button>
                </div>
              </div>
              <pre
                class="flex-1 m-0 p-3 overflow-auto font-mono-code text-[12px] leading-5 whitespace-pre-wrap break-all select-text"
                style="color: var(--gk-text);"
              >{{ selectedWsFrameFormatted.text || '(空帧)' }}</pre>
            </div>
          </div>
        </div>
      </div>
    </template>
  </section>
</template>
