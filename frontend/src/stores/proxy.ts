import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import * as api from '../api/wails'
import type {
  ProxyBreakpointDecision,
  ProxyBreakpointItem,
  ProxyCertStatus,
  ProxyComposeRequest,
  ProxyConfig,
  ProxyEntryDetail,
  ProxyEntrySummary,
  ProxyRuleGroup,
  ProxyStatus,
  ProxyThrottleConfig
} from '../api/wails'

export type ProxyStatusGroupFilter = 'all' | '2xx' | '3xx' | '4xx' | '5xx' | 'error'
export type ProxyContentCategoryFilter = 'all' | 'json' | 'html' | 'js' | 'css' | 'image' | 'ws' | 'other'

export interface ProxyFilters {
  app: string
  domain: string
  method: string
  statusGroup: ProxyStatusGroupFilter
  contentCategory: ProxyContentCategoryFilter
  keyword: string
}

export interface ProxyAppNode {
  name: string
  count: number
}

export interface ProxyDomainNode {
  host: string
  count: number
}

const DEFAULT_MAX_ENTRIES = 3000

function createDefaultStatus(): ProxyStatus {
  return {
    running: false,
    port: 8899,
    listenAddr: '127.0.0.1:8899',
    allowLAN: false,
    systemProxyEnabled: false,
    upstreamKind: 'auto',
    upstreamLabel: '直连',
    pendingBreakpoints: 0,
    totalCaptured: 0
  }
}

function createDefaultConfig(): ProxyConfig {
  return {
    port: 8899,
    allowLAN: false,
    systemProxyOnStart: true,
    httpsDecryptEnabled: true,
    httpsDecryptMode: 'all_except_blacklist',
    httpsBlacklist: [],
    httpsWhitelist: [],
    verifyUpstreamTLS: true,
    ignoreUpstreamTLSHosts: [],
    upstream: { mode: 'auto', address: '' },
    throttle: {
      enabled: false,
      preset: 'none',
      downlinkKbps: 0,
      uplinkKbps: 0,
      latencyMs: 0,
      jitterMs: 0,
      matchDomains: []
    },
    breakpointsEnabled: true,
    breakpointTimeoutSec: 60,
    maxEntries: DEFAULT_MAX_ENTRIES,
    maxBodyBytes: 2 * 1024 * 1024,
    appFilterMode: 'all',
    selectedApps: [],
    ruleGroups: []
  }
}

function normalizeProxyConfig(raw: Partial<ProxyConfig> | null | undefined): ProxyConfig {
  const def = createDefaultConfig()
  if (!raw) return def
  return {
    ...def,
    ...raw,
    httpsBlacklist: Array.isArray(raw.httpsBlacklist) ? raw.httpsBlacklist : [],
    httpsWhitelist: Array.isArray(raw.httpsWhitelist) ? raw.httpsWhitelist : [],
    ignoreUpstreamTLSHosts: Array.isArray(raw.ignoreUpstreamTLSHosts) ? raw.ignoreUpstreamTLSHosts : [],
    appFilterMode: raw.appFilterMode === 'selected_only' ? 'selected_only' : 'all',
    selectedApps: Array.isArray(raw.selectedApps) ? raw.selectedApps : [],
    upstream: {
      ...def.upstream,
      ...(raw.upstream || {})
    },
    throttle: {
      ...def.throttle,
      ...(raw.throttle || {}),
      matchDomains: Array.isArray(raw.throttle?.matchDomains) ? raw.throttle.matchDomains : []
    },
    ruleGroups: Array.isArray(raw.ruleGroups)
      ? raw.ruleGroups.map((g) => ({
          ...g,
          rules: Array.isArray(g.rules) ? g.rules : []
        }))
      : []
  }
}

function createDefaultFilters(): ProxyFilters {
  return {
    app: '',
    domain: '',
    method: '',
    statusGroup: 'all',
    contentCategory: 'all',
    keyword: ''
  }
}

/**
 * Classifies a captured entry into a content category for toolbar filtering.
 */
export function classifyProxyContentCategory(
  entry: ProxyEntrySummary
): Exclude<ProxyContentCategoryFilter, 'all'> {
  if (entry.isWebSocket || entry.scheme === 'ws' || entry.scheme === 'wss') {
    return 'ws'
  }
  const ct = (entry.contentType || '').toLowerCase()
  if (ct.includes('json')) return 'json'
  if (ct.includes('html')) return 'html'
  if (ct.includes('javascript') || ct.includes('ecmascript')) return 'js'
  if (ct.includes('css')) return 'css'
  if (ct.includes('image/')) return 'image'

  if (!ct) {
    const cleanPath = (entry.path || '').split('?')[0].toLowerCase()
    if (cleanPath.endsWith('.json')) return 'json'
    if (cleanPath.endsWith('.html') || cleanPath.endsWith('.htm')) return 'html'
    if (cleanPath.endsWith('.js') || cleanPath.endsWith('.mjs')) return 'js'
    if (cleanPath.endsWith('.css')) return 'css'
    if (/\.(png|jpe?g|gif|webp|svg|ico|bmp|avif)$/.test(cleanPath)) return 'image'
  }
  return 'other'
}

