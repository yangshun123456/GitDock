<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import * as api from '../api/wails'
import type { AIActionPlan, AIPlannedGitCommand, AIReviewReport } from '../api/wails'
import { useWorkspaceStore } from '../stores/workspace'

const props = defineProps<{
  open: boolean
  initialMode?: 'assistant' | 'review'
  initialPrompt?: string
  autoRunNonce?: number
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'openAiSettings'): void
}>()

const ws = useWorkspaceStore()

const activeTab = ref<'assistant' | 'review'>(props.initialMode || 'assistant')

// Assistant (A5)
const promptText = ref('')
const planning = ref(false)
const planError = ref('')
const actionPlan = ref<AIActionPlan | null>(null)
const cmdExecState = reactive<Record<number, { running: boolean; done: boolean; ok: boolean; output: string }>>({})
const batchRunning = ref(false)
const batchAbort = ref(false)
const batchConfirmHighRisk = ref(false)
const batchCurrentStep = ref(0)
const batchTotalSteps = ref(0)

const pendingCommands = computed(() => {
  const cmds = actionPlan.value?.commands || []
  return cmds
    .map((cmd, idx) => ({ idx, cmd }))
    .filter(({ idx }) => !(cmdExecState[idx]?.done && cmdExecState[idx]?.ok))
})

const hasPendingHighRisk = computed(() => pendingCommands.value.some(({ cmd }) => cmd.riskLevel === 'high'))

const quickPrompts = [
  '撤销最近一次提交但保留代码在暂存区',
  '列出已经合并到当前分支、可清理的本地分支',
  '把当前未提交的修改临时储藏起来',
  '总结最近 10 条提交记录的主要改动'
]

// Pre-commit Code Review (A2)
const reviewing = ref(false)
const reviewError = ref('')
const reviewReport = ref<AIReviewReport | null>(null)

function resetCommandStates() {
  for (const k of Object.keys(cmdExecState)) {
    delete cmdExecState[Number(k)]
  }
}

function hasExecutedAnyCommand(): boolean {
  return Object.values(cmdExecState).some((s) => s.done && s.ok)
}

function resetAssistantState() {
  promptText.value = ''
  planError.value = ''
  actionPlan.value = null
  batchRunning.value = false
  batchAbort.value = false
  batchConfirmHighRisk.value = false
  batchCurrentStep.value = 0
  batchTotalSteps.value = 0
  resetCommandStates()
}

async function runPlan(customPrompt?: string) {
  const repoPath = ws.activeRepoPath
  if (!repoPath) return
  if (customPrompt !== undefined) {
    promptText.value = customPrompt
  }
  const q = promptText.value.trim()
  if (!q) return

  planning.value = true
  planError.value = ''
  actionPlan.value = null
  resetCommandStates()
  try {
    actionPlan.value = await api.aiPlanGitAction({ ...ws.aiConfig }, repoPath, q)
  } catch (err) {
    planError.value = err instanceof Error ? err.message : String(err)
  } finally {
    planning.value = false
  }
}

async function executeCommand(idx: number, cmd: AIPlannedGitCommand): Promise<boolean> {
  if (!ws.activeRepoPath || cmdExecState[idx]?.running) return false
  if (cmdExecState[idx]?.done && cmdExecState[idx]?.ok) return true
  batchConfirmHighRisk.value = false
  cmdExecState[idx] = { running: true, done: false, ok: false, output: '' }
  try {
    const res = await ws.runGitOp((repo) => api.aiExecutePlannedCommand(repo, cmd.args), {
      suggestedCmd: cmd.displayCmd
    })
    if (res) {
      cmdExecState[idx] = {
        running: false,
        done: true,
        ok: res.success,
        output: (res.stdout || res.stderr || res.message || '').trim()
      }
      return res.success
    } else {
      cmdExecState[idx] = { running: false, done: true, ok: false, output: '当前有其他 Git 操作正在执行，请稍后再试' }
      return false
    }
  } catch (err) {
    cmdExecState[idx] = {
      running: false,
      done: true,
      ok: false,
      output: err instanceof Error ? err.message : String(err)
    }
    return false
  }
}

