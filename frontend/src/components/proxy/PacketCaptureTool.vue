<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as api from '../../api/wails'
import type {
  ProxyEntryDetail,
  ProxyEntrySummary,
  ProxyKeyValue,
  ProxyRuleType,
  ProxyThrottlePreset
} from '../../api/wails'
import {
  useProxyStore,
  type ProxyContentCategoryFilter,
  type ProxyStatusGroupFilter
} from '../../stores/proxy'
import UiCheckbox from '../UiCheckbox.vue'
import AppFilterModal from './AppFilterModal.vue'
import BreakpointDrawer from './BreakpointDrawer.vue'
import CertAndProxyModal from './CertAndProxyModal.vue'
import ComposerModal from './ComposerModal.vue'
import MobileConnectModal from './MobileConnectModal.vue'
import RequestDetailPane from './RequestDetailPane.vue'
import RulesDrawer from './RulesDrawer.vue'

const props = defineProps<{
  sidebarCollapsed: boolean
}>()

const emit = defineEmits<{
  (e: 'toggle-sidebar'): void
  (e: 'send-to-json', jsonText: string): void
}>()

const proxy = useProxyStore()

// Clean seed contracts for Task 13 drawers & modals
export interface ProxyRuleDraftSeed {
  type: ProxyRuleType
  method: string
  url: string
  host: string
  path: string
  status?: number
  contentType?: string
  headers?: ProxyKeyValue[]
  body?: string
}

export interface ProxyComposerSeed {
  method: string
  url: string
  headers: ProxyKeyValue[]
  body: string
  bodyBase64?: string
}

export type CertModalSection = 'cert' | 'upstream' | 'https' | 'throttle' | 'limits'

// Drawer / Modal states wired for Task 13
const rulesDrawerOpen = ref(false)
const ruleDraftSeed = ref<ProxyRuleDraftSeed | null>(null)
const breakpointDrawerOpen = ref(false)
const composerModalOpen = ref(false)
const composerSeed = ref<ProxyComposerSeed | null>(null)
const certModalOpen = ref(false)
const certModalInitialTab = ref<CertModalSection>('cert')
const mobileModalOpen = ref(false)
const appFilterModalOpen = ref(false)
const leftGroupTab = ref<'app' | 'domain'>('app')

// Toast notification inside workbench
const toastState = ref<{ type: 'success' | 'info' | 'warning' | 'error'; message: string } | null>(null)
let toastTimer: ReturnType<typeof setTimeout> | null = null

function showToast(type: 'success' | 'info' | 'warning' | 'error', message: string, durationMs = 2600) {
  toastState.value = { type, message }
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = setTimeout(() => {
    toastState.value = null
  }, durationMs)
}

// Resizable pane dimensions
const workbenchRef = ref<HTMLElement | null>(null)
const leftWidth = ref(196)
const rightWidth = ref(440)
let activeDrag: { kind: 'left' | 'right'; startX: number; startWidth: number } | null = null

function startResize(kind: 'left' | 'right', ev: MouseEvent) {
  ev.preventDefault()
  activeDrag = {
    kind,
    startX: ev.clientX,
    startWidth: kind === 'left' ? leftWidth.value : rightWidth.value
  }
  window.addEventListener('mousemove', onResizeMove)
  window.addEventListener('mouseup', stopResize)
}

function onResizeMove(ev: MouseEvent) {
  if (!activeDrag) return
  const totalWidth = workbenchRef.value?.clientWidth || 1200
  if (activeDrag.kind === 'left') {
    const next = activeDrag.startWidth + (ev.clientX - activeDrag.startX)
    leftWidth.value = Math.max(168, Math.min(340, next))
  } else {
    const maxRight = Math.max(340, totalWidth - leftWidth.value - 280)
    const next = activeDrag.startWidth - (ev.clientX - activeDrag.startX)
    rightWidth.value = Math.max(300, Math.min(maxRight, next))
  }
}

function stopResize() {
  activeDrag = null
  window.removeEventListener('mousemove', onResizeMove)
  window.removeEventListener('mouseup', stopResize)
}

// Filter option definitions
const METHOD_OPTIONS = ['', 'GET', 'POST', 'PUT', 'DELETE', 'PATCH', 'OPTIONS', 'HEAD', 'CONNECT']

const STATUS_PILLS: Array<{ id: ProxyStatusGroupFilter; label: string }> = [
  { id: 'all', label: '全部' },
  { id: '2xx', label: '2xx' },
  { id: '3xx', label: '3xx' },
  { id: '4xx', label: '4xx' },
  { id: '5xx', label: '5xx' },
  { id: 'error', label: '错误' }
]

const CATEGORY_PILLS: Array<{ id: ProxyContentCategoryFilter; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'json', label: 'JSON' },
  { id: 'html', label: 'HTML' },
  { id: 'js', label: 'JS' },
  { id: 'css', label: 'CSS' },
  { id: 'image', label: '图片' },
  { id: 'ws', label: 'WS' }
]

const THROTTLE_OPTIONS: Array<{ id: ProxyThrottlePreset; label: string }> = [
  { id: 'none', label: '不限速' },
  { id: 'wifi', label: 'Wi-Fi' },
  { id: '4g', label: '4G' },
  { id: '3g', label: '3G' },
  { id: 'custom', label: '自定义' }
]

const activeRuleCount = computed(() => {
  let count = 0
  for (const g of proxy.config.ruleGroups || []) {
    if (!g.enabled) continue
    for (const r of g.rules || []) {
      if (r.enabled) count += 1
    }
  }
  return count
})

const hasActiveFilters = computed(() => {
  const f = proxy.filters
  return Boolean(
    f.app ||
      f.domain ||
      f.method ||
      f.keyword.trim() ||
      f.statusGroup !== 'all' ||
      f.contentCategory !== 'all'
  )
})

const appFilterLabel = computed(() => {
  if (proxy.config.appFilterMode === 'selected_only' && (proxy.config.selectedApps || []).length > 0) {
    const list = proxy.config.selectedApps
    if (list.length === 1) return `仅抓: ${list[0]}`
    return `仅抓 ${list.length} 个应用`
  }
  return '全部应用'
})

const currentThrottlePreset = computed<ProxyThrottlePreset>(() => {
  if (!proxy.config.throttle.enabled) return 'none'
  const p = (proxy.config.throttle.preset || 'none') as ProxyThrottlePreset
  return p === 'wifi' || p === '4g' || p === '3g' || p === 'custom' ? p : 'none'
})

const upstreamShortLabel = computed(() => {
  const kind = (proxy.status.upstreamKind || '').toLowerCase()
  const label = (proxy.status.upstreamLabel || '').trim()
  if (kind === 'pac') return 'PAC 分流'
  if (!label || label === '直连') return '直连'
  if (label.startsWith('自动串联')) return label.replace(/^自动串联\s*/, '串联 ')
  return `串联 ${label}`
})

const httpsModeLabel = computed(() => {
  if (!proxy.config.httpsDecryptEnabled) return 'HTTPS: 已关闭'
  return proxy.config.httpsDecryptMode === 'whitelist_only' ? 'HTTPS: 仅白名单' : 'HTTPS: 全部解密'
})

// Lightweight virtual scrolling table
const ROW_HEIGHT = 30
const OVERSCAN = 8
const tableHeaderRef = ref<HTMLElement | null>(null)
const listContainerRef = ref<HTMLElement | null>(null)
const scrollTop = ref(0)
const viewportHeight = ref(420)
const followTail = ref(true)
let listResizeObserver: ResizeObserver | null = null