/**
 * Checks whether an entry matches the active status group filter.
 */
export function matchesProxyStatusGroup(entry: ProxyEntrySummary, group: ProxyStatusGroupFilter): boolean {
  if (group === 'all') return true
  if (group === 'error') return entry.hasError || entry.status === 0
  if (group === '2xx') return entry.status >= 200 && entry.status < 300
  if (group === '3xx') return entry.status >= 300 && entry.status < 400
  if (group === '4xx') return entry.status >= 400 && entry.status < 500
  if (group === '5xx') return entry.status >= 500 && entry.status < 600
  return true
}

/**
 * Pinia store managing HTTP/HTTPS/WS packet capture state, breakpoints, rules, certificates, and auto-stop on leave.
 */
export const useProxyStore = defineStore('proxy', () => {
  const status = ref<ProxyStatus>(createDefaultStatus())
  const config = ref<ProxyConfig>(createDefaultConfig())
  const certStatus = ref<ProxyCertStatus | null>(null)
  const entries = ref<ProxyEntrySummary[]>([])
  const selectedId = ref('')
  const selectedDetail = ref<ProxyEntryDetail | null>(null)
  const detailLoading = ref(false)
  const pendingBreakpoints = ref<ProxyBreakpointItem[]>([])
  const recoveredNotice = ref('')
  const lanAddresses = ref<string[]>([])
  const runningApps = ref<string[]>([])
  const filters = ref<ProxyFilters>(createDefaultFilters())
  const initialized = ref(false)
  const busy = ref(false)
  const errorMessage = ref('')

  let unsubs: Array<() => void> = []
  let initPromise: Promise<void> | null = null
  let startingPromise: Promise<void> | null = null
  let stoppingPromise: Promise<void> | null = null
  let stopRequestedDuringStart = false
  let detailReqSeq = 0

  const appTree = computed<ProxyAppNode[]>(() => {
    const counts = new Map<string, number>()
    for (const entry of entries.value) {
      const name = (entry.appName || '').trim() || '本机应用'
      counts.set(name, (counts.get(name) || 0) + 1)
    }
    return Array.from(counts.entries())
      .map(([name, count]) => ({ name, count }))
      .sort((a, b) => b.count - a.count || a.name.localeCompare(b.name))
  })

  const domainTree = computed<ProxyDomainNode[]>(() => {
    const counts = new Map<string, number>()
    for (const entry of entries.value) {
      const host = (entry.host || '').trim() || '(unknown)'
      counts.set(host, (counts.get(host) || 0) + 1)
    }
    return Array.from(counts.entries())
      .map(([host, count]) => ({ host, count }))
      .sort((a, b) => b.count - a.count || a.host.localeCompare(b.host))
  })

  const filteredEntries = computed<ProxyEntrySummary[]>(() => {
    const app = filters.value.app.trim().toLowerCase()
    const domain = filters.value.domain.trim().toLowerCase()
    const method = filters.value.method.trim().toUpperCase()
    const statusGroup = filters.value.statusGroup
    const category = filters.value.contentCategory
    const keyword = filters.value.keyword.trim().toLowerCase()

    return entries.value.filter((entry) => {
      if (app && ((entry.appName || '').trim() || '本机应用').toLowerCase() !== app) {
        return false
      }
      if (domain && (entry.host || '').toLowerCase() !== domain) {
        return false
      }
      if (method && method !== 'ALL' && (entry.method || '').toUpperCase() !== method) {
        return false
      }
      if (!matchesProxyStatusGroup(entry, statusGroup)) {
        return false
      }
      if (category !== 'all' && classifyProxyContentCategory(entry) !== category) {
        return false
      }
      if (keyword) {
        const haystack = [
          entry.url,
          entry.host,
          entry.path,
          entry.appName || '',
          entry.method,
          String(entry.status || ''),
          entry.contentType,
          ...(entry.matchedRules || [])
        ]
          .join('\n')
          .toLowerCase()
        if (!haystack.includes(keyword)) {
          return false
        }
      }
      return true
    })
  })

  const pendingBreakpointCount = computed(() => pendingBreakpoints.value.length)

  function maxEntriesLimit(): number {
    return config.value.maxEntries > 0 ? config.value.maxEntries : DEFAULT_MAX_ENTRIES
  }

  function trimEntriesToLimit() {
    const limit = maxEntriesLimit()
    if (entries.value.length > limit) {
      entries.value = entries.value.slice(entries.value.length - limit)
    }
  }

  function upsertEntriesBatch(batch: ProxyEntrySummary[]) {
    if (!batch || batch.length === 0) return
    const next = entries.value.slice()
    const indexById = new Map<string, number>()
    for (let i = 0; i < next.length; i += 1) {
      indexById.set(next[i].id, i)
    }
    for (const item of batch) {
      const existingIdx = indexById.get(item.id)
      if (existingIdx !== undefined) {
        next[existingIdx] = item
      } else {
        indexById.set(item.id, next.length)
        next.push(item)
      }
    }
    const limit = maxEntriesLimit()
    entries.value = next.length > limit ? next.slice(next.length - limit) : next
  }

  function upsertBreakpoint(item: ProxyBreakpointItem) {
    const idx = pendingBreakpoints.value.findIndex((b) => b.id === item.id)
    if (idx >= 0) {
      const next = pendingBreakpoints.value.slice()
      next[idx] = item
      pendingBreakpoints.value = next
    } else {
      pendingBreakpoints.value = [...pendingBreakpoints.value, item]
    }
  }

  function subscribeEvents() {
    if (unsubs.length > 0) return
    unsubs.push(
      api.onProxyEntriesBatch((batch) => {
        upsertEntriesBatch(batch)
      }),
      api.onProxyStatusChanged((nextStatus) => {
        status.value = nextStatus
      }),
      api.onProxyBreakpointHit((item) => {
        upsertBreakpoint(item)
      }),
      api.onProxyBreakpointResolved((id) => {
        pendingBreakpoints.value = pendingBreakpoints.value.filter((b) => b.id !== id)
      }),
      api.onProxyWSFrame((ev) => {
        if (!selectedDetail.value || selectedDetail.value.id !== ev.entryId) return
        const exists = selectedDetail.value.wsFrames.some((f) => f.id === ev.frame.id)
        if (!exists) {
          selectedDetail.value = {
            ...selectedDetail.value,
            wsFrames: [...selectedDetail.value.wsFrames, ev.frame]
          }
        }
      }),
      api.onProxySysProxyRecovered((msg) => {
        if (msg) {
          recoveredNotice.value = msg
        }
      })
    )
  }

  /**
   * Idempotently subscribes to proxy backend events and hydrates initial store state.
   */
  async function init(): Promise<void> {
    if (initialized.value) return
    if (initPromise) return initPromise

    initPromise = (async () => {
      subscribeEvents()
      const results = await Promise.allSettled([
        api.proxyGetStatus(),
        api.proxyGetConfig(),
        api.proxyGetCertStatus(),
        api.proxyListEntries(),
        api.proxyGetPendingBreakpoints(),
        api.proxyConsumeRecoveredNotice()
      ])
      if (results[0].status === 'fulfilled' && results[0].value) {
        status.value = results[0].value
      }
      if (results[1].status === 'fulfilled' && results[1].value) {
        config.value = normalizeProxyConfig(results[1].value)
      }
      if (results[2].status === 'fulfilled' && results[2].value) {
        certStatus.value = results[2].value
      }
      if (results[3].status === 'fulfilled' && Array.isArray(results[3].value)) {
        entries.value = []
        upsertEntriesBatch(results[3].value)
      }
      if (results[4].status === 'fulfilled' && Array.isArray(results[4].value)) {
        pendingBreakpoints.value = results[4].value
      }
      if (results[5].status === 'fulfilled' && results[5].value) {
        recoveredNotice.value = results[5].value
      }
      initialized.value = true
    })().finally(() => {
      initPromise = null
    })

    return initPromise
  }

  /**
   * Unsubscribes all Wails event listeners and resets initialization state.
   */
  function dispose(): void {
    for (const off of unsubs) {
      off()
    }
    unsubs = []
    initialized.value = false
    initPromise = null
  }

  function formatErr(err: unknown): string {
    return err instanceof Error ? err.message : String(err)
  }

  async function start(): Promise<void> {
    if (startingPromise) return startingPromise
    stopRequestedDuringStart = false
    startingPromise = (async () => {
      busy.value = true
      errorMessage.value = ''
      try {
        status.value = await api.proxyStart()
      } catch (err) {
        errorMessage.value = formatErr(err)
      } finally {
        busy.value = false
        startingPromise = null
      }
      if (stopRequestedDuringStart && status.value.running) {
        await stop()
      }
    })()
    return startingPromise
  }

  async function stop(): Promise<void> {
    if (stoppingPromise) return stoppingPromise
    stoppingPromise = (async () => {
      busy.value = true
      errorMessage.value = ''
      try {
        status.value = await api.proxyStop()
      } catch (err) {
        errorMessage.value = formatErr(err)
      } finally {
        busy.value = false
        stoppingPromise = null
      }
    })()
    return stoppingPromise
  }

  /**
   * Automatically stops active capture when leaving the packet capture view while preserving captured entries.
   */
  async function handlePageVisibilityChange(visible: boolean): Promise<void> {
    if (visible) {
      stopRequestedDuringStart = false
      return
    }
    stopRequestedDuringStart = true
    if (startingPromise) {
      await startingPromise
    }
    if (stopRequestedDuringStart && status.value.running) {
      await stop()
    }
  }

  async function toggleSystemProxy(enable: boolean): Promise<void> {
    busy.value = true
    errorMessage.value = ''
    try {
      status.value = await api.proxyToggleSystemProxy(enable)
    } catch (err) {
      errorMessage.value = formatErr(err)
    } finally {
      busy.value = false
    }
  }

  async function saveConfig(cfg: ProxyConfig): Promise<void> {
    busy.value = true
    errorMessage.value = ''
    try {
      await api.proxySaveConfig(cfg)
      config.value = normalizeProxyConfig(cfg)
      trimEntriesToLimit()
    } catch (err) {
      errorMessage.value = formatErr(err)
    } finally {
      busy.value = false
    }
  }

  async function saveRuleGroups(groups: ProxyRuleGroup[]): Promise<void> {
    busy.value = true
    errorMessage.value = ''
    try {
      await api.proxySaveRuleGroups(groups)
      config.value = normalizeProxyConfig({ ...config.value, ruleGroups: groups })
    } catch (err) {
      errorMessage.value = formatErr(err)
    } finally {
      busy.value = false
    }
  }

  async function updateThrottle(cfg: ProxyThrottleConfig): Promise<void> {
    busy.value = true
    errorMessage.value = ''
    try {
      await api.proxyUpdateThrottle(cfg)
      config.value = normalizeProxyConfig({ ...config.value, throttle: cfg })
    } catch (err) {
      errorMessage.value = formatErr(err)
    } finally {
      busy.value = false
    }
  }

  async function addHttpsRule(host: string, listType: 'blacklist' | 'whitelist'): Promise<void> {
    errorMessage.value = ''
    try {
      await api.proxyAddHttpsRule(host, listType)
      config.value = normalizeProxyConfig(await api.proxyGetConfig())
    } catch (err) {
      errorMessage.value = formatErr(err)
    }
  }

  async function addIgnoreTLSHost(host: string): Promise<void> {
    errorMessage.value = ''
    try {
      await api.proxyAddIgnoreTLSHost(host)
      config.value = normalizeProxyConfig(await api.proxyGetConfig())
    } catch (err) {
      errorMessage.value = formatErr(err)
    }
  }

  async function selectEntry(id: string): Promise<void> {
    selectedId.value = id
    const reqSeq = ++detailReqSeq
    if (!id) {
      selectedDetail.value = null
      detailLoading.value = false
      return
    }
    detailLoading.value = true
    errorMessage.value = ''
    try {
      const detail = await api.proxyGetEntryDetail(id)
      if (reqSeq === detailReqSeq) {
        selectedDetail.value = detail
      }
    } catch (err) {
      if (reqSeq === detailReqSeq) {
        errorMessage.value = formatErr(err)
      }
    } finally {
      if (reqSeq === detailReqSeq) {
        detailLoading.value = false
      }
    }
  }

  async function clear(): Promise<void> {
    errorMessage.value = ''
    try {
      await api.proxyClearEntries()
      detailReqSeq += 1
      detailLoading.value = false
      entries.value = []
      selectedId.value = ''
      selectedDetail.value = null
    } catch (err) {
      errorMessage.value = formatErr(err)
    }
  }

  async function replay(id: string): Promise<ProxyEntryDetail | null> {
    busy.value = true
    errorMessage.value = ''
    try {
      const detail = await api.proxyReplay(id)
      selectedId.value = detail.id
      selectedDetail.value = detail
      return detail
    } catch (err) {
      errorMessage.value = formatErr(err)
      return null
    } finally {
      busy.value = false
    }
  }

  async function sendCustomRequest(req: ProxyComposeRequest): Promise<ProxyEntryDetail | null> {
    busy.value = true
    errorMessage.value = ''
    try {
      const detail = await api.proxySendRequest(req)
      selectedId.value = detail.id
      selectedDetail.value = detail
      return detail
    } catch (err) {
      errorMessage.value = formatErr(err)
      return null
    } finally {
      busy.value = false
    }
  }

  async function copyCurl(id: string): Promise<string> {
    errorMessage.value = ''
    try {
      return await api.proxyCopyCurl(id)
    } catch (err) {
      errorMessage.value = formatErr(err)
      return ''
    }
  }

  async function resolveBreakpoint(dec: ProxyBreakpointDecision): Promise<void> {
    errorMessage.value = ''
    try {
      await api.proxyResolveBreakpoint(dec)
      pendingBreakpoints.value = pendingBreakpoints.value.filter((b) => b.id !== dec.id)
    } catch (err) {
      errorMessage.value = formatErr(err)
    }
  }

  async function exportHAR(ids: string[] = []): Promise<string> {
    errorMessage.value = ''
    try {
      return await api.proxyExportHAR(ids)
    } catch (err) {
      errorMessage.value = formatErr(err)
      return ''
    }
  }

  async function importHAR(): Promise<ProxyEntrySummary[]> {
    busy.value = true
    errorMessage.value = ''
    try {
      const imported = await api.proxyImportHAR()
      if (Array.isArray(imported) && imported.length > 0) {
        upsertEntriesBatch(imported)
      }
      return imported || []
    } catch (err) {
      errorMessage.value = formatErr(err)
      return []
    } finally {
      busy.value = false
    }
  }

  async function refreshCertStatus(): Promise<void> {
    try {
      certStatus.value = await api.proxyGetCertStatus()
    } catch (err) {
      errorMessage.value = formatErr(err)
    }
  }

  async function installCert(): Promise<void> {
    busy.value = true
    errorMessage.value = ''
    try {
      await api.proxyInstallCert()
      await refreshCertStatus()
    } catch (err) {
      errorMessage.value = formatErr(err)
    } finally {
      busy.value = false
    }
  }

  async function exportCert(): Promise<string> {
    errorMessage.value = ''
    try {
      return await api.proxyExportCert()
    } catch (err) {
      errorMessage.value = formatErr(err)
      return ''
    }
  }

  async function regenerateCert(): Promise<void> {
    busy.value = true
    errorMessage.value = ''
    try {
      certStatus.value = await api.proxyRegenerateCert()
    } catch (err) {
      errorMessage.value = formatErr(err)
    } finally {
      busy.value = false
    }
  }

  async function refreshLanAddresses(): Promise<void> {
    try {
      lanAddresses.value = await api.proxyGetLanAddresses()
    } catch (err) {
      errorMessage.value = formatErr(err)
    }
  }

  async function refreshRunningApps(): Promise<void> {
    try {
      const apps = await api.proxyListRunningApps()
      runningApps.value = Array.isArray(apps) ? apps : []
    } catch (err) {
      errorMessage.value = formatErr(err)
    }
  }

  async function updateAppFilter(mode: 'all' | 'selected_only', apps: string[]): Promise<void> {
    busy.value = true
    errorMessage.value = ''
    try {
      await api.proxyUpdateAppFilter(mode, apps)
      config.value = normalizeProxyConfig({
        ...config.value,
        appFilterMode: mode,
        selectedApps: apps
      })
    } catch (err) {
      errorMessage.value = formatErr(err)
    } finally {
      busy.value = false
    }
  }

  function dismissRecoveredNotice(): void {
    recoveredNotice.value = ''
  }

  function resetFilters(): void {
    filters.value = createDefaultFilters()
  }

  return {
    status,
    config,
    certStatus,
    entries,
    selectedId,
    selectedDetail,
    detailLoading,
    pendingBreakpoints,
    recoveredNotice,
    lanAddresses,
    runningApps,
    filters,
    initialized,
    busy,
    errorMessage,
    appTree,
    domainTree,
    filteredEntries,
    pendingBreakpointCount,
    init,
    dispose,
    start,
    stop,
    handlePageVisibilityChange,
    toggleSystemProxy,
    saveConfig,
    saveRuleGroups,
    updateThrottle,
    addHttpsRule,
    addIgnoreTLSHost,
    selectEntry,
    clear,
    replay,
    sendCustomRequest,
    copyCurl,
    resolveBreakpoint,
    exportHAR,
    importHAR,
    refreshCertStatus,
    installCert,
    exportCert,
    regenerateCert,
    refreshLanAddresses,
    refreshRunningApps,
    updateAppFilter,
    dismissRecoveredNotice,
    resetFilters
  }
})
