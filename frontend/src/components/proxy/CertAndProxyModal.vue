<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { ProxyConfig, ProxyThrottlePreset, ProxyUpstreamMode } from '../../api/wails'
import { useProxyStore } from '../../stores/proxy'
import ConfirmDialog from '../ConfirmDialog.vue'
import UiCheckbox from '../UiCheckbox.vue'
import type { CertModalSection } from './PacketCaptureTool.vue'

const props = defineProps<{
  open: boolean
  initialTab: CertModalSection
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'toast', payload: { type: 'success' | 'info' | 'warning' | 'error'; message: string }): void
}>()

const proxy = useProxyStore()

const DEFAULT_HTTPS_BLACKLIST = [
  '*.apple.com',
  '*.icloud.com',
  '*.mzstatic.com',
  '*.push.apple.com',
  'ocsp.*',
  '*.digicert.com',
  '*.verisign.com',
  '*.alipay.com',
  '*.tenpay.com'
]

const TABS: Array<{ id: CertModalSection; label: string }> = [
  { id: 'cert', label: '证书管理' },
  { id: 'upstream', label: '上游代理与 TLS' },
  { id: 'https', label: 'HTTPS 解密范围' },
  { id: 'throttle', label: '弱网限速' },
  { id: 'limits', label: '内存与超时上限' }
]

const UPSTREAM_MODES: Array<{ id: ProxyUpstreamMode; label: string; desc: string }> = [
  { id: 'auto', label: '自动串联（推荐）', desc: '接管系统代理前自动检测并串联现有 HTTP / SOCKS5 / PAC 代理' },
  { id: 'direct', label: '直连目标服务器', desc: '不经过上游代理，直接连接目标主机' },
  { id: 'http', label: '手动 HTTP 代理', desc: '所有外发流量统一转发至指定 HTTP 代理' },
  { id: 'socks5', label: '手动 SOCKS5 代理', desc: '所有外发流量统一转发至指定 SOCKS5 代理' }
]

const THROTTLE_PRESETS: Array<{
  id: ProxyThrottlePreset
  label: string
  down: number
  up: number
  latency: number
  jitter: number
}> = [
  { id: 'none', label: '不限速', down: 0, up: 0, latency: 0, jitter: 0 },
  { id: 'wifi', label: 'Wi-Fi', down: 30000, up: 15000, latency: 10, jitter: 5 },
  { id: '4g', label: '4G', down: 4000, up: 1500, latency: 80, jitter: 20 },
  { id: '3g', label: '弱 3G', down: 750, up: 250, latency: 250, jitter: 60 },
  { id: 'custom', label: '自定义', down: 2000, up: 1000, latency: 100, jitter: 30 }
]

const activeTab = ref<CertModalSection>('cert')
const draft = ref<ProxyConfig>(cloneConfig(proxy.config))
const maxBodyMb = ref(2)
const saving = ref(false)
const confirmRegenOpen = ref(false)

const newIgnoreHost = ref('')
const newBlacklistHost = ref('')
const newWhitelistHost = ref('')
const newThrottleDomain = ref('')

function cloneConfig(cfg: ProxyConfig): ProxyConfig {
  return {
    ...cfg,
    httpsBlacklist: [...(cfg.httpsBlacklist || [])],
    httpsWhitelist: [...(cfg.httpsWhitelist || [])],
    ignoreUpstreamTLSHosts: [...(cfg.ignoreUpstreamTLSHosts || [])],
    upstream: { ...(cfg.upstream || { mode: 'auto', address: '' }) },
    throttle: {
      ...(cfg.throttle || {
        enabled: false,
        preset: 'none',
        downlinkKbps: 0,
        uplinkKbps: 0,
        latencyMs: 0,
        jitterMs: 0,
        matchDomains: []
      }),
      matchDomains: [...(cfg.throttle?.matchDomains || [])]
    },
    ruleGroups: [...(cfg.ruleGroups || [])]
  }
}

function applyPresetRatesIfNamed(throttle: ProxyConfig['throttle']) {
  if (!throttle.enabled) return
  if (throttle.preset === 'wifi' || throttle.preset === '4g' || throttle.preset === '3g') {
    const preset = THROTTLE_PRESETS.find((p) => p.id === throttle.preset)
    if (preset) {
      throttle.downlinkKbps = preset.down
      throttle.uplinkKbps = preset.up
      throttle.latencyMs = preset.latency
      throttle.jitterMs = preset.jitter
    }
  }
}

