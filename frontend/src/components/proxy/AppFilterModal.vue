<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useProxyStore } from '../../stores/proxy'
import UiCheckbox from '../UiCheckbox.vue'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'toast', payload: { type: 'success' | 'info' | 'warning' | 'error'; message: string }): void
}>()

const proxy = useProxyStore()

const mode = ref<'all' | 'selected_only'>('all')
const selected = ref<string[]>([])
const keyword = ref('')
const customApp = ref('')
const refreshing = ref(false)
const saving = ref(false)

function hydrate() {
  mode.value = proxy.config.appFilterMode === 'selected_only' ? 'selected_only' : 'all'
  selected.value = [...(proxy.config.selectedApps || [])]
  keyword.value = ''
  customApp.value = ''
}

async function refreshApps() {
  refreshing.value = true
  try {
    await proxy.refreshRunningApps()
  } finally {
    refreshing.value = false
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      hydrate()
      void refreshApps()
    }
  },
  { immediate: true }
)

const candidateApps = computed(() => {
  const seen = new Set<string>()
  const list: string[] = []
  const add = (name: string) => {
    const clean = name.trim()
    if (!clean) return
    const key = clean.toLowerCase()
    if (!seen.has(key)) {
      seen.add(key)
      list.push(clean)
    }
  }
  for (const a of selected.value) add(a)
  for (const node of proxy.appTree) {
    if (node.name && node.name !== '本机应用' && node.name !== '未知应用') {
      add(node.name)
    }
  }
  for (const a of proxy.runningApps) add(a)

  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return list
  return list.filter((a) => a.toLowerCase().includes(kw))
})

function isSelected(name: string): boolean {
  const target = name.toLowerCase()
  return selected.value.some((s) => s.toLowerCase() === target)
}

function toggleApp(name: string) {
  const target = name.toLowerCase()
  if (isSelected(name)) {
    selected.value = selected.value.filter((s) => s.toLowerCase() !== target)
  } else {
    selected.value = [...selected.value, name]
    if (mode.value === 'all') {
      mode.value = 'selected_only'
    }
  }
}

function addCustomApp() {
  const clean = customApp.value.trim()
  if (!clean) return
  if (!isSelected(clean)) {
    selected.value = [...selected.value, clean]
  }
  mode.value = 'selected_only'
  customApp.value = ''
}

