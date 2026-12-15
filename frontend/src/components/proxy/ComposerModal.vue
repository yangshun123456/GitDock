<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { ProxyComposeRequest, ProxyEntryDetail, ProxyKeyValue } from '../../api/wails'
import { useProxyStore } from '../../stores/proxy'
import UiCheckbox from '../UiCheckbox.vue'
import type { ProxyComposerSeed } from './PacketCaptureTool.vue'

const props = defineProps<{
  open: boolean
  seed: ProxyComposerSeed | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'toast', payload: { type: 'success' | 'info' | 'warning' | 'error'; message: string }): void
}>()

const proxy = useProxyStore()

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS']

const method = ref('GET')
const url = ref('https://')
const headers = ref<ProxyKeyValue[]>([])
const body = ref('')
const bodyBase64 = ref('')
const applyRules = ref(false)
const sending = ref(false)
const sendError = ref('')
const responseDetail = ref<ProxyEntryDetail | null>(null)
const responseTab = ref<'body' | 'headers'>('body')
const prettyJson = ref(true)
const reqTab = ref<'headers' | 'body'>('headers')

const IGNORED_SEED_HEADERS = new Set([
  'content-length',
  'content-encoding',
  'connection',
  'transfer-encoding',
  'upgrade',
  'proxy-connection',
  'keep-alive'
])

function hydrateFromSeed() {
  sendError.value = ''
  responseDetail.value = null
  responseTab.value = 'body'
  applyRules.value = false

  if (!props.seed) {
    method.value = 'GET'
    url.value = 'https://'
    headers.value = []
    body.value = ''
    bodyBase64.value = ''
    reqTab.value = 'headers'
    return
  }

  method.value = (props.seed.method || 'GET').toUpperCase()
  url.value = props.seed.url || 'https://'
  headers.value = (props.seed.headers || [])
    .filter((h) => h.key && !h.key.startsWith(':') && !IGNORED_SEED_HEADERS.has(h.key.toLowerCase()))
    .map((h) => ({ ...h }))
  body.value = props.seed.body || ''
  bodyBase64.value = !props.seed.body && props.seed.bodyBase64 ? props.seed.bodyBase64 : ''
  reqTab.value = body.value || bodyBase64.value ? 'body' : 'headers'
}

watch(
  () => [props.open, props.seed] as const,
  ([isOpen]) => {
    if (isOpen) {
      hydrateFromSeed()
    }
  },
  { immediate: true }
)

function addHeaderRow() {
  headers.value.push({ key: '', value: '' })
}

function removeHeaderRow(idx: number) {
  headers.value.splice(idx, 1)
}

function onBodyInput() {
  if (bodyBase64.value) {
    bodyBase64.value = ''
  }
}

