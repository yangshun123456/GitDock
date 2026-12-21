import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import * as api from '../api/wails'
import type {
  ProxyBreakpointItem,
  ProxyCertStatus,
  ProxyConfig,
  ProxyEntryDetail,
  ProxyEntrySummary,
  ProxyStatus,
  ProxyWSFrameEvent
} from '../api/wails'
import { useProxyStore } from './proxy'

type ListenerMap = {
  entriesBatch?: (entries: ProxyEntrySummary[]) => void
  statusChanged?: (status: ProxyStatus) => void
  breakpointHit?: (item: ProxyBreakpointItem) => void
  breakpointResolved?: (id: string) => void
  wsFrame?: (ev: ProxyWSFrameEvent) => void
  sysProxyRecovered?: (message: string) => void
}

const listeners: ListenerMap = {}

vi.mock('../api/wails', () => ({
  proxyConsumeRecoveredNotice: vi.fn(),
  proxyGetStatus: vi.fn(),
  proxyStart: vi.fn(),
  proxyStop: vi.fn(),
  proxyGetConfig: vi.fn(),
  proxySaveConfig: vi.fn(),
  proxyToggleSystemProxy: vi.fn(),
  proxyGetCertStatus: vi.fn(),
  proxyInstallCert: vi.fn(),
  proxyExportCert: vi.fn(),
  proxyRegenerateCert: vi.fn(),
  proxyGetLanAddresses: vi.fn(),
  proxyListEntries: vi.fn(),
  proxyGetEntryDetail: vi.fn(),
  proxyClearEntries: vi.fn(),
  proxyExportHAR: vi.fn(),
  proxyImportHAR: vi.fn(),
  proxyReplay: vi.fn(),
  proxySendRequest: vi.fn(),
  proxyCopyCurl: vi.fn(),
  proxyGetPendingBreakpoints: vi.fn(),
  proxyResolveBreakpoint: vi.fn(),
  proxySaveRuleGroups: vi.fn(),
  proxyUpdateThrottle: vi.fn(),
  proxyAddHttpsRule: vi.fn(),
  proxyAddIgnoreTLSHost: vi.fn(),
  proxyListRunningApps: vi.fn(),
  proxyUpdateAppFilter: vi.fn(),
  onProxyEntriesBatch: vi.fn((cb: (entries: ProxyEntrySummary[]) => void) => {
    listeners.entriesBatch = cb
    return () => {
      if (listeners.entriesBatch === cb) delete listeners.entriesBatch
    }
  }),
  onProxyStatusChanged: vi.fn((cb: (status: ProxyStatus) => void) => {
    listeners.statusChanged = cb
    return () => {
      if (listeners.statusChanged === cb) delete listeners.statusChanged
    }
  }),
  onProxyBreakpointHit: vi.fn((cb: (item: ProxyBreakpointItem) => void) => {
    listeners.breakpointHit = cb
    return () => {
      if (listeners.breakpointHit === cb) delete listeners.breakpointHit
    }
  }),
  onProxyBreakpointResolved: vi.fn((cb: (id: string) => void) => {
    listeners.breakpointResolved = cb
    return () => {
      if (listeners.breakpointResolved === cb) delete listeners.breakpointResolved
    }
  }),
  onProxyWSFrame: vi.fn((cb: (ev: ProxyWSFrameEvent) => void) => {
    listeners.wsFrame = cb
    return () => {
      if (listeners.wsFrame === cb) delete listeners.wsFrame
    }
  }),
  onProxySysProxyRecovered: vi.fn((cb: (message: string) => void) => {
    listeners.sysProxyRecovered = cb
    return () => {
      if (listeners.sysProxyRecovered === cb) delete listeners.sysProxyRecovered
    }
  })
}))

function makeConfig(overrides: Partial<ProxyConfig> = {}): ProxyConfig {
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
    maxEntries: 3000,
    maxBodyBytes: 2 * 1024 * 1024,
    appFilterMode: 'all',
    selectedApps: [],
    ruleGroups: [],
    ...overrides
  }
}

function makeStatus(overrides: Partial<ProxyStatus> = {}): ProxyStatus {
  return {
    running: false,
    port: 8899,
    listenAddr: '127.0.0.1:8899',
    allowLAN: false,
    systemProxyEnabled: false,
    upstreamKind: 'auto',
    upstreamLabel: '直连',
    pendingBreakpoints: 0,
    totalCaptured: 0,
    ...overrides
  }
}