function hydrateDraft() {
  confirmRegenOpen.value = false
  draft.value = cloneConfig(proxy.config)
  applyPresetRatesIfNamed(draft.value.throttle)
  const mb = (proxy.config.maxBodyBytes || 2 * 1024 * 1024) / (1024 * 1024)
  maxBodyMb.value = Math.max(0.5, Math.round(mb * 10) / 10)
  newIgnoreHost.value = ''
  newBlacklistHost.value = ''
  newWhitelistHost.value = ''
  newThrottleDomain.value = ''
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      activeTab.value = props.initialTab || 'cert'
      hydrateDraft()
    } else {
      confirmRegenOpen.value = false
    }
  },
  { immediate: true }
)

watch(
  () => props.initialTab,
  (tab) => {
    if (props.open && tab) {
      activeTab.value = tab
    }
  }
)

const formattedNotAfter = computed(() => {
  const ts = proxy.certStatus?.notAfter
  if (!ts) return '未生成'
  const d = new Date(ts)
  return Number.isNaN(d.getTime()) ? String(ts) : d.toLocaleString('zh-CN')
})

async function copyText(text: string, label: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    emit('toast', { type: 'success', message: `${label}已复制到剪贴板` })
  } catch {
    emit('toast', { type: 'warning', message: `无法写入剪贴板，请手动复制${label}` })
  }
}

async function handleInstallCert() {
  await proxy.installCert()
  if (proxy.errorMessage) {
    emit('toast', { type: 'error', message: `安装证书失败：${proxy.errorMessage}` })
  } else if (proxy.certStatus?.trusted) {
    emit('toast', { type: 'success', message: 'Root CA 已安装并受系统信任' })
  } else {
    emit('toast', {
      type: 'warning',
      message: proxy.certStatus?.statusMessage || '已执行安装，请在系统钥匙串/证书管理器中确认信任状态'
    })
  }
}

async function handleExportCert() {
  const outPath = await proxy.exportCert()
  if (proxy.errorMessage) {
    emit('toast', { type: 'error', message: `导出证书失败：${proxy.errorMessage}` })
  } else if (outPath) {
    emit('toast', { type: 'success', message: `证书已导出至：${outPath}` })
  }
}

async function confirmRegenerateCert() {
  confirmRegenOpen.value = false
  await proxy.regenerateCert()
  if (proxy.errorMessage) {
    emit('toast', { type: 'error', message: `重新生成证书失败：${proxy.errorMessage}` })
  } else {
    emit('toast', { type: 'warning', message: '已重新生成 Root CA，请重新安装并信任新证书' })
  }
}

function addHostItem(list: string[], raw: string, clear: () => void) {
  const val = raw.trim()
  if (!val) return
  if (!list.includes(val)) {
    list.push(val)
  }
  clear()
}

function removeHostItem(list: string[], idx: number) {
  list.splice(idx, 1)
}

function restoreDefaultBlacklist() {
  draft.value.httpsBlacklist = [...DEFAULT_HTTPS_BLACKLIST]
  emit('toast', { type: 'info', message: '已恢复默认 HTTPS 透传黑名单（保存后生效）' })
}

function selectThrottlePreset(presetId: ProxyThrottlePreset) {
  const preset = THROTTLE_PRESETS.find((p) => p.id === presetId)
  if (!preset) return
  draft.value.throttle.preset = preset.id
  if (preset.id === 'none') {
    draft.value.throttle.enabled = false
    draft.value.throttle.downlinkKbps = 0
    draft.value.throttle.uplinkKbps = 0
    draft.value.throttle.latencyMs = 0
    draft.value.throttle.jitterMs = 0
    return
  }
  draft.value.throttle.enabled = true
  if (preset.id !== 'custom') {
    draft.value.throttle.downlinkKbps = preset.down
    draft.value.throttle.uplinkKbps = preset.up
    draft.value.throttle.latencyMs = preset.latency
    draft.value.throttle.jitterMs = preset.jitter
  } else if (
    draft.value.throttle.downlinkKbps === 0 &&
    draft.value.throttle.uplinkKbps === 0 &&
    draft.value.throttle.latencyMs === 0
  ) {
    draft.value.throttle.downlinkKbps = preset.down
    draft.value.throttle.uplinkKbps = preset.up
    draft.value.throttle.latencyMs = preset.latency
    draft.value.throttle.jitterMs = preset.jitter
  }
}

function onCustomThrottleInput() {
  draft.value.throttle.enabled = true
  draft.value.throttle.preset = 'custom'
}