async function handleExecuteAll() {
  if (batchRunning.value || ws.busyOp || !actionPlan.value) return
  const queue = [...pendingCommands.value]
  if (queue.length === 0) return

  if (hasPendingHighRisk.value && !batchConfirmHighRisk.value) {
    batchConfirmHighRisk.value = true
    return
  }

  batchConfirmHighRisk.value = false
  batchRunning.value = true
  batchAbort.value = false
  batchTotalSteps.value = queue.length
  batchCurrentStep.value = 0

  let completed = 0
  try {
    for (let i = 0; i < queue.length; i++) {
      if (batchAbort.value) {
        ws.showNotice({ type: 'warning', message: `已停止后续命令（已完成 ${completed}/${queue.length} 条）` })
        return
      }
      batchCurrentStep.value = i + 1
      const { idx, cmd } = queue[i]
      const ok = await executeCommand(idx, cmd)
      if (!ok) {
        ws.showNotice({
          type: 'error',
          message: `第 ${i + 1} 条命令（${cmd.displayCmd}）执行失败，已自动停止剩余 ${queue.length - i - 1} 条命令`
        })
        return
      }
      completed++
    }
    ws.showNotice({ type: 'success', message: `已按顺序执行全部 ${completed} 条 AI 建议命令` })
  } finally {
    batchRunning.value = false
    batchAbort.value = false
    batchCurrentStep.value = 0
    batchTotalSteps.value = 0
  }
}

async function runCodeReview() {
  const repoPath = ws.activeRepoPath
  if (!repoPath) return
  reviewing.value = true
  reviewError.value = ''
  reviewReport.value = null
  try {
    reviewReport.value = await api.aiReviewChanges({ ...ws.aiConfig }, repoPath, [...ws.activeExcludedForAI])
  } catch (err) {
    reviewError.value = err instanceof Error ? err.message : String(err)
  } finally {
    reviewing.value = false
  }
}

function riskBadgeStyle(risk: string) {
  if (risk === 'high') {
    return { bg: 'rgba(229,83,75,0.2)', color: '#ff9b95', label: '高风险' }
  }
  if (risk === 'medium') {
    return { bg: 'rgba(226,164,59,0.2)', color: '#f6d38b', label: '中风险' }
  }
  return { bg: 'rgba(56,161,105,0.18)', color: '#86efac', label: '安全 / 低风险' }
}

function severityMeta(sev: string) {
  switch (sev) {
    case 'high':
      return { bg: 'rgba(229,83,75,0.2)', color: '#ff9b95', label: '高危' }
    case 'medium':
      return { bg: 'rgba(226,164,59,0.2)', color: '#f6d38b', label: '中危' }
    case 'low':
      return { bg: 'rgba(76,139,245,0.2)', color: '#9dc1ff', label: '建议' }
    default:
      return { bg: 'rgba(154,163,180,0.18)', color: 'var(--gk-muted)', label: '提示' }
  }
}

const drawerWidth = ref(440)
const resizingDrawer = ref(false)
let resizeStartX = 0
let resizeStartW = 440

function startDrawerResize(ev: MouseEvent) {
  resizingDrawer.value = true
  resizeStartX = ev.clientX
  resizeStartW = drawerWidth.value
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
  window.addEventListener('mousemove', onDrawerResizeMove)
  window.addEventListener('mouseup', stopDrawerResize)
}

function onDrawerResizeMove(ev: MouseEvent) {
  if (!resizingDrawer.value) return
  const dx = resizeStartX - ev.clientX
  drawerWidth.value = Math.min(720, Math.max(340, Math.round(resizeStartW + dx)))
}

function stopDrawerResize() {
  if (!resizingDrawer.value) return
  resizingDrawer.value = false
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
  window.removeEventListener('mousemove', onDrawerResizeMove)
  window.removeEventListener('mouseup', stopDrawerResize)
}

let lastAutoRunNonce = 0