function formatReqJson() {
  const raw = body.value.trim()
  if (!raw) return
  try {
    body.value = JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    emit('toast', { type: 'warning', message: '请求 Body 不是合法 JSON，无法格式化' })
  }
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes < 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function statusColor(detail: ProxyEntryDetail): string {
  if (detail.hasError || detail.status === 0) return 'var(--gk-red)'
  if (detail.status >= 200 && detail.status < 300) return 'var(--gk-green)'
  if (detail.status >= 300 && detail.status < 400) return 'var(--gk-teal)'
  if (detail.status >= 400 && detail.status < 500) return 'var(--gk-amber)'
  return 'var(--gk-red)'
}

const formattedResponseBody = computed(() => {
  const d = responseDetail.value
  if (!d) return ''
  if (d.resBodyIsBinary) {
    return d.resBodyBase64
      ? `[二进制响应内容，共 ${formatBytes(d.resSize)}]\nBase64 预览：\n${d.resBodyBase64.slice(0, 1200)}${d.resBodyBase64.length > 1200 ? '\n...(已截断)' : ''}`
      : `[二进制响应内容，共 ${formatBytes(d.resSize)}]`
  }
  const raw = d.resBody || ''
  if (!prettyJson.value || !raw.trim()) return raw
  const looksJson =
    (d.contentType || '').toLowerCase().includes('json') ||
    raw.trimStart().startsWith('{') ||
    raw.trimStart().startsWith('[')
  if (!looksJson) return raw
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
})

async function handleSend() {
  const targetUrl = url.value.trim()
  if (!/^https?:\/\/\S+/i.test(targetUrl)) {
    sendError.value = '请输入以 http:// 或 https:// 开头的完整请求地址'
    return
  }

  sendError.value = ''
  sending.value = true
  try {
    const cleanHeaders = headers.value
      .filter((h) => h.key.trim() !== '')
      .map((h) => ({ key: h.key.trim(), value: h.value }))

    const req: ProxyComposeRequest = {
      method: method.value.trim().toUpperCase() || 'GET',
      url: targetUrl,
      headers: cleanHeaders,
      body: body.value,
      bodyBase64: bodyBase64.value || undefined,
      applyRules: applyRules.value
    }

    const detail = await proxy.sendCustomRequest(req)
    if (detail) {
      responseDetail.value = detail
      if (proxy.errorMessage) {
        sendError.value = proxy.errorMessage
      }
    } else if (proxy.errorMessage) {
      sendError.value = proxy.errorMessage
    }
  } finally {
    sending.value = false
  }
}

async function locateInCaptureList() {
  if (!responseDetail.value) return
  await proxy.selectEntry(responseDetail.value.id)
  emit('close')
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
      class="w-[840px] max-w-[96vw] max-h-[90vh] rounded-xl border flex flex-col text-xs shadow-2xl overflow-hidden"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2">
          <span class="text-sm font-semibold">自定义发包与编辑重发 (Composer)</span>
          <span
            v-if="!proxy.status.running"
            class="px-2 py-0.5 rounded text-[11px]"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
          >
            代理未启动时也可直接发送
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
      <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-3.5">
        <!-- URL Bar + Send -->
        <div class="flex items-center gap-2">
          <select
            v-model="method"
            class="w-28 shrink-0 px-2.5 py-1.5 rounded font-mono-code font-bold text-xs focus:outline-none cursor-pointer"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
          >
            <option v-for="m in HTTP_METHODS" :key="m" :value="m">{{ m }}</option>
          </select>

          <input
            v-model="url"
            type="text"
            placeholder="https://api.example.com/v1/resource"
            class="flex-1 min-w-0 px-3 py-1.5 rounded font-mono-code text-xs focus:outline-none"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
            @keyup.enter="handleSend"
          />

          <button
            type="button"
            class="px-4 py-1.5 rounded font-semibold cursor-pointer shrink-0 disabled:opacity-50"
            style="background: var(--gk-blue); color: #ffffff;"
            :disabled="sending"
            @click="handleSend"
          >
            {{ sending ? '发送中...' : '发送请求' }}
          </button>
        </div>

        <!-- Apply Rules Option -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div
            class="inline-flex items-center gap-2 cursor-pointer select-none"
            @click="applyRules = !applyRules"
          >
            <UiCheckbox :checked="applyRules" @toggle="applyRules = !applyRules" />
            <span class="font-medium">应用当前抓包规则（默认关闭）</span>
            <span class="text-[11px]" style="color: var(--gk-dim);">
              开启后会经过 Map / Mock / Rewrite / 断点 / 限速流水线
            </span>
          </div>

          <!-- Request Sub-Tabs -->
          <div class="flex items-center gap-1">
            <button
              type="button"
              class="px-2.5 py-1 rounded text-[11px] cursor-pointer"
              :style="
                reqTab === 'headers'
                  ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              @click="reqTab = 'headers'"
            >
              请求 Headers ({{ headers.length }})
            </button>
            <button
              type="button"
              class="px-2.5 py-1 rounded text-[11px] cursor-pointer"
              :style="
                reqTab === 'body'
                  ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                  : 'color: var(--gk-muted);'
              "
              @click="reqTab = 'body'"
            >
              请求 Body
            </button>
          </div>
        </div>

        <!-- Request Headers Editor -->
        <div
          v-if="reqTab === 'headers'"
          class="p-3 rounded-lg border space-y-2"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div class="flex items-center justify-between">
            <span class="text-[11px] font-medium" style="color: var(--gk-muted);">请求 Headers</span>
            <button
              type="button"
              class="text-[11px] hover:underline cursor-pointer"
              style="color: var(--gk-blue);"
              @click="addHeaderRow"
            >
              + 添加 Header
            </button>
          </div>
          <div v-if="headers.length === 0" class="text-[11px]" style="color: var(--gk-dim);">
            暂无自定义 Header，点击右上角「+ 添加 Header」新增（如 Authorization / Content-Type）。
          </div>
          <div class="space-y-1.5 max-h-44 overflow-y-auto">
            <div v-for="(kv, idx) in headers" :key="idx" class="flex items-center gap-1.5">
              <input
                v-model="kv.key"
                type="text"
                placeholder="Header Name"
                class="w-44 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
              <input
                v-model="kv.value"
                type="text"
                placeholder="Header Value"
                class="flex-1 min-w-0 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
              <button
                type="button"
                class="px-1.5 py-1 hover:text-[var(--gk-red)] cursor-pointer"
                style="color: var(--gk-dim);"
                @click="removeHeaderRow(idx)"
              >
                ×
              </button>
            </div>
          </div>
        </div>

        <!-- Request Body Editor -->
        <div
          v-else
          class="p-3 rounded-lg border space-y-2"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div class="flex items-center justify-between">
            <span class="text-[11px] font-medium" style="color: var(--gk-muted);">
              请求 Body
              <span v-if="bodyBase64" class="ml-1.5" style="color: var(--gk-amber);">
                （已预填二进制 Base64 载荷，输入文本将覆盖）
              </span>
            </span>
            <button
              type="button"
              class="text-[11px] hover:underline cursor-pointer"
              style="color: var(--gk-teal);"
              @click="formatReqJson"
            >
              格式化 JSON
            </button>
          </div>
          <textarea
            v-model="body"
            rows="6"
            placeholder='{"key": "value"}'
            class="w-full px-2.5 py-2 rounded font-mono-code text-xs focus:outline-none resize-y"
            style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
            @input="onBodyInput"
          />
        </div>

        <!-- Error Message -->
        <div
          v-if="sendError"
          class="p-2.5 rounded-lg border text-[11.5px]"
          style="background: rgba(224, 93, 93, 0.14); border-color: rgba(224, 93, 93, 0.45); color: var(--gk-red);"
        >
          {{ sendError }}
        </div>

        <!-- Inline Response Preview -->
        <div
          v-if="responseDetail"
          class="rounded-lg border overflow-hidden"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div
            class="px-3 py-2 border-b flex flex-wrap items-center justify-between gap-2"
            style="background: var(--gk-toolbar); border-color: var(--gk-divider);"
          >
            <div class="flex flex-wrap items-center gap-2">
              <span class="font-semibold">响应预览</span>
              <span
                class="px-2 py-0.5 rounded font-mono-code font-bold text-[11px]"
                :style="{
                  background: 'var(--gk-inset)',
                  color: statusColor(responseDetail),
                  border: '1px solid var(--gk-border)'
                }"
              >
                {{ responseDetail.hasError || responseDetail.status === 0 ? 'ERR' : responseDetail.status }}
                {{ responseDetail.statusText || '' }}
              </span>
              <span class="font-mono-code text-[11px]" style="color: var(--gk-muted);">
                {{ responseDetail.durationMs }}ms
              </span>
              <span class="font-mono-code text-[11px]" style="color: var(--gk-muted);">
                {{ formatBytes(responseDetail.resSize) }}
              </span>
              <span
                v-for="r in responseDetail.matchedRules || []"
                :key="r"
                class="px-1.5 py-0 rounded text-[10.5px]"
                style="background: rgba(63, 182, 198, 0.16); color: var(--gk-teal);"
              >
                {{ r }}
              </span>
            </div>

            <button
              type="button"
              class="px-2.5 py-1 rounded text-[11px] font-semibold cursor-pointer"
              style="background: var(--gk-select); color: var(--gk-text); border: 1px solid rgba(76, 139, 245, 0.45);"
              @click="locateInCaptureList"
            >
              在抓包列表中查看
            </button>
          </div>

          <!-- Response Sub-Tabs -->
          <div
            class="px-3 py-1.5 border-b flex items-center justify-between"
            style="border-color: var(--gk-divider);"
          >
            <div class="flex items-center gap-1">
              <button
                type="button"
                class="px-2 py-0.5 rounded text-[11px] cursor-pointer"
                :style="
                  responseTab === 'body'
                    ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                    : 'color: var(--gk-muted);'
                "
                @click="responseTab = 'body'"
              >
                Body
              </button>
              <button
                type="button"
                class="px-2 py-0.5 rounded text-[11px] cursor-pointer"
                :style="
                  responseTab === 'headers'
                    ? 'background: var(--gk-select); color: var(--gk-text); font-weight: 600;'
                    : 'color: var(--gk-muted);'
                "
                @click="responseTab = 'headers'"
              >
                Headers ({{ responseDetail.resHeaders.length }})
              </button>
            </div>
            <label v-if="responseTab === 'body' && !responseDetail.resBodyIsBinary" class="inline-flex items-center gap-1.5 cursor-pointer">
              <UiCheckbox :checked="prettyJson" @toggle="prettyJson = !prettyJson" />
              <span class="text-[11px]" style="color: var(--gk-muted);">JSON 美化</span>
            </label>
          </div>

          <div class="max-h-64 overflow-y-auto p-3">
            <pre
              v-if="responseTab === 'body'"
              class="font-mono-code text-[11.5px] whitespace-pre-wrap break-all m-0"
              style="color: var(--gk-text);"
            >{{ formattedResponseBody || '(空响应体)' }}</pre>

            <div v-else class="space-y-1 font-mono-code text-[11.5px]">
              <div
                v-for="(kv, idx) in responseDetail.resHeaders"
                :key="idx"
                class="flex items-start gap-2 py-0.5 border-b"
                style="border-color: var(--gk-divider);"
              >
                <span class="w-48 shrink-0 font-semibold break-all" style="color: var(--gk-teal);">{{ kv.key }}</span>
                <span class="flex-1 min-w-0 break-all" style="color: var(--gk-text);">{{ kv.value }}</span>
              </div>
              <div v-if="responseDetail.resHeaders.length === 0" style="color: var(--gk-dim);">
                (无响应 Header)
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
