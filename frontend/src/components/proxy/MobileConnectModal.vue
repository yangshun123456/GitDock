<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useProxyStore } from '../../stores/proxy'
import { generateQrSvg } from '../../utils/qrSvg'
import UiCheckbox from '../UiCheckbox.vue'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'toast', payload: { type: 'success' | 'info' | 'warning' | 'error'; message: string }): void
}>()

const proxy = useProxyStore()

const selectedIp = ref('')
const refreshing = ref(false)
const togglingLan = ref(false)

const activePort = computed(() =>
  proxy.status.running && proxy.status.port > 0 ? proxy.status.port : proxy.config.port || 8899
)

const setupUrl = computed(() => {
  const ip = selectedIp.value.trim()
  if (!ip) return ''
  return `http://${ip}:${activePort.value}/setup`
})

const qrSvg = computed(() => {
  if (!setupUrl.value) return ''
  try {
    return generateQrSvg(setupUrl.value)
  } catch {
    return ''
  }
})

function syncSelectedIp() {
  const list = proxy.lanAddresses || []
  if (list.length === 0) {
    selectedIp.value = ''
    return
  }
  if (!selectedIp.value || !list.includes(selectedIp.value)) {
    selectedIp.value = list[0]
  }
}

async function refreshIps() {
  refreshing.value = true
  try {
    await proxy.refreshLanAddresses()
    syncSelectedIp()
  } finally {
    refreshing.value = false
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      syncSelectedIp()
      void refreshIps()
    }
  },
  { immediate: true }
)

watch(
  () => proxy.lanAddresses,
  () => syncSelectedIp()
)

async function toggleAllowLan() {
  if (togglingLan.value) return
  togglingLan.value = true
  const next = !proxy.config.allowLAN
  try {
    await proxy.saveConfig({
      ...proxy.config,
      allowLAN: next
    })
    if (proxy.errorMessage) {
      emit('toast', { type: 'error', message: `切换局域网监听失败：${proxy.errorMessage}` })
    } else {
      emit('toast', {
        type: 'info',
        message: next
          ? '已允许局域网设备连接（0.0.0.0，仅本次运行有效）'
          : '已关闭局域网接入，仅监听本机 127.0.0.1'
      })
    }
  } finally {
    togglingLan.value = false
  }
}

async function startCaptureNow() {
  await proxy.start()
  if (proxy.errorMessage) {
    emit('toast', { type: 'error', message: `启动抓包失败：${proxy.errorMessage}` })
  } else {
    emit('toast', { type: 'success', message: `抓包监听已启动 (${proxy.status.listenAddr})` })
  }
}

