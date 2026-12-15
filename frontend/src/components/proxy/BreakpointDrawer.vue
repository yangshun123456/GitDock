<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import type { ProxyBreakpointDecision, ProxyBreakpointItem, ProxyKeyValue } from '../../api/wails'
import { useProxyStore } from '../../stores/proxy'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'toast', payload: { type: 'success' | 'info' | 'warning' | 'error'; message: string }): void
}>()

const proxy = useProxyStore()

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS', 'HEAD']

interface BreakpointDraft {
  method: string
  url: string
  status: number
  headers: ProxyKeyValue[]
  body: string
  originalBody: string
  isBinary: boolean
  overrideBinary: boolean
  abortStatus: number
  abortBody: string
}

const selectedId = ref('')
const draftsById = reactive<Record<string, BreakpointDraft>>({})
const nowMs = ref(Date.now())
const busyAction = ref(false)
let tickTimer: ReturnType<typeof setInterval> | null = null

function createDraftFromItem(bp: ProxyBreakpointItem): BreakpointDraft {
  return {
    method: bp.method || 'GET',
    url: bp.url || '',
    status: bp.status && bp.status >= 100 ? bp.status : 200,
    headers: (bp.headers || []).map((h) => ({ ...h })),
    body: bp.body || '',
    originalBody: bp.body || '',
    isBinary: Boolean(bp.isBinary),
    overrideBinary: false,
    abortStatus: 502,
    abortBody: ''
  }
}

watch(
  () => proxy.pendingBreakpoints,
  (list) => {
    const activeIds = new Set(list.map((item) => item.id))
    for (const bp of list) {
      if (!draftsById[bp.id]) {
        draftsById[bp.id] = createDraftFromItem(bp)
      }
    }
    for (const key of Object.keys(draftsById)) {
      if (!activeIds.has(key)) {
        delete draftsById[key]
      }
    }
    if (list.length === 0) {
      selectedId.value = ''
    } else if (!selectedId.value || !activeIds.has(selectedId.value)) {
      selectedId.value = list[0].id
    }
  },
  { immediate: true, deep: true }
)

onMounted(() => {
  nowMs.value = Date.now()
  tickTimer = setInterval(() => {
    nowMs.value = Date.now()
  }, 1000)
})

onBeforeUnmount(() => {
  if (tickTimer) {
    clearInterval(tickTimer)
    tickTimer = null
  }
})

const selectedItem = computed<ProxyBreakpointItem | null>(
  () => proxy.pendingBreakpoints.find((b) => b.id === selectedId.value) || null
)

const activeDraft = computed<BreakpointDraft | null>(() => {
  if (!selectedItem.value) return null
  return draftsById[selectedItem.value.id] || null
})

function remainingSeconds(bp: ProxyBreakpointItem): number {
  if (!bp.expiresAt) return 0
  return Math.max(0, Math.ceil((bp.expiresAt - nowMs.value) / 1000))
}

function isBodyActuallyModified(item: ProxyBreakpointItem, draft: BreakpointDraft): boolean {
  if (item.isBinary) {
    return draft.overrideBinary
  }
  return draft.body !== draft.originalBody
}

function addHeaderRow(draft: BreakpointDraft) {
  draft.headers.push({ key: '', value: '' })
}

function removeHeaderRow(draft: BreakpointDraft, idx: number) {
  draft.headers.splice(idx, 1)
}

function resetBodyToOriginal(item: ProxyBreakpointItem, draft: BreakpointDraft) {
  draft.body = draft.originalBody
  draft.overrideBinary = false
  if (item.isBinary) {
    emit('toast', { type: 'info', message: '已恢复为原样透传二进制 Body' })
  }
}

async function handleContinueSelected() {
  const item = selectedItem.value
  const draft = activeDraft.value
  if (!item || !draft || busyAction.value) return

  const bodyChanged = isBodyActuallyModified(item, draft)
  const sanitizedHeaders = draft.headers
    .filter((h) => h.key.trim() !== '')
    .map((h) => ({ key: h.key.trim(), value: h.value }))

  const dec: ProxyBreakpointDecision = {
    id: item.id,
    action: 'continue',
    headers: sanitizedHeaders,
    bodyModified: bodyChanged
  }

  if (item.stage === 'request') {
    dec.method = draft.method.trim().toUpperCase() || item.method
    dec.url = draft.url.trim() || item.url
  } else {
    const code = Number(draft.status)
    dec.status = code >= 100 && code <= 599 ? code : item.status || 200
  }

  if (bodyChanged) {
    dec.body = draft.body
  }

  busyAction.value = true
  try {
    await proxy.resolveBreakpoint(dec)
    if (proxy.errorMessage) {
      emit('toast', { type: 'error', message: `放行断点失败：${proxy.errorMessage}` })
    } else {
      emit('toast', {
        type: 'success',
        message: bodyChanged ? '已修改并放行断点' : '已放行断点'
      })
    }
  } finally {
    busyAction.value = false
  }
}