const totalFilteredCount = computed(() => proxy.filteredEntries.length)
const lastFilteredTailKey = computed(() => {
  const list = proxy.filteredEntries
  if (list.length === 0) return ''
  const last = list[list.length - 1]
  return `${last.id}:${last.seq}`
})
const virtualStartIdx = computed(() => Math.max(0, Math.floor(scrollTop.value / ROW_HEIGHT) - OVERSCAN))
const virtualEndIdx = computed(() =>
  Math.min(totalFilteredCount.value, Math.ceil((scrollTop.value + viewportHeight.value) / ROW_HEIGHT) + OVERSCAN)
)
const visibleRows = computed(() =>
  proxy.filteredEntries.slice(virtualStartIdx.value, virtualEndIdx.value)
)
const topSpacerHeight = computed(() => virtualStartIdx.value * ROW_HEIGHT)
const bottomSpacerHeight = computed(() => Math.max(0, (totalFilteredCount.value - virtualEndIdx.value) * ROW_HEIGHT))

function onListScroll() {
  closeContextMenu()
  const el = listContainerRef.value
  if (!el) return
  if (tableHeaderRef.value && tableHeaderRef.value.scrollLeft !== el.scrollLeft) {
    tableHeaderRef.value.scrollLeft = el.scrollLeft
  }
  scrollTop.value = el.scrollTop
  followTail.value = el.scrollHeight - el.scrollTop - el.clientHeight < ROW_HEIGHT * 2
}

function syncViewportHeight() {
  if (listContainerRef.value) {
    viewportHeight.value = listContainerRef.value.clientHeight || 420
  }
  const totalWidth = workbenchRef.value?.clientWidth
  if (totalWidth && totalWidth > 0) {
    const minCenter = Math.min(490, Math.max(260, totalWidth - leftWidth.value - 308))
    const maxRight = Math.max(300, totalWidth - leftWidth.value - minCenter - 8)
    if (rightWidth.value > maxRight) {
      rightWidth.value = maxRight
    }
  }
}

watch(
  [() => proxy.filteredEntries.length, lastFilteredTailKey],
  async ([nextLen, nextTailKey], [prevLen, prevTailKey]) => {
    await nextTick()
    const el = listContainerRef.value
    if (!el) return
    const maxScroll = Math.max(0, nextLen * ROW_HEIGHT - el.clientHeight)
    if (el.scrollTop > maxScroll) {
      el.scrollTop = maxScroll
      scrollTop.value = maxScroll
    } else if (
      proxy.status.running &&
      followTail.value &&
      nextLen > 0 &&
      (nextLen > (prevLen || 0) || nextTailKey !== prevTailKey)
    ) {
      el.scrollTop = maxScroll
      scrollTop.value = maxScroll
    }
  }
)

// Keyboard arrow navigation inside the virtual list
function handleListKeyDown(ev: KeyboardEvent) {
  if (ev.key !== 'ArrowDown' && ev.key !== 'ArrowUp') return
  const list = proxy.filteredEntries
  if (list.length === 0) return
  ev.preventDefault()
  const curIdx = list.findIndex((item) => item.id === proxy.selectedId)
  const nextIdx =
    ev.key === 'ArrowDown'
      ? Math.min(list.length - 1, curIdx < 0 ? 0 : curIdx + 1)
      : Math.max(0, curIdx < 0 ? 0 : curIdx - 1)
  const target = list[nextIdx]
  if (!target) return
  void proxy.selectEntry(target.id)
  const el = listContainerRef.value
  if (el) {
    const rowTop = nextIdx * ROW_HEIGHT
    const rowBottom = rowTop + ROW_HEIGHT
    if (rowTop < el.scrollTop) {
      el.scrollTop = rowTop
      scrollTop.value = rowTop
    } else if (rowBottom > el.scrollTop + el.clientHeight) {
      const nextScroll = rowBottom - el.clientHeight
      el.scrollTop = nextScroll
      scrollTop.value = nextScroll
    }
  }
}

// Context menu
const contextMenu = ref<{ open: boolean; x: number; y: number; entry: ProxyEntrySummary | null }>({
  open: false,
  x: 0,
  y: 0,
  entry: null
})

function openContextMenu(ev: MouseEvent, entry: ProxyEntrySummary) {
  void proxy.selectEntry(entry.id)
  const menuWidth = 228
  const menuHeight = 300
  const maxX = Math.max(8, window.innerWidth - menuWidth - 8)
  const maxY = Math.max(8, window.innerHeight - menuHeight - 8)
  contextMenu.value = {
    open: true,
    x: Math.min(ev.clientX, maxX),
    y: Math.min(ev.clientY, maxY),
    entry
  }
}

function closeContextMenu() {
  if (contextMenu.value.open) {
    contextMenu.value = { open: false, x: 0, y: 0, entry: null }
  }
}

function onGlobalKeyDown(ev: KeyboardEvent) {
  if (ev.key === 'Escape') {
    closeContextMenu()
    closeRulesDrawer()
    breakpointDrawerOpen.value = false
    composerModalOpen.value = false
    certModalOpen.value = false
    mobileModalOpen.value = false
    appFilterModalOpen.value = false
  }
}

onMounted(() => {
  void proxy.init()
  syncViewportHeight()
  if (listContainerRef.value && typeof ResizeObserver !== 'undefined') {
    listResizeObserver = new ResizeObserver(() => syncViewportHeight())
    listResizeObserver.observe(listContainerRef.value)
    if (workbenchRef.value) {
      listResizeObserver.observe(workbenchRef.value)
    }
  }
  window.addEventListener('click', closeContextMenu)
  window.addEventListener('keydown', onGlobalKeyDown)
})

onBeforeUnmount(() => {
  stopResize()
  listResizeObserver?.disconnect()
  listResizeObserver = null
  window.removeEventListener('click', closeContextMenu)
  window.removeEventListener('keydown', onGlobalKeyDown)
  if (toastTimer) clearTimeout(toastTimer)
})

// Toolbar Actions
async function toggleCapture() {
  if (proxy.status.running) {
    await proxy.stop()
    if (proxy.errorMessage) {
      showToast('error', `停止抓包失败：${proxy.errorMessage}`, 3500)
    } else {
      showToast('info', '已停止抓包并还原系统代理')
    }
  } else {
    await proxy.start()
    if (proxy.errorMessage) {
      showToast('error', `启动抓包失败：${proxy.errorMessage}`, 3500)
    } else {
      showToast('success', `抓包监听已启动 (${proxy.status.listenAddr})`)
    }
  }
}

async function handleToggleSystemProxy() {
  const next = !proxy.status.systemProxyEnabled
  await proxy.toggleSystemProxy(next)
  if (proxy.errorMessage) {
    showToast('error', proxy.errorMessage, 3500)
  } else {
    showToast('info', next ? '已接管系统代理' : '已还原系统代理')
  }
}

async function toggleHttpsDecryptMode() {
  const nextMode =
    proxy.config.httpsDecryptMode === 'whitelist_only' ? 'all_except_blacklist' : 'whitelist_only'
  await proxy.saveConfig({
    ...proxy.config,
    httpsDecryptEnabled: true,
    httpsDecryptMode: nextMode
  })
  if (proxy.errorMessage) {
    showToast('error', proxy.errorMessage, 3500)
  } else {
    showToast('info', nextMode === 'whitelist_only' ? 'HTTPS 解密模式已切换为「仅白名单」' : 'HTTPS 解密模式已切换为「全部解密（排除黑名单）」')
  }
}

async function toggleBreakpointMaster() {
  const next = !proxy.config.breakpointsEnabled
  await proxy.saveConfig({
    ...proxy.config,
    breakpointsEnabled: next
  })
  if (proxy.errorMessage) {
    showToast('error', proxy.errorMessage, 3500)
  } else {
    showToast('info', next ? '已开启断点拦截总开关' : '已关闭断点拦截总开关')
  }
}