function makeCertStatus(): ProxyCertStatus {
  return {
    exists: true,
    trusted: true,
    certPath: '/tmp/ca.pem',
    fingerprintSha256: 'abc',
    commonName: 'GitDock Proxy CA',
    notAfter: 1900000000,
    platform: 'darwin'
  }
}

function makeEntry(id: string, overrides: Partial<ProxyEntrySummary> = {}): ProxyEntrySummary {
  return {
    id,
    seq: Number(id.replace(/\D/g, '')) || 1,
    method: 'GET',
    scheme: 'https',
    host: 'api.example.com',
    path: `/v1/${id}`,
    url: `https://api.example.com/v1/${id}`,
    status: 200,
    contentType: 'application/json; charset=utf-8',
    reqSize: 128,
    resSize: 512,
    durationMs: 24,
    startedAt: 1700000000000,
    protocol: 'HTTP/1.1',
    isTunnel: false,
    isWebSocket: false,
    matchedRules: [],
    hasError: false,
    imported: false,
    ...overrides
  }
}

function makeDetail(id: string): ProxyEntryDetail {
  return {
    ...makeEntry(id),
    queryParams: [],
    reqHeaders: [],
    reqCookies: [],
    reqBody: '',
    reqBodyIsBinary: false,
    reqBodyTruncated: false,
    resHeaders: [],
    resCookies: [],
    resBody: '{"ok":true}',
    resBodyIsBinary: false,
    resBodyTruncated: false,
    bodyTruncated: false,
    resRawSize: 11,
    skippedRules: [],
    wsFrames: [],
    timing: {
      dnsMs: 1,
      connectMs: 2,
      tlsMs: 3,
      ttfbMs: 10,
      downloadMs: 8,
      totalMs: 24
    }
  }
}

function makeBreakpoint(id: string): ProxyBreakpointItem {
  return {
    id,
    entryId: `entry-${id}`,
    stage: 'request',
    ruleName: 'bp-rule',
    method: 'POST',
    url: 'https://api.example.com/v1/submit',
    headers: [{ key: 'Content-Type', value: 'application/json' }],
    body: '{"a":1}',
    isBinary: false,
    timeoutSec: 60,
    expiresAt: Date.now() + 60_000,
    createdAt: Date.now()
  }
}

