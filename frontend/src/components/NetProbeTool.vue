<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import * as api from '../api/wails'
import type { NetworkProbeResult } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'

const ws = useWorkspaceStore()

const STORAGE_KEY = 'gitdock:netprobe:recent'
const COMMON_PORTS = [22, 80, 443, 3306, 5432, 6379, 5173, 8080, 8888]
const TIMEOUT_OPTIONS = [
  { label: '1 秒', value: 1000 },
  { label: '3 秒', value: 3000 },
  { label: '5 秒', value: 5000 },
  { label: '10 秒', value: 10000 }
]

interface ProbeRecord extends NetworkProbeResult {
  uid: string
  reprobing?: boolean
}

let uidSeq = 1
const mode = ref<'single' | 'batch'>('single')
const singleInput = ref('')
const batchInput = ref('')
const timeoutMs = ref(3000)
const running = ref(false)
const results = ref<ProbeRecord[]>([])
const expandedDetails = reactive<Record<string, boolean>>({})

function loadRecentTargets(): string[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    const parsed = raw ? JSON.parse(raw) : []
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string' && x.trim() !== '').slice(0, 12) : []
  } catch {
    return []
  }
}

const recentTargets = ref<string[]>(loadRecentTargets())

function saveRecentTarget(target: string) {
  const clean = target.trim()
  if (!clean) return
  const next = [clean, ...recentTargets.value.filter((t) => t !== clean)].slice(0, 12)
  recentTargets.value = next
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next))
  } catch {
    // Ignore storage quota errors
  }
}

function removeRecentTarget(target: string) {
  recentTargets.value = recentTargets.value.filter((t) => t !== target)
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(recentTargets.value))
  } catch {
    // Ignore storage errors
  }
}

const summary = computed(() => {
  let ok = 0
  let fail = 0
  for (const r of results.value) {
    if (r.reachable) ok++
    else fail++
  }
  return { total: results.value.length, ok, fail }
})

function extractHostBase(raw: string): string {
  const s = raw.trim()
  if (!s) return ''
  // Strip existing :port or space port so clicking a port chip swaps cleanly
  if (s.startsWith('[')) {
    const closeIdx = s.indexOf(']')
    return closeIdx > 0 ? s.slice(0, closeIdx + 1) : s
  }
  if (s.includes('://')) {
    try {
      const u = new URL(s)
      return u.hostname
    } catch {
      return s
    }
  }
  const spaceIdx = s.indexOf(' ')
  if (spaceIdx > 0) return s.slice(0, spaceIdx)
  const colonIdx = s.indexOf(':')
  const lastColon = s.lastIndexOf(':')
  if (colonIdx > 0 && colonIdx === lastColon) {
    return s.slice(0, colonIdx)
  }
  return s
}

async function runSingleProbe(overrideTarget?: string) {
  const target = (overrideTarget ?? singleInput.value).trim()
  if (!target || running.value) return
  if (overrideTarget !== undefined) {
    singleInput.value = target
  }
  running.value = true
  try {
    const res = await api.probeNetworkTarget(target, timeoutMs.value)
    const uid = `probe-${uidSeq++}`
    results.value.unshift({ ...res, uid })
    if (results.value.length > 100) {
      results.value.splice(100)
    }
    if (res.mode !== 'invalid') {
      saveRecentTarget(target)
    }
  } catch (err) {
    ws.showNotice({ type: 'error', message: `检测失败：${err instanceof Error ? err.message : String(err)}` })
  } finally {
    running.value = false
  }
}

async function probeWithPort(port: number) {
  const base = extractHostBase(singleInput.value)
  if (!base) {
    ws.showNotice({ type: 'info', message: '请先输入 IP 或域名，再点击端口快捷探测' }, 2500)
    return
  }
  const next = `${base}:${port}`
  singleInput.value = next
  await runSingleProbe(next)
}

async function runBatchProbe() {
  if (running.value) return
  const lines = batchInput.value
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('#'))
  if (lines.length === 0) {
    ws.showNotice({ type: 'info', message: '请先输入至少一条 IP 或 IP:端口（每行一条）' }, 2500)
    return
  }
  running.value = true
  try {
    const list = await api.probeNetworkBatch(lines, timeoutMs.value)
    const stamped = list.map((res) => ({ ...res, uid: `probe-${uidSeq++}` }))
    results.value = [...stamped, ...results.value].slice(0, 120)
    for (const r of list) {
      if (r.mode !== 'invalid' && r.input) {
        saveRecentTarget(r.input)
      }
    }
  } catch (err) {
    ws.showNotice({ type: 'error', message: `批量检测失败：${err instanceof Error ? err.message : String(err)}` })
  } finally {
    running.value = false
  }
}