async function onSelectThrottlePreset(ev: Event) {
  const val = (ev.target as HTMLSelectElement).value as ProxyThrottlePreset
  if (val === 'none') {
    await proxy.updateThrottle({
      ...proxy.config.throttle,
      enabled: false,
      preset: 'none'
    })
    if (proxy.errorMessage) {
      showToast('error', `关闭限速失败：${proxy.errorMessage}`, 3500)
    } else {
      showToast('info', '已关闭弱网限速')
    }
    return
  }
  if (val === 'custom') {
    await proxy.updateThrottle({
      ...proxy.config.throttle,
      enabled: true,
      preset: 'custom'
    })
    if (proxy.errorMessage) {
      showToast('error', `切换限速失败：${proxy.errorMessage}`, 3500)
    } else {
      openCertSettings('throttle')
    }
    return
  }
  await proxy.updateThrottle({
    ...proxy.config.throttle,
    enabled: true,
    preset: val
  })
  if (proxy.errorMessage) {
    showToast('error', `启用限速失败：${proxy.errorMessage}`, 3500)
  } else {
    showToast('info', `已启用限速预设：${val.toUpperCase()}`)
  }
}

async function toggleRuleGroup(groupId: string) {
  const nextGroups = proxy.config.ruleGroups.map((g) =>
    g.id === groupId ? { ...g, enabled: !g.enabled } : g
  )
  await proxy.saveRuleGroups(nextGroups)
  if (proxy.errorMessage) {
    showToast('error', proxy.errorMessage, 3500)
  }
}

async function handleImportHAR() {
  const imported = await proxy.importHAR()
  if (proxy.errorMessage) {
    showToast('error', `导入 HAR 失败：${proxy.errorMessage}`, 3500)
  } else if (imported.length > 0) {
    showToast('success', `已导入 ${imported.length} 条 HAR 记录`)
  }
}

async function handleExportHAR() {
  if (proxy.entries.length === 0) {
    showToast('warning', '当前没有可导出的抓包记录')
    return
  }
  if (hasActiveFilters.value && proxy.filteredEntries.length === 0) {
    showToast('warning', '当前筛选结果为空，没有可导出的记录')
    return
  }
  const ids = hasActiveFilters.value ? proxy.filteredEntries.map((e) => e.id) : []
  const filePath = await proxy.exportHAR(ids)
  if (proxy.errorMessage) {
    showToast('error', `导出 HAR 失败：${proxy.errorMessage}`, 3500)
  } else if (filePath) {
    showToast('success', `HAR 已导出：${filePath}`)
  }
}

async function handleClearEntries() {
  await proxy.clear()
  scrollTop.value = 0
  if (listContainerRef.value) listContainerRef.value.scrollTop = 0
  showToast('info', '已清空抓包列表')
}

// Detail & Context Menu Actions
function canReplaySummary(entry: ProxyEntrySummary): boolean {
  if (entry.isTunnel || (entry.method || '').toUpperCase() === 'CONNECT') return false
  if (entry.isWebSocket || entry.url.startsWith('ws://') || entry.url.startsWith('wss://')) return false
  return true
}

async function handleReplay(id: string) {
  closeContextMenu()
  const detail = await proxy.replay(id)
  if (detail) {
    showToast('success', `重发完成：${detail.method} ${detail.status || 'ERR'}`)
  } else if (proxy.errorMessage) {
    showToast('error', `重发失败：${proxy.errorMessage}`, 3500)
  }
}

async function handleCopyCurl(id: string) {
  closeContextMenu()
  const cmd = await proxy.copyCurl(id)
  if (!cmd) {
    if (proxy.errorMessage) showToast('error', `生成 cURL 失败：${proxy.errorMessage}`, 3500)
    return
  }
  try {
    await navigator.clipboard.writeText(cmd)
    showToast('success', 'cURL 命令已复制到剪贴板')
  } catch {
    showToast('warning', '剪贴板写入失败，请在详情面板手动复制')
  }
}

async function handleAddHttpsRule(host: string, listType: 'blacklist' | 'whitelist') {
  closeContextMenu()
  if (!host) return
  await proxy.addHttpsRule(host, listType)
  if (proxy.errorMessage) {
    showToast('error', proxy.errorMessage, 3500)
  } else {
    showToast(
      'success',
      listType === 'blacklist' ? `已将 ${host} 加入 HTTPS 透传黑名单` : `已将 ${host} 加入 HTTPS 解密白名单`
    )
  }
}

async function handleIgnoreUpstreamTls(host: string) {
  if (!host) return
  await proxy.addIgnoreTLSHost(host)
  if (proxy.errorMessage) {
    showToast('error', proxy.errorMessage, 3500)
  } else {
    showToast('success', `已忽略 ${host} 的上游自签名证书校验`)
  }
}

async function fetchEntryDetailSafe(entry: ProxyEntrySummary): Promise<ProxyEntryDetail | null> {
  if (proxy.selectedDetail?.id === entry.id) {
    return proxy.selectedDetail
  }
  try {
    return await api.proxyGetEntryDetail(entry.id)
  } catch {
    return null
  }
}

function openComposerFromDetail(detail: ProxyEntryDetail) {
  composerSeed.value = {
    method: detail.method || 'GET',
    url: detail.url,
    headers: (detail.reqHeaders || []).map((h) => ({ ...h })),
    body: detail.reqBody || '',
    bodyBase64: detail.reqBodyBase64
  }
  composerModalOpen.value = true
}

async function openComposerFromSummary(entry: ProxyEntrySummary) {
  closeContextMenu()
  const detail = await fetchEntryDetailSafe(entry)
  if (detail) {
    openComposerFromDetail(detail)
    return
  }
  composerSeed.value = {
    method: entry.method || 'GET',
    url: entry.url,
    headers: [],
    body: ''
  }
  composerModalOpen.value = true
}

function openBlankComposer() {
  composerSeed.value = {
    method: 'GET',
    url: 'https://',
    headers: [],
    body: ''
  }
  composerModalOpen.value = true
}

function openRulesDrawer(seed: ProxyRuleDraftSeed | null) {
  ruleDraftSeed.value = seed
  rulesDrawerOpen.value = true
}

function closeRulesDrawer() {
  rulesDrawerOpen.value = false
  ruleDraftSeed.value = null
}

function handleComponentToast(payload: { type: 'success' | 'info' | 'warning' | 'error'; message: string }) {
  showToast(payload.type, payload.message, payload.type === 'error' ? 3500 : 2600)
}

async function releaseAllBreakpointsQuick() {
  if (proxy.pendingBreakpoints.length === 0) return
  const ids = proxy.pendingBreakpoints.map((b) => b.id)
  await Promise.all(ids.map((id) => proxy.resolveBreakpoint({ id, action: 'continue' })))
  if (proxy.errorMessage) {
    showToast('error', `全部放行失败：${proxy.errorMessage}`, 3500)
  } else {
    showToast('success', `已放行全部 ${ids.length} 个挂起断点`)
  }
}

async function createRuleFromEntry(entry: ProxyEntrySummary, type: ProxyRuleType) {
  closeContextMenu()
  const detail = type === 'mock' ? await fetchEntryDetailSafe(entry) : null
  openRulesDrawer({
    type,
    method: entry.method || 'GET',
    url: entry.url,
    host: entry.host,
    path: entry.path,
    status: detail?.status || entry.status || 200,
    contentType: detail?.contentType || entry.contentType || 'application/json',
    headers: detail?.resHeaders ? detail.resHeaders.map((h) => ({ ...h })) : [],
    body: detail?.resBody || ''
  })
}