async function handleSave() {
  const port = Number(draft.value.port)
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    activeTab.value = 'upstream'
    emit('toast', { type: 'warning', message: '监听端口必须在 1 ~ 65535 之间' })
    return
  }

  if (
    (draft.value.upstream.mode === 'http' || draft.value.upstream.mode === 'socks5') &&
    !draft.value.upstream.address.trim()
  ) {
    activeTab.value = 'upstream'
    emit('toast', { type: 'warning', message: '使用手动上游代理时请填写代理地址（如 127.0.0.1:7890）' })
    return
  }

  const clampedEntries = Math.min(10000, Math.max(500, Math.round(Number(draft.value.maxEntries) || 3000)))
  const clampedMb = Math.min(64, Math.max(0.5, Number(maxBodyMb.value) || 2))
  const clampedTimeout = Math.min(3600, Math.max(5, Math.round(Number(draft.value.breakpointTimeoutSec) || 120)))

  const finalConfig: ProxyConfig = {
    ...draft.value,
    port,
    allowLAN: proxy.config.allowLAN,
    appFilterMode: proxy.config.appFilterMode,
    selectedApps: [...(proxy.config.selectedApps || [])],
    ruleGroups: proxy.config.ruleGroups,
    upstream: {
      mode: draft.value.upstream.mode,
      address: draft.value.upstream.address.trim(),
      username: draft.value.upstream.username?.trim() || '',
      password: draft.value.upstream.password || ''
    },
    throttle: {
      ...draft.value.throttle,
      downlinkKbps: Math.max(0, Math.round(Number(draft.value.throttle.downlinkKbps) || 0)),
      uplinkKbps: Math.max(0, Math.round(Number(draft.value.throttle.uplinkKbps) || 0)),
      latencyMs: Math.max(0, Math.round(Number(draft.value.throttle.latencyMs) || 0)),
      jitterMs: Math.max(0, Math.round(Number(draft.value.throttle.jitterMs) || 0))
    },
    maxEntries: clampedEntries,
    maxBodyBytes: Math.round(clampedMb * 1024 * 1024),
    breakpointTimeoutSec: clampedTimeout
  }

  saving.value = true
  try {
    await proxy.saveConfig(finalConfig)
    if (proxy.errorMessage) {
      emit('toast', { type: 'error', message: `保存配置失败：${proxy.errorMessage}` })
      return
    }
    emit('toast', { type: 'success', message: '代理与证书设置已保存并生效' })
    emit('close')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-40 flex items-center justify-center p-4"
    style="background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(2px);"
    @click.self="emit('close')"
  >
    <div
      class="w-[760px] max-w-[96vw] max-h-[88vh] rounded-xl border flex flex-col text-xs shadow-2xl overflow-hidden"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <span class="text-sm font-semibold">证书与抓包代理设置</span>
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          @click="emit('close')"
        >
          关闭
        </button>
      </div>

      <!-- Tabs -->
      <div
        class="px-3 pt-2 border-b flex flex-wrap items-center gap-1 shrink-0 select-none"
        style="background: var(--gk-left); border-color: var(--gk-border);"
      >
        <button
          v-for="tab in TABS"
          :key="tab.id"
          type="button"
          class="px-3 py-1.5 rounded-t-md cursor-pointer transition-colors border-b-2"
          :style="
            activeTab === tab.id
              ? 'background: var(--gk-right); color: var(--gk-text); font-weight: 600; border-bottom-color: var(--gk-blue);'
              : 'color: var(--gk-muted); border-bottom-color: transparent;'
          "
          @click="activeTab = tab.id"
        >
          {{ tab.label }}
        </button>
      </div>

      <!-- Body -->
      <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-4">
        <!-- Tab 1: Cert Management -->
        <template v-if="activeTab === 'cert'">
          <div
            class="p-3.5 rounded-lg border space-y-3"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div class="flex items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <span
                  class="w-2.5 h-2.5 rounded-full shrink-0"
                  :style="{
                    background: proxy.certStatus?.trusted
                      ? 'var(--gk-green)'
                      : proxy.certStatus?.exists
                        ? 'var(--gk-amber)'
                        : 'var(--gk-dim)'
                  }"
                />
                <span class="font-semibold text-[13px]">
                  {{
                    proxy.certStatus?.trusted
                      ? 'Root CA 已安装并受系统信任'
                      : proxy.certStatus?.exists
                        ? 'Root CA 已生成但尚未受系统信任'
                        : 'Root CA 尚未生成'
                  }}
                </span>
              </div>
              <button
                type="button"
                class="px-2 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                @click="proxy.refreshCertStatus()"
              >
                刷新状态
              </button>
            </div>

            <div v-if="proxy.certStatus?.statusMessage" class="text-[11.5px]" style="color: var(--gk-muted);">
              {{ proxy.certStatus.statusMessage }}
            </div>

            <div
              v-if="proxy.certStatus?.platform === 'darwin' && !proxy.certStatus?.trusted && proxy.certStatus?.certPath"
              class="px-2.5 py-2 rounded border text-[11px] space-y-1"
              style="background: var(--gk-inset); border-color: var(--gk-divider); color: var(--gk-muted);"
            >
              <div>macOS 点击下方「一键安装并信任」会弹出系统钥匙串指纹/密码授权窗口；若未弹出或需手动信任，也可复制命令在终端执行：</div>
              <div class="flex items-center gap-1.5">
                <code class="flex-1 font-mono-code text-[10.5px] truncate select-all" style="color: var(--gk-text);">
                  security add-trusted-cert -r trustRoot -k ~/Library/Keychains/login.keychain-db "{{ proxy.certStatus.certPath }}"
                </code>
                <button
                  type="button"
                  class="px-1.5 py-0.5 rounded text-[10.5px] shrink-0 cursor-pointer hover:bg-[var(--gk-hover)]"
                  style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
                  @click="copyText(`security add-trusted-cert -r trustRoot -k ~/Library/Keychains/login.keychain-db &quot;${proxy.certStatus.certPath}&quot;`.replace(/&quot;/g, String.fromCharCode(34)), '终端安装命令')"
                >
                  复制命令
                </button>
              </div>
            </div>

            <div class="grid grid-cols-1 gap-2 pt-1 text-[11.5px]">
              <div class="flex items-center justify-between gap-2 py-1 border-b" style="border-color: var(--gk-divider);">
                <span style="color: var(--gk-dim);">证书通用名称</span>
                <span class="font-mono-code">{{ proxy.certStatus?.commonName || 'GitDock Proxy Root CA' }}</span>
              </div>
              <div class="flex items-center justify-between gap-2 py-1 border-b" style="border-color: var(--gk-divider);">
                <span style="color: var(--gk-dim);">有效期至</span>
                <span class="font-mono-code">{{ formattedNotAfter }}</span>
              </div>
              <div class="flex items-start justify-between gap-2 py-1 border-b" style="border-color: var(--gk-divider);">
                <span class="shrink-0" style="color: var(--gk-dim);">SHA-256 指纹</span>
                <div class="flex items-center gap-1.5 min-w-0">
                  <span class="font-mono-code break-all text-right">
                    {{ proxy.certStatus?.fingerprintSha256 || '（将在首次生成 CA 后显示）' }}
                  </span>
                  <button
                    v-if="proxy.certStatus?.fingerprintSha256"
                    type="button"
                    class="px-1.5 py-0.5 rounded text-[10.5px] shrink-0 cursor-pointer hover:bg-[var(--gk-hover)]"
                    style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
                    @click="copyText(proxy.certStatus?.fingerprintSha256 || '', '指纹')"
                  >
                    复制
                  </button>
                </div>
              </div>
              <div class="flex items-start justify-between gap-2 py-1">
                <span class="shrink-0" style="color: var(--gk-dim);">本地路径</span>
                <div class="flex items-center gap-1.5 min-w-0">
                  <span class="font-mono-code break-all text-right">
                    {{ proxy.certStatus?.certPath || '-' }}
                  </span>
                  <button
                    v-if="proxy.certStatus?.certPath"
                    type="button"
                    class="px-1.5 py-0.5 rounded text-[10.5px] shrink-0 cursor-pointer hover:bg-[var(--gk-hover)]"
                    style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
                    @click="copyText(proxy.certStatus?.certPath || '', '证书路径')"
                  >
                    复制
                  </button>
                </div>
              </div>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <button
              type="button"
              class="px-3.5 py-1.5 rounded font-semibold cursor-pointer disabled:opacity-50"
              style="background: var(--gk-green-btn-active); color: #ffffff;"
              :disabled="proxy.busy"
              @click="handleInstallCert"
            >
              一键安装并信任证书
            </button>
            <button
              type="button"
              class="px-3 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-50"
              style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              :disabled="proxy.busy"
              @click="handleExportCert"
            >
              导出证书 (.crt)
            </button>
            <button
              type="button"
              class="px-3 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-50"
              style="background: rgba(224, 93, 93, 0.14); border: 1px solid rgba(224, 93, 93, 0.45); color: var(--gk-red);"
              :disabled="proxy.busy"
              @click="confirmRegenOpen = true"
            >
              重新生成 CA
            </button>
          </div>

          <div class="text-[11px] leading-relaxed" style="color: var(--gk-dim);">
            提示：macOS 安装系统根证书时会触发系统钥匙串授权弹窗；如浏览器仍提示不信任，请确认已开启该证书对「SSL」的始终信任，或在手机扫码页下载安装移动端证书。
          </div>
        </template>

        <!-- Tab 2: Upstream & TLS -->
        <template v-else-if="activeTab === 'upstream'">
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <label class="p-3 rounded-lg border space-y-1.5" style="background: var(--gk-left); border-color: var(--gk-border);">
              <span class="block font-medium" style="color: var(--gk-muted);">代理监听端口</span>
              <input
                v-model.number="draft.port"
                type="number"
                min="1"
                max="65535"
                class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
              <span class="block text-[10.5px]" style="color: var(--gk-dim);">默认 8899；若被占用启动时自动向后探测可用端口</span>
            </label>

            <div
              class="p-3 rounded-lg border flex flex-col justify-between gap-2 cursor-pointer"
              style="background: var(--gk-left); border-color: var(--gk-border);"
              @click="draft.systemProxyOnStart = !draft.systemProxyOnStart"
            >
              <div class="flex items-center justify-between">
                <span class="font-medium">启动抓包时自动接管系统代理</span>
                <UiCheckbox
                  :checked="draft.systemProxyOnStart"
                  @toggle="draft.systemProxyOnStart = !draft.systemProxyOnStart"
                />
              </div>
              <span class="text-[10.5px]" style="color: var(--gk-dim);">
                开启后点击「开始抓包」自动写入系统代理，停止抓包或离开页面时自动还原原系统代理。
              </span>
            </div>
          </div>

          <!-- Upstream Mode -->
          <div
            class="p-3 rounded-lg border space-y-3"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div class="font-semibold">上游代理模式</div>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <button
                v-for="m in UPSTREAM_MODES"
                :key="m.id"
                type="button"
                class="p-2.5 rounded-lg border text-left cursor-pointer transition-colors space-y-1"
                :style="
                  draft.upstream.mode === m.id
                    ? 'background: var(--gk-select); border-color: rgba(76, 139, 245, 0.55);'
                    : 'background: var(--gk-inset); border-color: var(--gk-border);'
                "
                @click="draft.upstream.mode = m.id"
              >
                <div class="font-semibold">{{ m.label }}</div>
                <div class="text-[10.5px] leading-snug" style="color: var(--gk-dim);">{{ m.desc }}</div>
              </button>
            </div>

            <div
              v-if="draft.upstream.mode === 'http' || draft.upstream.mode === 'socks5'"
              class="grid grid-cols-1 sm:grid-cols-3 gap-2 pt-1"
            >
              <label class="space-y-1 sm:col-span-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">代理地址 (host:port)</span>
                <input
                  v-model="draft.upstream.address"
                  type="text"
                  placeholder="127.0.0.1:7890"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                />
              </label>
              <label class="space-y-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">用户名（可选）</span>
                <input
                  v-model="draft.upstream.username"
                  type="text"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                />
              </label>
              <label class="space-y-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">密码（可选）</span>
                <input
                  v-model="draft.upstream.password"
                  type="password"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                />
              </label>
            </div>
          </div>

          <!-- Upstream TLS Verification -->
          <div
            class="p-3 rounded-lg border space-y-3"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div
              class="flex items-center justify-between cursor-pointer"
              @click="draft.verifyUpstreamTLS = !draft.verifyUpstreamTLS"
            >
              <div>
                <div class="font-semibold">严格校验上游服务器 TLS 证书</div>
                <div class="text-[11px]" style="color: var(--gk-dim);">
                  建议保持开启以防止中间人攻击；内网测试或自签名证书域名可加入下方忽略列表
                </div>
              </div>
              <UiCheckbox :checked="draft.verifyUpstreamTLS" @toggle="draft.verifyUpstreamTLS = !draft.verifyUpstreamTLS" />
            </div>

            <div class="space-y-2 pt-1 border-t" style="border-color: var(--gk-divider);">
              <span class="block text-[11px] font-medium" style="color: var(--gk-muted);">
                忽略上游自签名证书校验的域名（支持通配符 *.dev.local）
              </span>
              <div class="flex items-center gap-1.5">
                <input
                  v-model="newIgnoreHost"
                  type="text"
                  placeholder="例如：*.internal.test 或 localhost"
                  class="flex-1 min-w-0 px-2.5 py-1 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @keyup.enter="addHostItem(draft.ignoreUpstreamTLSHosts, newIgnoreHost, () => (newIgnoreHost = ''))"
                />
                <button
                  type="button"
                  class="px-2.5 py-1 rounded cursor-pointer"
                  style="background: var(--gk-blue); color: #fff;"
                  @click="addHostItem(draft.ignoreUpstreamTLSHosts, newIgnoreHost, () => (newIgnoreHost = ''))"
                >
                  添加
                </button>
              </div>
              <div class="flex flex-wrap gap-1.5">
                <span
                  v-for="(host, idx) in draft.ignoreUpstreamTLSHosts"
                  :key="host"
                  class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded font-mono-code text-[11px]"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border);"
                >
                  <span>{{ host }}</span>
                  <button
                    type="button"
                    class="hover:text-[var(--gk-red)] cursor-pointer"
                    style="color: var(--gk-dim);"
                    @click="removeHostItem(draft.ignoreUpstreamTLSHosts, idx)"
                  >
                    ×
                  </button>
                </span>
                <span v-if="draft.ignoreUpstreamTLSHosts.length === 0" class="text-[11px]" style="color: var(--gk-dim);">
                  暂无忽略域名
                </span>
              </div>
            </div>
          </div>
        </template>

        <!-- Tab 3: HTTPS Decrypt Scope -->
        <template v-else-if="activeTab === 'https'">
          <div
            class="p-3 rounded-lg border space-y-3"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div
              class="flex items-center justify-between cursor-pointer"
              @click="draft.httpsDecryptEnabled = !draft.httpsDecryptEnabled"
            >
              <div>
                <div class="font-semibold">启用 HTTPS MITM 解密</div>
                <div class="text-[11px]" style="color: var(--gk-dim);">
                  关闭后所有 HTTPS CONNECT 请求均直接透传，不解密明文内容
                </div>
              </div>
              <UiCheckbox :checked="draft.httpsDecryptEnabled" @toggle="draft.httpsDecryptEnabled = !draft.httpsDecryptEnabled" />
            </div>

            <div class="flex flex-wrap gap-2 pt-1">
              <button
                type="button"
                class="flex-1 min-w-[200px] p-2.5 rounded-lg border text-left cursor-pointer"
                :style="
                  draft.httpsDecryptMode === 'all_except_blacklist'
                    ? 'background: var(--gk-select); border-color: rgba(76, 139, 245, 0.55);'
                    : 'background: var(--gk-inset); border-color: var(--gk-border);'
                "
                @click="draft.httpsDecryptMode = 'all_except_blacklist'"
              >
                <div class="font-semibold">全部解密（排除黑名单）</div>
                <div class="text-[10.5px]" style="color: var(--gk-dim);">解密除黑名单外的所有 HTTPS 域名（推荐）</div>
              </button>
              <button
                type="button"
                class="flex-1 min-w-[200px] p-2.5 rounded-lg border text-left cursor-pointer"
                :style="
                  draft.httpsDecryptMode === 'whitelist_only'
                    ? 'background: var(--gk-select); border-color: rgba(76, 139, 245, 0.55);'
                    : 'background: var(--gk-inset); border-color: var(--gk-border);'
                "
                @click="draft.httpsDecryptMode = 'whitelist_only'"
              >
                <div class="font-semibold">仅解密白名单域名</div>
                <div class="text-[10.5px]" style="color: var(--gk-dim);">仅解密白名单中的域名，其余全部透传</div>
              </button>
            </div>
          </div>

          <!-- Blacklist Editor -->
          <div
            class="p-3 rounded-lg border space-y-2"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="font-semibold">HTTPS 透传黑名单（跳过解密，{{ draft.httpsBlacklist.length }} 项）</span>
              <button
                type="button"
                class="px-2 py-0.5 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-teal);"
                @click="restoreDefaultBlacklist"
              >
                恢复默认黑名单
              </button>
            </div>
            <div class="flex items-center gap-1.5">
              <input
                v-model="newBlacklistHost"
                type="text"
                placeholder="输入域名或通配符，例如 *.apple.com"
                class="flex-1 min-w-0 px-2.5 py-1 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                @keyup.enter="addHostItem(draft.httpsBlacklist, newBlacklistHost, () => (newBlacklistHost = ''))"
              />
              <button
                type="button"
                class="px-2.5 py-1 rounded cursor-pointer"
                style="background: var(--gk-blue); color: #fff;"
                @click="addHostItem(draft.httpsBlacklist, newBlacklistHost, () => (newBlacklistHost = ''))"
              >
                添加
              </button>
            </div>
            <div class="flex flex-wrap gap-1.5 max-h-32 overflow-y-auto">
              <span
                v-for="(host, idx) in draft.httpsBlacklist"
                :key="host"
                class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded font-mono-code text-[11px]"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border);"
              >
                <span>{{ host }}</span>
                <button
                  type="button"
                  class="hover:text-[var(--gk-red)] cursor-pointer"
                  style="color: var(--gk-dim);"
                  @click="removeHostItem(draft.httpsBlacklist, idx)"
                >
                  ×
                </button>
              </span>
            </div>
          </div>

          <!-- Whitelist Editor -->
          <div
            class="p-3 rounded-lg border space-y-2"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div class="font-semibold">HTTPS 解密白名单（{{ draft.httpsWhitelist.length }} 项）</div>
            <div class="flex items-center gap-1.5">
              <input
                v-model="newWhitelistHost"
                type="text"
                placeholder="输入域名或通配符，例如 api.example.com"
                class="flex-1 min-w-0 px-2.5 py-1 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                @keyup.enter="addHostItem(draft.httpsWhitelist, newWhitelistHost, () => (newWhitelistHost = ''))"
              />
              <button
                type="button"
                class="px-2.5 py-1 rounded cursor-pointer"
                style="background: var(--gk-blue); color: #fff;"
                @click="addHostItem(draft.httpsWhitelist, newWhitelistHost, () => (newWhitelistHost = ''))"
              >
                添加
              </button>
            </div>
            <div class="flex flex-wrap gap-1.5 max-h-32 overflow-y-auto">
              <span
                v-for="(host, idx) in draft.httpsWhitelist"
                :key="host"
                class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded font-mono-code text-[11px]"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border);"
              >
                <span>{{ host }}</span>
                <button
                  type="button"
                  class="hover:text-[var(--gk-red)] cursor-pointer"
                  style="color: var(--gk-dim);"
                  @click="removeHostItem(draft.httpsWhitelist, idx)"
                >
                  ×
                </button>
              </span>
              <span v-if="draft.httpsWhitelist.length === 0" class="text-[11px]" style="color: var(--gk-dim);">
                暂无白名单域名
              </span>
            </div>
          </div>
        </template>

        <!-- Tab 4: Network Throttling -->
        <template v-else-if="activeTab === 'throttle'">
          <div
            class="p-3 rounded-lg border space-y-3"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div
              class="flex items-center justify-between cursor-pointer"
              @click="
                draft.throttle.enabled = !draft.throttle.enabled;
                if (draft.throttle.enabled && draft.throttle.preset === 'none') selectThrottlePreset('4g')
              "
            >
              <div>
                <div class="font-semibold">启用弱网限速模拟</div>
                <div class="text-[11px]" style="color: var(--gk-dim);">
                  对经过代理的请求（含 Map Local / Mock）施加带宽上限与人工延迟
                </div>
              </div>
              <UiCheckbox
                :checked="draft.throttle.enabled"
                @toggle="
                  draft.throttle.enabled = !draft.throttle.enabled;
                  if (draft.throttle.enabled && draft.throttle.preset === 'none') selectThrottlePreset('4g')
                "
              />
            </div>

            <div class="flex flex-wrap gap-1.5">
              <button
                v-for="preset in THROTTLE_PRESETS"
                :key="preset.id"
                type="button"
                class="px-3 py-1 rounded cursor-pointer transition-colors"
                :style="
                  (draft.throttle.enabled ? draft.throttle.preset : 'none') === preset.id
                    ? 'background: var(--gk-select); color: var(--gk-text); border: 1px solid var(--gk-blue); font-weight: 600;'
                    : 'background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);'
                "
                @click="selectThrottlePreset(preset.id)"
              >
                {{ preset.label }}
              </button>
            </div>

            <div class="grid grid-cols-2 sm:grid-cols-4 gap-2.5 pt-1">
              <label class="space-y-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">下行带宽 (kbps)</span>
                <input
                  v-model.number="draft.throttle.downlinkKbps"
                  type="number"
                  min="0"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="onCustomThrottleInput"
                />
              </label>
              <label class="space-y-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">上行带宽 (kbps)</span>
                <input
                  v-model.number="draft.throttle.uplinkKbps"
                  type="number"
                  min="0"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="onCustomThrottleInput"
                />
              </label>
              <label class="space-y-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">固定延迟 (ms)</span>
                <input
                  v-model.number="draft.throttle.latencyMs"
                  type="number"
                  min="0"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="onCustomThrottleInput"
                />
              </label>
              <label class="space-y-1">
                <span class="block text-[11px]" style="color: var(--gk-muted);">随机抖动 (ms)</span>
                <input
                  v-model.number="draft.throttle.jitterMs"
                  type="number"
                  min="0"
                  class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  @input="onCustomThrottleInput"
                />
              </label>
            </div>
          </div>

          <div
            class="p-3 rounded-lg border space-y-2"
            style="background: var(--gk-left); border-color: var(--gk-border);"
          >
            <div class="font-semibold">限速生效域名过滤（留空表示对所有域名生效）</div>
            <div class="flex items-center gap-1.5">
              <input
                v-model="newThrottleDomain"
                type="text"
                placeholder="例如：*.api.example.com"
                class="flex-1 min-w-0 px-2.5 py-1 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                @keyup.enter="addHostItem(draft.throttle.matchDomains, newThrottleDomain, () => (newThrottleDomain = ''))"
              />
              <button
                type="button"
                class="px-2.5 py-1 rounded cursor-pointer"
                style="background: var(--gk-blue); color: #fff;"
                @click="addHostItem(draft.throttle.matchDomains, newThrottleDomain, () => (newThrottleDomain = ''))"
              >
                添加
              </button>
            </div>
            <div class="flex flex-wrap gap-1.5">
              <span
                v-for="(host, idx) in draft.throttle.matchDomains"
                :key="host"
                class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded font-mono-code text-[11px]"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border);"
              >
                <span>{{ host }}</span>
                <button
                  type="button"
                  class="hover:text-[var(--gk-red)] cursor-pointer"
                  style="color: var(--gk-dim);"
                  @click="removeHostItem(draft.throttle.matchDomains, idx)"
                >
                  ×
                </button>
              </span>
              <span v-if="draft.throttle.matchDomains.length === 0" class="text-[11px]" style="color: var(--gk-dim);">
                当前将对所有代理域名生效
              </span>
            </div>
          </div>
        </template>

        <!-- Tab 5: Memory & Timeout Limits -->
        <template v-else>
          <div class="grid grid-cols-1 gap-3">
            <label
              class="p-3.5 rounded-lg border space-y-1.5"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between">
                <span class="font-semibold">最大保留抓包条数（500 ~ 10000）</span>
                <span class="font-mono-code text-[11px]" style="color: var(--gk-teal);">{{ draft.maxEntries }} 条</span>
              </div>
              <input
                v-model.number="draft.maxEntries"
                type="number"
                min="500"
                max="10000"
                step="100"
                class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
              <span class="block text-[11px]" style="color: var(--gk-dim);">
                抓包记录采用环形缓冲区仅存于内存，超出上限时自动淘汰最早记录（默认 3000 条）。
              </span>
            </label>

            <label
              class="p-3.5 rounded-lg border space-y-1.5"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between">
                <span class="font-semibold">单条 Body 最大采集内存上限（MB）</span>
                <span class="font-mono-code text-[11px]" style="color: var(--gk-teal);">{{ maxBodyMb }} MB</span>
              </div>
              <input
                v-model.number="maxBodyMb"
                type="number"
                min="0.5"
                max="64"
                step="0.5"
                class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
              <span class="block text-[11px]" style="color: var(--gk-dim);">
                默认 2 MB；超大文件下载或 SSE 流超过上限时仍会正常透传客户端，仅截断抓包预览并跳过 Body 改写。
              </span>
            </label>

            <label
              class="p-3.5 rounded-lg border space-y-1.5"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between">
                <span class="font-semibold">断点等待超时自动放行时间（秒）</span>
                <span class="font-mono-code text-[11px]" style="color: var(--gk-teal);">{{ draft.breakpointTimeoutSec }} 秒</span>
              </div>
              <input
                v-model.number="draft.breakpointTimeoutSec"
                type="number"
                min="5"
                max="3600"
                class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
              <span class="block text-[11px]" style="color: var(--gk-dim);">
                命中断点后若未在倒计时结束前手动操作，超时后将自动原样放行，防止客户端连接无限挂起（默认 120 秒）。
              </span>
            </label>
          </div>
        </template>
      </div>

      <!-- Footer -->
      <div
        class="px-4 py-3 border-t flex items-center justify-end gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <button
          type="button"
          class="px-3 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          @click="emit('close')"
        >
          取消
        </button>
        <button
          type="button"
          class="px-4 py-1.5 rounded font-semibold cursor-pointer disabled:opacity-50"
          style="background: var(--gk-blue); color: #ffffff;"
          :disabled="saving"
          @click="handleSave"
        >
          {{ saving ? '保存中...' : '保存并生效' }}
        </button>
      </div>
    </div>

    <ConfirmDialog
      :open="confirmRegenOpen"
      title="确认重新生成 Root CA 根证书？"
      message="重新生成后，原先在电脑或手机上已安装并信任的 GitDock Proxy Root CA 将立即失效，需要重新安装并信任新证书。"
      confirm-label="确认重新生成"
      :danger="true"
      @confirm="confirmRegenerateCert"
      @cancel="confirmRegenOpen = false"
    />
  </div>
</template>