async function save() {
  if (saving.value) return
  if (mode.value === 'selected_only' && selected.value.length === 0) {
    emit('toast', { type: 'warning', message: '请至少选择一个要抓包的应用，或切换为「全部应用」' })
    return
  }
  saving.value = true
  try {
    await proxy.updateAppFilter(mode.value, selected.value)
    if (proxy.errorMessage) {
      emit('toast', { type: 'error', message: `保存应用过滤失败：${proxy.errorMessage}` })
    } else {
      emit('toast', {
        type: 'success',
        message:
          mode.value === 'selected_only'
            ? `已生效：仅抓取并解密选定的 ${selected.value.length} 个应用，其余应用静默透传`
            : '已切换为抓取全部应用流量'
      })
      emit('close')
    }
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-center justify-center p-4"
    style="background: rgba(0, 0, 0, 0.52);"
    @click.self="emit('close')"
  >
    <div
      class="w-full max-w-lg max-h-[82vh] flex flex-col rounded-xl border shadow-2xl overflow-hidden text-xs"
      style="background: var(--gk-right); border-color: var(--gk-border); color: var(--gk-text);"
    >
      <!-- Header -->
      <div
        class="px-4 py-3 border-b flex items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div>
          <h3 class="text-sm font-semibold">选择抓包应用</h3>
          <p class="text-[11px] mt-0.5" style="color: var(--gk-dim);">
            勾选需要抓取的应用，未选中的其他应用将静默透传（不解密、不产生噪音、不触发 SSL Pinning）
          </p>
        </div>
        <button
          type="button"
          class="px-2 py-1 rounded hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
          style="color: var(--gk-muted);"
          @click="emit('close')"
        >
          ✕
        </button>
      </div>

      <!-- Mode Switch -->
      <div class="px-4 py-3 border-b flex items-center gap-2 shrink-0" style="border-color: var(--gk-divider);">
        <button
          type="button"
          class="flex-1 px-3 py-2 rounded-lg border text-left cursor-pointer transition-colors"
          :style="
            mode === 'all'
              ? 'background: rgba(76, 139, 245, 0.16); border-color: var(--gk-blue); color: var(--gk-text);'
              : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
          "
          @click="mode = 'all'"
        >
          <div class="font-semibold">全部应用</div>
          <div class="text-[10.5px] mt-0.5" style="color: var(--gk-dim);">捕获所有经过代理的本机与手机流量</div>
        </button>
        <button
          type="button"
          class="flex-1 px-3 py-2 rounded-lg border text-left cursor-pointer transition-colors"
          :style="
            mode === 'selected_only'
              ? 'background: rgba(56, 161, 105, 0.16); border-color: var(--gk-green); color: var(--gk-text);'
              : 'background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);'
          "
          @click="mode = 'selected_only'"
        >
          <div class="font-semibold">仅抓选定应用（推荐）</div>
          <div class="text-[10.5px] mt-0.5" style="color: var(--gk-dim);">
            已选 {{ selected.length }} 个，其余应用直接透传放行
          </div>
        </button>
      </div>

      <!-- Search + Refresh -->
      <div class="px-4 py-2.5 border-b flex items-center gap-2 shrink-0" style="border-color: var(--gk-divider);">
        <input
          v-model="keyword"
          type="text"
          placeholder="搜索运行中的应用（如 Chrome / WeChat / node / curl）..."
          class="flex-1 px-2.5 py-1.5 rounded border text-xs focus:outline-none"
          style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
        />
        <button
          type="button"
          class="px-2.5 py-1.5 rounded border hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-50"
          style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);"
          :disabled="refreshing"
          @click="refreshApps"
        >
          {{ refreshing ? '刷新中...' : '刷新列表' }}
        </button>
        <button
          v-if="selected.length > 0"
          type="button"
          class="px-2 py-1.5 rounded border hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
          style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-muted);"
          @click="selected = []"
        >
          清空已选
        </button>
      </div>

      <!-- Running Apps Checklist -->
      <div class="flex-1 min-h-[180px] overflow-y-auto px-4 py-2 space-y-1">
        <div
          v-if="candidateApps.length === 0"
          class="py-8 text-center"
          style="color: var(--gk-dim);"
        >
          没有匹配的应用，可在下方手动添加进程名称
        </div>
        <div
          v-for="appName in candidateApps"
          :key="appName"
          class="px-2.5 py-1.5 rounded-lg flex items-center justify-between gap-2 hover:bg-[var(--gk-hover)] cursor-pointer transition-colors"
          :style="isSelected(appName) ? 'background: var(--gk-select);' : ''"
          @click="toggleApp(appName)"
        >
          <div class="flex items-center gap-2 min-w-0">
            <UiCheckbox :checked="isSelected(appName)" @toggle="toggleApp(appName)" />
            <span class="truncate font-medium">{{ appName }}</span>
          </div>
          <span
            v-if="isSelected(appName)"
            class="px-1.5 py-0.5 rounded text-[10px] font-medium shrink-0"
            style="background: rgba(56, 161, 105, 0.2); color: var(--gk-green);"
          >
            已选中
          </span>
        </div>
      </div>

      <!-- Custom Process Input -->
      <div class="px-4 py-2.5 border-t flex items-center gap-2 shrink-0" style="border-color: var(--gk-divider);">
        <input
          v-model="customApp"
          type="text"
          placeholder="手动添加应用/进程关键词（如 局域网设备 / python3 / Apifox）..."
          class="flex-1 px-2.5 py-1.5 rounded border text-xs focus:outline-none"
          style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
          @keydown.enter.prevent="addCustomApp"
        />
        <button
          type="button"
          class="px-3 py-1.5 rounded border hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 disabled:opacity-40"
          style="background: var(--gk-toolbar); border-color: var(--gk-border); color: var(--gk-text);"
          :disabled="!customApp.trim()"
          @click="addCustomApp"
        >
          + 添加
        </button>
      </div>

      <!-- Footer -->
      <div
        class="px-4 py-2.5 border-t flex items-center justify-between gap-2 shrink-0"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <span class="text-[11px]" style="color: var(--gk-dim);">
          {{ mode === 'selected_only' ? `当前将只抓选定的 ${selected.length} 个应用` : '当前将抓取全部应用' }}
        </span>
        <div class="flex items-center gap-2">
          <button
            type="button"
            class="px-3 py-1.5 rounded border hover:bg-[var(--gk-hover)] cursor-pointer"
            style="border-color: var(--gk-border); color: var(--gk-muted);"
            @click="emit('close')"
          >
            取消
          </button>
          <button
            type="button"
            class="px-3.5 py-1.5 rounded font-semibold cursor-pointer disabled:opacity-50"
            style="background: var(--gk-blue); color: #ffffff;"
            :disabled="saving"
            @click="save"
          >
            {{ saving ? '应用中...' : '应用并生效' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