watch(
  () => [props.open, props.initialMode, props.autoRunNonce] as const,
  ([isOpen, mode, nonce]) => {
    if (isOpen) {
      if (hasExecutedAnyCommand()) {
        resetAssistantState()
      }
      activeTab.value = mode || 'assistant'
      if (typeof nonce === 'number' && nonce > 0 && nonce !== lastAutoRunNonce && props.initialPrompt?.trim()) {
        lastAutoRunNonce = nonce
        activeTab.value = 'assistant'
        resetAssistantState()
        promptText.value = props.initialPrompt.trim()
        if (ws.isAIConfigured && !planning.value) {
          void runPlan(props.initialPrompt.trim())
        }
      } else if (mode === 'review' && ws.isAIConfigured && !reviewing.value) {
        void runCodeReview()
      }
    } else {
      if (hasExecutedAnyCommand()) {
        resetAssistantState()
      }
    }
  },
  { immediate: true }
)

watch(activeTab, (nextTab, prevTab) => {
  if (prevTab === 'assistant' && nextTab !== 'assistant' && hasExecutedAnyCommand()) {
    resetAssistantState()
  }
})

watch(
  () => ws.activeRepoPath,
  () => {
    resetAssistantState()
    reviewError.value = ''
    reviewReport.value = null
  }
)

onBeforeUnmount(() => {
  stopDrawerResize()
})
</script>