describe('useProxyStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    for (const k of Object.keys(listeners) as Array<keyof ListenerMap>) {
      delete listeners[k]
    }
    vi.mocked(api.proxyGetStatus).mockResolvedValue(makeStatus())
    vi.mocked(api.proxyGetConfig).mockResolvedValue(makeConfig())
    vi.mocked(api.proxyGetCertStatus).mockResolvedValue(makeCertStatus())
    vi.mocked(api.proxyListEntries).mockResolvedValue([])
    vi.mocked(api.proxyGetPendingBreakpoints).mockResolvedValue([])
    vi.mocked(api.proxyConsumeRecoveredNotice).mockResolvedValue('')
    vi.mocked(api.proxyStop).mockResolvedValue(makeStatus({ running: false, systemProxyEnabled: false }))
    vi.mocked(api.proxyStart).mockResolvedValue(makeStatus({ running: true, systemProxyEnabled: true }))
    vi.mocked(api.proxyGetEntryDetail).mockImplementation(async (id) => makeDetail(id))
  })

  it('trims entries by maxEntries on proxy:entries-batch and computes domainTree counts', async () => {
    vi.mocked(api.proxyGetConfig).mockResolvedValue(makeConfig({ maxEntries: 3 }))
    const store = useProxyStore()
    await store.init()

    listeners.entriesBatch?.([
      makeEntry('1', { host: 'a.example.com' }),
      makeEntry('2', { host: 'b.example.com' })
    ])
    expect(store.entries.map((e) => e.id)).toEqual(['1', '2'])

    // Upserting existing id updates in place without inflating length; new entries push and trim oldest
    listeners.entriesBatch?.([
      makeEntry('2', { host: 'b.example.com', durationMs: 99 }),
      makeEntry('3', { host: 'b.example.com' }),
      makeEntry('4', { host: 'c.example.com' })
    ])

    expect(store.entries.map((e) => e.id)).toEqual(['2', '3', '4'])
    expect(store.entries[0].durationMs).toBe(99)
    expect(store.domainTree).toEqual([
      { host: 'b.example.com', count: 2 },
      { host: 'c.example.com', count: 1 }
    ])
  })

  it('filters entries accurately by domain, method, statusGroup (2xx/4xx/5xx/error), contentCategory, and keyword', async () => {
    const store = useProxyStore()
    await store.init()

    listeners.entriesBatch?.([
      makeEntry('1', {
        host: 'api.example.com',
        method: 'GET',
        status: 200,
        contentType: 'application/json',
        path: '/users',
        url: 'https://api.example.com/users'
      }),
      makeEntry('2', {
        host: 'api.example.com',
        method: 'POST',
        status: 404,
        contentType: 'application/json',
        path: '/orders/missing',
        url: 'https://api.example.com/orders/missing'
      }),
      makeEntry('3', {
        host: 'cdn.example.com',
        method: 'GET',
        status: 502,
        contentType: 'text/html',
        path: '/error.html',
        url: 'https://cdn.example.com/error.html'
      }),
      makeEntry('4', {
        host: 'ws.example.com',
        method: 'GET',
        scheme: 'wss',
        status: 101,
        contentType: '',
        isWebSocket: true,
        path: '/socket',
        url: 'wss://ws.example.com/socket'
      }),
      makeEntry('5', {
        host: 'broken.example.com',
        method: 'DELETE',
        status: 0,
        contentType: '',
        hasError: true,
        path: '/timeout',
        url: 'https://broken.example.com/timeout'
      })
    ])

    store.filters.domain = 'api.example.com'
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['1', '2'])

    store.filters.method = 'POST'
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['2'])

    store.filters.statusGroup = '4xx'
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['2'])

    store.filters.statusGroup = '2xx'
    store.filters.method = ''
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['1'])

    store.resetFilters()
    store.filters.statusGroup = '5xx'
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['3'])

    store.filters.statusGroup = 'error'
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['5'])

    store.resetFilters()
    store.filters.contentCategory = 'ws'
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['4'])

    store.filters.contentCategory = 'json'
    store.filters.keyword = 'missing'
    expect(store.filteredEntries.map((e) => e.id)).toEqual(['2'])
  })

  it('maintains pendingBreakpoints count on proxy:breakpoint-hit and proxy:breakpoint-resolved', async () => {
    const store = useProxyStore()
    await store.init()

    expect(store.pendingBreakpointCount).toBe(0)

    listeners.breakpointHit?.(makeBreakpoint('bp-1'))
    listeners.breakpointHit?.(makeBreakpoint('bp-2'))
    expect(store.pendingBreakpoints.map((b) => b.id)).toEqual(['bp-1', 'bp-2'])
    expect(store.pendingBreakpointCount).toBe(2)

    // Duplicate hit updates rather than duplicates
    listeners.breakpointHit?.(makeBreakpoint('bp-1'))
    expect(store.pendingBreakpointCount).toBe(2)

    listeners.breakpointResolved?.('bp-1')
    expect(store.pendingBreakpoints.map((b) => b.id)).toEqual(['bp-2'])
    expect(store.pendingBreakpointCount).toBe(1)

    listeners.breakpointResolved?.('bp-2')
    expect(store.pendingBreakpointCount).toBe(0)
  })

  it('auto-stops capture when handlePageVisibilityChange(false) is called while running and keeps entries in memory', async () => {
    const store = useProxyStore()
    await store.init()

    listeners.entriesBatch?.([makeEntry('e-1'), makeEntry('e-2')])
    expect(store.entries).toHaveLength(2)

    // When not running, should NOT call proxyStop
    expect(store.status.running).toBe(false)
    await store.handlePageVisibilityChange(false)
    expect(api.proxyStop).not.toHaveBeenCalled()
    expect(store.entries).toHaveLength(2)

    // Start capture -> status.running becomes true
    await store.start()
    expect(store.status.running).toBe(true)

    // Concurrent handlePageVisibilityChange(false) calls only trigger one proxyStop
    let resolveStop!: (st: ProxyStatus) => void
    vi.mocked(api.proxyStop).mockImplementationOnce(
      () =>
        new Promise<ProxyStatus>((resolve) => {
          resolveStop = resolve
        })
    )

    const p1 = store.handlePageVisibilityChange(false)
    const p2 = store.handlePageVisibilityChange(false)
    expect(api.proxyStop).toHaveBeenCalledTimes(1)

    resolveStop(makeStatus({ running: false, systemProxyEnabled: false }))
    await Promise.all([p1, p2])

    expect(store.status.running).toBe(false)
    expect(store.entries.map((e) => e.id)).toEqual(['e-1', 'e-2'])
  })

  it('auto-stops capture when handlePageVisibilityChange(false) is called while start() is pending and preserves entries', async () => {
    const store = useProxyStore()
    await store.init()

    listeners.entriesBatch?.([makeEntry('e-1'), makeEntry('e-2')])
    expect(store.entries.map((e) => e.id)).toEqual(['e-1', 'e-2'])

    let resolveStart!: (st: ProxyStatus) => void
    vi.mocked(api.proxyStart).mockImplementationOnce(
      () =>
        new Promise<ProxyStatus>((resolve) => {
          resolveStart = resolve
        })
    )

    const startPromise = store.start()
    expect(store.status.running).toBe(false)

    // Leave page while proxyStart() is still pending
    const leavePromise = store.handlePageVisibilityChange(false)
    expect(api.proxyStop).not.toHaveBeenCalled()

    // Now proxyStart() resolves with running: true
    resolveStart(makeStatus({ running: true, systemProxyEnabled: true }))
    await Promise.all([startPromise, leavePromise])

    expect(api.proxyStop).toHaveBeenCalledTimes(1)
    expect(store.status.running).toBe(false)
    expect(store.entries.map((e) => e.id)).toEqual(['e-1', 'e-2'])
  })

  it('ignores stale in-flight selectEntry result after clear()', async () => {
    vi.mocked(api.proxyClearEntries).mockResolvedValue(undefined)
    const store = useProxyStore()
    await store.init()

    listeners.entriesBatch?.([makeEntry('e-1')])

    let resolveDetail!: (detail: ProxyEntryDetail) => void
    vi.mocked(api.proxyGetEntryDetail).mockImplementationOnce(
      () =>
        new Promise<ProxyEntryDetail>((resolve) => {
          resolveDetail = resolve
        })
    )

    const selectPromise = store.selectEntry('e-1')
    expect(store.detailLoading).toBe(true)

    await store.clear()
    expect(store.entries).toEqual([])
    expect(store.selectedId).toBe('')
    expect(store.selectedDetail).toBeNull()
    expect(store.detailLoading).toBe(false)

    resolveDetail(makeDetail('e-1'))
    await selectPromise

    expect(store.selectedDetail).toBeNull()
    expect(store.detailLoading).toBe(false)
  })

  it('appends live WS frames for selected entry and manages recoveredNotice idempotently', async () => {
    vi.mocked(api.proxyConsumeRecoveredNotice).mockResolvedValue('已自动恢复系统代理')
    const store = useProxyStore()

    await Promise.all([store.init(), store.init()])
    expect(api.proxyGetStatus).toHaveBeenCalledTimes(1)
    expect(store.recoveredNotice).toBe('已自动恢复系统代理')

    store.dismissRecoveredNotice()
    expect(store.recoveredNotice).toBe('')

    listeners.sysProxyRecovered?.('异常退出后已恢复')
    expect(store.recoveredNotice).toBe('异常退出后已恢复')

    await store.selectEntry('ws-1')
    expect(store.selectedId).toBe('ws-1')
    expect(store.selectedDetail?.id).toBe('ws-1')

    listeners.wsFrame?.({
      entryId: 'other-id',
      frame: {
        id: 'f-0',
        seq: 1,
        direction: 'recv',
        opcode: 1,
        type: 'text',
        payload: 'ignored',
        size: 7,
        truncated: false,
        timestampMs: 1700000000001
      }
    })
    expect(store.selectedDetail?.wsFrames).toHaveLength(0)

    listeners.wsFrame?.({
      entryId: 'ws-1',
      frame: {
        id: 'f-1',
        seq: 1,
        direction: 'send',
        opcode: 1,
        type: 'text',
        payload: 'hello',
        size: 5,
        truncated: false,
        timestampMs: 1700000000002
      }
    })
    expect(store.selectedDetail?.wsFrames.map((f) => f.id)).toEqual(['f-1'])

    store.dispose()
    expect(store.initialized).toBe(false)
  })

  it('normalizes null slice fields from backend ProxyConfig into empty arrays', async () => {
    vi.mocked(api.proxyGetConfig).mockResolvedValueOnce({
      ...makeConfig(),
      httpsBlacklist: null as unknown as string[],
      httpsWhitelist: null as unknown as string[],
      ignoreUpstreamTLSHosts: null as unknown as string[],
      throttle: {
        ...makeConfig().throttle,
        matchDomains: null as unknown as string[]
      },
      ruleGroups: null as unknown as []
    })

    const store = useProxyStore()
    await store.init()

    expect(store.config.httpsBlacklist).toEqual([])
    expect(store.config.httpsWhitelist).toEqual([])
    expect(store.config.ignoreUpstreamTLSHosts).toEqual([])
    expect(store.config.throttle.matchDomains).toEqual([])
    expect(store.config.ruleGroups).toEqual([])
  })
})
