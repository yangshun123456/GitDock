<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { AIProtocol, AITestResult } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'

export type SettingsTab = 'appearance' | 'fonts' | 'ai' | 'workspace'

const props = defineProps<{
  initialSection?: SettingsTab
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const ws = useWorkspaceStore()

const activeSection = ref<SettingsTab>(props.initialSection || 'appearance')
watch(
  () => props.initialSection,
  (sec) => {
    if (sec) activeSection.value = sec
  }
)

interface ProviderPreset {
  id: string
  name: string
  protocol: AIProtocol
  baseUrl: string
  model: string
  tag: string
}

const aiPresets: ProviderPreset[] = [
  { id: 'deepseek', name: 'DeepSeek', protocol: 'openai', baseUrl: 'https://api.deepseek.com/v1', model: 'deepseek-chat', tag: 'OpenAI 兼容' },
  { id: 'openai', name: 'OpenAI', protocol: 'openai', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o-mini', tag: 'OpenAI 兼容' },
  { id: 'anthropic', name: 'Anthropic Claude', protocol: 'anthropic', baseUrl: 'https://api.anthropic.com', model: 'claude-sonnet-4-20250514', tag: 'Anthropic 原生' },
  { id: 'gemini', name: 'Google Gemini', protocol: 'gemini', baseUrl: 'https://generativelanguage.googleapis.com', model: 'gemini-2.5-flash', tag: 'Gemini 原生' },
  { id: 'qwen', name: '通义千问', protocol: 'openai', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen-plus', tag: 'OpenAI 兼容' },
  { id: 'siliconflow', name: '硅基流动', protocol: 'openai', baseUrl: 'https://api.siliconflow.cn/v1', model: 'Qwen/Qwen2.5-72B-Instruct', tag: 'OpenAI 兼容' },
  { id: 'zhipu', name: '智谱 GLM', protocol: 'openai', baseUrl: 'https://open.bigmodel.cn/api/paas/v4', model: 'glm-4-flash', tag: 'OpenAI 兼容' },
  { id: 'ollama', name: 'Ollama 本地', protocol: 'openai', baseUrl: 'http://localhost:11434/v1', model: 'qwen2.5-coder:7b', tag: '免 Key 本地' },
  { id: 'custom', name: '自定义中转', protocol: 'openai', baseUrl: '', model: '', tag: '自定义' }
]

const aiForm = reactive({
  protocol: ws.aiConfig.protocol || 'openai',
  provider: ws.aiConfig.provider || 'deepseek',
  baseUrl: ws.aiConfig.baseUrl || '',
  apiKey: ws.aiConfig.apiKey || '',
  model: ws.aiConfig.model || '',
  commitStyle: ws.aiConfig.commitStyle || 'conventional-zh'
})

const showApiKey = ref(false)
const testingAI = ref(false)
const testResult = ref<AITestResult | null>(null)
const savedHint = ref(false)

function selectPreset(p: ProviderPreset) {
  aiForm.provider = p.id
  if (p.id !== 'custom') {
    aiForm.protocol = p.protocol
    aiForm.baseUrl = p.baseUrl
    aiForm.model = p.model
  }
  testResult.value = null
  void saveAIConfig(false)
}

async function saveAIConfig(showToast = true) {
  await ws.updateAIConfig({
    protocol: aiForm.protocol,
    provider: aiForm.provider,
    baseUrl: aiForm.baseUrl.trim(),
    apiKey: aiForm.apiKey.trim(),
    model: aiForm.model.trim(),
    commitStyle: aiForm.commitStyle
  })
  savedHint.value = true
  setTimeout(() => {
    savedHint.value = false
  }, 1800)
  if (showToast) {
    ws.showNotice({ type: 'success', message: 'AI 模型配置已保存' })
  }
}

async function runAITest() {
  testingAI.value = true
  testResult.value = null
  try {
    await saveAIConfig(false)
    testResult.value = await api.testAIConnection({ ...ws.aiConfig })
  } catch (err) {
    testResult.value = {
      ok: false,
      protocol: aiForm.protocol,
      model: aiForm.model,
      latencyMs: 0,
      message: err instanceof Error ? err.message : String(err)
    }
  } finally {
    testingAI.value = false
  }
}

const uiPresets = [
  { label: '紧凑', value: 13 },
  { label: '标准', value: 14 },
  { label: '偏大', value: 15 },
  { label: '大号', value: 16 }
]

const codePresets = [
  { label: '精致', value: 11 },
  { label: '标准', value: 12 },
  { label: '适中', value: 13 },
  { label: '舒适', value: 14 }
]

async function chooseScanDirectory() {
  try {
    const dir = await api.pickScanDirectory()
    if (dir) {
      await ws.setDefaultScanDir(dir)
      ws.showNotice({ type: 'success', message: `已更新默认工程扫描目录：${dir}` })
    }
  } catch (err) {
    ws.showNotice({
      type: 'error',
      message: `选择目录失败：${err instanceof Error ? err.message : String(err)}`
    })
  }
}

function onKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape') {
    ev.stopPropagation()
    emit('close')
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <section
    class="flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden"
    style="background: var(--gk-canvas); color: var(--gk-text);"
  >
    <!-- Settings Top Header -->
    <header
      class="px-5 py-3 border-b flex items-center justify-between gap-3 shrink-0 select-none"
      style="background: var(--gk-toolbar); border-color: var(--gk-border);"
    >
      <div class="flex items-center gap-2.5">
        <span
          class="w-7 h-7 rounded-lg flex items-center justify-center"
          style="background: rgba(76, 139, 245, 0.16); color: #8ab4ff;"
        >
          <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="12" cy="12" r="3" />
            <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
          </svg>
        </span>
        <div>
          <div class="font-semibold" style="font-size: var(--ui-font-lg);">应用设置</div>
          <div style="color: var(--gk-muted); font-size: var(--ui-font-xs);">所有修改实时生效并自动保存到本地配置</div>
        </div>
      </div>

      <button
        type="button"
        class="px-3.5 py-1.5 rounded-md font-medium hover:bg-[var(--gk-hover)] cursor-pointer"
        style="border: 1px solid var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
        @click="emit('close')"
      >
        ← 返回工作台
      </button>
    </header>

    <!-- Main Split: Left Nav + Right Content -->
    <div class="flex-1 flex min-h-0 overflow-hidden">
      <!-- Left Settings Category Sidebar -->
      <aside
        class="w-56 shrink-0 border-r p-3 space-y-1 select-none"
        style="background: var(--gk-left); border-color: var(--gk-border); font-size: var(--ui-font-sm);"
      >
        <button
          type="button"
          class="w-full px-3 py-2 rounded-lg text-left flex items-center gap-2.5 cursor-pointer transition-colors"
          :style="{
            background: activeSection === 'appearance' ? 'var(--gk-select)' : 'transparent',
            color: activeSection === 'appearance' ? 'var(--gk-text)' : 'var(--gk-muted)',
            fontWeight: activeSection === 'appearance' ? '600' : '400'
          }"
          @click="activeSection = 'appearance'"
        >
          <span>🎨</span>
          <span>外观与主题</span>
        </button>

        <button
          type="button"
          class="w-full px-3 py-2 rounded-lg text-left flex items-center gap-2.5 cursor-pointer transition-colors"
          :style="{
            background: activeSection === 'fonts' ? 'var(--gk-select)' : 'transparent',
            color: activeSection === 'fonts' ? 'var(--gk-text)' : 'var(--gk-muted)',
            fontWeight: activeSection === 'fonts' ? '600' : '400'
          }"
          @click="activeSection = 'fonts'"
        >
          <span class="font-mono-code font-bold text-xs">Aa</span>
          <span>字体与图标</span>
        </button>

        <button
          type="button"
          class="w-full px-3 py-2 rounded-lg text-left flex items-center justify-between gap-2 cursor-pointer transition-colors"
          :style="{
            background: activeSection === 'ai' ? 'var(--gk-select)' : 'transparent',
            color: activeSection === 'ai' ? 'var(--gk-text)' : 'var(--gk-muted)',
            fontWeight: activeSection === 'ai' ? '600' : '400'
          }"
          @click="activeSection = 'ai'"
        >
          <span class="flex items-center gap-2.5">
            <span>✨</span>
            <span>AI 模型配置</span>
          </span>
          <span
            class="w-2 h-2 rounded-full shrink-0"
            :style="{ background: ws.isAIConfigured ? '#68d391' : 'var(--gk-dim)' }"
            :title="ws.isAIConfigured ? '已配置可用' : '尚未配置 API Key'"
          />
        </button>

        <button
          type="button"
          class="w-full px-3 py-2 rounded-lg text-left flex items-center gap-2.5 cursor-pointer transition-colors"
          :style="{
            background: activeSection === 'workspace' ? 'var(--gk-select)' : 'transparent',
            color: activeSection === 'workspace' ? 'var(--gk-text)' : 'var(--gk-muted)',
            fontWeight: activeSection === 'workspace' ? '600' : '400'
          }"
          @click="activeSection = 'workspace'"
        >
          <span>📁</span>
          <span>工作区与环境</span>
        </button>
      </aside>

      <!-- Right Content Canvas -->
      <div class="flex-1 overflow-y-auto p-6">
        <div class="max-w-2xl mx-auto space-y-6">
          <!-- SECTION 1: APPEARANCE & THEME -->
          <div v-if="activeSection === 'appearance'" class="space-y-5">
            <div>
              <h2 class="font-semibold" style="font-size: calc(var(--ui-font) + 3px);">外观与主题</h2>
              <p class="mt-1" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
                选择最适合你当前光线环境的界面配色主题，将同步应用于提交图谱、代码编辑器与三栏冲突解决器。
              </p>
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
              <!-- Dark Theme Card -->
              <button
                type="button"
                class="rounded-xl border-2 p-4 text-left space-y-3 cursor-pointer transition-all"
                :style="{
                  background: 'var(--gk-right)',
                  borderColor: ws.theme === 'dark' ? 'var(--gk-blue)' : 'var(--gk-border)'
                }"
                @click="ws.setTheme('dark')"
              >
                <!-- Mini Dark UI Mock -->
                <div class="h-24 rounded-lg border overflow-hidden flex flex-col" style="background: #181a20; border-color: #303643;">
                  <div class="h-5 px-2 flex items-center gap-1 border-b" style="background: #252932; border-color: #303643;">
                    <span class="w-2 h-2 rounded-full" style="background: #e05d5d;" />
                    <span class="w-2 h-2 rounded-full" style="background: #e2a43b;" />
                    <span class="w-2 h-2 rounded-full" style="background: #38a169;" />
                  </div>
                  <div class="flex-1 flex">
                    <div class="w-1/4 border-r p-1.5 space-y-1" style="background: #1f232b; border-color: #303643;">
                      <div class="h-1.5 rounded w-3/4" style="background: #4c8bf5;" />
                      <div class="h-1.5 rounded w-1/2" style="background: #4b5563;" />
                    </div>
                    <div class="flex-1 p-2 space-y-1.5">
                      <div class="h-1.5 rounded w-2/3" style="background: #3fb6c6;" />
                      <div class="h-1.5 rounded w-4/5" style="background: #374151;" />
                      <div class="h-1.5 rounded w-1/2" style="background: #b15ce6;" />
                    </div>
                  </div>
                </div>

                <div class="flex items-center justify-between">
                  <div>
                    <div class="font-semibold" style="font-size: var(--ui-font);">深色主题（Dark）</div>
                    <div style="color: var(--gk-muted); font-size: var(--ui-font-xs);">经典 GitKraken 暗色工作台，久看不刺眼</div>
                  </div>
                  <span
                    v-if="ws.theme === 'dark'"
                    class="px-2 py-0.5 rounded-full text-xs font-semibold shrink-0"
                    style="background: rgba(76, 139, 245, 0.2); color: #8ab4ff;"
                  >
                    ✓ 当前使用
                  </span>
                </div>
              </button>

              <!-- Light Theme Card -->
              <button
                type="button"
                class="rounded-xl border-2 p-4 text-left space-y-3 cursor-pointer transition-all"
                :style="{
                  background: 'var(--gk-right)',
                  borderColor: ws.theme === 'light' ? 'var(--gk-blue)' : 'var(--gk-border)'
                }"
                @click="ws.setTheme('light')"
              >
                <!-- Mini Light UI Mock -->
                <div class="h-24 rounded-lg border overflow-hidden flex flex-col" style="background: #ffffff; border-color: #d4d9e2;">
                  <div class="h-5 px-2 flex items-center gap-1 border-b" style="background: #f1f3f7; border-color: #d4d9e2;">
                    <span class="w-2 h-2 rounded-full" style="background: #e05d5d;" />
                    <span class="w-2 h-2 rounded-full" style="background: #e2a43b;" />
                    <span class="w-2 h-2 rounded-full" style="background: #38a169;" />
                  </div>
                  <div class="flex-1 flex">
                    <div class="w-1/4 border-r p-1.5 space-y-1" style="background: #f5f7fa; border-color: #d4d9e2;">
                      <div class="h-1.5 rounded w-3/4" style="background: #2563eb;" />
                      <div class="h-1.5 rounded w-1/2" style="background: #cbd5e1;" />
                    </div>
                    <div class="flex-1 p-2 space-y-1.5">
                      <div class="h-1.5 rounded w-2/3" style="background: #0e8b9c;" />
                      <div class="h-1.5 rounded w-4/5" style="background: #e2e8f0;" />
                      <div class="h-1.5 rounded w-1/2" style="background: #8b3bc9;" />
                    </div>
                  </div>
                </div>

                <div class="flex items-center justify-between">
                  <div>
                    <div class="font-semibold" style="font-size: var(--ui-font);">浅色主题（Light）</div>
                    <div style="color: var(--gk-muted); font-size: var(--ui-font-xs);">高对比度明亮风格，适合日间强光环境</div>
                  </div>
                  <span
                    v-if="ws.theme === 'light'"
                    class="px-2 py-0.5 rounded-full text-xs font-semibold shrink-0"
                    style="background: rgba(37, 99, 235, 0.16); color: var(--gk-blue);"
                  >
                    ✓ 当前使用
                  </span>
                </div>
              </button>
            </div>
          </div>

          <!-- SECTION 2: FONTS & ICONS -->
          <div v-else-if="activeSection === 'fonts'" class="space-y-6">
            <div class="flex items-start justify-between gap-4">
              <div>
                <h2 class="font-semibold" style="font-size: calc(var(--ui-font) + 3px);">字体与图标</h2>
                <p class="mt-1" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
                  分别调节界面文字/工具栏图标大小，以及代码编辑器、Diff 和三栏冲突视图的代码字号。
                </p>
              </div>
              <button
                type="button"
                class="px-3 py-1.5 rounded-md hover:bg-[var(--gk-hover)] cursor-pointer shrink-0"
                style="border: 1px solid var(--gk-border); color: var(--gk-muted); font-size: var(--ui-font-xs);"
                @click="ws.resetFontSizes()"
              >
                恢复默认
              </button>
            </div>

            <!-- UI Font Card -->
            <div
              class="rounded-xl border p-5 space-y-4"
              style="background: var(--gk-right); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between gap-2">
                <div>
                  <div class="font-semibold" style="font-size: var(--ui-font);">界面文字与工具栏图标</div>
                  <div style="color: var(--gk-muted); font-size: var(--ui-font-xs);">
                    控制顶部工具栏、冲突操作栏、分支栏及图标尺寸（默认 14px）
                  </div>
                </div>
                <span
                  class="font-mono-code px-2.5 py-0.5 rounded font-semibold"
                  style="background: var(--gk-inset); color: var(--gk-teal); border: 1px solid var(--gk-border); font-size: var(--ui-font);"
                >
                  {{ ws.uiFontSize }}px
                </span>
              </div>

              <div class="flex items-center gap-3">
                <button
                  type="button"
                  class="w-8 h-8 rounded-md border flex items-center justify-center font-bold hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35"
                  style="border-color: var(--gk-border);"
                  :disabled="ws.uiFontSize <= 12"
                  @click="ws.setUIFontSize(ws.uiFontSize - 1)"
                >
                  −
                </button>
                <input
                  type="range"
                  min="12"
                  max="18"
                  step="1"
                  :value="ws.uiFontSize"
                  class="flex-1 accent-[var(--gk-blue)] cursor-pointer"
                  @input="ws.setUIFontSize(Number(($event.target as HTMLInputElement).value))"
                />
                <button
                  type="button"
                  class="w-8 h-8 rounded-md border flex items-center justify-center font-bold hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35"
                  style="border-color: var(--gk-border);"
                  :disabled="ws.uiFontSize >= 18"
                  @click="ws.setUIFontSize(ws.uiFontSize + 1)"
                >
                  +
                </button>
              </div>

              <div class="grid grid-cols-4 gap-2">
                <button
                  v-for="p in uiPresets"
                  :key="p.value"
                  type="button"
                  class="py-1.5 rounded-md cursor-pointer transition-colors"
                  :style="{
                    background: ws.uiFontSize === p.value ? 'rgba(76, 139, 245, 0.22)' : 'var(--gk-inset)',
                    border: `1px solid ${ws.uiFontSize === p.value ? 'var(--gk-blue)' : 'var(--gk-border)'}`,
                    color: ws.uiFontSize === p.value ? '#9dc1ff' : 'var(--gk-muted)',
                    fontSize: 'var(--ui-font-xs)'
                  }"
                  @click="ws.setUIFontSize(p.value)"
                >
                  {{ p.label }} ({{ p.value }}px)
                </button>
              </div>
            </div>

            <!-- Code Font Card -->
            <div
              class="rounded-xl border p-5 space-y-4"
              style="background: var(--gk-right); border-color: var(--gk-border);"
            >
              <div class="flex items-center justify-between gap-2">
                <div>
                  <div class="font-semibold" style="font-size: var(--ui-font);">代码、Diff 与冲突预览字号</div>
                  <div style="color: var(--gk-muted); font-size: var(--ui-font-xs);">
                    控制代码编辑器、变更对比和三栏合并视图代码密度（默认 12px）
                  </div>
                </div>
                <span
                  class="font-mono-code px-2.5 py-0.5 rounded font-semibold"
                  style="background: var(--gk-inset); color: #8ab4ff; border: 1px solid var(--gk-border); font-size: var(--ui-font);"
                >
                  {{ ws.codeFontSize }}px
                </span>
              </div>

              <div class="flex items-center gap-3">
                <button
                  type="button"
                  class="w-8 h-8 rounded-md border flex items-center justify-center font-bold hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35"
                  style="border-color: var(--gk-border);"
                  :disabled="ws.codeFontSize <= 10"
                  @click="ws.setCodeFontSize(ws.codeFontSize - 1)"
                >
                  −
                </button>
                <input
                  type="range"
                  min="10"
                  max="18"
                  step="1"
                  :value="ws.codeFontSize"
                  class="flex-1 accent-[var(--gk-blue)] cursor-pointer"
                  @input="ws.setCodeFontSize(Number(($event.target as HTMLInputElement).value))"
                />
                <button
                  type="button"
                  class="w-8 h-8 rounded-md border flex items-center justify-center font-bold hover:bg-[var(--gk-hover)] cursor-pointer disabled:opacity-35"
                  style="border-color: var(--gk-border);"
                  :disabled="ws.codeFontSize >= 18"
                  @click="ws.setCodeFontSize(ws.codeFontSize + 1)"
                >
                  +
                </button>
              </div>

              <div class="grid grid-cols-4 gap-2">
                <button
                  v-for="p in codePresets"
                  :key="p.value"
                  type="button"
                  class="py-1.5 rounded-md cursor-pointer transition-colors"
                  :style="{
                    background: ws.codeFontSize === p.value ? 'rgba(76, 139, 245, 0.22)' : 'var(--gk-inset)',
                    border: `1px solid ${ws.codeFontSize === p.value ? 'var(--gk-blue)' : 'var(--gk-border)'}`,
                    color: ws.codeFontSize === p.value ? '#9dc1ff' : 'var(--gk-muted)',
                    fontSize: 'var(--ui-font-xs)'
                  }"
                  @click="ws.setCodeFontSize(p.value)"
                >
                  {{ p.label }} ({{ p.value }}px)
                </button>
              </div>

              <!-- Live Code Preview Sample -->
              <div
                class="px-4 py-3 rounded-lg border font-mono-code overflow-x-auto"
                style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
                :style="{ fontSize: `${ws.codeFontSize}px`, lineHeight: `${Math.round(ws.codeFontSize * 1.65)}px` }"
              >
                <div><span style="color: #b15ce6;">function</span> <span style="color: #8ab4ff;">positions</span>() &#123;</div>
                <div style="color: #68d391;">  if (settings.count === 1) return [[50, -1]];</div>
                <div>  return [[29, 0], [71, 0]];</div>
                <div>&#125;</div>
              </div>
            </div>
          </div>

          <!-- SECTION 3: AI MODEL CONFIGURATION -->
          <div v-else-if="activeSection === 'ai'" class="space-y-6">
            <div class="flex items-start justify-between gap-3">
              <div>
                <h2 class="font-semibold" style="font-size: calc(var(--ui-font) + 3px);">AI 模型配置</h2>
                <p class="mt-1" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
                  原生支持 OpenAI 兼容、Anthropic Claude 与 Google Gemini 三大协议。API Key 仅以 0600 权限保存在本机，直接由 Go 后端发起请求。
                </p>
              </div>
              <span
                v-if="savedHint"
                class="px-2.5 py-1 rounded text-xs font-medium shrink-0"
                style="background: rgba(56,161,105,0.2); color: #68d391;"
              >
                ✓ 已自动保存
              </span>
            </div>

            <!-- Provider Quick Presets -->
            <div
              class="rounded-xl border p-5 space-y-3"
              style="background: var(--gk-right); border-color: var(--gk-border);"
            >
              <div class="font-semibold" style="font-size: var(--ui-font);">快速选择服务商预设</div>
              <div class="grid grid-cols-2 sm:grid-cols-3 gap-2">
                <button
                  v-for="p in aiPresets"
                  :key="p.id"
                  type="button"
                  class="px-3 py-2 rounded-lg text-left cursor-pointer transition-colors"
                  :style="{
                    background: aiForm.provider === p.id ? 'rgba(76, 139, 245, 0.2)' : 'var(--gk-inset)',
                    border: `1px solid ${aiForm.provider === p.id ? 'var(--gk-blue)' : 'var(--gk-border)'}`
                  }"
                  @click="selectPreset(p)"
                >
                  <div class="font-medium truncate" style="color: var(--gk-text); font-size: var(--ui-font-sm);">
                    {{ p.name }}
                  </div>
                  <div class="truncate mt-0.5" style="color: var(--gk-dim); font-size: 11px;">
                    {{ p.tag }}
                  </div>
                </button>
              </div>
            </div>

            <!-- Protocol & Credentials Form -->
            <div
              class="rounded-xl border p-5 space-y-4"
              style="background: var(--gk-right); border-color: var(--gk-border);"
            >
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
                <div class="space-y-1.5">
                  <label class="block font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-xs);">API 协议格式</label>
                  <select
                    v-model="aiForm.protocol"
                    class="w-full px-3 py-2 rounded-md border focus:outline-none cursor-pointer"
                    style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
                    @change="saveAIConfig(false)"
                  >
                    <option value="openai">OpenAI 兼容 (/chat/completions)</option>
                    <option value="anthropic">Anthropic 原生 (/v1/messages)</option>
                    <option value="gemini">Google Gemini 原生 (:generateContent)</option>
                  </select>
                </div>

                <div class="space-y-1.5">
                  <label class="block font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-xs);">提交信息生成风格</label>
                  <select
                    v-model="aiForm.commitStyle"
                    class="w-full px-3 py-2 rounded-md border focus:outline-none cursor-pointer"
                    style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
                    @change="saveAIConfig(false)"
                  >
                    <option value="conventional-zh">Conventional Commits 中文（&lt;type&gt;(&lt;scope&gt;): &lt;subject&gt;）</option>
                    <option value="concise-zh">极简中文（精炼概括）</option>
                    <option value="conventional-en">Conventional Commits 英文</option>
                  </select>
                </div>
              </div>

              <div class="space-y-1.5">
                <label class="block font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-xs);">API Base URL</label>
                <input
                  v-model="aiForm.baseUrl"
                  type="text"
                  placeholder="例如：https://api.deepseek.com/v1 或 https://api.anthropic.com"
                  class="w-full px-3 py-2 rounded-md border font-mono-code focus:outline-none"
                  style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
                  @blur="saveAIConfig(false)"
                />
              </div>

              <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
                <div class="space-y-1.5">
                  <label class="block font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-xs);">模型名称 (Model)</label>
                  <input
                    v-model="aiForm.model"
                    type="text"
                    placeholder="如 deepseek-chat / claude-sonnet-4-20250514 / gemini-2.5-flash"
                    class="w-full px-3 py-2 rounded-md border font-mono-code focus:outline-none"
                    style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
                    @blur="saveAIConfig(false)"
                  />
                </div>

                <div class="space-y-1.5">
                  <label class="block font-medium" style="color: var(--gk-muted); font-size: var(--ui-font-xs);">
                    API Key（本地 Ollama 可留空）
                  </label>
                  <div class="flex items-center gap-1.5">
                    <input
                      v-model="aiForm.apiKey"
                      :type="showApiKey ? 'text' : 'password'"
                      placeholder="sk-..."
                      class="flex-1 min-w-0 px-3 py-2 rounded-md border font-mono-code focus:outline-none"
                      style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
                      @blur="saveAIConfig(false)"
                    />
                    <button
                      type="button"
                      class="px-2.5 py-2 rounded-md border hover:bg-[var(--gk-hover)] cursor-pointer shrink-0 text-xs"
                      style="border-color: var(--gk-border); color: var(--gk-muted);"
                      @click="showApiKey = !showApiKey"
                    >
                      {{ showApiKey ? '隐藏' : '显示' }}
                    </button>
                  </div>
                </div>
              </div>

              <!-- Action Row -->
              <div class="flex flex-wrap items-center justify-between gap-2 pt-2 border-t" style="border-color: var(--gk-divider);">
                <div class="text-xs" style="color: var(--gk-dim);">
                  自动排除锁文件、二进制与「永不提交文件」不发送给 AI
                </div>
                <div class="flex items-center gap-2">
                  <button
                    type="button"
                    class="px-3.5 py-1.5 rounded-md border hover:bg-[var(--gk-hover)] cursor-pointer font-medium disabled:opacity-45"
                    style="border-color: var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
                    :disabled="testingAI"
                    @click="runAITest"
                  >
                    {{ testingAI ? '正在测试连接...' : '测试连接' }}
                  </button>
                  <button
                    type="button"
                    class="px-4 py-1.5 rounded-md font-semibold cursor-pointer"
                    style="background: var(--gk-blue); color: #fff; font-size: var(--ui-font-sm);"
                    @click="saveAIConfig(true)"
                  >
                    保存配置
                  </button>
                </div>
              </div>

              <!-- Connection Test Feedback -->
              <div
                v-if="testResult"
                class="p-3 rounded-lg border text-xs leading-relaxed"
                :style="
                  testResult.ok
                    ? 'background: rgba(56,161,105,0.14); border-color: rgba(56,161,105,0.5); color: #86efac;'
                    : 'background: rgba(229,83,75,0.14); border-color: rgba(229,83,75,0.5); color: #ffb4ae;'
                "
              >
                {{ testResult.ok ? '✓ ' : '✕ ' }}{{ testResult.message }}
              </div>
            </div>
          </div>

          <!-- SECTION 4: WORKSPACE & ENVIRONMENT -->
          <div v-else class="space-y-6">
            <div>
              <h2 class="font-semibold" style="font-size: calc(var(--ui-font) + 3px);">工作区与本机环境</h2>
              <p class="mt-1" style="color: var(--gk-muted); font-size: var(--ui-font-sm);">
                管理快速切仓时默认扫描的本地工程根目录，并查看本机 Git 与终端运行环境。
              </p>
            </div>

            <div
              class="rounded-xl border p-5 space-y-3"
              style="background: var(--gk-right); border-color: var(--gk-border);"
            >
              <div class="font-semibold" style="font-size: var(--ui-font);">默认工程扫描目录</div>
              <div style="color: var(--gk-muted); font-size: var(--ui-font-xs);">
                欢迎页和快切面板会自动扫描该目录下的本地 Git 仓库。
              </div>
              <div class="flex items-center gap-2.5">
                <div
                  class="flex-1 px-3 py-2 rounded-md border font-mono-code truncate"
                  style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text); font-size: var(--ui-font-sm);"
                  :title="ws.defaultScanDir || '未配置'"
                >
                  {{ ws.defaultScanDir || '未配置' }}
                </div>
                <button
                  type="button"
                  class="px-3.5 py-2 rounded-md font-medium cursor-pointer shrink-0"
                  style="background: var(--gk-blue); color: #fff; font-size: var(--ui-font-sm);"
                  @click="chooseScanDirectory"
                >
                  更改目录
                </button>
              </div>
            </div>

            <div
              class="rounded-xl border p-5 space-y-3"
              style="background: var(--gk-right); border-color: var(--gk-border);"
            >
              <div class="font-semibold" style="font-size: var(--ui-font);">本机运行环境</div>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-3" style="font-size: var(--ui-font-sm);">
                <div class="p-3 rounded-lg border" style="background: var(--gk-inset); border-color: var(--gk-divider);">
                  <div style="color: var(--gk-dim); font-size: var(--ui-font-xs);">操作系统</div>
                  <div class="font-mono-code font-medium mt-0.5">{{ ws.envInfo?.os || '检测中...' }}</div>
                </div>
                <div class="p-3 rounded-lg border" style="background: var(--gk-inset); border-color: var(--gk-divider);">
                  <div style="color: var(--gk-dim); font-size: var(--ui-font-xs);">Git CLI 版本</div>
                  <div class="font-mono-code font-medium mt-0.5">{{ ws.envInfo?.gitVersion || ws.envInfo?.gitError || '检测中...' }}</div>
                </div>
              </div>
              <div v-if="ws.envInfo?.shells?.length" class="space-y-1.5 pt-1">
                <div style="color: var(--gk-dim); font-size: var(--ui-font-xs);">已探测到的本机终端 Shell</div>
                <div class="flex flex-wrap gap-2">
                  <span
                    v-for="sh in ws.envInfo.shells"
                    :key="sh.id"
                    class="px-2.5 py-1 rounded-md border font-mono-code"
                    style="background: var(--gk-inset); border-color: var(--gk-divider); color: var(--gk-text); font-size: var(--ui-font-xs);"
                  >
                    {{ sh.name }} ({{ sh.path }})
                  </span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>