async function handleAbortSelected() {
  const item = selectedItem.value
  const draft = activeDraft.value
  if (!item || !draft || busyAction.value) return

  const statusNum = Number(draft.abortStatus)
  const abortStatus = statusNum >= 100 && statusNum <= 599 ? statusNum : 502

  busyAction.value = true
  try {
    await proxy.resolveBreakpoint({
      id: item.id,
      action: 'abort',
      abortStatus,
      abortBody: draft.abortBody
    })
    if (proxy.errorMessage) {
      emit('toast', { type: 'error', message: `中止断点失败：${proxy.errorMessage}` })
    } else {
      emit('toast', { type: 'info', message: `已中止断点（返回 ${abortStatus}）` })
    }
  } finally {
    busyAction.value = false
  }
}

async function handleReleaseAll() {
  if (proxy.pendingBreakpoints.length === 0 || busyAction.value) return
  busyAction.value = true
  try {
    const ids = proxy.pendingBreakpoints.map((b) => b.id)
    await Promise.all(ids.map((id) => proxy.resolveBreakpoint({ id, action: 'continue' })))
    if (proxy.errorMessage) {
      emit('toast', { type: 'error', message: `全部放行时出错：${proxy.errorMessage}` })
    } else {
      emit('toast', { type: 'success', message: `已放行全部 ${ids.length} 个挂起断点` })
    }
  } finally {
    busyAction.value = false
  }
}
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-40 flex justify-end"
    style="background: rgba(0, 0, 0, 0.45); backdrop-filter: blur(2px);"
    @click.self="emit('close')"
  >
    <div
      class="w-[880px] max-w-[96vw] h-full border-l flex flex-col text-xs shadow-2xl overflow-hidden"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center gap-2 min-w-0">
          <span class="text-sm font-semibold">实时断点拦截队列</span>
          <span
            class="px-1.5 py-0.5 rounded font-mono-code text-[11px] font-semibold"
            :style="
              proxy.pendingBreakpointCount > 0
                ? 'background: rgba(239, 68, 68, 0.2); color: var(--gk-red); border: 1px solid rgba(239, 68, 68, 0.45);'
                : 'background: var(--gk-inset); color: var(--gk-muted); border: 1px solid var(--gk-border);'
            "
          >
            {{ proxy.pendingBreakpointCount }} 待放行
          </span>
        </div>

        <div class="flex items-center gap-2 shrink-0">
          <button
            type="button"
            class="px-2.5 py-1 rounded font-semibold cursor-pointer disabled:opacity-40"
            style="background: var(--gk-green-btn-active); color: #ffffff;"
            :disabled="proxy.pendingBreakpointCount === 0 || busyAction"
            @click="handleReleaseAll"
          >
            全部放行
          </button>
          <button
            type="button"
            class="px-2.5 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer"
            style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
            @click="emit('close')"
          >
            关闭
          </button>
        </div>
      </div>

      <!-- Empty State -->
      <div
        v-if="proxy.pendingBreakpoints.length === 0"
        class="flex-1 flex flex-col items-center justify-center p-8 text-center gap-2"
        style="color: var(--gk-dim);"
      >
        <div class="text-sm font-medium" style="color: var(--gk-muted);">当前没有挂起的断点请求或响应</div>
        <div class="text-[11.5px] max-w-md leading-relaxed">
          在「规则」中配置请求断点或响应断点，并确保顶部「断点开」处于启用状态；命中的流量将在此暂停等待修改与放行。
        </div>
      </div>

      <!-- Split Queue + Editor -->
      <div v-else class="flex-1 min-h-0 flex overflow-hidden">
        <!-- Pending List -->
        <aside
          class="w-[290px] shrink-0 border-r overflow-y-auto p-2 space-y-1.5"
          style="background: var(--gk-left); border-color: var(--gk-border);"
        >
          <div
            v-for="bp in proxy.pendingBreakpoints"
            :key="bp.id"
            class="p-2.5 rounded-lg border cursor-pointer transition-colors space-y-1.5"
            :style="
              bp.id === selectedId
                ? 'background: var(--gk-select); border-color: rgba(76, 139, 245, 0.5);'
                : 'background: var(--gk-inset); border-color: var(--gk-divider);'
            "
            @click="selectedId = bp.id"
          >
            <div class="flex items-center justify-between gap-1.5">
              <span
                class="px-1.5 py-0.5 rounded text-[10.5px] font-semibold"
                :style="
                  bp.stage === 'request'
                    ? 'background: rgba(226, 164, 59, 0.18); color: var(--gk-amber);'
                    : 'background: rgba(177, 92, 230, 0.2); color: var(--gk-purple);'
                "
              >
                {{ bp.stage === 'request' ? '请求拦截' : '响应拦截' }}
              </span>
              <span
                class="font-mono-code text-[11px] font-semibold"
                :style="{ color: remainingSeconds(bp) <= 15 ? 'var(--gk-red)' : 'var(--gk-muted)' }"
              >
                {{ remainingSeconds(bp) }}s
              </span>
            </div>

            <div class="text-[11px] truncate font-medium" style="color: var(--gk-text);">
              {{ bp.ruleName }}
            </div>

            <div class="font-mono-code text-[11px] truncate" style="color: var(--gk-muted);">
              <span class="font-bold" style="color: var(--gk-blue);">{{ bp.method }}</span>
              <span v-if="bp.stage === 'response' && bp.status" class="ml-1" style="color: var(--gk-teal);">
                [{{ bp.status }}]
              </span>
              <span class="ml-1">{{ bp.url }}</span>
            </div>
          </div>
        </aside>

        <!-- Selected Breakpoint Editor -->
        <main v-if="selectedItem && activeDraft" class="flex-1 min-w-0 flex flex-col min-h-0 overflow-hidden">
          <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-4">
            <!-- Status / Stage Summary -->
            <div
              class="p-2.5 rounded-lg border flex flex-wrap items-center justify-between gap-2"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="flex items-center gap-2 min-w-0">
                <span
                  class="px-2 py-0.5 rounded text-[11px] font-semibold"
                  :style="
                    selectedItem.stage === 'request'
                      ? 'background: rgba(226, 164, 59, 0.2); color: var(--gk-amber);'
                      : 'background: rgba(177, 92, 230, 0.2); color: var(--gk-purple);'
                  "
                >
                  {{ selectedItem.stage === 'request' ? '请求拦截 (Request)' : '响应拦截 (Response)' }}
                </span>
                <span class="font-medium truncate">{{ selectedItem.ruleName }}</span>
              </div>
              <span
                class="font-mono-code text-[11px] font-semibold"
                :style="{ color: remainingSeconds(selectedItem) <= 15 ? 'var(--gk-red)' : 'var(--gk-amber)' }"
              >
                剩余 {{ remainingSeconds(selectedItem) }}s 后自动放行
              </span>
            </div>

            <!-- Request Stage: Editable Method + URL -->
            <div v-if="selectedItem.stage === 'request'" class="flex items-center gap-2">
              <select
                v-model="activeDraft.method"
                class="w-28 shrink-0 px-2 py-1.5 rounded font-mono-code font-semibold text-xs focus:outline-none cursor-pointer"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              >
                <option v-for="m in HTTP_METHODS" :key="m" :value="m">{{ m }}</option>
              </select>
              <input
                v-model="activeDraft.url"
                type="text"
                class="flex-1 min-w-0 px-2.5 py-1.5 rounded font-mono-code text-xs focus:outline-none"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
            </div>

            <!-- Response Stage: Method + URL info + Editable Status -->
            <div v-else class="flex flex-wrap items-center gap-2">
              <div
                class="flex-1 min-w-[200px] px-2.5 py-1.5 rounded font-mono-code text-xs truncate"
                style="background: var(--gk-inset); border: 1px solid var(--gk-divider); color: var(--gk-muted);"
                :title="selectedItem.url"
              >
                <span class="font-bold mr-1.5" style="color: var(--gk-blue);">{{ selectedItem.method }}</span>
                <span>{{ selectedItem.url }}</span>
              </div>
              <label class="inline-flex items-center gap-1.5 shrink-0">
                <span class="text-[11px]" style="color: var(--gk-muted);">状态码</span>
                <input
                  v-model.number="activeDraft.status"
                  type="number"
                  min="100"
                  max="599"
                  class="w-24 px-2.5 py-1.5 rounded font-mono-code font-semibold text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                />
              </label>
            </div>

            <!-- Editable Headers -->
            <div class="space-y-1.5">
              <div class="flex items-center justify-between">
                <span class="font-semibold text-[11.5px]" style="color: var(--gk-muted);">
                  {{ selectedItem.stage === 'request' ? '请求 Headers' : '响应 Headers' }}
                  ({{ activeDraft.headers.length }})
                </span>
                <button
                  type="button"
                  class="text-[11px] hover:underline cursor-pointer"
                  style="color: var(--gk-blue);"
                  @click="addHeaderRow(activeDraft)"
                >
                  + 添加 Header
                </button>
              </div>
              <div class="space-y-1 max-h-48 overflow-y-auto pr-1">
                <div
                  v-for="(kv, idx) in activeDraft.headers"
                  :key="idx"
                  class="flex items-center gap-1.5"
                >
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
                    @click="removeHeaderRow(activeDraft, idx)"
                  >
                    ×
                  </button>
                </div>
              </div>
            </div>

            <!-- Editable Body -->
            <div class="space-y-1.5">
              <div class="flex items-center justify-between">
                <div class="flex items-center gap-2">
                  <span class="font-semibold text-[11.5px]" style="color: var(--gk-muted);">Body</span>
                  <span
                    v-if="isBodyActuallyModified(selectedItem, activeDraft)"
                    class="px-1.5 py-0 rounded text-[10.5px] font-medium"
                    style="background: rgba(226, 164, 59, 0.2); color: var(--gk-amber);"
                  >
                    已修改（将替换 Body）
                  </span>
                  <span
                    v-else
                    class="px-1.5 py-0 rounded text-[10.5px]"
                    style="background: var(--gk-inset); color: var(--gk-dim);"
                  >
                    未改动（原样透传）
                  </span>
                </div>
                <button
                  v-if="isBodyActuallyModified(selectedItem, activeDraft)"
                  type="button"
                  class="text-[11px] hover:underline cursor-pointer"
                  style="color: var(--gk-teal);"
                  @click="resetBodyToOriginal(selectedItem, activeDraft)"
                >
                  撤销 Body 修改
                </button>
              </div>

              <div
                v-if="selectedItem.isBinary && !activeDraft.overrideBinary"
                class="p-3 rounded-lg border space-y-2"
                style="background: rgba(226, 164, 59, 0.1); border-color: rgba(226, 164, 59, 0.35);"
              >
                <div class="font-medium" style="color: var(--gk-amber);">
                  检测到二进制 Body（默认原样透传，避免编码损坏）
                </div>
                <div class="text-[11px]" style="color: var(--gk-muted);">
                  直接点击「放行」将完整保留原始二进制字节；若确需用文本替换响应体，可点击下方按钮覆盖。
                </div>
                <button
                  type="button"
                  class="px-2.5 py-1 rounded text-[11px] hover:bg-[var(--gk-hover)] cursor-pointer"
                  style="border: 1px solid var(--gk-border); color: var(--gk-text); background: var(--gk-inset);"
                  @click="activeDraft.overrideBinary = true; activeDraft.body = ''"
                >
                  强制替换为文本 Body
                </button>
              </div>

              <textarea
                v-else
                v-model="activeDraft.body"
                rows="9"
                placeholder="(空 Body)"
                class="w-full px-2.5 py-2 rounded font-mono-code text-xs focus:outline-none resize-y"
                style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
              />
            </div>

            <!-- Abort Options -->
            <div
              class="p-3 rounded-lg border space-y-2"
              style="background: var(--gk-left); border-color: var(--gk-border);"
            >
              <div class="font-semibold text-[11.5px]" style="color: var(--gk-red);">中止选项（点击「中止」时生效）</div>
              <div class="flex flex-wrap items-center gap-2">
                <label class="inline-flex items-center gap-1.5">
                  <span class="text-[11px]" style="color: var(--gk-muted);">中止返回状态码</span>
                  <input
                    v-model.number="activeDraft.abortStatus"
                    type="number"
                    min="100"
                    max="599"
                    class="w-20 px-2 py-1 rounded font-mono-code text-xs focus:outline-none"
                    style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                  />
                </label>
                <input
                  v-model="activeDraft.abortBody"
                  type="text"
                  placeholder="可选自定义中止返回 Body（留空使用默认提示）"
                  class="flex-1 min-w-[200px] px-2.5 py-1 rounded font-mono-code text-xs focus:outline-none"
                  style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-text);"
                />
              </div>
            </div>
          </div>

          <!-- Footer Actions -->
          <div
            class="px-4 py-3 border-t flex items-center justify-end gap-2 shrink-0"
            style="background: var(--gk-toolbar); border-color: var(--gk-border);"
          >
            <button
              type="button"
              class="px-3.5 py-1.5 rounded font-semibold cursor-pointer disabled:opacity-50"
              style="background: rgba(224, 93, 93, 0.16); color: var(--gk-red); border: 1px solid rgba(224, 93, 93, 0.45);"
              :disabled="busyAction"
              @click="handleAbortSelected"
            >
              中止 (Abort)
            </button>
            <button
              type="button"
              class="px-4 py-1.5 rounded font-semibold cursor-pointer disabled:opacity-50"
              style="background: var(--gk-green-btn-active); color: #ffffff;"
              :disabled="busyAction"
              @click="handleContinueSelected"
            >
              放行 (Continue)
            </button>
          </div>
        </main>
      </div>
    </div>
  </div>
</template>