<template>
  <template v-if="open">
    <!-- Draggable Left Edge Resize Handle -->
    <div
      class="w-1.5 -mx-0.5 z-20 shrink-0 cursor-col-resize transition-colors select-none hover:bg-[var(--gk-blue)]/45"
      :style="resizingDrawer ? { background: 'rgba(177, 92, 230, 0.55)' } : undefined"
      title="左右拖动调整 AI 助手抽屉宽度（双击恢复默认）"
      @mousedown.prevent="startDrawerResize"
      @dblclick="drawerWidth = 440"
    />

    <aside
      class="shrink-0 h-full flex flex-col border-l overflow-hidden"
      :style="{
        width: `${drawerWidth}px`,
        background: 'var(--gk-right)',
        borderColor: 'var(--gk-border)',
        color: 'var(--gk-text)',
        boxShadow: '-8px 0 24px rgba(0, 0, 0, 0.18)'
      }"
      @keydown.esc.stop="emit('close')"
    >
      <!-- Header -->
      <div
        class="px-3.5 py-2.5 border-b space-y-2 shrink-0 select-none"
        style="background: var(--gk-toolbar); border-color: var(--gk-border);"
      >
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-2 min-w-0">
            <span
              class="w-6 h-6 rounded-md flex items-center justify-center shrink-0 text-xs"
              style="background: rgba(177, 92, 230, 0.22); color: #d6a8ff;"
            >
              ✨
            </span>
            <span class="text-[13.5px] font-semibold truncate">AI 助手</span>
            <span class="font-mono-code text-[11px] truncate" style="color: var(--gk-dim);">
              {{ ws.aiConfig.model || '未配置模型' }}
            </span>
          </div>

          <div class="flex items-center gap-1.5 shrink-0">
            <button
              type="button"
              class="px-2 py-0.5 rounded text-xs hover:bg-[var(--gk-hover)] cursor-pointer"
              style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
              @click="emit('openAiSettings')"
            >
              模型配置
            </button>
            <button
              type="button"
              class="w-6 h-6 rounded flex items-center justify-center hover:bg-[var(--gk-hover)] cursor-pointer text-xs"
              style="color: var(--gk-muted);"
              title="收起 AI 助手抽屉"
              @click="emit('close')"
            >
              ✕
            </button>
          </div>
        </div>

        <div class="grid grid-cols-2 gap-1 p-0.5 rounded-lg border" style="background: var(--gk-inset); border-color: var(--gk-border);">
          <button
            type="button"
            class="py-1 rounded-md text-xs font-medium cursor-pointer transition-colors"
            :style="
              activeTab === 'assistant'
                ? 'background: var(--gk-toolbar); color: var(--gk-text);'
                : 'color: var(--gk-muted);'
            "
            @click="activeTab = 'assistant'"
          >
            💬 Git 操作助手
          </button>
          <button
            type="button"
            class="py-1 rounded-md text-xs font-medium cursor-pointer transition-colors"
            :style="
              activeTab === 'review'
                ? 'background: var(--gk-toolbar); color: var(--gk-text);'
                : 'color: var(--gk-muted);'
            "
            @click="activeTab = 'review'"
          >
            🔍 提交前代码审查
          </button>
        </div>
      </div>

      <!-- Unconfigured Warning -->
      <div
        v-if="!ws.isAIConfigured"
        class="p-6 flex flex-col items-center justify-center text-center space-y-3"
      >
        <div class="text-base font-semibold">尚未配置 AI API Key</div>
        <p class="text-[13px] max-w-md" style="color: var(--gk-muted);">
          支持 OpenAI 兼容（DeepSeek / OpenAI / 通义千问 / 硅基流动 / Ollama）、Anthropic Claude 原生与 Google Gemini 原生协议。配置完成后即可使用全部 AI 能力。
        </p>
        <button
          type="button"
          class="px-4 py-2 rounded-lg text-xs font-semibold cursor-pointer"
          style="background: var(--gk-blue); color: #fff;"
          @click="emit('openAiSettings')"
        >
          前往设置页配置 AI 模型
        </button>
      </div>

      <!-- TAB 1: NATURAL LANGUAGE GIT ASSISTANT -->
      <div v-else-if="activeTab === 'assistant'" class="flex-1 overflow-y-auto p-4 space-y-4">
        <form class="space-y-2.5" @submit.prevent="runPlan()">
          <div class="space-y-2">
            <textarea
              v-model="promptText"
              rows="3"
              placeholder="用中文描述你想执行的 Git 操作或提问，例如：撤销最近两次提交但保留修改...（Enter 发送，Shift+Enter 换行）"
              class="w-full px-3 py-2 rounded-lg border text-[13px] focus:outline-none resize-none leading-relaxed"
              style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
              :disabled="planning"
              @keydown.enter.exact.prevent="runPlan()"
            />
            <div class="flex items-center justify-end">
              <button
                type="submit"
                class="px-3.5 py-1.5 rounded-lg text-xs font-semibold cursor-pointer shrink-0 disabled:opacity-45"
                style="background: var(--gk-blue); color: #fff;"
                :disabled="planning || !promptText.trim()"
              >
                {{ planning ? '分析中...' : '生成方案' }}
              </button>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-xs" style="color: var(--gk-dim);">快捷示例：</span>
            <button
              v-for="qp in quickPrompts"
              :key="qp"
              type="button"
              class="px-2.5 py-1 rounded-full text-xs text-left hover:bg-[var(--gk-hover)] cursor-pointer"
              style="background: var(--gk-inset); border: 1px solid var(--gk-border); color: var(--gk-muted);"
              :disabled="planning"
              @click="runPlan(qp)"
            >
              {{ qp }}
            </button>
          </div>
        </form>

        <div
          v-if="planError"
          class="p-3.5 rounded-lg border text-[13px]"
          style="background: rgba(229,83,75,0.12); border-color: rgba(229,83,75,0.45); color: #ffb4ae;"
        >
          {{ planError }}
        </div>

        <div v-if="planning" class="py-8 text-center text-[13.5px]" style="color: var(--gk-muted);">
          正在结合当前仓库分支与提交历史规划安全方案...
        </div>

        <template v-else-if="actionPlan">
          <div
            class="p-4 rounded-xl border text-[13.5px] leading-relaxed whitespace-pre-wrap"
            style="background: var(--gk-inset); border-color: var(--gk-border); color: var(--gk-text);"
          >
            {{ actionPlan.answer }}
          </div>

          <div v-if="actionPlan.commands.length > 0" class="space-y-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="text-xs font-semibold" style="color: var(--gk-muted);">
                建议执行的 Git 命令（支持逐条确认或一键按序执行，遇错自动中止）
              </div>

              <div v-if="actionPlan.commands.length >= 2" class="flex items-center gap-2 shrink-0">
                <template v-if="batchRunning">
                  <span class="text-xs font-mono-code flex items-center gap-1.5" style="color: var(--gk-teal);">
                    <svg class="w-3.5 h-3.5 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
                      <path d="M12 3a9 9 0 1 0 9 9" stroke-linecap="round" />
                    </svg>
                    <span>顺序执行中 ({{ batchCurrentStep }}/{{ batchTotalSteps }})...</span>
                  </span>
                  <button
                    type="button"
                    class="px-2.5 py-1 rounded text-xs font-medium cursor-pointer hover:bg-[var(--gk-hover)]"
                    style="border: 1px solid rgba(229,83,75,0.5); color: #ff9b95;"
                    @click="batchAbort = true"
                  >
                    停止后续
                  </button>
                </template>
                <span
                  v-else-if="pendingCommands.length === 0"
                  class="px-2.5 py-1 rounded text-xs font-semibold select-none"
                  style="background: rgba(56,161,105,0.18); color: #86efac;"
                >
                  ✓ 全部已执行
                </span>
                <template v-else-if="batchConfirmHighRisk">
                  <button
                    type="button"
                    class="px-2 py-1 rounded text-xs cursor-pointer hover:bg-[var(--gk-hover)]"
                    style="border: 1px solid var(--gk-border); color: var(--gk-muted);"
                    @click="batchConfirmHighRisk = false"
                  >
                    取消
                  </button>
                  <button
                    type="button"
                    class="px-3 py-1 rounded text-xs font-semibold cursor-pointer"
                    style="background: var(--gk-red); color: #fff;"
                    :disabled="ws.busyOp"
                    @click="handleExecuteAll"
                  >
                    ⚠ 含高风险命令，确认全部执行 ({{ pendingCommands.length }})
                  </button>
                </template>
                <button
                  v-else
                  type="button"
                  class="px-3 py-1 rounded text-xs font-semibold cursor-pointer disabled:opacity-45"
                  style="background: var(--gk-blue); color: #fff;"
                  :disabled="ws.busyOp"
                  @click="handleExecuteAll"
                >
                  ▶ 一键顺序执行 ({{ pendingCommands.length }} 条)
                </button>
              </div>
            </div>

            <div
              v-for="(cmd, idx) in actionPlan.commands"
              :key="idx"
              class="rounded-xl border p-3.5 space-y-2"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex items-center gap-2 min-w-0">
                  <span
                    class="px-2 py-0.5 rounded text-[11px] font-semibold shrink-0"
                    :style="{
                      background: riskBadgeStyle(cmd.riskLevel).bg,
                      color: riskBadgeStyle(cmd.riskLevel).color
                    }"
                  >
                    {{ riskBadgeStyle(cmd.riskLevel).label }}
                  </span>
                  <code class="font-mono-code text-[13px] truncate" style="color: #9dc1ff;">
                    $ {{ cmd.displayCmd }}
                  </code>
                </div>

                <span
                  v-if="cmdExecState[idx]?.done && cmdExecState[idx]?.ok"
                  class="px-3 py-1 rounded text-xs font-semibold shrink-0 select-none"
                  style="background: rgba(56,161,105,0.18); color: #86efac;"
                >
                  ✓ 已执行
                </span>
                <button
                  v-else
                  type="button"
                  class="px-3 py-1 rounded text-xs font-semibold cursor-pointer shrink-0 disabled:opacity-45"
                  :style="{
                    background: cmd.riskLevel === 'high' ? 'var(--gk-red)' : 'var(--gk-green-btn-active)',
                    color: '#fff'
                  }"
                  :disabled="cmdExecState[idx]?.running || batchRunning || ws.busyOp"
                  @click="executeCommand(idx, cmd)"
                >
                  {{ cmdExecState[idx]?.running ? '执行中...' : '确认执行' }}
                </button>
              </div>

              <div class="text-xs" style="color: var(--gk-muted);">{{ cmd.explanation }}</div>

              <pre
                v-if="cmdExecState[idx]?.done && cmdExecState[idx]?.output"
                class="p-2.5 rounded-lg font-mono-code text-xs overflow-x-auto max-h-40 whitespace-pre-wrap"
                :style="
                  cmdExecState[idx].ok
                    ? 'background: var(--gk-term); color: #86efac; border: 1px solid rgba(56,161,105,0.4);'
                    : 'background: rgba(229,83,75,0.12); color: #ffb4ae; border: 1px solid rgba(229,83,75,0.4);'
                "
              >{{ cmdExecState[idx].output }}</pre>
            </div>
          </div>
        </template>
      </div>

      <!-- TAB 2: PRE-COMMIT AI CODE REVIEW -->
      <div v-else class="flex-1 overflow-y-auto p-4 space-y-4">
        <div class="flex items-center justify-between gap-3">
          <div class="text-[13px]" style="color: var(--gk-muted);">
            审查当前已勾选的文件变更（自动跳过未勾选、锁文件与永不提交文件）。
          </div>
          <button
            type="button"
            class="px-3.5 py-1.5 rounded-lg text-xs font-semibold cursor-pointer shrink-0 disabled:opacity-45"
            style="background: var(--gk-blue); color: #fff;"
            :disabled="reviewing"
            @click="runCodeReview"
          >
            {{ reviewing ? '审查中...' : reviewReport ? '重新审查' : '开始 AI 审查' }}
          </button>
        </div>

        <div
          v-if="reviewError"
          class="p-3.5 rounded-lg border text-[13px]"
          style="background: rgba(229,83,75,0.12); border-color: rgba(229,83,75,0.45); color: #ffb4ae;"
        >
          {{ reviewError }}
        </div>

        <div v-if="reviewing" class="py-10 text-center text-[13.5px]" style="color: var(--gk-muted);">
          正在扫描代码变更中的潜在 Bug、调试残留与安全隐患...
        </div>

        <template v-else-if="reviewReport">
          <div
            class="p-4 rounded-xl border flex items-start justify-between gap-3"
            style="background: var(--gk-inset); border-color: var(--gk-border);"
          >
            <div class="space-y-1">
              <div class="flex items-center gap-2">
                <span
                  class="px-2 py-0.5 rounded text-xs font-semibold"
                  :style="{
                    background: riskBadgeStyle(reviewReport.overallRisk).bg,
                    color: riskBadgeStyle(reviewReport.overallRisk).color
                  }"
                >
                  整体风险：{{ riskBadgeStyle(reviewReport.overallRisk).label }}
                </span>
                <span class="text-xs" style="color: var(--gk-dim);">
                  审查范围：已勾选的变更文件
                </span>
              </div>
              <div class="text-[13.5px] leading-relaxed">{{ reviewReport.summary }}</div>
            </div>
          </div>

          <div
            v-if="reviewReport.issues.length === 0"
            class="p-6 rounded-xl border text-center text-[13.5px]"
            style="background: rgba(56,161,105,0.1); border-color: rgba(56,161,105,0.4); color: #86efac;"
          >
            ✓ 未发现明显 Bug、安全风险或调试残留，可以放心提交！
          </div>

          <div v-else class="space-y-2.5">
            <div
              v-for="(iss, idx) in reviewReport.issues"
              :key="idx"
              class="rounded-xl border p-3.5 space-y-1.5"
              style="background: var(--gk-inset); border-color: var(--gk-border);"
            >
              <div class="flex flex-wrap items-center gap-2">
                <span
                  class="px-2 py-0.5 rounded text-[11px] font-semibold"
                  :style="{
                    background: severityMeta(iss.severity).bg,
                    color: severityMeta(iss.severity).color
                  }"
                >
                  {{ severityMeta(iss.severity).label }}
                </span>
                <span class="font-semibold text-[13.5px]">{{ iss.title }}</span>
                <span v-if="iss.file" class="font-mono-code text-xs ml-auto" style="color: var(--gk-teal);">
                  {{ iss.file }}
                </span>
              </div>
              <div class="text-[13px] leading-relaxed" style="color: var(--gk-muted);">{{ iss.detail }}</div>
              <div v-if="iss.suggestion" class="text-xs pt-1" style="color: #86efac;">
                💡 建议：{{ iss.suggestion }}
              </div>
            </div>
          </div>
        </template>
      </div>
    </aside>
  </template>
</template>