function openCertSettings(tab: CertModalSection = 'cert') {
  certModalInitialTab.value = tab
  void proxy.refreshCertStatus()
  certModalOpen.value = true
}

function openMobileModal() {
  void proxy.refreshLanAddresses()
  mobileModalOpen.value = true
}

function selectDomain(host: string) {
  proxy.filters.domain = proxy.filters.domain === host ? '' : host
}

// Formatting helpers for table rows
function formatBytes(bytes?: number): string {
  if (!bytes || bytes < 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)}K`
  return `${(bytes / (1024 * 1024)).toFixed(1)}M`
}

function shortContentType(entry: ProxyEntrySummary): string {
  if (entry.isWebSocket || entry.scheme === 'ws' || entry.scheme === 'wss') return 'WS'
  if (entry.isTunnel) return 'TUNNEL'
  const ct = (entry.contentType || '').split(';')[0].trim().toLowerCase()
  if (!ct) return '-'
  if (ct.includes('json')) return 'json'
  if (ct.includes('html')) return 'html'
  if (ct.includes('javascript') || ct.includes('ecmascript')) return 'js'
  if (ct.includes('css')) return 'css'
  if (ct.startsWith('image/')) return ct.slice(6).replace('+xml', '') || 'img'
  if (ct.includes('xml')) return 'xml'
  if (ct.includes('plain')) return 'text'
  if (ct.includes('form-urlencoded')) return 'form'
  if (ct.includes('octet-stream')) return 'bin'
  const slash = ct.indexOf('/')
  return slash >= 0 ? ct.slice(slash + 1, slash + 9) : ct.slice(0, 8)
}

function rowMethodColor(method: string): string {
  const m = (method || '').toUpperCase()
  if (m === 'GET') return 'var(--gk-blue)'
  if (m === 'POST') return 'var(--gk-green)'
  if (m === 'PUT' || m === 'PATCH') return 'var(--gk-amber)'
  if (m === 'DELETE') return 'var(--gk-red)'
  if (m === 'CONNECT') return 'var(--gk-purple)'
  return 'var(--gk-muted)'
}

function rowStatusColor(entry: ProxyEntrySummary): string {
  if (entry.hasError || entry.status === 0) return 'var(--gk-red)'
  if (entry.status === 101) return 'var(--gk-purple)'
  if (entry.status >= 200 && entry.status < 300) return 'var(--gk-green)'
  if (entry.status >= 300 && entry.status < 400) return 'var(--gk-teal)'
  if (entry.status >= 400 && entry.status < 500) return 'var(--gk-amber)'
  return 'var(--gk-red)'
}
</script>

<template>
  <section class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden relative" style="background: var(--gk-canvas); color: var(--gk-text);">
    <!-- Top Compact Control Bar -->
    <div
      class="px-3 py-2 border-b flex flex-wrap items-center justify-between gap-2 shrink-0 select-none text-xs"
      style="background: var(--gk-toolbar); border-color: var(--gk-border);"
    >
      <!-- Left Primary Capture Controls -->
      <div class="flex flex-wrap items-center gap-1.5">
        <!-- Start / Stop Capture Toggle -->
        <button
          type="button"
          class="px-2.5 py-1 rounded-md font-semibold cursor-pointer inline-flex items-center gap-1.5 disabled:opacity-50 transition-colors"
          :style="
            proxy.status.running
              ? 'background: rgba(224, 93, 93, 0.18); color: var(--gk-red); border: 1px solid rgba(224, 93, 93, 0.5);'
              : 'background: var(--gk-green-btn-active); color: #ffffff; border: 1px solid rgba(56, 161, 105, 0.55);'
          "
          :disabled="proxy.busy"
          :title="
            proxy.status.running
              ? `正在监听 ${proxy.status.listenAddr}，点击停止抓包（离开抓包页面时也将自动停抓并还原系统代理）`
              : `点击启动抓包监听（默认端口 ${proxy.config.port}，离开抓包页面时会自动停止抓包并还原系统代理）`
          "
          @click="toggleCapture"
        >
          <span
            class="w-2 h-2 rounded-full shrink-0"
            :class="proxy.status.running ? 'animate-pulse' : ''"
            :style="{ background: proxy.status.running ? 'var(--gk-red)' : '#ffffff' }"
          />
          <span v-if="proxy.status.running" class="font-mono-code">停止抓包 · :{{ proxy.status.port }}</span>
          <span v-else>开始抓包</span>
        </button>

        <!-- System Proxy Toggle + Chained Upstream / PAC Indicator -->
        <button
          type="button"
          class="px-2.5 py-1 rounded-md cursor-pointer inline-flex items-center gap-1.5 disabled:opacity-50 transition-colors"
          :style="
            proxy.status.systemProxyEnabled
              ? 'background: rgba(76, 139, 245, 0.16); color: var(--gk-blue); border: 1px solid rgba(76, 139, 245, 0.42);'
              : 'background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);'
          "
          :disabled="proxy.busy"
          :title="
            [
              proxy.status.systemProxyEnabled ? '系统代理已接管，点击还原原系统代理' : '点击一键接管系统代理',
              `当前上游：${proxy.status.upstreamLabel}`,
              proxy.status.pacError ? `PAC 提示：${proxy.status.pacError}` : ''
            ]
              .filter(Boolean)
              .join('\n')
          "
          @click="handleToggleSystemProxy"
        >
          <span
            class="w-1.5 h-1.5 rounded-full shrink-0"
            :style="{ background: proxy.status.systemProxyEnabled ? 'var(--gk-blue)' : 'var(--gk-dim)' }"
          />
          <span>系统代理</span>
          <span
            v-if="proxy.status.systemProxyEnabled"
            class="px-1 py-0 rounded text-[10.5px] font-medium max-w-[140px] truncate"
            style="background: rgba(76, 139, 245, 0.16); color: var(--gk-text);"
          >
            {{ upstreamShortLabel }}
          </span>
          <span
            v-if="proxy.status.pacError"
            class="px-1 rounded text-[10px] font-bold"
            style="background: rgba(226, 164, 59, 0.22); color: var(--gk-amber);"
          >
            !
          </span>
        </button>

        <!-- App Filter Selection Pill -->
        <button
          type="button"
          class="px-2.5 py-1 rounded-md cursor-pointer inline-flex items-center gap-1.5 transition-colors hover:bg-[var(--gk-hover)]"
          :style="
            proxy.config.appFilterMode === 'selected_only' && (proxy.config.selectedApps || []).length > 0
              ? 'background: rgba(56, 161, 105, 0.16); color: var(--gk-green); border: 1px solid rgba(56, 161, 105, 0.45); font-weight: 600;'
              : 'background: var(--gk-inset); color: var(--gk-text); border: 1px solid var(--gk-border);'
          "
          :title="
            proxy.config.appFilterMode === 'selected_only' && (proxy.config.selectedApps || []).length > 0
              ? `当前仅抓取选定应用：${(proxy.config.selectedApps || []).join('、')}（未选中应用静默透传）`
              : '点击选择只抓指定应用（例如只抓 Chrome / 微信 / node）'
          "
          @click="appFilterModalOpen = true"
        >
          <span>应用</span>
          <span class="max-w-[120px] truncate">{{ appFilterLabel }}</span>
        </button>

        <!-- HTTPS Decrypt Mode Quick Pill -->
        <button
          type="button"
          class="px-2.5 py-1 rounded-md cursor-pointer transition-colors hover:bg-[var(--gk-hover)]"
          :style="
            proxy.config.httpsDecryptMode === 'whitelist_only'
              ? 'background: rgba(226, 164, 59, 0.14); color: var(--gk-amber); border: 1px solid rgba(226, 164, 59, 0.4);'
              : 'background: rgba(63, 182, 198, 0.14); color: var(--gk-teal); border: 1px solid rgba(63, 182, 198, 0.38);'
          "
          :title="`点击切换 HTTPS 解密模式（当前黑名单 ${(proxy.config.httpsBlacklist || []).length} 项 / 白名单 ${(proxy.config.httpsWhitelist || []).length} 项）`"
          @click="toggleHttpsDecryptMode"
        >
          {{ httpsModeLabel }}
        </button>

        <!-- Breakpoint Master Toggle + Pending Counter -->
        <div
          class="inline-flex items-center rounded-md border overflow-hidden"
          style="background: var(--gk-inset); border-color: var(--gk-border);"
        >
          <button
            type="button"
            class="px-2 py-1 cursor-pointer inline-flex items-center gap-1 hover:bg-[var(--gk-hover)] transition-colors"
            :style="
              proxy.config.breakpointsEnabled
                ? 'color: var(--gk-text);'
                : 'color: var(--gk-dim);'
            "
            title="开启或关闭实时断点拦截总开关"
            @click="toggleBreakpointMaster"
          >
            <span
              class="w-1.5 h-1.5 rounded-full"
              :style="{ background: proxy.config.breakpointsEnabled ? 'var(--gk-amber)' : 'var(--gk-dim)' }"
            />
            <span>断点{{ proxy.config.breakpointsEnabled ? '开' : '关' }}</span>
          </button>
          <button
            type="button"
            class="px-2 py-1 border-l cursor-pointer inline-flex items-center gap-1 font-medium transition-colors"
            :style="
              proxy.pendingBreakpointCount > 0
                ? 'background: #ef4444; color: #ffffff; border-color: #ef4444;'
                : 'color: var(--gk-muted); border-color: var(--gk-border);'
            "
            title="打开实时断点待放行队列"
            @click="breakpointDrawerOpen = true"
          >
            <span v-if="proxy.pendingBreakpointCount > 0" class="font-mono-code font-bold animate-pulse">
              待放行 {{ proxy.pendingBreakpointCount }}
            </span>
            <span v-else>队列 (0)</span>
          </button>
        </div>

        <!-- Rules Drawer Button -->
        <button
          type="button"
          class="px-2.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer inline-flex items-center gap-1"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          title="管理 Map Remote / Map Local / Mock / Rewrite / 断点规则"
          @click="openRulesDrawer(null)"
        >
          <span>规则</span>
          <span
            class="px-1.5 rounded-full font-mono-code text-[10.5px]"
            style="background: var(--gk-toolbar); color: var(--gk-teal);"
          >
            {{ activeRuleCount }}
          </span>
        </button>

        <!-- Throttle Preset Selector -->
        <div
          class="inline-flex items-center rounded-md border px-2 py-0.5 gap-1"
          :style="
            proxy.config.throttle.enabled && currentThrottlePreset !== 'none'
              ? 'background: rgba(226, 164, 59, 0.14); border-color: rgba(226, 164, 59, 0.42); color: var(--gk-amber);'
              : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
          "
          title="切换弱网限速预设"
        >
          <span>限速</span>
          <select
            :value="currentThrottlePreset"
            class="bg-transparent text-xs focus:outline-none cursor-pointer font-medium"
            style="color: inherit;"
            @change="onSelectThrottlePreset"
          >
            <option
              v-for="opt in THROTTLE_OPTIONS"
              :key="opt.id"
              :value="opt.id"
              style="background: var(--gk-toolbar); color: var(--gk-text);"
            >
              {{ opt.label }}
            </option>
          </select>
        </div>
      </div>

      <!-- Right Secondary & Utility Controls -->
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          class="px-2.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer inline-flex items-center gap-1.5"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          title="打开手机局域网扫码配置引导"
          @click="openMobileModal"
        >
          <span>手机扫码</span>
          <span
            v-if="proxy.config.allowLAN"
            class="px-1 rounded text-[10px] font-semibold"
            style="background: rgba(56, 161, 105, 0.2); color: var(--gk-green);"
          >
            LAN
          </span>
        </button>

        <button
          type="button"
          class="px-2.5 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer inline-flex items-center gap-1.5"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          :title="proxy.certStatus?.trusted ? 'Root CA 根证书已信任，点击管理证书与代理设置' : 'Root CA 尚未受信任或未安装，点击安装证书与配置代理'"
          @click="openCertSettings('cert')"
        >
          <span
            class="w-2 h-2 rounded-full shrink-0"
            :style="{ background: proxy.certStatus?.trusted ? '#22c55e' : '#e2a43b' }"
          />
          <span>证书与设置</span>
        </button>

        <div class="w-px h-4 mx-0.5" style="background: var(--gk-border);" />

        <button
          type="button"
          class="px-2 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-45"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
          :disabled="proxy.busy"
          title="导入 HAR 1.2 文件到当前会话列表"
          @click="handleImportHAR"
        >
          导入 HAR
        </button>

        <button
          type="button"
          class="px-2 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
          :disabled="proxy.entries.length === 0"
          :title="hasActiveFilters ? '导出当前筛选结果为 HAR 1.2 文件' : '导出全部抓包记录为 HAR 1.2 文件'"
          @click="handleExportHAR"
        >
          导出 HAR
        </button>

        <button
          type="button"
          class="px-2 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
          :disabled="proxy.entries.length === 0"
          title="清空当前抓包记录"
          @click="handleClearEntries"
        >
          清空
        </button>

        <button
          type="button"
          class="px-2 py-1 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer inline-flex items-center gap-1"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
          :title="sidebarCollapsed ? '展开工具箱左侧菜单' : '折叠工具箱左侧菜单以获得更大抓包视野'"
          @click="emit('toggle-sidebar')"
        >
          <svg class="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path v-if="sidebarCollapsed" d="m9 18 6-6-6-6" />
            <path v-else d="m15 18-6-6 6-6" />
          </svg>
          <span>{{ sidebarCollapsed ? '展开工具栏' : '收起工具栏' }}</span>
        </button>
      </div>
    </div>

    <!-- Error / Warning Banner (if backend reports lastError or pacError) -->
    <div
      v-if="proxy.status.lastError || proxy.status.pacError"
      class="px-3.5 py-1.5 border-b text-[11.5px] flex items-center justify-between gap-2 shrink-0"
      style="background: rgba(226, 164, 59, 0.14); border-color: rgba(226, 164, 59, 0.4); color: var(--gk-amber);"
    >
      <span class="truncate">{{ proxy.status.lastError || proxy.status.pacError }}</span>
    </div>

    <!-- Pending Breakpoint Quick Switch Banner -->
    <div
      v-if="proxy.pendingBreakpointCount > 0 && !breakpointDrawerOpen"
      class="px-3.5 py-1.5 border-b text-[11.5px] flex items-center justify-between gap-2 shrink-0"
      style="background: rgba(239, 68, 68, 0.14); border-color: rgba(239, 68, 68, 0.42); color: var(--gk-text);"
    >
      <div class="flex items-center gap-2 min-w-0">
        <span class="w-2 h-2 rounded-full bg-red-500 animate-pulse shrink-0" />
        <span class="font-medium truncate">
          有 {{ proxy.pendingBreakpointCount }} 个请求/响应命中断点正挂起等待处理
        </span>
      </div>
      <div class="flex items-center gap-1.5 shrink-0">
        <button
          type="button"
          class="px-2.5 py-0.5 rounded font-semibold cursor-pointer"
          style="background: var(--gk-red); color: #ffffff;"
          @click="breakpointDrawerOpen = true"
        >
          立即处理断点
        </button>
        <button
          type="button"
          class="px-2.5 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-text); background: var(--gk-inset);"
          @click="releaseAllBreakpointsQuick"
        >
          全部放行
        </button>
      </div>
    </div>

    <!-- Three-Pane Main Workbench -->
    <div ref="workbenchRef" class="flex-1 flex min-h-0 overflow-hidden">
      <!-- Left Pane: Domain Tree + Rule Group Quick Toggles -->
      <aside
        class="shrink-0 flex flex-col min-h-0 overflow-hidden border-r select-none"
        :style="{ width: `${leftWidth}px`, background: 'var(--gk-left)', borderColor: 'var(--gk-border)' }"
      >
        <!-- App / Domain Tree -->
        <div class="flex-1 min-h-0 flex flex-col overflow-hidden">
          <div
            class="px-2 py-1.5 border-b flex items-center justify-between gap-1 shrink-0"
            style="border-color: var(--gk-divider);"
          >
            <div class="inline-flex items-center rounded p-0.5 border text-[11px]" style="background: var(--gk-inset); border-color: var(--gk-border);">
              <button
                type="button"
                class="px-2 py-0.5 rounded cursor-pointer transition-colors"
                :style="leftGroupTab === 'app' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="leftGroupTab = 'app'"
              >
                应用
              </button>
              <button
                type="button"
                class="px-2 py-0.5 rounded cursor-pointer transition-colors"
                :style="leftGroupTab === 'domain' ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;' : 'color: var(--gk-muted);'"
                @click="leftGroupTab = 'domain'"
              >
                域名
              </button>
            </div>
            <button
              v-if="leftGroupTab === 'app' ? proxy.filters.app : proxy.filters.domain"
              type="button"
              class="text-[10.5px] hover:underline cursor-pointer"
              style="color: var(--gk-teal);"
              @click="leftGroupTab === 'app' ? (proxy.filters.app = '') : (proxy.filters.domain = '')"
            >
              全部
            </button>
          </div>
          <!-- App Tree List -->
          <div v-if="leftGroupTab === 'app'" class="flex-1 min-h-0 overflow-y-auto p-1.5 space-y-0.5 text-xs">
            <button
              type="button"
              class="w-full px-2 py-1 rounded flex items-center justify-between gap-1.5 cursor-pointer transition-colors"
              :style="
                !proxy.filters.app
                  ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              @click="proxy.filters.app = ''"
            >
              <span class="truncate">全部应用</span>
              <span
                class="px-1.5 rounded-full font-mono-code text-[10.5px] shrink-0"
                style="background: var(--gk-toolbar); color: var(--gk-muted);"
              >
                {{ proxy.entries.length }}
              </span>
            </button>

            <button
              v-for="node in proxy.appTree"
              :key="node.name"
              type="button"
              class="w-full px-2 py-1 rounded flex items-center justify-between gap-1.5 cursor-pointer hover:bg-[var(--gk-hover)] transition-colors"
              :style="
                proxy.filters.app.toLowerCase() === node.name.toLowerCase()
                  ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              :title="node.name"
              @click="proxy.filters.app = proxy.filters.app.toLowerCase() === node.name.toLowerCase() ? '' : node.name"
            >
              <span class="text-[11.5px] truncate">{{ node.name }}</span>
              <span
                class="px-1.5 rounded-full font-mono-code text-[10.5px] shrink-0"
                style="background: var(--gk-toolbar); color: var(--gk-dim);"
              >
                {{ node.count }}
              </span>
            </button>
          </div>
          <!-- Domain Tree List -->
          <div v-else class="flex-1 min-h-0 overflow-y-auto p-1.5 space-y-0.5 text-xs">
            <button
              type="button"
              class="w-full px-2 py-1 rounded flex items-center justify-between gap-1.5 cursor-pointer transition-colors"
              :style="
                !proxy.filters.domain
                  ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              @click="proxy.filters.domain = ''"
            >
              <span class="truncate">全部请求</span>
              <span
                class="px-1.5 rounded-full font-mono-code text-[10.5px] shrink-0"
                style="background: var(--gk-toolbar); color: var(--gk-muted);"
              >
                {{ proxy.entries.length }}
              </span>
            </button>

            <button
              v-for="node in proxy.domainTree"
              :key="node.host"
              type="button"
              class="w-full px-2 py-1 rounded flex items-center justify-between gap-1.5 cursor-pointer hover:bg-[var(--gk-hover)] transition-colors"
              :style="
                proxy.filters.domain.toLowerCase() === node.host.toLowerCase()
                  ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              :title="node.host"
              @click="selectDomain(node.host)"
            >
              <span class="font-mono-code text-[11.5px] truncate">{{ node.host }}</span>
              <span
                class="px-1.5 rounded-full font-mono-code text-[10.5px] shrink-0"
                style="background: var(--gk-toolbar); color: var(--gk-dim);"
              >
                {{ node.count }}
              </span>
            </button>
          </div>
        </div>

        <!-- Rule Groups Quick Toggles -->
        <div
          class="h-[38%] min-h-[130px] max-h-[260px] border-t flex flex-col overflow-hidden shrink-0"
          style="border-color: var(--gk-border);"
        >
          <div
            class="px-3 py-1.5 border-b flex items-center justify-between gap-1 shrink-0"
            style="border-color: var(--gk-divider);"
          >
            <span class="text-[11px] font-semibold" style="color: var(--gk-dim);">规则分组快捷开关</span>
            <button
              type="button"
              class="text-[10.5px] hover:underline cursor-pointer"
              style="color: var(--gk-blue);"
              @click="openRulesDrawer(null)"
            >
              管理
            </button>
          </div>
          <div class="flex-1 min-h-0 overflow-y-auto p-1.5 space-y-1 text-xs">
            <div
              v-if="(proxy.config.ruleGroups || []).length === 0"
              class="h-full flex flex-col items-center justify-center text-center px-2 gap-1.5 text-[11px]"
              style="color: var(--gk-dim);"
            >
              <span>暂无规则分组</span>
              <button
                type="button"
                class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                @click="openRulesDrawer(null)"
              >
                去创建规则
              </button>
            </div>
            <div
              v-for="group in proxy.config.ruleGroups || []"
              :key="group.id"
              class="px-2 py-1 rounded flex items-center gap-2 hover:bg-[var(--gk-hover)] cursor-pointer"
              @click="toggleRuleGroup(group.id)"
            >
              <UiCheckbox :checked="group.enabled" @toggle="toggleRuleGroup(group.id)" />
              <span
                class="flex-1 truncate text-[11.5px]"
                :style="{ color: group.enabled ? 'var(--gk-text)' : 'var(--gk-dim)' }"
                :title="group.name"
              >
                {{ group.name }}
              </span>
              <span class="font-mono-code text-[10.5px] shrink-0" style="color: var(--gk-dim);">
                {{ (group.rules || []).length }}
              </span>
            </div>
          </div>
        </div>
      </aside>

      <!-- Left / Center Resize Handle -->
      <div
        class="w-1 shrink-0 cursor-col-resize hover:bg-[var(--gk-blue)] transition-colors"
        style="background: transparent;"
        title="拖拽调整左侧栏宽度"
        @mousedown="startResize('left', $event)"
      />

      <!-- Center Pane: Filter Bar + Virtual Scrolling Request Table -->
      <div class="flex-1 flex flex-col min-w-[260px] min-h-0 overflow-hidden border-r" style="border-color: var(--gk-border);">
        <!-- Filter Bar -->
        <div
          class="px-2.5 py-2 border-b space-y-1.5 shrink-0"
          style="background: var(--gk-left); border-color: var(--gk-divider);"
        >
          <!-- Row 1: Search + Method + Composer shortcut + Count -->
          <div class="flex items-center gap-1.5">
            <div class="relative flex-1 min-w-0">
              <input
                v-model="proxy.filters.keyword"
                type="text"
                placeholder="搜索 URL / 域名 / 路径 / 状态码 / 命中规则..."
                class="w-full pl-2.5 pr-6 py-1 rounded text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
              <button
                v-if="proxy.filters.keyword"
                type="button"
                class="absolute right-1.5 top-1/2 -translate-y-1/2 text-xs px-1 cursor-pointer"
                style="color: var(--gk-dim);"
                title="清空关键字"
                @click="proxy.filters.keyword = ''"
              >
                ×
              </button>
            </div>

            <select
              v-model="proxy.filters.method"
              class="px-2 py-1 rounded text-xs focus:outline-none cursor-pointer shrink-0"
              style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              title="按请求方法过滤"
            >
              <option v-for="m in METHOD_OPTIONS" :key="m || 'ALL'" :value="m">
                {{ m || '全部方法' }}
              </option>
            </select>

            <button
              v-if="hasActiveFilters"
              type="button"
              class="px-2 py-1 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
              style="border: 1px solid var(--gk-border); color: var(--gk-amber);"
              title="重置全部过滤条件"
              @click="proxy.resetFilters()"
            >
              重置
            </button>

            <button
              type="button"
              class="px-2 py-1 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
              style="border: 1px solid var(--gk-border); color: var(--gk-text); background: var(--gk-inset);"
              title="新建自定义 HTTP 请求 (Composer)"
              @click="openBlankComposer"
            >
              + 发包
            </button>

            <span class="font-mono-code text-[11px] shrink-0 pl-0.5" style="color: var(--gk-dim);">
              {{ proxy.filteredEntries.length }}/{{ proxy.entries.length }}
            </span>
          </div>

          <!-- Row 2: Status Group Pills + Content Category Pills -->
          <div class="flex flex-wrap items-center gap-1 text-[11px] select-none">
            <button
              v-for="pill in STATUS_PILLS"
              :key="pill.id"
              type="button"
              class="px-1.5 py-0.5 rounded cursor-pointer transition-colors"
              :style="
                proxy.filters.statusGroup === pill.id
                  ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600; border: 1px solid rgba(76, 139, 245, 0.4);'
                  : 'color: var(--gk-muted); border: 1px solid transparent;'
              "
              @click="proxy.filters.statusGroup = pill.id"
            >
              {{ pill.label }}
            </button>

            <div class="w-px h-3.5 mx-1" style="background: var(--gk-border);" />

            <button
              v-for="cat in CATEGORY_PILLS"
              :key="cat.id"
              type="button"
              class="px-1.5 py-0.5 rounded cursor-pointer transition-colors"
              :style="
                proxy.filters.contentCategory === cat.id
                  ? 'background: rgba(63, 182, 198, 0.18); color: var(--gk-teal); font-weight: 600; border: 1px solid rgba(63, 182, 198, 0.4);'
                  : 'color: var(--gk-muted); border: 1px solid transparent;'
              "
              @click="proxy.filters.contentCategory = cat.id"
            >
              {{ cat.label }}
            </button>
          </div>
        </div>

        <!-- Sticky Table Header (scrollLeft synced with virtual list container) -->
        <div
          ref="tableHeaderRef"
          class="border-b shrink-0 overflow-hidden select-none"
          style="background: var(--gk-toolbar); border-color: var(--gk-border); color: var(--gk-dim);"
        >
          <div class="h-7 px-2 flex items-center gap-1 text-[11px] font-semibold min-w-[490px]">
            <span class="w-9 shrink-0 text-right pr-1">#</span>
            <span class="w-[48px] shrink-0">方法</span>
            <span class="w-[40px] shrink-0">状态</span>
            <span class="flex-[0.85] min-w-[76px]">域名</span>
            <span class="flex-[1.35] min-w-[90px]">路径</span>
            <span class="w-[48px] shrink-0">类型</span>
            <span class="w-[54px] shrink-0 text-right">大小</span>
            <span class="w-[50px] shrink-0 text-right">耗时</span>
          </div>
        </div>

        <!-- Virtual Scrolling List Container -->
        <div
          ref="listContainerRef"
          tabindex="0"
          class="flex-1 min-h-0 overflow-auto focus:outline-none relative"
          @scroll="onListScroll"
          @keydown="handleListKeyDown"
        >
          <!-- Empty State: No entries captured yet -->
          <div
            v-if="proxy.entries.length === 0"
            class="h-full flex flex-col items-center justify-center p-6 text-center gap-2.5 select-none"
            style="color: var(--gk-dim);"
          >
            <div class="text-xs font-medium" style="color: var(--gk-muted);">
              {{ proxy.status.running ? '正在监听流量，等待请求接入...' : '尚未开始抓包' }}
            </div>
            <div class="text-[11px] max-w-sm leading-relaxed">
              <template v-if="proxy.status.running">
                代理监听地址：<span class="font-mono-code" style="color: var(--gk-text);">{{ proxy.status.listenAddr }}</span>
                <span v-if="proxy.status.systemProxyEnabled">（系统代理已接管）</span>
              </template>
              <template v-else>
                点击上方「开始抓包」即可一键启动代理并接管系统流量；离开此页面时会自动停止抓包并还原系统代理。
              </template>
            </div>
            <div class="flex items-center gap-2 pt-1">
              <button
                v-if="!proxy.status.running"
                type="button"
                class="px-3 py-1 rounded text-xs font-semibold cursor-pointer"
                style="background: var(--gk-green-btn-active); color: #ffffff;"
                @click="toggleCapture"
              >
                立即开始抓包
              </button>
              <button
                type="button"
                class="px-3 py-1 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                @click="handleImportHAR"
              >
                导入 HAR 文件
              </button>
            </div>
          </div>

          <!-- Empty State: Filtered to 0 -->
          <div
            v-else-if="proxy.filteredEntries.length === 0"
            class="h-full flex flex-col items-center justify-center p-6 text-center gap-2 select-none text-xs"
            style="color: var(--gk-dim);"
          >
            <div>没有匹配当前筛选条件的抓包记录</div>
            <button
              type="button"
              class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
              style="border: 1px solid var(--gk-border); color: var(--gk-text);"
              @click="proxy.resetFilters()"
            >
              重置筛选条件
            </button>
          </div>

          <!-- Virtual Slice Spacer + Rows -->
          <div v-else class="w-full min-w-[490px]">
            <div :style="{ height: `${topSpacerHeight}px` }" />
            <div
              v-for="entry in visibleRows"
              :key="entry.id"
              class="px-2 border-b flex items-center gap-1 text-[11.5px] cursor-pointer select-none hover:bg-[var(--gk-hover)] transition-colors"
              :style="{
                height: `${ROW_HEIGHT}px`,
                borderColor: 'var(--gk-divider)',
                background: proxy.selectedId === entry.id ? 'var(--gk-select)' : 'transparent',
                boxShadow: proxy.selectedId === entry.id ? 'inset 2px 0 0 var(--gk-blue)' : 'none'
              }"
              @click="proxy.selectEntry(entry.id)"
              @contextmenu.prevent="openContextMenu($event, entry)"
            >
              <!-- # Seq -->
              <span class="w-9 shrink-0 text-right pr-1 font-mono-code text-[10.5px]" style="color: var(--gk-dim);">
                {{ entry.seq }}
              </span>

              <!-- Method -->
              <span
                class="w-[48px] shrink-0 font-mono-code text-[11px] font-bold uppercase truncate"
                :style="{ color: rowMethodColor(entry.method) }"
              >
                {{ entry.method }}
              </span>

              <!-- Status -->
              <span
                class="w-[40px] shrink-0 font-mono-code text-[11px] font-semibold"
                :style="{ color: rowStatusColor(entry) }"
              >
                {{ entry.hasError || entry.status === 0 ? 'ERR' : entry.status }}
              </span>

              <!-- Host + Matched Rule Dot + Badges -->
              <div class="flex-[0.85] min-w-[76px] flex items-center gap-1 overflow-hidden">
                <span
                  v-if="entry.matchedRules && entry.matchedRules.length > 0"
                  class="w-1.5 h-1.5 rounded-full shrink-0"
                  style="background: var(--gk-teal);"
                  :title="`命中规则：${entry.matchedRules.join('、')}`"
                />
                <span
                  class="font-mono-code truncate"
                  :style="{ color: entry.hasError ? 'var(--gk-red)' : 'var(--gk-text)' }"
                  :title="entry.host"
                >
                  {{ entry.host || '(unknown)' }}
                </span>
                <span
                  v-if="entry.isWebSocket"
                  class="px-1 rounded text-[9.5px] font-bold shrink-0"
                  style="background: rgba(177, 92, 230, 0.2); color: var(--gk-purple);"
                >
                  WS
                </span>
                <span
                  v-else-if="entry.isTunnel"
                  class="px-1 rounded text-[9.5px] font-semibold shrink-0"
                  style="background: var(--gk-toolbar); color: var(--gk-dim);"
                >
                  TUN
                </span>
                <span
                  v-if="entry.imported"
                  class="px-1 rounded text-[9.5px] shrink-0"
                  style="background: rgba(63, 182, 198, 0.16); color: var(--gk-teal);"
                >
                  HAR
                </span>
              </div>

              <!-- Path -->
              <span
                class="flex-[1.35] min-w-[90px] overflow-hidden font-mono-code truncate"
                :style="{ color: entry.hasError ? 'var(--gk-red)' : 'var(--gk-muted)' }"
                :title="entry.url"
              >
                {{ entry.path || '/' }}
              </span>

              <!-- Content Type -->
              <span class="w-[48px] shrink-0 font-mono-code text-[10.5px] truncate" style="color: var(--gk-dim);">
                {{ shortContentType(entry) }}
              </span>

              <!-- Size -->
              <span class="w-[54px] shrink-0 text-right font-mono-code text-[10.5px]" style="color: var(--gk-muted);">
                {{ formatBytes(entry.resSize || entry.reqSize) }}
              </span>

              <!-- Duration -->
              <span class="w-[50px] shrink-0 text-right font-mono-code text-[10.5px]" style="color: var(--gk-dim);">
                {{ entry.durationMs }}ms
              </span>
            </div>
            <div :style="{ height: `${bottomSpacerHeight}px` }" />
          </div>
        </div>
      </div>

      <!-- Center / Right Resize Handle -->
      <div
        class="w-1 shrink-0 cursor-col-resize hover:bg-[var(--gk-blue)] transition-colors"
        style="background: transparent;"
        title="拖拽调整详情面板宽度"
        @mousedown="startResize('right', $event)"
      />

      <!-- Right Pane: RequestDetailPane -->
      <div
        class="shrink-0 flex flex-col min-w-[300px] min-h-0 overflow-hidden"
        :style="{ width: `${rightWidth}px` }"
      >
        <RequestDetailPane
          :detail="proxy.selectedDetail"
          :loading="proxy.detailLoading"
          @replay="handleReplay"
          @compose="openComposerFromDetail"
          @copy-curl="handleCopyCurl"
          @send-to-json="emit('send-to-json', $event)"
          @add-https-rule="handleAddHttpsRule"
          @ignore-upstream-tls="handleIgnoreUpstreamTls"
        />
      </div>
    </div>

    <!-- Context Menu -->
    <div
      v-if="contextMenu.open && contextMenu.entry"
      class="fixed z-50 w-56 py-1 rounded-lg shadow-xl border text-xs select-none"
      :style="{
        left: `${contextMenu.x}px`,
        top: `${contextMenu.y}px`,
        background: 'var(--gk-toolbar)',
        borderColor: 'var(--gk-border)',
        color: 'var(--gk-text)'
      }"
      @click.stop
    >
      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
        :disabled="!canReplaySummary(contextMenu.entry)"
        @click="handleReplay(contextMenu.entry.id)"
      >
        重发 (Replay)
      </button>
      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer"
        @click="openComposerFromSummary(contextMenu.entry)"
      >
        编辑重发 (Composer)
      </button>
      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer"
        @click="handleCopyCurl(contextMenu.entry.id)"
      >
        复制 cURL
      </button>

      <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
        :disabled="!contextMenu.entry.host"
        @click="handleAddHttpsRule(contextMenu.entry.host, 'blacklist')"
      >
        加入 HTTPS 黑名单（透传）
      </button>
      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-40"
        :disabled="!contextMenu.entry.host"
        @click="handleAddHttpsRule(contextMenu.entry.host, 'whitelist')"
      >
        加入 HTTPS 白名单
      </button>

      <div class="my-1 border-t" style="border-color: var(--gk-divider);" />

      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer"
        @click="createRuleFromEntry(contextMenu.entry, 'mock')"
      >
        以此创建 Mock 规则
      </button>
      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer"
        @click="createRuleFromEntry(contextMenu.entry, 'map_local')"
      >
        以此创建 Map Local 规则
      </button>
      <button
        type="button"
        class="w-full px-3 py-1.5 text-left hover:bg-[var(--gk-hover)] cursor-pointer"
        @click="createRuleFromEntry(contextMenu.entry, 'breakpoint_request')"
      >
        以此创建断点规则
      </button>
    </div>

    <!-- Floating Toast Feedback -->
    <div
      v-if="toastState"
      class="fixed bottom-5 right-5 z-50 px-3 py-2 rounded-lg shadow-lg border text-xs font-medium max-w-md truncate"
      :style="
        toastState.type === 'error'
          ? 'background: var(--gk-toolbar); border-color: rgba(224, 93, 93, 0.55); color: var(--gk-red);'
          : toastState.type === 'warning'
            ? 'background: var(--gk-toolbar); border-color: rgba(226, 164, 59, 0.55); color: var(--gk-amber);'
            : toastState.type === 'success'
              ? 'background: var(--gk-toolbar); border-color: rgba(56, 161, 105, 0.55); color: var(--gk-green);'
              : 'background: var(--gk-toolbar); border-color: var(--gk-border); color: var(--gk-text);'
      "
    >
      {{ toastState.message }}
    </div>

    <!-- Mounted Task 13 Drawers & Modals -->
    <RulesDrawer
      :open="rulesDrawerOpen"
      :draft-seed="ruleDraftSeed"
      @close="closeRulesDrawer"
      @toast="handleComponentToast"
    />

    <BreakpointDrawer
      :open="breakpointDrawerOpen"
      @close="breakpointDrawerOpen = false"
      @toast="handleComponentToast"
    />

    <ComposerModal
      :open="composerModalOpen"
      :seed="composerSeed"
      @close="composerModalOpen = false"
      @toast="handleComponentToast"
    />

    <CertAndProxyModal
      :open="certModalOpen"
      :initial-tab="certModalInitialTab"
      @close="certModalOpen = false"
      @toast="handleComponentToast"
    />

    <MobileConnectModal
      :open="mobileModalOpen"
      @close="mobileModalOpen = false"
      @toast="handleComponentToast"
    />

    <AppFilterModal
      :open="appFilterModalOpen"
      @close="appFilterModalOpen = false"
      @toast="handleComponentToast"
    />
  </section>
</template>