async function reprobeRow(row: ProbeRecord) {
  if (row.reprobing) return
  row.reprobing = true
  try {
    const res = await api.probeNetworkTarget(row.input, timeoutMs.value)
    Object.assign(row, res)
  } finally {
    row.reprobing = false
  }
}

async function reprobeAllResults() {
  if (running.value || results.value.length === 0) return
  const targets = results.value.map((r) => r.input)
  running.value = true
  try {
    const list = await api.probeNetworkBatch(targets, timeoutMs.value)
    results.value = list.map((res) => ({ ...res, uid: `probe-${uidSeq++}` }))
  } finally {
    running.value = false
  }
}

function fillBatchSample() {
  batchInput.value = [
    '# 每行一条，支持 IP、域名、IP:端口、空格分隔或 URL',
    '127.0.0.1',
    '127.0.0.1:5173',
    'github.com:443',
    '223.5.5.5:53'
  ].join('\n')
}

function formatTime(ts: number): string {
  const d = new Date(ts)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function latencyColor(ms: number): string {
  if (ms < 50) return '#3fb950'
  if (ms < 200) return 'var(--gk-amber)'
  return 'var(--gk-red)'
}

async function copyResult(row: ProbeRecord) {
  const line = `${row.input} | ${row.mode.toUpperCase()} | ${row.reachable ? '通' : '不通'}${row.reachable ? ` (${row.latencyMs}ms)` : ''} | ${row.message}`
  try {
    await navigator.clipboard.writeText(line)
    ws.showNotice({ type: 'info', message: `已复制检测结果：${row.input}` }, 2200)
  } catch {
    ws.showNotice({ type: 'warning', message: '复制失败' })
  }
}
</script>

<template>
  <section class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden" style="background: var(--gk-canvas);">
    <!-- Top Control Panel -->
    <div
      class="px-5 py-3.5 border-b space-y-3 shrink-0"
      style="background: var(--gk-left); border-color: var(--gk-divider);"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2.5">
          <span class="text-sm font-semibold" style="color: var(--gk-text);">网络连通性测试</span>
          <div
            class="inline-flex items-center p-0.5 rounded-md border text-xs"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <button
              type="button"
              class="px-2.5 py-0.5 rounded cursor-pointer transition-colors"
              :style="
                mode === 'single'
                  ? 'background: var(--gk-toolbar); color: var(--gk-teal); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              @click="mode = 'single'"
            >
              单目标测试
            </button>
            <button
              type="button"
              class="px-2.5 py-0.5 rounded cursor-pointer transition-colors"
              :style="
                mode === 'batch'
                  ? 'background: var(--gk-toolbar); color: var(--gk-teal); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              @click="mode = 'batch'"
            >
              批量并发测试
            </button>
          </div>
        </div>

        <div class="flex items-center gap-2 text-xs">
          <span style="color: var(--gk-muted);">超时时间</span>
          <div
            class="inline-flex items-center p-0.5 rounded-md border"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <button
              v-for="opt in TIMEOUT_OPTIONS"
              :key="opt.value"
              type="button"
              class="px-2 py-0.5 rounded cursor-pointer transition-colors"
              :style="
                timeoutMs === opt.value
                  ? 'background: var(--gk-toolbar); color: var(--gk-text); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              @click="timeoutMs = opt.value"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>
      </div>

      <!-- Single Mode Form -->
      <div v-if="mode === 'single'" class="space-y-2.5">
        <form class="flex items-center gap-2" @submit.prevent="runSingleProbe()">
          <input
            v-model="singleInput"
            type="text"
            placeholder="输入 IP（如 172.16.40.101）、IP:端口（如 172.16.40.101:8888）、IP 端口 或完整 URL..."
            class="flex-1 px-3 py-2 rounded-lg font-mono-code text-[13px] focus:outline-none"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          />
          <button
            type="submit"
            class="px-4 py-2 rounded-lg text-xs font-semibold cursor-pointer shrink-0 disabled:opacity-45"
            style="background: var(--gk-blue); color: #fff;"
            :disabled="running || !singleInput.trim()"
          >
            {{ running ? '探测中...' : '立即测试' }}
          </button>
        </form>

        <!-- Quick Common Ports Strip -->
        <div class="flex flex-wrap items-center gap-1.5 text-xs">
          <span style="color: var(--gk-dim);">快捷附加端口：</span>
          <button
            v-for="port in COMMON_PORTS"
            :key="port"
            type="button"
            class="px-2 py-0.5 rounded font-mono-code hover:bg-[var(--gk-hover)] cursor-pointer border transition-colors"
            style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);"
            :disabled="running"
            :title="`对当前 IP/主机测试 TCP 端口 ${port}`"
            @click="probeWithPort(port)"
          >
            :{{ port }}
          </button>
          <span class="ml-auto text-[11px]" style="color: var(--gk-dim);">
            纯 IP / 域名走 ICMP Ping · 带端口或 URL 走 TCP 握手探测
          </span>
        </div>
      </div>

      <!-- Batch Mode Form -->
      <div v-else class="space-y-2">
        <textarea
          v-model="batchInput"
          rows="4"
          placeholder="每行输入一个目标（支持 IP、域名、IP:端口、空格分隔端口或 URL，以 # 开头的行自动忽略）&#10;例如：&#10;172.16.40.101&#10;172.16.40.101:8888&#10;192.168.1.10 3306"
          class="w-full px-3 py-2 rounded-lg font-mono-code text-xs focus:outline-none resize-y leading-relaxed"
          style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
        />
        <div class="flex items-center justify-between gap-2 text-xs">
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
              style="border-color: var(--gk-border); color: var(--gk-muted);"
              @click="fillBatchSample"
            >
              填入示例
            </button>
            <button
              type="button"
              class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
              style="border-color: var(--gk-border); color: var(--gk-muted);"
              @click="batchInput = ''"
            >
              清空输入
            </button>
          </div>
          <button
            type="button"
            class="px-4 py-1.5 rounded-lg text-xs font-semibold cursor-pointer disabled:opacity-45"
            style="background: var(--gk-blue); color: #fff;"
            :disabled="running || !batchInput.trim()"
            @click="runBatchProbe"
          >
            {{ running ? '并发探测中...' : '并发批量测试' }}
          </button>
        </div>
      </div>

      <!-- Recent Targets Quick Chips -->
      <div v-if="recentTargets.length > 0" class="flex flex-wrap items-center gap-1.5 text-xs pt-0.5">
        <span style="color: var(--gk-dim);">最近检测：</span>
        <div
          v-for="rt in recentTargets"
          :key="rt"
          class="inline-flex items-center rounded-full border overflow-hidden"
          style="background: var(--gk-inset); border-color: var(--gk-border);"
        >
          <button
            type="button"
            class="px-2.5 py-0.5 font-mono-code hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-text);"
            :disabled="running"
            @click="runSingleProbe(rt)"
          >
            {{ rt }}
          </button>
          <button
            type="button"
            class="px-1.5 py-0.5 hover:bg-[var(--gk-hover)] cursor-pointer"
            style="color: var(--gk-dim);"
            title="移除此记录"
            @click="removeRecentTarget(rt)"
          >
            ×
          </button>
        </div>
      </div>
    </div>

    <!-- Results Header Bar -->
    <div
      class="px-5 py-2 border-b flex items-center justify-between gap-2 text-xs shrink-0"
      style="background: var(--gk-toolbar); border-color: var(--gk-divider);"
    >
      <div class="flex items-center gap-3">
        <span class="font-medium" style="color: var(--gk-text);">检测结果</span>
        <span v-if="summary.total > 0" style="color: var(--gk-muted);">
          总计 <strong style="color: var(--gk-text);">{{ summary.total }}</strong> ·
          <span style="color: #3fb950;">通 {{ summary.ok }}</span> ·
          <span style="color: var(--gk-red);">不通 {{ summary.fail }}</span>
        </span>
      </div>
      <div class="flex items-center gap-2">
        <button
          v-if="results.length > 0"
          type="button"
          class="px-2.5 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border disabled:opacity-45"
          style="border-color: var(--gk-border); color: var(--gk-text);"
          :disabled="running"
          @click="reprobeAllResults"
        >
          全部重测
        </button>
        <button
          v-if="results.length > 0"
          type="button"
          class="px-2.5 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
          style="border-color: var(--gk-border); color: var(--gk-muted);"
          @click="results = []"
        >
          清空结果
        </button>
      </div>
    </div>

    <!-- Results List -->
    <div class="flex-1 overflow-y-auto p-4 space-y-2">
      <div
        v-if="results.length === 0"
        class="h-full flex flex-col items-center justify-center text-center space-y-2 text-xs"
        style="color: var(--gk-dim);"
      >
        <div class="text-sm font-medium" style="color: var(--gk-muted);">输入 IP 或 IP:端口 开始测试网络连通性</div>
        <div>支持直接粘贴内网地址（如 172.16.40.101:8888）、空格分隔（192.168.1.10 3306）或完整 HTTP/Redis/DB 链接</div>
      </div>

      <div
        v-for="row in results"
        :key="row.uid"
        class="rounded-lg border overflow-hidden"
        :style="{
          background: 'var(--gk-left)',
          borderColor: row.reachable ? 'rgba(63, 185, 80, 0.35)' : 'rgba(229, 83, 75, 0.4)'
        }"
      >
        <div class="px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2.5 min-w-0 flex-1">
            <span
              class="px-2 py-0.5 rounded text-xs font-semibold shrink-0"
              :style="
                row.reachable
                  ? 'background: rgba(63, 185, 80, 0.18); color: #3fb950;'
                  : 'background: rgba(229, 83, 75, 0.2); color: var(--gk-red);'
              "
            >
              {{ row.reachable ? '✓ 通' : '✗ 不通' }}
            </span>

            <span
              class="px-1.5 py-0.5 rounded font-mono-code text-[11px] font-semibold uppercase shrink-0"
              :style="
                row.mode === 'tcp'
                  ? 'background: rgba(76, 139, 245, 0.18); color: var(--gk-blue);'
                  : row.mode === 'ping'
                    ? 'background: rgba(63, 182, 198, 0.18); color: var(--gk-teal);'
                    : 'background: var(--gk-inset); color: var(--gk-dim);'
              "
            >
              {{ row.mode === 'tcp' ? 'TCP' : row.mode === 'ping' ? 'PING' : '无效' }}
            </span>

            <span class="font-mono-code text-[13px] font-semibold truncate" style="color: var(--gk-text);">
              {{ row.input }}
            </span>

            <span
              v-if="row.resolvedIp && row.resolvedIp !== row.host"
              class="font-mono-code text-[11px] px-1.5 py-0.5 rounded shrink-0"
              style="background: var(--gk-inset); color: var(--gk-muted);"
            >
              {{ row.resolvedIp }}
            </span>

            <span class="text-xs truncate" style="color: var(--gk-muted);" :title="row.message">
              {{ row.message }}
            </span>
          </div>

          <div class="flex items-center gap-2 shrink-0 text-xs">
            <span
              v-if="row.reachable && row.latencyMs >= 0"
              class="font-mono-code font-semibold px-2 py-0.5 rounded"
              :style="{ background: 'var(--gk-inset)', color: latencyColor(row.latencyMs) }"
            >
              {{ row.latencyMs.toFixed(1) }} ms
            </span>
            <span class="font-mono-code text-[11px]" style="color: var(--gk-dim);">
              {{ formatTime(row.checkedAt) }}
            </span>
            <button
              v-if="row.detail"
              type="button"
              class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
              style="border-color: var(--gk-border); color: var(--gk-muted);"
              @click="expandedDetails[row.uid] = !expandedDetails[row.uid]"
            >
              {{ expandedDetails[row.uid] ? '收起详情' : '详情' }}
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border disabled:opacity-45"
              style="border-color: var(--gk-border); color: var(--gk-text);"
              :disabled="row.reprobing"
              @click="reprobeRow(row)"
            >
              {{ row.reprobing ? '测试中...' : '重测' }}
            </button>
            <button
              type="button"
              class="px-2 py-0.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer border"
              style="border-color: var(--gk-border); color: var(--gk-muted);"
              @click="copyResult(row)"
            >
              复制
            </button>
          </div>
        </div>

        <pre
          v-if="row.detail && expandedDetails[row.uid]"
          class="m-0 px-3.5 py-2.5 border-t font-mono-code text-[11.5px] leading-5 whitespace-pre-wrap break-words max-h-48 overflow-auto select-text"
          style="background: var(--gk-inset); border-color: var(--gk-divider); color: var(--gk-muted);"
        >{{ row.detail }}</pre>
      </div>
    </div>
  </section>
</template>