async function copyText(text: string, label: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    emit('toast', { type: 'success', message: `${label}已复制` })
  } catch {
    emit('toast', { type: 'warning', message: `无法写入剪贴板，请手动复制${label}` })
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
      class="w-[660px] max-w-[96vw] max-h-[90vh] rounded-xl border flex flex-col text-xs shadow-2xl overflow-hidden"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2">
          <span class="text-sm font-semibold">手机抓包扫码协同</span>
          <span
            class="px-1.5 py-0.5 rounded font-mono-code text-[10.5px]"
            :style="
              proxy.config.allowLAN
                ? 'background: rgba(56, 161, 105, 0.2); color: var(--gk-green);'
                : 'background: var(--gk-inset); color: var(--gk-dim);'
            "
          >
            {{ proxy.config.allowLAN ? '0.0.0.0 局域网已开放' : '仅监听 127.0.0.1' }}
          </span>
        </div>
        <button
          type="button"
          class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
          style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
          @click="emit('close')"
        >
          关闭
        </button>
      </div>

      <!-- Content -->
      <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-4">
        <!-- LAN Toggle + Non-persisted Amber Warning -->
        <div
          class="p-3 rounded-lg border space-y-2"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div class="flex items-center justify-between gap-3 cursor-pointer" @click="toggleAllowLan">
            <div>
              <div class="font-semibold text-[12.5px]">允许局域网设备连接（监听 0.0.0.0）</div>
              <div class="text-[11px]" style="color: var(--gk-muted);">
                开启后同一局域网下的手机/平板可通过下方 IP 与端口接入 GitDock 抓包代理
              </div>
            </div>
            <UiCheckbox :checked="proxy.config.allowLAN" :disabled="togglingLan" @toggle="toggleAllowLan" />
          </div>

          <div
            class="px-2.5 py-1.5 rounded border text-[11px] font-medium"
            style="background: rgba(226, 164, 59, 0.14); border-color: rgba(226, 164, 59, 0.42); color: var(--gk-amber);"
          >
            注意：该开关不持久化，重启 GitDock 后自动回落仅监听本机 127.0.0.1
          </div>

          <div
            v-if="proxy.config.allowLAN && !proxy.status.running"
            class="px-2.5 py-1.5 rounded border flex items-center justify-between gap-2 text-[11px]"
            style="background: rgba(76, 139, 245, 0.12); border-color: rgba(76, 139, 245, 0.35); color: var(--gk-text);"
          >
            <span>抓包服务尚未启动，手机暂时无法访问配置页或代理端口。</span>
            <button
              type="button"
              class="px-2.5 py-1 rounded font-semibold cursor-pointer shrink-0"
              style="background: var(--gk-green-btn-active); color: #ffffff;"
              :disabled="proxy.busy"
              @click="startCaptureNow"
            >
              立即开始抓包
            </button>
          </div>
        </div>

        <!-- QR Code + LAN IP Selector & Copyable Params -->
        <div class="grid grid-cols-1 sm:grid-cols-[200px_1fr] gap-4 items-start">
          <!-- QR Code Box -->
          <div class="flex flex-col items-center gap-2">
            <div
              v-if="qrSvg"
              class="qr-box w-48 h-48 p-2.5 rounded-xl border bg-white shadow-sm flex items-center justify-center"
              style="border-color: var(--gk-border);"
              v-html="qrSvg"
            />
            <div
              v-else
              class="w-48 h-48 rounded-xl border flex flex-col items-center justify-center text-center p-4 gap-2"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-dim);"
            >
              <span>未检测到可用局域网 IPv4</span>
              <button
                type="button"
                class="px-2.5 py-1 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer"
                style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                @click="refreshIps"
              >
                重新探测
              </button>
            </div>
            <div class="text-[11px] text-center" style="color: var(--gk-muted);">
              手机相机扫码打开证书与配置引导页
            </div>
          </div>

          <!-- LAN IP & Proxy Details -->
          <div class="space-y-3 min-w-0">
            <div class="space-y-1.5">
              <div class="flex items-center justify-between">
                <span class="font-medium" style="color: var(--gk-muted);">选择本机局域网 IPv4</span>
                <button
                  type="button"
                  class="text-[11px] hover:underline cursor-pointer disabled:opacity-50"
                  style="color: var(--gk-blue);"
                  :disabled="refreshing"
                  @click="refreshIps"
                >
                  {{ refreshing ? '探测中...' : '刷新网卡 IP' }}
                </button>
              </div>
              <select
                v-model="selectedIp"
                class="w-full px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none cursor-pointer"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                :disabled="proxy.lanAddresses.length === 0"
              >
                <option v-if="proxy.lanAddresses.length === 0" value="">暂无可用局域网 IP</option>
                <option v-for="ip in proxy.lanAddresses" :key="ip" :value="ip">{{ ip }}</option>
              </select>
            </div>

            <!-- Setup URL -->
            <div class="space-y-1">
              <span class="block text-[11px]" style="color: var(--gk-muted);">手机浏览器配置引导地址</span>
              <div class="flex items-center gap-1.5">
                <div
                  class="flex-1 min-w-0 px-2.5 py-1.5 rounded font-mono-code text-[11.5px] truncate"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-teal);"
                  :title="setupUrl"
                >
                  {{ setupUrl || '-' }}
                </div>
                <button
                  type="button"
                  class="px-2.5 py-1.5 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40"
                  style="border: 1px solid var(--gk-border); color: var(--gk-text);"
                  :disabled="!setupUrl"
                  @click="copyText(setupUrl, '引导地址')"
                >
                  复制
                </button>
              </div>
            </div>

            <!-- Proxy Host & Port Cards -->
            <div class="grid grid-cols-2 gap-2">
              <div
                class="p-2.5 rounded-lg border space-y-1"
                style="background: var(--gk-left); border-color: var(--gk-border);"
              >
                <div class="text-[10.5px]" style="color: var(--gk-dim);">代理服务器 (Host)</div>
                <div class="flex items-center justify-between gap-1">
                  <span class="font-mono-code font-semibold truncate">{{ selectedIp || '-' }}</span>
                  <button
                    type="button"
                    class="px-1.5 py-0.5 rounded text-[10.5px] hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40"
                    style="border: 1px solid var(--gk-border); color: var(--gk-blue);"
                    :disabled="!selectedIp"
                    @click="copyText(selectedIp, '代理服务器 IP')"
                  >
                    复制
                  </button>
                </div>
              </div>

              <div
                class="p-2.5 rounded-lg border space-y-1"
                style="background: var(--gk-left); border-color: var(--gk-border);"
              >
                <div class="text-[10.5px]" style="color: var(--gk-dim);">代理端口 (Port)</div>
                <div class="flex items-center justify-between gap-1">
                  <span class="font-mono-code font-semibold">{{ activePort }}</span>
                  <button
                    type="button"
                    class="px-1.5 py-0.5 rounded text-[10.5px] hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
                    style="border: 1px solid var(--gk-border); color: var(--gk-blue);"
                    @click="copyText(String(activePort), '代理端口')"
                  >
                    复制
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- iOS & Android Setup Steps Card -->
        <div
          class="p-3.5 rounded-lg border grid grid-cols-1 sm:grid-cols-2 gap-4 text-[11.5px]"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div class="space-y-1.5">
            <div class="font-semibold" style="color: var(--gk-blue);">iOS 配置步骤</div>
            <ol class="list-decimal pl-4 space-y-1 leading-relaxed" style="color: var(--gk-muted);">
              <li>确保手机与电脑在同一 Wi-Fi，使用 Safari 扫码打开 <span class="font-mono-code">/setup</span> 并下载描述文件。</li>
              <li>打开「设置 → 通用 → VPN 与设备管理」安装 <strong>GitDock Proxy Root CA</strong>。</li>
              <li>打开「设置 → 通用 → 关于本机 → 证书信任设置」开启完全信任。</li>
              <li>在当前 Wi-Fi 详情配置「HTTP 代理 → 手动」，填入上方服务器与端口。</li>
            </ol>
          </div>

          <div class="space-y-1.5">
            <div class="font-semibold" style="color: var(--gk-green);">Android 配置步骤</div>
            <ol class="list-decimal pl-4 space-y-1 leading-relaxed" style="color: var(--gk-muted);">
              <li>使用系统浏览器扫码打开 <span class="font-mono-code">/setup</span>，下载 <span class="font-mono-code">.crt</span> 根证书。</li>
              <li>打开「设置 → 安全/隐私 → 加密与凭据 → 安装证书 → CA 证书」选择下载的证书完成安装。</li>
              <li>长按当前已连接 Wi-Fi → 修改网络 → 高级选项，将代理改为「手动」并填入上方 IP 与端口。</li>
            </ol>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.qr-box :deep(svg) {
  width: 100%;
  height: 100%;
  display: block;
}
</style>
